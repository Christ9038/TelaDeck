package matte

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"teladeck/internal/matte/ort"
)

// leftHalf keeps the left half of every frame, whatever it shows.
func leftHalf(ort.Tensor) (ort.Tensor, error) {
	out := ort.Tensor{Data: make([]float32, Side*Side), Shape: []int64{1, 1, Side, Side}}
	for i := range out.Data {
		out.Data[i] = 20
		if i%Side >= Side/2 {
			out.Data[i] = -20
		}
	}
	return out, nil
}

func ff(t *testing.T, args ...string) []byte {
	t.Helper()
	out, err := exec.Command("ffmpeg", append([]string{"-v", "error", "-y"}, args...)...).Output()
	if err != nil {
		t.Fatalf("ffmpeg %v: %v", args, err)
	}
	return out
}

// pixel reads one RGBA pixel of the first frame.
func pixel(t *testing.T, path string, x, y int, decoder ...string) [4]byte {
	t.Helper()
	args := append(decoder, "-i", path, "-vf", "format=rgba,crop=1:1:"+itoa(x)+":"+itoa(y), "-frames:v", "1", "-f", "rawvideo", "-pix_fmt", "rgba", "-")
	b := ff(t, args...)
	return [4]byte{b[0], b[1], b[2], b[3]}
}

func itoa(n int) string { return strings.TrimSpace(string(rune('0'+n/10)) + string(rune('0'+n%10))) }

func TestProcessVideo(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not installed")
	}
	dir := t.TempDir()
	in := filepath.Join(dir, "in.mp4")
	ff(t, "-f", "lavfi", "-i", "color=c=red:size=64x48:rate=24", "-f", "lavfi", "-i", "sine=duration=1",
		"-t", "1", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", in)
	var progress strings.Builder
	o := Options{FFmpeg: "ffmpeg", Input: in, Dir: dir, W: 64, H: 48, Rate: "24/1", Frames: 24, Audio: true,
		Outputs: []string{Green, WebM, ProRes}, Background: "#0000FF", CRF: "16", Preset: "ultrafast"}
	if err := Process(o, leftHalf, &progress); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(progress.String(), "frame 24/24\n") {
		t.Errorf("progress ends %q", progress.String())
	}
	green := filepath.Join(dir, "result_green.mp4")
	if p := pixel(t, green, 10, 24); p[0] < 200 || p[2] > 60 {
		t.Errorf("kept side %v, want red", p)
	}
	if p := pixel(t, green, 54, 24); p[2] < 200 || p[0] > 60 {
		t.Errorf("cut side %v, want the blue key color", p)
	}
	mov := filepath.Join(dir, "result_transparent.mov")
	if a, b := pixel(t, mov, 10, 24), pixel(t, mov, 54, 24); a[3] < 250 || b[3] > 5 {
		t.Errorf("prores alpha %d and %d", a[3], b[3])
	}
	webm := filepath.Join(dir, "result_transparent.webm")
	// Only libvpx's own decoder returns VP9 alpha.
	if a, b := pixel(t, webm, 10, 24, "-c:v", "libvpx-vp9"), pixel(t, webm, 54, 24, "-c:v", "libvpx-vp9"); a[3] < 250 || b[3] > 5 {
		t.Errorf("webm alpha %d and %d", a[3], b[3])
	}
	for _, p := range []string{green, mov, webm} {
		out, err := exec.Command("ffprobe", "-v", "error", "-count_frames", "-select_streams", "v", "-show_entries", "stream=nb_read_frames", "-of", "csv=p=0", p).Output()
		if err != nil || !strings.HasPrefix(string(out), "24") {
			t.Errorf("%s has %q frames (%v)", filepath.Base(p), out, err)
		}
		if a, _ := exec.Command("ffprobe", "-v", "error", "-select_streams", "a", "-show_entries", "stream=codec_name", "-of", "csv=p=0", p).Output(); len(a) == 0 {
			t.Errorf("%s lost the audio", filepath.Base(p))
		}
	}
}

func TestProcessImage(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not installed")
	}
	dir := t.TempDir()
	in := filepath.Join(dir, "in.png")
	ff(t, "-f", "lavfi", "-i", "color=c=red:size=63x47", "-frames:v", "1", in)
	o := Options{FFmpeg: "ffmpeg", Input: in, Dir: dir, W: 63, H: 47, Image: true, Frames: 1,
		Outputs: []string{Green, ProRes}, Background: "#00FF00", CRF: "16", Preset: "ultrafast"}
	if err := Process(o, leftHalf, io.Discard); err != nil {
		t.Fatal(err)
	}
	if p := pixel(t, filepath.Join(dir, "result_green.png"), 54, 24); p[1] != 255 || p[0] != 0 {
		t.Errorf("cut side %v, want pure green", p)
	}
	clear := filepath.Join(dir, "result_transparent.png")
	if a, b := pixel(t, clear, 10, 24), pixel(t, clear, 54, 24); a[3] < 250 || b[3] > 5 {
		t.Errorf("png alpha %d and %d", a[3], b[3])
	}
	if _, err := os.Stat(filepath.Join(dir, "result_transparent.mov")); err == nil {
		t.Error("a picture must not become a movie")
	}
}
