package jobs

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"teladeck/internal/config"
	"teladeck/internal/schema"
)

func build(t *testing.T, p schema.Params) []string {
	t.Helper()
	argv, err := Build(&config.Config{}, Request{Type: "render", Params: p}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return argv
}

// A run stopped at a step leaves its latent and, for video, a preview to judge it by.
func TestStopAfterStepWritesLatentAndPreview(t *testing.T) {
	argv := build(t, schema.Params{"prompt": {"x"}, "steps": {"20"}, "stop-after-step": {"8"}})
	if !slices.Contains(argv, "--stop-after-step=8") {
		t.Errorf("argv %q", argv)
	}
	i := slices.Index(argv, "-o")
	if i < 0 || filepath.Base(argv[i+1]) != "latent.safetensors" {
		t.Errorf("output %q", argv)
	}
	if !slices.ContainsFunc(argv, func(a string) bool {
		return strings.HasPrefix(a, "--stop-preview=") && strings.HasSuffix(a, "/preview.mp4")
	}) {
		t.Errorf("no preview in %q", argv)
	}
	still := build(t, schema.Params{"prompt": {"x"}, "frames": {"1"}, "format": {"png"}, "stop-after-step": {"4"}})
	if slices.ContainsFunc(still, func(a string) bool { return strings.HasPrefix(a, "--stop-preview") }) {
		t.Errorf("a still has no video to preview: %q", still)
	}
}

func TestSaveRequestGetsAPath(t *testing.T) {
	argv := build(t, schema.Params{"prompt": {"x"}, "save-request": {"on"}})
	if !slices.ContainsFunc(argv, func(a string) bool {
		return strings.HasPrefix(a, "--save-request=") && strings.HasSuffix(a, "/request.safetensors")
	}) {
		t.Errorf("argv %q", argv)
	}
	if slices.Contains(argv, "--save-request=on") {
		t.Error("the switch itself must not reach tela")
	}
	if off := build(t, schema.Params{"prompt": {"x"}, "save-request": {"off"}}); slices.ContainsFunc(off, func(a string) bool { return strings.Contains(a, "save-request") }) {
		t.Errorf("off still saves: %q", off)
	}
}

func TestPullBuildsAnUnattendedCommand(t *testing.T) {
	argv, err := Build(&config.Config{}, Request{Type: "pull", Params: schema.Params{"recipe": {"ref2va"}, "quant": {"dit=bf16", "text=w4a8"}}}, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"pull", "ref2va", "--yes", "--gpu=auto", "--quant=dit=bf16", "--quant=text=w4a8"}
	if !slices.Equal(argv, want) {
		t.Errorf("argv %q, want %q", argv, want)
	}
	argv, _ = Build(&config.Config{}, Request{Type: "pull", Params: schema.Params{"recipe": {"ref2va"}, "gpu": {"off"}}}, t.TempDir())
	if !slices.Equal(argv, []string{"pull", "ref2va", "--yes", "--gpu=off"}) {
		t.Errorf("argv %q", argv)
	}
}
