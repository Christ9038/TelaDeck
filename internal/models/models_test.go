package models

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"teladeck/internal/config"
)

func wait(t *testing.T, s *Store) Item {
	t.Helper()
	for range 1500 {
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

func zipOf(t *testing.T, files map[string]string, exec string) []byte {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		h := &zip.FileHeader{Name: name, Method: zip.Deflate}
		if name == exec {
			h.SetMode(0o755)
		} else {
			h.SetMode(0o644)
		}
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(body))
	}
	zw.Close()
	return buf.Bytes()
}

func TestProgramArchiveIsUnpackedIntoTools(t *testing.T) {
	data := zipOf(t, map[string]string{"ubuntu/rife-ncnn-vulkan": "#!/bin/sh\n", "ubuntu/rife-v4.26/flownet.param": "p"}, "ubuntu/rife-ncnn-vulkan")
	sum := sha256.Sum256(data)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "f", time.Time{}, bytes.NewReader(data))
	}))
	defer srv.Close()
	t.Setenv("TELA_MODELS", t.TempDir())
	t.Setenv("COMFYUI_MODELS", "off")
	cfg, err := config.New(t.TempDir(), "tela", nil)
	if err != nil {
		t.Fatal(err)
	}
	s := New(cfg)
	item := Item{ID: "rife", Repo: "x/rife", File: "ubuntu.zip", Dest: "rife", Tool: true, Unzip: true, Marker: "ubuntu/rife-ncnn-vulkan",
		URL: srv.URL + "/ubuntu.zip", Size: int64(len(data)), SHA: hex.EncodeToString(sum[:])}
	s.items = []Item{item}
	if s.Catalog()[0].State != "missing" {
		t.Fatal("should start missing")
	}
	// Whatever source is chosen, a program comes from its own address.
	if err := s.Download("rife", ModelScope); err != nil {
		t.Fatal(err)
	}
	if it := wait(t, s); it.State != "installed" {
		t.Fatalf("%+v", it)
	}
	bin := filepath.Join(cfg.Tools(), "rife", "ubuntu", "rife-ncnn-vulkan")
	if st, err := os.Stat(bin); err != nil || st.Mode()&0o111 == 0 {
		t.Errorf("program not executable: %v %v", st, err)
	}
	if _, err := os.Stat(filepath.Join(cfg.Tools(), "rife", "ubuntu", "rife-v4.26", "flownet.param")); err != nil {
		t.Error(err)
	}
	// The archive and the unpacking folder go away once the install is done.
	for range 100 {
		if _, err := os.Stat(s.target(item) + ".part"); err != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	left, _ := filepath.Glob(filepath.Join(cfg.Tools(), "rife", "*"))
	if len(left) != 1 || filepath.Base(left[0]) != "ubuntu" {
		t.Errorf("leftovers in the tools folder: %v", left)
	}
	if cfg.Rife() != bin {
		t.Errorf("config finds %q, want %q", cfg.Rife(), bin)
	}
}

func TestArchiveCannotWriteOutsideItsFolder(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "bad.zip")
	os.WriteFile(bad, zipOf(t, map[string]string{"../escape.txt": "x"}, ""), 0o644)
	if err := unzip(bad, filepath.Join(dir, "out")); err == nil {
		t.Error("accepted a path that leaves the folder")
	}
	if _, err := os.Stat(filepath.Join(dir, "escape.txt")); err == nil {
		t.Error("file escaped")
	}
}

func TestUpscalerWeightsAreInTheCatalog(t *testing.T) {
	// File name -> the folder TelaDeck keeps it in, and whether ModelScope has it.
	want := map[string][2]any{
		"seedvr2_ema_vae_fp16.safetensors": {"seedvr2", true}, "seedvr2_7b_int8_convrot.safetensors": {"seedvr2", true},
		"seedvr2_7b_sharp_int8_convrot.safetensors": {"seedvr2", true}, "seedvr2_3b_int8_convrot.safetensors": {"seedvr2", true},
		"relayvsr_x2_lightx2v_int8_convrot.safetensors": {"relayvsr", true}, "relayvsr_flash_vae_x2_fp32.safetensors": {"relayvsr", true},
	}
	for _, it := range catalog() {
		if it.Set != "upscale" {
			continue
		}
		w, ok := want[path.Base(it.File)]
		if !ok || it.Dest != w[0] || (it.MS != "") != w[1].(bool) || len(it.SHA) != 64 {
			t.Errorf("unexpected upscale item %+v", it)
		}
		delete(want, path.Base(it.File))
	}
	if len(want) != 0 {
		t.Errorf("missing from the catalog: %v", want)
	}
}

// TaoMate-RefVSR: the upsampler goes where --latent-upscaler looks, the adapter beside the LoRAs.
func TestTaoMateRefVSRIsInTheCatalog(t *testing.T) {
	want := map[string]string{"upsampler.safetensors": "latent_upscale_models", "adapter.safetensors": "loras"}
	for _, it := range catalog() {
		if it.Set != "refvsr" {
			continue
		}
		if it.Repo != "TaoLiveAIGC/TaoMate-RefVSR" || want[it.File] != it.Dest || len(it.SHA) != 64 || it.Size < 1<<30 {
			t.Errorf("unexpected item %+v", it)
		}
		delete(want, it.File)
	}
	if len(want) != 0 {
		t.Errorf("missing from the catalog: %v", want)
	}
}

func TestIdeogramStackIsInTheCatalog(t *testing.T) {
	want := map[string]string{
		"ideogram_4.6_int8_convrot.safetensors": "diffusion_models", "qwen3vl_8b_int8_convrot.safetensors": "text_encoders",
		"flux2-vae.safetensors": "vae",
	}
	for _, it := range catalog() {
		if it.Set != "ideogram" {
			continue
		}
		dest, ok := want[path.Base(it.File)]
		// The Hugging Face repository is gated; ModelScope holds the same files.
		if !ok || it.Dest != dest || it.MS != it.Repo || !it.Gated || len(it.SHA) != 64 || it.Size <= 0 {
			t.Errorf("unexpected ideogram item %+v", it)
		}
		delete(want, path.Base(it.File))
	}
	if len(want) != 0 {
		t.Errorf("missing from the catalog: %v", want)
	}
}

// A gated Hugging Face file answers 401 without a token; the error must say what to do about it.
func TestGatedDownloadExplainsTheLogin(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "gated", http.StatusUnauthorized) }))
	defer srv.Close()
	t.Setenv("HF_ENDPOINT", srv.URL)
	t.Setenv("TELA_MODELS", t.TempDir())
	t.Setenv("COMFYUI_MODELS", "off")
	cfg, err := config.New(t.TempDir(), "tela", nil)
	if err != nil {
		t.Fatal(err)
	}
	s := New(cfg)
	s.items = []Item{{ID: "g", Repo: "org/gated", File: "vae/g.safetensors", Dest: "vae", Size: 10, SHA: strings.Repeat("0", 64), Gated: true}}
	if err := s.Download("g", HuggingFace); err != nil {
		t.Fatal(err)
	}
	if it := wait(t, s); it.State != "error" || !strings.Contains(it.Error, "HF_TOKEN") || !strings.Contains(it.Error, "ModelScope") {
		t.Fatalf("%+v", it)
	}
}
