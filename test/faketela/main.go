// Command faketela imitates the tela CLI so TelaDeck can be developed and
// tested without an NVIDIA GPU. It renders nothing real.
package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func flagValue(args []string, name string) string {
	for i, a := range args {
		if v, ok := strings.CutPrefix(a, "--"+name+"="); ok {
			return v
		}
		if (a == "--"+name || (name == "output" && a == "-o")) && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}

func writePNG(path string) error {
	img := image.NewRGBA(image.Rect(0, 0, 320, 200))
	for y := range 200 {
		for x := range 320 {
			img.Set(x, y, color.RGBA{uint8(x * 255 / 320), uint8(y * 255 / 200), 140, 255})
		}
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, img)
}

func write(path string) {
	if strings.HasSuffix(path, "/") {
		path = filepath.Join(path, "fake_00001.png")
	}
	os.MkdirAll(filepath.Dir(path), 0o755)
	var err error
	if strings.HasSuffix(path, ".png") {
		err = writePNG(path)
	} else {
		err = os.WriteFile(path, []byte("faketela output"), 0o644)
	}
	if err != nil {
		fail(err.Error())
	}
}

func fail(msg string) {
	fmt.Fprintln(os.Stderr, "tela: "+msg)
	os.Exit(1)
}

func delay() time.Duration {
	if d, err := time.ParseDuration(os.Getenv("FAKETELA_DELAY")); err == nil {
		return d
	}
	return 400 * time.Millisecond
}

func main() {
	if len(os.Args) < 2 {
		fail("missing subcommand")
	}
	args := os.Args[2:]
	switch os.Args[1] {
	case "--version":
		fmt.Println("sfumato tela 0.5.16-fake (abi v5)")
	case "doctor":
		json.NewEncoder(os.Stdout).Encode(map[string]any{"ok": true, "abi_version": 5,
			"gpu": map[string]any{"ok": true, "name": "Fake GPU", "cc": 89, "vram_free_mb": 15000, "vram_total_mb": 16000}})
	case "render", "quantize":
		out := flagValue(args, "output")
		if strings.Contains(flagValue(args, "prompt"), "FAIL") {
			fail("simulated failure")
		}
		fmt.Printf("faketela %s %s\r\n", os.Args[1], strings.Join(args, " "))
		const steps = 6
		for i := 1; i <= steps; i++ {
			if i > 1 {
				fmt.Print("\x1b[2A\r")
			}
			fmt.Printf("\x1b[38;2;200;100;60m%s\x1b[0m\x1b[K\n step %d/%d  0.4 s/step\x1b[K\n", strings.Repeat("▀", i*8), i, steps)
			time.Sleep(delay())
		}
		write(out)
		fmt.Println("saved " + out)
	case "refmod":
		root := os.Getenv("TELA_MODELS")
		if root == "" {
			fail("TELA_MODELS is not set")
		}
		path := filepath.Join(root, "refmods", flagValue(args, "output")+".safetensors")
		write(path)
		fmt.Printf("saved %s (v4, 1 item, 256 tokens, 12.0 ms)\n", path)
	case "serve":
		serve(flagValue(args, "listen"))
	default:
		fail("unknown subcommand")
	}
}

func serve(listen string) {
	reply := func(w http.ResponseWriter, v any) { json.NewEncoder(w).Encode(v) }
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) { reply(w, map[string]any{"status": "ok"}) })
	// Like tela, report healthy before the weights are ready.
	ready := time.Now().Add(delay())
	loading := func(w http.ResponseWriter) bool {
		if time.Now().Before(ready) {
			http.Error(w, `{"error":{"message":"server is still loading weights"}}`, http.StatusServiceUnavailable)
			return true
		}
		return false
	}
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, _ *http.Request) {
		if !loading(w) {
			reply(w, map[string]any{"ready": true})
		}
	})
	mux.HandleFunc("POST /free", func(w http.ResponseWriter, _ *http.Request) { reply(w, map[string]any{"ok": true}) })
	mux.HandleFunc("POST /v1/images/generations", func(w http.ResponseWriter, _ *http.Request) {
		if loading(w) {
			return
		}
		tmp := filepath.Join(os.TempDir(), "faketela.png")
		writePNG(tmp)
		b, _ := os.ReadFile(tmp)
		reply(w, map[string]any{"data": []any{map[string]string{"b64_json": base64.StdEncoding.EncodeToString(b)}}})
	})
	mux.HandleFunc("POST /v1/videos", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, map[string]any{"id": "vid_1", "status": "queued"})
	})
	mux.HandleFunc("GET /v1/videos/vid_1", func(w http.ResponseWriter, _ *http.Request) {
		reply(w, map[string]any{"id": "vid_1", "status": "completed", "progress": 100})
	})
	mux.HandleFunc("GET /v1/videos/vid_1/content", func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("fake video")) })
	mux.HandleFunc("DELETE /v1/videos/vid_1", func(w http.ResponseWriter, _ *http.Request) { reply(w, map[string]any{}) })
	if err := http.ListenAndServe(listen, mux); err != nil {
		fail(err.Error())
	}
}
