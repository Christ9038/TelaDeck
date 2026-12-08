package models

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"teladeck/internal/config"
)

func wait(t *testing.T, s *Store) Item {
	t.Helper()
	for range 300 {
		it := s.Catalog()[0]
		if it.State == "installed" || it.State == "error" {
			return it
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("download did not finish")
	return Item{}
}

func TestDownloadSources(t *testing.T) {
	data := bytes.Repeat([]byte("weights"), 1000)
	sum := sha256.Sum256(data)
	var mu sync.Mutex
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.URL.Path+" auth="+r.Header.Get("Authorization")+" range="+r.Header.Get("Range"))
		mu.Unlock()
		http.ServeContent(w, r, "f", time.Time{}, bytes.NewReader(data))
	}))
	defer srv.Close()
	t.Setenv("HF_ENDPOINT", srv.URL+"/hf")
	t.Setenv("MODELSCOPE_ENDPOINT", srv.URL+"/ms")
	t.Setenv("HF_TOKEN", "secret")
	t.Setenv("TELA_MODELS", t.TempDir())
	t.Setenv("COMFYUI_MODELS", "off")
	cfg, err := config.New(t.TempDir(), "tela", nil)
	if err != nil {
		t.Fatal(err)
	}
	s := New(cfg)
	item := Item{ID: "a", Repo: "org/repo", MS: "mirror/repo", File: "dir/f.safetensors", Dest: "vae",
		Size: int64(len(data)), SHA: hex.EncodeToString(sum[:])}
	s.items = []Item{item}

	// Resume a partial file from ModelScope without leaking the HF token.
	part := s.target(item) + ".part"
	os.MkdirAll(strings.TrimSuffix(part, "/f.safetensors.part"), 0o755)
	os.WriteFile(part, data[:100], 0o644)
	if err := s.Download("a", ModelScope); err != nil {
		t.Fatal(err)
	}
	if it := wait(t, s); it.State != "installed" {
		t.Fatalf("%+v", it)
	}
	mu.Lock()
	want := "/ms/mirror/repo/resolve/master/dir/f.safetensors auth= range=bytes=100-"
	if len(seen) != 1 || seen[0] != want {
		t.Errorf("requests: %q", seen)
	}
	seen = nil
	mu.Unlock()

	// A file that does not match the hash is never installed.
	os.Remove(s.target(item))
	s.items[0].SHA = strings.Repeat("0", 64)
	if err := s.Download("a", HuggingFace); err != nil {
		t.Fatal(err)
	}
	if it := wait(t, s); it.State != "error" || !strings.Contains(it.Error, "checksum") {
		t.Fatalf("%+v", it)
	}
	if _, err := os.Stat(s.target(item)); err == nil {
		t.Error("bad file was installed")
	}
	mu.Lock()
	defer mu.Unlock()
	if len(seen) != 1 || !strings.Contains(seen[0], "/hf/org/repo/resolve/main/") || !strings.Contains(seen[0], "Bearer secret") {
		t.Errorf("requests: %q", seen)
	}

	s.items[0].MS = ""
	if s.Download("a", ModelScope) == nil || s.Download("a", "nowhere") == nil {
		t.Error("accepted an unavailable source")
	}
}

func TestCatalog(t *testing.T) {
	seen := map[string]bool{}
	for _, it := range catalog() {
		if len(it.SHA) != 64 || it.Size <= 0 || seen[it.rel()] {
			t.Errorf("bad or duplicate entry %s", it.ID)
		}
		seen[it.rel()] = true
	}
}
