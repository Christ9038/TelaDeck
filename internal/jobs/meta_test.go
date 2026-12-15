package jobs

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"teladeck/internal/config"
	"teladeck/internal/schema"
)

func TestTelaEmbedsUnlessMetadataIsOff(t *testing.T) {
	for _, tc := range []struct {
		typ, mode string
		want      bool
	}{
		{"render", "", true}, {"render", "embed", true},
		{"render", "sidecar", false}, {"render", "none", false},
		{"enhance", "", false},
	} {
		p := schema.Params{}
		if tc.mode != "" {
			p.Set("metadata", tc.mode)
		}
		if got := telaEmbeds(Job{Request: Request{Type: tc.typ, Params: p}}); got != tc.want {
			t.Errorf("%s metadata=%q: got %v, want %v", tc.typ, tc.mode, got, tc.want)
		}
	}
}

// tela writes a replayable RenderSpec into the MP4 comment tag; TelaDeck's own
// note must not replace it, or --from could no longer read the file.
func TestEmbedMP4LeavesTelasCommentAlone(t *testing.T) {
	ffmpeg, err := exec.LookPath("ffmpeg")
	if err != nil {
		t.Skip("ffmpeg is not installed")
	}
	cfg, err := config.New(t.TempDir(), "tela", nil)
	if err != nil {
		t.Fatal(err)
	}
	m := &Manager{cfg: cfg}
	spec := `{"tela_version":"0.5.21","seed":42}`
	tag := func(path, key string) string {
		out, _ := exec.Command("ffprobe", "-v", "error", "-show_entries", "format_tags="+key, "-of", "default=nw=1:nk=1", path).Output()
		return strings.TrimSpace(string(out))
	}
	clip := func(name string) string {
		path := filepath.Join(t.TempDir(), name)
		if out, err := exec.Command(ffmpeg, "-v", "error", "-y", "-f", "lavfi", "-i", "testsrc=size=64x64:rate=8", "-t", "1",
			"-c:v", "libx264", "-pix_fmt", "yuv420p", "-metadata", "comment="+spec, path).CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return path
	}

	owned := clip("a.mp4")
	m.embedMP4(owned, []byte(`{"teladeck":"x"}`), true)
	if got := tag(owned, "comment"); got != spec {
		t.Errorf("tela's comment was replaced: %q", got)
	}
	if got := tag(owned, "teladeck"); got != `{"teladeck":"x"}` {
		t.Errorf("teladeck tag = %q", got)
	}

	free := clip("b.mp4")
	m.embedMP4(free, []byte(`{"teladeck":"y"}`), false)
	if got := tag(free, "comment"); got != `{"teladeck":"y"}` {
		t.Errorf("comment tag = %q", got)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(free), ".recipe-b.mp4")); err == nil {
		t.Error("temporary file left behind")
	}
}
