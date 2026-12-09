package api

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"teladeck/internal/jobs"
)

// The fake upscaler and interpolator are shell scripts that still use the real
// ffmpeg, so frame counts, sizes, audio and cleanup are all checked for real.
const fakeSD = `#!/bin/bash
while [ $# -gt 0 ]; do case "$1" in --dgl-arg) shift; kv="$1"; eval "A_${kv%%=*}='${kv#*=}'";; esac; shift; done
[ -n "$FAKE_SD_FAIL" ] && { echo "[E] ggml: CUDA error: out of memory" >&2; exit 1; }
[ -n "$FAKE_SD_SLEEP" ] && sleep "$FAKE_SD_SLEEP"
echo "$A_window_size $A_out_w $A_out_h $(ls "$A_input_path" | wc -l)" >> "$FAKE_LOG"
ffmpeg -v error -y -framerate 24 -i "$A_input_path/%06d.png" -vf "scale=${A_out_w}:${A_out_h}:flags=neighbor" -c:v rawvideo -pix_fmt bgr24 "$A_output_path"
`

const fakeRife = `#!/bin/bash
while [ $# -gt 0 ]; do case "$1" in -i) IN=$2;; -o) OUT=$2;; -n) N=$2;; -m) M=$2;; esac; shift; done
[ -d "$M" ] || exit 2
count=$(ls "$IN" | wc -l)
for k in $(seq 1 "$N"); do src=$(( (k-1)*count/N + 1 )); cp "$IN/$(printf %06d $src).png" "$OUT/$(printf %08d $k).png"; done
`

type enhanceEnv struct {
	*env
	input, still, log string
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
	t.Setenv("TELADECK_SDCLI", write("sd-cli", fakeSD))
	t.Setenv("TELADECK_RIFE", write("rife-ncnn-vulkan", fakeRife))
	os.MkdirAll(filepath.Join(tools, "rife-v4.26"), 0o755)
	logFile := filepath.Join(tools, "sd.log")
	t.Setenv("FAKE_LOG", logFile)
	e := &enhanceEnv{env: setup(t), log: logFile}
	weights := filepath.Join(os.Getenv("TELA_MODELS"), "seedvr2")
	os.MkdirAll(weights, 0o755)
	for _, name := range []string{"seedvr2_7b_int8_convrot.safetensors", "seedvr2_ema_vae_fp16.safetensors"} {
		os.WriteFile(filepath.Join(weights, name), []byte("x"), 0o644)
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

func (e *enhanceEnv) sdCalls() [][]string {
	b, _ := os.ReadFile(e.log)
	var calls [][]string
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if l != "" {
			calls = append(calls, strings.Fields(l))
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
	// 24 frames are batched sixteen at a time.
	if calls := e.sdCalls(); len(calls) != 2 || calls[0][0] != "1" || calls[0][1] != "128" || calls[1][3] != "8" {
		t.Errorf("upscaler calls %v", calls)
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
	if len(e.sdCalls()) != 0 {
		t.Error("the upscaler must not run for interpolation only")
	}
}

func TestEnhanceTwoPasses(t *testing.T) {
	e := setupEnhance(t)
	j := e.job(fmt.Sprintf(`{"input":%q,"up-height":144}`, e.input), jobs.Completed)
	calls := e.sdCalls()
	// 48 -> 144 is 3x: a 2x pass first, then the rest.
	if len(calls) != 4 {
		t.Fatalf("calls %v", calls)
	}
	if calls[0][1] != "128" || calls[1][2] != "96" || calls[2][1] != "192" || calls[3][2] != "144" {
		t.Errorf("pass sizes %v", calls)
	}
	v, _ := probe(t, j.Outputs[0])
	if v.Streams[0].W != 192 || v.Streams[0].H != 144 || v.Streams[0].Frames != "24" {
		t.Errorf("result %+v", v.Streams)
	}
}

func TestEnhanceWindowsWithOverlapKeepEveryFrame(t *testing.T) {
	e := setupEnhance(t)
	j := e.job(fmt.Sprintf(`{"input":%q,"up-height":96,"up-window":9,"up-overlap":4}`, e.input), jobs.Completed)
	calls := e.sdCalls()
	// 24 frames in windows of 9 starting every 5: 0-9, 5-14, 10-19, 15-24.
	if len(calls) != 4 {
		t.Fatalf("calls %v", calls)
	}
	for _, c := range calls {
		if c[0] != "9" {
			t.Errorf("window %v", c)
		}
	}
	if v, _ := probe(t, j.Outputs[0]); v.Streams[0].Frames != "24" {
		t.Errorf("frames %+v", v.Streams)
	}
}

func TestEnhanceBatchesFramesAndImages(t *testing.T) {
	e := setupEnhance(t)
	e.job(fmt.Sprintf(`{"input":%q,"up-height":96}`, e.input), jobs.Completed)
	// Small frames are batched sixteen at a time: 24 frames make two runs.
	if calls := e.sdCalls(); len(calls) != 2 || calls[0][3] != "16" || calls[1][3] != "8" {
		t.Errorf("calls %v", calls)
	}
	j := e.job(fmt.Sprintf(`{"input":%q,"up-height":96}`, e.still), jobs.Completed)
	if len(j.Outputs) != 1 || filepath.Base(j.Outputs[0]) != "result.png" {
		t.Errorf("outputs %v", j.Outputs)
	}
	if v, _ := probe(t, j.Outputs[0]); v.Streams[0].H != 96 {
		t.Errorf("image %+v", v.Streams)
	}
}

func TestEnhanceFailuresAreExplained(t *testing.T) {
	e := setupEnhance(t)
	t.Setenv("FAKE_SD_FAIL", "1")
	j := e.job(fmt.Sprintf(`{"input":%q,"up-height":96}`, e.input), jobs.Failed)
	if !strings.Contains(j.Error, "out of memory") || !strings.Contains(j.Error, "显存不足") {
		t.Errorf("error %q", j.Error)
	}
	t.Setenv("FAKE_SD_FAIL", "")
	// The video is 48 pixels high, so 64 is allowed and 48 would not be an upscale.
	j = e.job(fmt.Sprintf(`{"input":%q,"up-height":64,"fps":10}`, e.input), jobs.Failed)
	if !strings.Contains(j.Error, "must exceed the source frame rate") && !strings.Contains(j.Error, "must exceed the source 24") {
		t.Errorf("error %q", j.Error)
	}
	t.Setenv("TELADECK_SDCLI", filepath.Join(t.TempDir(), "missing"))
	j = e.job(fmt.Sprintf(`{"input":%q,"up-height":96}`, e.input), jobs.Failed)
	if !strings.Contains(j.Error, "sd-cli") {
		t.Errorf("error %q", j.Error)
	}
}

func TestEnhanceCancelStopsTheToolAndCleansUp(t *testing.T) {
	e := setupEnhance(t)
	t.Setenv("FAKE_SD_SLEEP", "30")
	var j jobs.Job
	e.json("POST", "/api/jobs", fmt.Sprintf(`{"type":"enhance","params":{"input":%q,"up-height":96}}`, e.input), &j)
	for range 500 {
		cur, _ := e.srv.Jobs.Get(j.ID)
		if cur.Stage != "" && strings.HasPrefix(cur.Stage, "upscale") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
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
		SDCli      string `json:"sdcli"`
		Rife       string `json:"rife"`
		RifeModels []string
		Weights    map[string]bool
	}
	e.json("GET", "/api/enhance/status", "", &st)
	if !st.FFmpeg || st.SDCli == "" || st.Rife == "" || !st.Weights["7b"] || !st.Weights["vae"] || st.Weights["3b"] {
		t.Errorf("status %+v", st)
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
