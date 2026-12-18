package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image/jpeg"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"teladeck/internal/jobs"
)

// The fake tela, upscaler and interpolator are shell scripts that still use the
// real ffmpeg, so frame counts, sizes, audio and cleanup are all checked for real.
// The fake tela doubles the size, as the native upscalers do, and logs its call.
const fakeTela = `#!/bin/bash
if [ "$1" = render ] && [ "$2" = --help ]; then echo "usage: tela render [-i <path>] [--upscaler <name|path|off>[:x<scale>]]"; exit 0; fi
while [ $# -gt 0 ]; do case "$1" in -i) IN=$2; shift;; --upscaler) SPEC=$2; shift;; -o) OUT=$2; shift;; --crf) CRF=$2; shift;; --vram-budget) VRAM=$2; shift;; esac; shift; done
[ -n "$FAKE_UP_FAIL" ] && { echo "tela: CUDA error: out of memory" >&2; exit 1; }
echo "step 1/2"
[ -n "$FAKE_UP_SLEEP" ] && sleep "$FAKE_UP_SLEEP"
echo "$SPEC|$IN|$OUT|$CRF|$VRAM" >> "$FAKE_LOG"
echo "step 2/2"
case "$OUT" in
  *.png) ffmpeg -v error -y -i "$IN" -vf "scale=iw*2:ih*2:flags=neighbor" "$OUT";;
  *) ffmpeg -v error -y -i "$IN" -vf "scale=iw*2:ih*2:flags=neighbor" -c:v libx264 -pix_fmt yuv420p -c:a copy "$OUT";;
esac
`

// A tela from before 0.5.19: no --upscaler in its help.
const oldTela = `#!/bin/bash
echo "usage: tela render [--prompt <text>]"
`

const fakeRife = `#!/bin/bash
while [ $# -gt 0 ]; do case "$1" in -i) IN=$2;; -o) OUT=$2;; -n) N=$2;; -m) M=$2;; esac; shift; done
[ -d "$M" ] || exit 2
count=$(ls "$IN" | wc -l)
for k in $(seq 1 "$N"); do src=$(( (k-1)*count/N + 1 )); cp "$IN/$(printf %06d $src).png" "$OUT/$(printf %08d $k).png"; done
`

type enhanceEnv struct {
	*env
	input, still, log, tools, old string
}

func setupEnhance(t *testing.T) *enhanceEnv {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not installed")
	}
	tools := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(tools, name)
		if err := os.WriteFile(p, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	t.Setenv("TELADECK_RIFE", write("rife-ncnn-vulkan", fakeRife))
	os.MkdirAll(filepath.Join(tools, "rife-v4.26"), 0o755)
	logFile := filepath.Join(tools, "tela.log")
	t.Setenv("FAKE_LOG", logFile)
	e := &enhanceEnv{env: setup(t), log: logFile, tools: tools}
	e.srv.Cfg.TelaBin = write("tela", fakeTela)
	e.old = write("tela-old", oldTela)
	for dir, names := range map[string][]string{
		"relayvsr": {"relayvsr_x2_lightx2v_int8_convrot.safetensors", "relayvsr_flash_vae_x2_fp32.safetensors"},
		"seedvr2":  {"seedvr2_7b_int8_convrot.safetensors", "seedvr2_ema_vae_fp16.safetensors"},
	} {
		folder := filepath.Join(os.Getenv("TELA_MODELS"), dir)
		os.MkdirAll(folder, 0o755)
		for _, name := range names {
			os.WriteFile(filepath.Join(folder, name), []byte("x"), 0o644)
		}
	}
	e.input = filepath.Join(e.srv.Cfg.Uploads(), "in.mp4")
	out, err := exec.Command("ffmpeg", "-v", "error", "-y", "-f", "lavfi", "-i", "testsrc=size=64x48:rate=24", "-f", "lavfi", "-i", "sine=frequency=440:duration=1",
		"-t", "1", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", e.input).CombinedOutput()
	if err != nil {
		t.Fatalf("cannot make a test video: %v %s", err, out)
	}
	e.still = filepath.Join(e.srv.Cfg.Uploads(), "in.png")
	if out, err := exec.Command("ffmpeg", "-v", "error", "-y", "-i", e.input, "-frames:v", "1", e.still).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	return e
}

func (e *enhanceEnv) job(params string, want string) jobs.Job {
	var j jobs.Job
	if code := e.json("POST", "/api/jobs", `{"type":"enhance","params":`+params+`}`, &j); code != 202 {
		e.t.Fatalf("submit: %d %+v", code, j)
	}
	for range 3000 {
		cur, _ := e.srv.Jobs.Get(j.ID)
		if cur.Done() {
			if cur.Status != want {
				e.t.Fatalf("job %s: %s %q, want %s", cur.ID, cur.Status, cur.Error, want)
			}
			if _, err := os.Stat(filepath.Join(e.srv.Jobs.Dir(cur.ID), "work")); !os.IsNotExist(err) {
				e.t.Errorf("the frame folder was left behind (%v)", err)
			}
			return cur
		}
		time.Sleep(10 * time.Millisecond)
	}
	e.t.Fatal("timeout")
	return jobs.Job{}
}

type streamInfo struct {
	Streams []struct {
		Type   string `json:"codec_type"`
		W      int    `json:"width"`
		H      int    `json:"height"`
		Rate   string `json:"r_frame_rate"`
		Frames string `json:"nb_read_frames"`
	}
}

func probe(t *testing.T, path string) (video streamInfo, audio bool) {
	out, err := exec.Command("ffprobe", "-v", "error", "-count_frames", "-show_entries", "stream=codec_type,width,height,r_frame_rate,nb_read_frames", "-of", "json", path).Output()
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(out, &video); err != nil {
		t.Fatal(err)
	}
	for _, s := range video.Streams {
		audio = audio || s.Type == "audio"
	}
	return
}

// call is one run of the fake tela.
type call struct{ spec, in, out, crf, vram string }

func (e *enhanceEnv) calls() []call {
	b, _ := os.ReadFile(e.log)
	var calls []call
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if f := strings.Split(l, "|"); len(f) == 5 {
			calls = append(calls, call{f[0], f[1], f[2], f[3], f[4]})
		}
	}
	return calls
}

func TestEnhanceUpscaleAndInterpolate(t *testing.T) {
	e := setupEnhance(t)
	j := e.job(fmt.Sprintf(`{"input":%q,"up-height":96,"fps":60,"crf":23}`, e.input), jobs.Completed)
	if len(j.Outputs) != 1 || filepath.Base(j.Outputs[0]) != "result.mp4" || j.Progress != 100 || j.Stage != "" {
		t.Errorf("outputs=%v progress=%d stage=%q", j.Outputs, j.Progress, j.Stage)
	}
	v, audio := probe(t, j.Outputs[0])
	var vs = v.Streams[0]
	if vs.Type != "video" || vs.W != 128 || vs.H != 96 || vs.Rate != "60/1" || vs.Frames != "60" || !audio {
		t.Errorf("result %+v audio=%v", v.Streams, audio)
	}
	tags, _ := exec.Command("ffprobe", "-v", "error", "-show_entries", "format_tags=comment", "-of", "default=nw=1:nk=1", j.Outputs[0]).Output()
	if !strings.Contains(string(tags), `"up-height"`) {
		t.Errorf("the mp4 carries no parameters: %q", tags)
	}
	// One native run on the whole clip, by the weights' own paths. The clip is
	// interpolated and encoded again afterwards, so tela writes it at a high quality.
	calls := e.calls()
	if len(calls) != 1 || calls[0].in != e.input || calls[0].crf != "10" || calls[0].vram != "" {
		t.Fatalf("tela calls %+v", calls)
	}
	weights := os.Getenv("TELA_MODELS")
	if want := filepath.Join(weights, "relayvsr", "relayvsr_x2_lightx2v_int8_convrot.safetensors") + ":x2:vae=" +
		filepath.Join(weights, "relayvsr", "relayvsr_flash_vae_x2_fp32.safetensors") + ":seed=42"; calls[0].spec != want {
		t.Errorf("spec %s, want %s", calls[0].spec, want)
	}
	if !strings.HasPrefix(strings.Join(j.Command, " "), "enhance --input=") {
		t.Errorf("command %v", j.Command)
	}
	_, log := e.do("GET", "/api/jobs/"+j.ID+"/log", "", nil)
	if !strings.Contains(string(log), "upscale pass 1/1") || !strings.Contains(string(log), "interpolating to 60 frames") {
		t.Errorf("log: %s", log)
	}
}

func TestEnhanceInterpolateOnlyDropsAudioOnRequest(t *testing.T) {
	e := setupEnhance(t)
	j := e.job(fmt.Sprintf(`{"input":%q,"fps":48,"keep-audio":false}`, e.input), jobs.Completed)
	v, audio := probe(t, j.Outputs[0])
	if v.Streams[0].W != 64 || v.Streams[0].Rate != "48/1" || v.Streams[0].Frames != "48" || audio {
		t.Errorf("result %+v audio=%v", v.Streams, audio)
	}
	if len(e.calls()) != 0 {
		t.Error("tela must not run for interpolation only")
	}
}

func TestEnhanceDeliversTelasOwnFileWhenItIsTheTarget(t *testing.T) {
	e := setupEnhance(t)
	// 48 -> 96 is exactly the native 2x: nothing touches the clip after tela, so tela encodes it at the asked quality.
	j := e.job(fmt.Sprintf(`{"input":%q,"up-height":96,"crf":21,"up-vram":"8gb"}`, e.input), jobs.Completed)
	calls := e.calls()
	if len(calls) != 1 || calls[0].crf != "21" || calls[0].vram != "8gb" || calls[0].out != filepath.Join(e.srv.Jobs.Dir(j.ID), "work", "up1.mp4") {
		t.Errorf("calls %+v", calls)
	}
	v, audio := probe(t, j.Outputs[0])
	if v.Streams[0].W != 128 || v.Streams[0].H != 96 || v.Streams[0].Frames != "24" || !audio {
		t.Errorf("result %+v audio=%v", v.Streams, audio)
	}
}

func TestEnhanceDroppingAudioKeepsTheAskedQuality(t *testing.T) {
	e := setupEnhance(t)
	j := e.job(fmt.Sprintf(`{"input":%q,"up-height":96,"crf":21,"keep-audio":false}`, e.input), jobs.Completed)
	if calls := e.calls(); len(calls) != 1 || calls[0].crf != "21" {
		t.Errorf("tela must encode at the asked quality: %+v", calls)
	}
	if v, audio := probe(t, j.Outputs[0]); v.Streams[0].W != 128 || audio {
		t.Errorf("result %+v audio=%v", v.Streams, audio)
	}
}

func TestEnhanceScalesToTheExactTarget(t *testing.T) {
	e := setupEnhance(t)
	// 48 -> 72 is 1.5x: one 2x pass, then lanczos down to 96x72. Audio stays.
	j := e.job(fmt.Sprintf(`{"input":%q,"up-height":72}`, e.input), jobs.Completed)
	if calls := e.calls(); len(calls) != 1 || calls[0].crf != "10" {
		t.Errorf("calls %+v", calls)
	}
	v, audio := probe(t, j.Outputs[0])
	if v.Streams[0].W != 96 || v.Streams[0].H != 72 || v.Streams[0].Frames != "24" || !audio {
		t.Errorf("result %+v audio=%v", v.Streams, audio)
	}
}

func TestEnhanceTwoPasses(t *testing.T) {
	e := setupEnhance(t)
	j := e.job(fmt.Sprintf(`{"input":%q,"up-height":144}`, e.input), jobs.Completed)
	calls := e.calls()
	// 48 -> 144 is 3x: two native 2x passes (48 -> 96 -> 192), the second on the first's clip.
	if len(calls) != 2 || calls[0].in != e.input || calls[1].in != calls[0].out {
		t.Fatalf("calls %+v", calls)
	}
	v, audio := probe(t, j.Outputs[0])
	if v.Streams[0].W != 192 || v.Streams[0].H != 144 || v.Streams[0].Frames != "24" || !audio {
		t.Errorf("result %+v audio=%v", v.Streams, audio)
	}
}

func TestEnhanceKnobsReachTheRightModel(t *testing.T) {
	e := setupEnhance(t)
	e.job(fmt.Sprintf(`{"input":%q,"up-height":96,"up-detail":0.6,"up-color-fix":"wavelet","up-batch":9}`, e.input), jobs.Completed)
	e.job(fmt.Sprintf(`{"input":%q,"up-height":96,"up-model":"7b","up-detail":0.6,"up-color-fix":"wavelet","up-batch":9,"up-tile":"512"}`, e.input), jobs.Completed)
	calls := e.calls()
	if len(calls) != 2 {
		t.Fatalf("calls %+v", calls)
	}
	if !strings.Contains(calls[0].spec, ":detail=0.6") || strings.Contains(calls[0].spec, "color-fix") || strings.Contains(calls[0].spec, "batch") {
		t.Errorf("relayvsr spec %s", calls[0].spec)
	}
	if !strings.Contains(calls[1].spec, "seedvr2_7b_int8_convrot.safetensors:x2:vae=") || !strings.Contains(calls[1].spec, ":color-fix=wavelet:batch=9:tile=512") ||
		strings.Contains(calls[1].spec, "detail") {
		t.Errorf("seedvr2 spec %s", calls[1].spec)
	}
}

func TestEnhanceImages(t *testing.T) {
	e := setupEnhance(t)
	j := e.job(fmt.Sprintf(`{"input":%q,"up-height":96}`, e.still), jobs.Completed)
	if len(j.Outputs) != 1 || filepath.Base(j.Outputs[0]) != "result.png" {
		t.Errorf("outputs %v", j.Outputs)
	}
	if v, _ := probe(t, j.Outputs[0]); v.Streams[0].H != 96 {
		t.Errorf("image %+v", v.Streams)
	}
	if calls := e.calls(); len(calls) != 1 || calls[0].crf != "" {
		t.Errorf("an image has no crf: %+v", calls)
	}
}

func TestEnhanceFailuresAreExplained(t *testing.T) {
	e := setupEnhance(t)
	t.Setenv("FAKE_UP_FAIL", "1")
	j := e.job(fmt.Sprintf(`{"input":%q,"up-height":96}`, e.input), jobs.Failed)
	if !strings.Contains(j.Error, "out of memory") || !strings.Contains(j.Error, "显存不足") {
		t.Errorf("error %q", j.Error)
	}
	t.Setenv("FAKE_UP_FAIL", "")
	// The video is 48 pixels high, so 64 is allowed and 48 would not be an upscale.
	j = e.job(fmt.Sprintf(`{"input":%q,"up-height":64,"fps":10}`, e.input), jobs.Failed)
	if !strings.Contains(j.Error, "must exceed the source frame rate") && !strings.Contains(j.Error, "must exceed the source 24") {
		t.Errorf("error %q", j.Error)
	}
	// A tela from before 0.5.19 cannot upscale; one that is not there cannot either.
	e.srv.Cfg.TelaBin = e.old
	j = e.job(fmt.Sprintf(`{"input":%q,"up-height":96}`, e.input), jobs.Failed)
	if !strings.Contains(j.Error, "--upscaler") || !strings.Contains(j.Error, "0.5.19") {
		t.Errorf("error %q", j.Error)
	}
	e.srv.Cfg.TelaBin = filepath.Join(t.TempDir(), "missing")
	j = e.job(fmt.Sprintf(`{"input":%q,"up-height":96}`, e.input), jobs.Failed)
	if !strings.Contains(j.Error, "tela was not found") {
		t.Errorf("error %q", j.Error)
	}
	// Weights of another model are no help.
	os.Remove(filepath.Join(os.Getenv("TELA_MODELS"), "relayvsr", "relayvsr_flash_vae_x2_fp32.safetensors"))
	e.srv.Cfg.TelaBin = filepath.Join(e.tools, "tela")
	j = e.job(fmt.Sprintf(`{"input":%q,"up-height":96}`, e.input), jobs.Failed)
	if !strings.Contains(j.Error, "relayvsr_flash_vae_x2_fp32.safetensors") {
		t.Errorf("error %q", j.Error)
	}
}

func TestEnhanceCancelStopsTheToolAndCleansUp(t *testing.T) {
	e := setupEnhance(t)
	t.Setenv("FAKE_UP_SLEEP", "30")
	var j jobs.Job
	e.json("POST", "/api/jobs", fmt.Sprintf(`{"type":"enhance","params":{"input":%q,"up-height":96}}`, e.input), &j)
	for range 500 {
		cur, _ := e.srv.Jobs.Get(j.ID)
		if cur.Stage != "" && strings.HasPrefix(cur.Stage, "upscale") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond) // let the fake tela start its sleep
	start := time.Now()
	e.json("POST", "/api/jobs/"+j.ID+"/cancel", "", nil)
	e.wait(j.ID, jobs.Canceled)
	if time.Since(start) > 8*time.Second {
		t.Error("cancel was slow")
	}
	if _, err := os.Stat(filepath.Join(e.srv.Jobs.Dir(j.ID), "work")); !os.IsNotExist(err) {
		t.Errorf("work folder left behind: %v", err)
	}
}

func TestEnhanceRejectsBadRequests(t *testing.T) {
	e := setupEnhance(t)
	for _, body := range []string{
		`{"type":"enhance","params":{"input":"/etc/passwd.mp4","up-height":96}}`,
		`{"type":"enhance","params":{"up-height":96}}`,
		fmt.Sprintf(`{"type":"enhance","params":{"input":%q}}`, e.input),
	} {
		var out map[string]any
		if code := e.json("POST", "/api/jobs", body, &out); code != 400 {
			t.Errorf("%s: %d %v", body, code, out)
		}
	}
}

func TestEnhanceStatusReportsWhatIsReady(t *testing.T) {
	e := setupEnhance(t)
	var st struct {
		FFmpeg     bool
		Upscaler   bool   `json:"upscaler"`
		Rife       string `json:"rife"`
		RifeModels []string
		Weights    map[string]bool
	}
	e.json("GET", "/api/enhance/status", "", &st)
	if !st.FFmpeg || !st.Upscaler || st.Rife == "" || !st.Weights["relayvsr_x2_lightx2v_int8_convrot.safetensors"] || !st.Weights["seedvr2_ema_vae_fp16.safetensors"] ||
		!st.Weights["seedvr2_7b_int8_convrot.safetensors"] || st.Weights["seedvr2_3b_int8_convrot.safetensors"] {
		t.Errorf("status %+v", st)
	}
	e.srv.Cfg.TelaBin = e.old
	e.json("GET", "/api/enhance/status", "", &st)
	if st.Upscaler {
		t.Error("a tela without --upscaler was reported as able")
	}
	// The fake package has a model folder, but no weights inside: it is not listed.
	if len(st.RifeModels) != 0 {
		t.Errorf("models %v", st.RifeModels)
	}
	os.WriteFile(filepath.Join(filepath.Dir(st.Rife), "rife-v4.26", "flownet.param"), []byte("p"), 0o644)
	e.json("GET", "/api/enhance/status", "", &st)
	if len(st.RifeModels) != 1 || st.RifeModels[0] != "rife-v4.26" {
		t.Errorf("models %v", st.RifeModels)
	}
}

func TestEnhanceProbeDescribesASource(t *testing.T) {
	e := setupEnhance(t)
	var m struct {
		Width, Height, Frames int
		FPS                   float64 `json:"fps"`
		Audio                 string
		Image                 bool
	}
	if code := e.json("GET", "/api/enhance/probe?path="+url.QueryEscape(e.input), "", &m); code != 200 {
		t.Fatalf("status %d", code)
	}
	if m.Width != 64 || m.Height != 48 || m.Frames != 24 || m.FPS != 24 || m.Audio != "aac" || m.Image {
		t.Errorf("%+v", m)
	}
	var img struct{ Image bool }
	e.json("GET", "/api/enhance/probe?path="+url.QueryEscape(e.still), "", &img)
	if !img.Image {
		t.Error("a png is an image")
	}
	if code := e.json("GET", "/api/enhance/probe?path="+url.QueryEscape("/etc/hosts"), "", nil); code != 400 {
		t.Errorf("outside the allowed folders: %d", code)
	}
}

func TestVideoThumbnail(t *testing.T) {
	e := setupEnhance(t)
	code, body := e.do("GET", "/api/thumb?path="+url.QueryEscape(e.input), "", nil)
	if code != 200 || len(body) < 4 || body[0] != 0xff || body[1] != 0xd8 {
		t.Fatalf("thumbnail: %d, %d bytes", code, len(body))
	}
	if code, _ := e.do("GET", "/api/thumb?path="+url.QueryEscape("/etc/passwd"), "", nil); code != 403 {
		t.Errorf("outside the allowed folders: %d", code)
	}
	png := filepath.Join(t.TempDir(), "a.png")
	if code, _ := e.do("GET", "/api/thumb?path="+url.QueryEscape(png), "", nil); code == 200 {
		t.Error("a non-video was accepted")
	}
}

// The fake matting worker logs its command line and writes the outputs' names.
const fakeMatte = `#!/bin/bash
echo "$*" >> "$FAKE_LOG"
while [ $# -gt 0 ]; do case "$1" in -dir) DIR=$2;; -in) IN=$2;; esac; shift; done
[ -f "$IN" ] || exit 2
echo "frame 1/2"
echo "frame 2/2"
cp "$IN" "$DIR/result_green.mp4"
`

func TestMatteJob(t *testing.T) {
	e := setupEnhance(t)
	lib := filepath.Join(e.tools, "libonnxruntime.so")
	os.WriteFile(lib, []byte("x"), 0o644)
	worker := filepath.Join(e.tools, "matte")
	os.WriteFile(worker, []byte(fakeMatte), 0o755)
	t.Setenv("TELADECK_MATTE", worker)
	params := fmt.Sprintf(`{"input":%q,"matte":"on","matte-bg":"#112233"}`, e.input)

	// Without the runtime and the weights the job says what to fetch.
	failed := e.job(params, "failed")
	if !strings.Contains(failed.Error, "ONNX Runtime") || !strings.Contains(failed.Error, "BiRefNet") {
		t.Errorf("error %q", failed.Error)
	}
	t.Setenv("TELADECK_ORT", lib)
	weights := filepath.Join(os.Getenv("TELA_MODELS"), "matte", "birefnet", "model_fp16.onnx")
	os.MkdirAll(filepath.Dir(weights), 0o755)
	os.WriteFile(weights, []byte("x"), 0o644)

	// Matting alone reads the source itself and must leave it where it is.
	done := e.job(params, "completed")
	if _, err := os.Stat(e.input); err != nil {
		t.Fatalf("the source is gone: %v", err)
	}
	if len(done.Outputs) != 1 || filepath.Base(done.Outputs[0]) != "result_green.mp4" {
		t.Errorf("outputs %v", done.Outputs)
	}
	log, _ := os.ReadFile(e.log)
	for _, want := range []string{"__matte", "-in " + e.input, "-bg #112233", "-outputs green,webm", "-width 64 -height 48", "-frames 24", "-audio"} {
		if !strings.Contains(string(log), want) {
			t.Errorf("worker arguments lack %q: %s", want, log)
		}
	}

	// After interpolating, the masks are made from the new clip.
	both := e.job(fmt.Sprintf(`{"input":%q,"fps":"48","matte":"on"}`, e.input), "completed")
	if len(both.Outputs) != 2 || filepath.Base(both.Outputs[0]) != "result.mp4" {
		t.Errorf("outputs %v", both.Outputs)
	}
	log, _ = os.ReadFile(e.log)
	if !strings.Contains(string(log), "result.mp4 -dir") || !strings.Contains(string(log), "-frames 48") {
		t.Errorf("matting did not follow interpolation: %s", log)
	}

	for _, bad := range []string{`"matte":"on","matte-bg":"green"`, `"matte":"on","matte-out":"gif"`} {
		if code := e.json("POST", "/api/jobs", fmt.Sprintf(`{"type":"enhance","params":{"input":%q,%s}}`, e.input, bad), nil); code != 400 {
			t.Errorf("%s: %d", bad, code)
		}
	}
}

// The thumbnail of a transparent matte must not show what was cut away.
func TestThumbOfTransparentMatte(t *testing.T) {
	e := setupEnhance(t)
	clip := filepath.Join(e.srv.Cfg.Uploads(), "result_transparent.webm")
	// Red everywhere, fully transparent.
	if out, err := exec.Command("ffmpeg", "-v", "error", "-y", "-f", "lavfi", "-i", "color=c=red:size=64x48:rate=24,format=rgba,colorchannelmixer=aa=0",
		"-t", "1", "-c:v", "libvpx-vp9", "-pix_fmt", "yuva420p", clip).CombinedOutput(); err != nil {
		t.Skipf("no VP9 encoder: %v %s", err, out)
	}
	code, data := e.do("GET", "/api/thumb?path="+url.QueryEscape(clip), "", nil)
	if code != 200 {
		t.Fatalf("thumb: %d %s", code, data)
	}
	img, err := jpeg.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if r, g, b, _ := img.At(10, 10).RGBA(); r>>8 > 220 || g>>8 < 180 || b>>8 < 180 {
		t.Errorf("pixel %d %d %d, want gray", r>>8, g>>8, b>>8)
	}
}
