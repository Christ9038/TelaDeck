// Package models lists installed weights and downloads the documented ones.
package models

import (
	"context"
	_ "embed"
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
	ID    string  `json:"id"`
	Repo  string  `json:"repo"`
	File  string  `json:"file"`
	Dest  string  `json:"dest"`
	Set   string  `json:"set"`
	GB    float64 `json:"gb,omitempty"`
	Keep  bool    `json:"keep,omitempty"` // keep the repo sub-folder under dest
	State string  `json:"state"`          // missing | partial | queued | downloading | installed | error
	Done  int64   `json:"done"`
	Total int64   `json:"total"`
	Error string  `json:"error,omitempty"`
}

type Store struct {
	cfg *config.Config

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
	return &Store{cfg: cfg, state: map[string]*progress{}, slot: make(chan struct{}, 1), client: &http.Client{}}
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
	items := catalog()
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

func find(id string) (Item, error) {
	for _, it := range catalog() {
		if it.ID == id {
			return it, nil
		}
	}
	return Item{}, fmt.Errorf("unknown model %q", id)
}

// Download starts a resumable background transfer.
func (s *Store) Download(id string) error {
	it, err := find(id)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if p := s.state[id]; p != nil && (p.state == "queued" || p.state == "downloading") {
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
			err = s.fetch(ctx, it, p)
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

func (s *Store) fetch(ctx context.Context, it Item, p *progress) error {
	endpoint := strings.TrimRight(s.cfg.Getenv("HF_ENDPOINT"), "/")
	if endpoint == "" {
		endpoint = "https://huggingface.co"
	}
	dst := s.target(it)
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	part := dst + ".part"
	var have int64
	if st, err := os.Stat(part); err == nil {
		have = st.Size()
	}
	req, err := http.NewRequestWithContext(ctx, "GET", endpoint+"/"+it.Repo+"/resolve/main/"+it.File, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "teladeck")
	if t := s.cfg.Getenv("HF_TOKEN"); t != "" {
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
	case http.StatusRequestedRangeNotSatisfiable:
		os.Remove(part)
		return fmt.Errorf("stale partial file removed; start the download again")
	default:
		return fmt.Errorf("download failed: %s", res.Status)
	}
	f, err := os.OpenFile(part, flags, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	s.set(func() { p.done, p.total = have, have+max(res.ContentLength, 0) })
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
			break
		}
		if rerr != nil {
			return rerr
		}
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(part, dst)
}
