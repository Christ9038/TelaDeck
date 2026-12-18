// Package models lists installed weights and downloads the documented ones.
package models

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"

	"teladeck/internal/config"
)

//go:embed catalog.json
var catalogJSON []byte

var Folders = []string{"diffusion_models", "text_encoders", "vae", "loras", "refmods", "dials", "model_patches", "latent_upscale_models"}

type File struct {
	Folder string `json:"folder"`
	Name   string `json:"name"` // as passed to tela
	Path   string `json:"path"`
	Size   int64  `json:"size"`
}

type Item struct {
	ID   string `json:"id"`
	Repo string `json:"repo"`
	File string `json:"file"`
	Dest string `json:"dest"`
	Set  string `json:"set"`
	// MS is the ModelScope repository holding a byte-identical copy, if any.
	MS string `json:"ms,omitempty"`
	// Gated marks a Hugging Face repository that asks for a login and an accepted
	// license first: it needs HF_TOKEN, or the ModelScope copy.
	Gated bool   `json:"gated,omitempty"`
	Size  int64  `json:"size"`
	SHA   string `json:"sha256"`
	Keep  bool   `json:"keep,omitempty"` // keep the repo sub-folder under dest
	// Programs rather than weights: fetched from URL into the tools folder, and
	// unpacked there when Unzip is set. Marker is a file inside Dest that exists once installed.
	Tool   bool   `json:"tool,omitempty"`
	URL    string `json:"url,omitempty"`
	Unzip  bool   `json:"unzip,omitempty"`
	Marker string `json:"marker,omitempty"`
	State  string `json:"state"` // missing | partial | queued | downloading | verifying | installed | error
	Done   int64  `json:"done"`
	Total  int64  `json:"total"`
	Error  string `json:"error,omitempty"`
}

// Download sources.
const (
	HuggingFace = "huggingface"
	ModelScope  = "modelscope"
)

type Store struct {
	cfg   *config.Config
	items []Item

	mu     sync.Mutex
	state  map[string]*progress
	slot   chan struct{} // one transfer at a time
	client *http.Client
}

type progress struct {
	state, err  string
	done, total int64
	cancel      context.CancelFunc
}

func New(cfg *config.Config) *Store {
	return &Store{cfg: cfg, items: catalog(), state: map[string]*progress{}, slot: make(chan struct{}, 1), client: &http.Client{}}
}

// Installed scans every model root; the first root wins on duplicate names.
func (s *Store) Installed() []File {
	out := []File{}
	seen := map[string]bool{}
	for _, root := range s.cfg.ModelRoots() {
		for _, folder := range Folders {
			base := filepath.Join(root, folder)
			if real, err := filepath.EvalSymlinks(base); err == nil {
				filepath.WalkDir(real, func(p string, d fs.DirEntry, err error) error {
					if err != nil || d.IsDir() || !strings.HasSuffix(p, ".safetensors") {
						return nil
					}
					rel, _ := filepath.Rel(real, p)
					name := filepath.ToSlash(rel)
					if folder == "refmods" {
						name = strings.TrimSuffix(name, ".safetensors")
					}
					if st, err := os.Stat(p); err == nil && !seen[folder+"/"+name] {
						seen[folder+"/"+name] = true
						out = append(out, File{folder, name, filepath.Join(base, rel), st.Size()})
					}
					return nil
				})
			}
		}
	}
	return out
}

func (it Item) rel() string {
	name := path.Base(it.File)
	if it.Keep {
		name = it.File
	}
	return filepath.Join(it.Dest, filepath.FromSlash(name))
}

func catalog() []Item {
	var items []Item
	if err := json.Unmarshal(catalogJSON, &items); err != nil {
		panic(err)
	}
	for i := range items {
		items[i].ID = items[i].Repo + "/" + items[i].File
	}
	return items
}

func (s *Store) base(it Item) string {
	if it.Tool {
		return s.cfg.Tools()
	}
	return s.cfg.ModelsDir()
}

func (s *Store) target(it Item) string { return filepath.Join(s.base(it), it.rel()) }

// installed reports whether the item is in place, and its size.
func (s *Store) installed(it Item) (int64, bool) {
	if it.Tool {
		if it.Marker != "" {
			_, err := os.Stat(filepath.Join(s.base(it), it.Dest, it.Marker))
			return it.Size, err == nil
		}
		st, err := os.Stat(s.target(it))
		return it.Size, err == nil && !st.IsDir()
	}
	for _, root := range s.cfg.ModelRoots() {
		if st, err := os.Stat(filepath.Join(root, it.rel())); err == nil {
			return st.Size(), true
		}
	}
	return 0, false
}

func (s *Store) Catalog() []Item {
	items := append([]Item(nil), s.items...)
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range items {
		it := &items[i]
		it.State = "missing"
		if size, ok := s.installed(*it); ok {
			it.State, it.Done, it.Total = "installed", size, size
		}
		if it.State == "missing" {
			if st, err := os.Stat(s.target(*it) + ".part"); err == nil {
				it.State, it.Done = "partial", st.Size()
			}
		}
		if p := s.state[it.ID]; p != nil && it.State != "installed" {
			it.State, it.Done, it.Total, it.Error = p.state, max(p.done, it.Done), p.total, p.err
		}
	}
	return items
}

func (s *Store) find(id string) (Item, error) {
	for _, it := range s.items {
		if it.ID == id {
			return it, nil
		}
	}
	return Item{}, fmt.Errorf("unknown model %q", id)
}

// url builds the download address of an item on a source.
func (s *Store) url(it Item, source string) (string, error) {
	if it.URL != "" {
		return it.URL, nil // a program release: one address whatever the chosen source
	}
	env, base, repo, branch := "HF_ENDPOINT", "https://huggingface.co", it.Repo, "/resolve/main/"
	switch source {
	case "", HuggingFace:
	case ModelScope:
		if it.MS == "" {
			return "", fmt.Errorf("%s is not available on ModelScope", it.File)
		}
		env, base, repo, branch = "MODELSCOPE_ENDPOINT", "https://modelscope.cn/models", it.MS, "/resolve/master/"
	default:
		return "", fmt.Errorf("unknown download source %q", source)
	}
	if v := s.cfg.Getenv(env); v != "" {
		base = strings.TrimRight(v, "/")
	}
	return base + "/" + repo + branch + it.File, nil
}

// Download starts a resumable background transfer. Sources hold identical
// files, so a partial download may be resumed from either.
func (s *Store) Download(id, source string) error {
	it, err := s.find(id)
	if err != nil {
		return err
	}
	url, err := s.url(it, source)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if p := s.state[id]; p != nil && p.state != "error" {
		return nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	p := &progress{state: "queued", cancel: cancel}
	s.state[id] = p
	go func() {
		defer cancel()
		var err error
		select {
		case s.slot <- struct{}{}:
			s.set(func() { p.state = "downloading" })
			err = s.fetch(ctx, it, url, source != ModelScope, p)
			<-s.slot
		case <-ctx.Done():
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if ctx.Err() != nil || err == nil {
			if s.state[id] == p {
				delete(s.state, id)
			}
			return
		}
		p.state, p.err = "error", err.Error()
	}()
	return nil
}

func (s *Store) set(fn func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fn()
}

// Cancel stops a transfer; the partial file is kept for resuming.
func (s *Store) Cancel(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p := s.state[id]; p != nil {
		p.cancel()
		delete(s.state, id)
	}
}

// fetch downloads into a .part file and installs it once the hash matches.
func (s *Store) fetch(ctx context.Context, it Item, url string, isHF bool, p *progress) error {
	dst := s.target(it)
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	part := dst + ".part"
	var have int64
	if st, err := os.Stat(part); err == nil {
		have = st.Size()
	}
	if have > it.Size {
		have = 0
	}
	if have < it.Size {
		if err := s.transfer(ctx, url, isHF, part, have, it.Size, p); err != nil {
			return err
		}
	}
	s.set(func() { p.state, p.done, p.total = "verifying", it.Size, it.Size })
	sum, size, err := hashFile(ctx, part)
	if err != nil {
		return err
	}
	if size < it.Size {
		return fmt.Errorf("download incomplete; start it again to resume")
	}
	if sum != it.SHA {
		os.Remove(part)
		return fmt.Errorf("checksum mismatch; the downloaded file was removed")
	}
	if it.Unzip {
		defer os.Remove(part)
		return install(part, filepath.Dir(dst), it.File)
	}
	return os.Rename(part, dst)
}

// install unpacks an archive beside its destination and moves the result into
// place, so a half-unpacked program never looks installed.
func install(archive, dir, name string) error {
	tmp, err := os.MkdirTemp(dir, ".unpack-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	unpack := unzip
	if strings.HasSuffix(name, ".tgz") || strings.HasSuffix(name, ".tar.gz") {
		unpack = untar
	}
	if err := unpack(archive, tmp); err != nil {
		return err
	}
	entries, err := os.ReadDir(tmp)
	if err != nil {
		return err
	}
	for _, e := range entries {
		final := filepath.Join(dir, e.Name())
		if err := os.RemoveAll(final); err != nil {
			return err
		}
		if err := os.Rename(filepath.Join(tmp, e.Name()), final); err != nil {
			return err
		}
	}
	return nil
}

// unzip extracts an archive, refusing paths that leave dir. Files that were
// executable in the archive stay so.
func unzip(archive, dir string) error {
	zr, err := zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer zr.Close()
	root, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	for _, f := range zr.File {
		dst := filepath.Join(root, f.Name)
		if rel, err := filepath.Rel(root, dst); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return fmt.Errorf("the archive contains an unsafe path: %s", f.Name)
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(dst, 0o755); err != nil {
				return err
			}
			continue
		}
		if f.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		mode := os.FileMode(0o644)
		if f.Mode()&0o111 != 0 {
			mode = 0o755
		}
		if err := copyZipFile(f, dst, mode); err != nil {
			return err
		}
	}
	return nil
}

// untar extracts a .tar.gz under the same rules as unzip. Links are kept only
// when they name a file beside themselves, as library version links do.
func untar(archive, dir string) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	root, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		dst := filepath.Join(root, h.Name)
		if rel, err := filepath.Rel(root, dst); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return fmt.Errorf("the archive contains an unsafe path: %s", h.Name)
		}
		if h.Typeflag == tar.TypeDir {
			if err := os.MkdirAll(dst, 0o755); err != nil {
				return err
			}
			continue
		}
		if h.Typeflag != tar.TypeReg && h.Typeflag != tar.TypeSymlink {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		// An earlier entry may have left a link here; never write through one.
		if err := os.Remove(dst); err != nil && !os.IsNotExist(err) {
			return err
		}
		if h.Typeflag == tar.TypeSymlink {
			if h.Linkname != filepath.Base(h.Linkname) || h.Linkname == ".." || h.Linkname == "." {
				return fmt.Errorf("the archive contains an unsafe link: %s -> %s", h.Name, h.Linkname)
			}
			if err := os.Symlink(h.Linkname, dst); err != nil {
				return err
			}
			continue
		}
		mode := os.FileMode(0o644)
		if h.Mode&0o111 != 0 {
			mode = 0o755
		}
		out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
		if err != nil {
			return err
		}
		if _, err := io.Copy(out, tr); err != nil {
			out.Close()
			return err
		}
		if err := out.Close(); err != nil {
			return err
		}
	}
}

func copyZipFile(f *zip.File, dst string, mode os.FileMode) error {
	in, err := f.Open()
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func (s *Store) transfer(ctx context.Context, url string, isHF bool, part string, have, size int64, p *progress) error {
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "teladeck")
	// The Hugging Face token must never reach another service.
	if t := s.cfg.Getenv("HF_TOKEN"); t != "" && isHF {
		req.Header.Set("Authorization", "Bearer "+t) // dropped by net/http on cross-host redirects
	}
	if have > 0 {
		req.Header.Set("Range", fmt.Sprintf("bytes=%d-", have))
	}
	res, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	flags := os.O_CREATE | os.O_WRONLY
	switch res.StatusCode {
	case http.StatusOK:
		flags, have = flags|os.O_TRUNC, 0
	case http.StatusPartialContent:
		flags |= os.O_APPEND
	case http.StatusUnauthorized, http.StatusForbidden:
		if isHF {
			return fmt.Errorf("download failed: %s. Hugging Face wants a login for this file: accept its license there and set HF_TOKEN, or download from ModelScope / "+
				"下载失败：%s。Hugging Face 要求登录：请在其页面同意许可并设置 HF_TOKEN，或改用 ModelScope 下载", res.Status, res.Status)
		}
		return fmt.Errorf("download failed: %s", res.Status)
	default:
		return fmt.Errorf("download failed: %s", res.Status)
	}
	f, err := os.OpenFile(part, flags, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	s.set(func() { p.done, p.total = have, size })
	buf := make([]byte, 1<<20)
	for {
		n, rerr := res.Body.Read(buf)
		if n > 0 {
			if _, err := f.Write(buf[:n]); err != nil {
				return err
			}
			s.set(func() { p.done += int64(n) })
		}
		if rerr == io.EOF {
			return f.Close()
		}
		if rerr != nil {
			return rerr
		}
	}
}

func hashFile(ctx context.Context, path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	var size int64
	buf := make([]byte, 1<<20)
	for ctx.Err() == nil {
		n, err := f.Read(buf)
		h.Write(buf[:n])
		size += int64(n)
		if err == io.EOF {
			return hex.EncodeToString(h.Sum(nil)), size, nil
		}
		if err != nil {
			return "", 0, err
		}
	}
	return "", 0, ctx.Err()
}
