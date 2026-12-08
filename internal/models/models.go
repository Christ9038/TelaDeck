// Package models lists installed weights and downloads the documented ones.
package models

import (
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

var Folders = []string{"diffusion_models", "text_encoders", "vae", "loras", "refmods"}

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
	MS    string `json:"ms,omitempty"`
	Size  int64  `json:"size"`
	SHA   string `json:"sha256"`
	Keep  bool   `json:"keep,omitempty"` // keep the repo sub-folder under dest
	State string `json:"state"`          // missing | partial | queued | downloading | verifying | installed | error
	Done  int64  `json:"done"`
	Total int64  `json:"total"`
	Error string `json:"error,omitempty"`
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

func (s *Store) target(it Item) string { return filepath.Join(s.cfg.ModelsDir(), it.rel()) }

func (s *Store) Catalog() []Item {
	items := append([]Item(nil), s.items...)
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range items {
		it := &items[i]
		it.State = "missing"
		for _, root := range s.cfg.ModelRoots() {
			if st, err := os.Stat(filepath.Join(root, it.rel())); err == nil {
				it.State, it.Done, it.Total = "installed", st.Size(), st.Size()
				break
			}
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
	return os.Rename(part, dst)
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
