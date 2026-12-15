package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"teladeck/internal/config"
	"teladeck/internal/jobs"
	"teladeck/internal/models"
	"teladeck/internal/resident"
)

var fake string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "faketela")
	if err != nil {
		panic(err)
	}
	fake = filepath.Join(dir, "tela")
	if out, err := exec.Command("go", "build", "-o", fake, "teladeck/test/faketela").CombinedOutput(); err != nil {
		panic(string(out))
	}
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

type env struct {
	t   *testing.T
	srv *Server
	url string
}

func setup(t *testing.T) *env {
	t.Setenv("FAKETELA_DELAY", "10ms")
	t.Setenv("TELA_MODELS", t.TempDir())
	t.Setenv("TELA_OUTPUT_DIR", t.TempDir())
	t.Setenv("COMFYUI_MODELS", "off")
	cfg, err := config.New(t.TempDir(), fake, nil)
	if err != nil {
		t.Fatal(err)
	}
	res := resident.New(cfg)
	manager, err := jobs.NewManager(cfg, res)
	if err != nil {
		t.Fatal(err)
	}
	srv := &Server{Cfg: cfg, Jobs: manager, Resident: res, Models: models.New(cfg), Token: "secret",
		Web: fstest.MapFS{"index.html": {Data: []byte("ui")}}}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { manager.Run(ctx); close(done) }()
	hs := httptest.NewServer(srv.Handler())
	t.Cleanup(func() { hs.Close(); cancel(); <-done; res.Stop() })
	return &env{t, srv, hs.URL}
}

func (e *env) do(method, path, contentType string, body io.Reader) (int, []byte) {
	req, err := http.NewRequest(method, e.url+path, body)
	if err != nil {
		e.t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer secret")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	return res.StatusCode, data
}

func (e *env) json(method, path, body string, out any) int {
	code, data := e.do(method, path, "application/json", strings.NewReader(body))
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			e.t.Fatalf("%s %s: %d %s", method, path, code, data)
		}
	}
	return code
}

func (e *env) wait(id string, want string) jobs.Job {
	for range 500 {
		j, _ := e.srv.Jobs.Get(id)
		if j.Done() {
			if j.Status != want {
				e.t.Fatalf("job %s: %s %s, want %s", id, j.Status, j.Error, want)
			}
			return j
		}
		time.Sleep(10 * time.Millisecond)
	}
	e.t.Fatal("timeout waiting for " + id)
	return jobs.Job{}
}

func (e *env) submit(body string) jobs.Job {
	var j jobs.Job
	if code := e.json("POST", "/api/jobs", body, &j); code != 202 {
		e.t.Fatalf("submit: %d %+v", code, j)
	}
	return j
}

func TestAuthAndOrigin(t *testing.T) {
	e := setup(t)
	for path, want := range map[string]int{"/api/jobs": 401, "/v1/models": 401, "/health": 401, "/": 200} {
		res, err := http.Get(e.url + path)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != want {
			t.Errorf("%s without token: %d, want %d", path, res.StatusCode, want)
		}
	}
	req, _ := http.NewRequest("POST", e.url+"/free", nil)
	req.Header.Set("Authorization", "Bearer secret")
	req.Header.Set("Origin", "http://evil.example")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != 403 {
		t.Errorf("cross-origin POST: %d", res.StatusCode)
	}
}

func TestPathsAreConfined(t *testing.T) {
	e := setup(t)
	if code, _ := e.do("GET", "/api/file?path=/etc/passwd", "", nil); code != 403 {
		t.Errorf("read outside roots: %d", code)
	}
	escape := e.srv.Cfg.Uploads() + "/../token"
	if code, _ := e.do("GET", "/api/file?path="+escape, "", nil); code != 403 {
		t.Errorf("traversal: %d", code)
	}
	for _, p := range []string{
		`{"prompt":"x","ref":["/etc/hosts.png"]}`,
		`{"prompt":"x","checkpoint":"../../x.safetensors"}`,
		`{"shots":"[{\"prompt\":\"a\",\"ref\":\"/etc/a.png\"}]"}`,
	} {
		if code := e.json("POST", "/api/jobs", `{"type":"render","params":`+p+`}`, nil); code != 400 {
			t.Errorf("%s accepted: %d", p, code)
		}
	}
}

func TestRenderLifecycle(t *testing.T) {
	e := setup(t)
	j := e.wait(e.submit(`{"type":"render","params":{"prompt":"cat","seed":1,"format":"png"}}`).ID, jobs.Completed)
	if len(j.Outputs) != 1 || filepath.Base(j.Outputs[0]) != "result.png" || j.Steps != 6 {
		t.Errorf("outputs=%v steps=%d", j.Outputs, j.Steps)
	}
	if !slices.Contains(j.Command, "--preview=on") {
		t.Errorf("command %v", j.Command)
	}
	_, log := e.do("GET", "/api/jobs/"+j.ID+"/log", "", nil)
	if !bytes.Contains(log, []byte("step 6/6")) {
		t.Errorf("log: %q", log)
	}
	// A random seed is settled at submission and travels inside the result.
	rnd := e.wait(e.submit(`{"type":"render","params":{"prompt":"owl","seed":-1,"format":"png"}}`).ID, jobs.Completed)
	if seed := rnd.Request.Params["seed"][0]; seed == "-1" || !slices.Contains(rnd.Command, "--seed="+seed) {
		t.Errorf("seed %q in %v", seed, rnd.Command)
	}
	if png, _ := os.ReadFile(rnd.Outputs[0]); !bytes.Contains(png, []byte("teladeck\x00")) || !bytes.Contains(png, []byte(`"owl"`)) {
		t.Error("the png carries no parameters")
	}
	failed := e.wait(e.submit(`{"type":"render","params":{"prompt":"FAIL"}}`).ID, jobs.Failed)
	if failed.Error != "simulated failure" {
		t.Errorf("error = %q", failed.Error)
	}
	shots := e.wait(e.submit(`{"type":"render","params":{"shots":"[{\"prompt\":\"a\"}]"}}`).ID, jobs.Completed)
	if !strings.Contains(strings.Join(shots.Command, " "), "--shots=@") {
		t.Errorf("command %v", shots.Command)
	}
	e.wait(e.submit(`{"type":"refmod","params":{"ref":["`+j.Outputs[0]+`"],"output":"hero"}}`).ID, jobs.Completed)
	_, refmods := e.do("GET", "/api/refmods", "", nil)
	if !bytes.Contains(refmods, []byte(`"hero"`)) {
		t.Errorf("refmods: %s", refmods)
	}
}

func TestCancel(t *testing.T) {
	e := setup(t)
	t.Setenv("FAKETELA_DELAY", "2s")
	first := e.submit(`{"type":"render","params":{"prompt":"slow"}}`)
	second := e.submit(`{"type":"render","params":{"prompt":"next"}}`)
	e.json("POST", "/api/jobs/"+second.ID+"/cancel", "", nil)
	time.Sleep(200 * time.Millisecond)
	start := time.Now()
	e.json("POST", "/api/jobs/"+first.ID+"/cancel", "", nil)
	e.wait(first.ID, jobs.Canceled)
	e.wait(second.ID, jobs.Canceled)
	if time.Since(start) > 8*time.Second {
		t.Error("cancel was slow")
	}
}

func TestCompatibleRoutes(t *testing.T) {
	e := setup(t)
	var img struct {
		Data []map[string]string
	}
	if code := e.json("POST", "/v1/images/generations", `{"prompt":"cafe","size":"736x1024","seed":42}`, &img); code != 200 {
		t.Fatalf("image: %d", code)
	}
	if img.Data[0]["b64_json"] == "" {
		t.Error("no image data")
	}

	var form bytes.Buffer
	w := multipart.NewWriter(&form)
	f, _ := w.CreateFormFile("image", "face.png")
	f.Write([]byte("png"))
	w.WriteField("prompt", "edit <Picture 1>")
	w.WriteField("response_format", "url")
	w.Close()
	code, data := e.do("POST", "/v1/images/edits", w.FormDataContentType(), &form)
	if code != 200 || !bytes.Contains(data, []byte("/content")) {
		t.Fatalf("edit: %d %s", code, data)
	}

	var video struct{ ID, Status string }
	if code := e.json("POST", "/v1/videos", `{"prompt":"waves","seconds":2,"quant":"w4a8","options":["spark=on"]}`, &video); code != 202 {
		t.Fatalf("video: %d", code)
	}
	j := e.wait(video.ID, jobs.Completed)
	for _, want := range []string{"--frames=48", "--quant=dit=w4a8", "--spark=on"} {
		if !slices.Contains(j.Command, want) {
			t.Errorf("missing %s in %v", want, j.Command)
		}
	}
	if code, data := e.do("GET", "/v1/videos/"+video.ID+"/content", "", nil); code != 200 || len(data) == 0 {
		t.Errorf("content: %d", code)
	}
	var deleted map[string]any
	e.json("DELETE", "/v1/videos/"+video.ID, "", &deleted)
	if deleted["deleted"] != true {
		t.Errorf("delete: %v", deleted)
	}
	var missing struct {
		Error struct {
			Type string
			Code int
		}
	}
	e.json("GET", "/v1/videos/"+video.ID, "", &missing)
	if missing.Error.Type != "not_found_error" || missing.Error.Code != 404 {
		t.Errorf("error envelope: %+v", missing)
	}
	out := filepath.Join(e.srv.Cfg.OutputDir(), "legacy.png")
	var legacy struct{ OK bool }
	if code := e.json("POST", "/render", `{"prompt":"x","out":"`+out+`"}`, &legacy); code != 200 || !legacy.OK {
		t.Errorf("legacy: %d", code)
	}
}

func TestResidentMode(t *testing.T) {
	e := setup(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	s := e.srv.Cfg.Settings()
	s.Resident = config.Resident{Enabled: true, Port: port}
	body, _ := json.Marshal(s)
	if code := e.json("PUT", "/api/settings", string(body), nil); code != 200 {
		t.Fatalf("settings: %d", code)
	}
	plain := e.wait(e.submit(`{"type":"render","params":{"prompt":"warm"}}`).ID, jobs.Completed)
	if plain.Executor != "resident" || len(plain.Outputs) != 1 {
		t.Errorf("plain: %+v", plain)
	}
	edit := e.wait(e.submit(`{"type":"render","params":{"prompt":"x","canvas":"`+plain.Outputs[0]+`"}}`).ID, jobs.Completed)
	if edit.Executor != "cli" {
		t.Errorf("canvas should use the CLI, got %s", edit.Executor)
	}
}

func TestDubWritesAudioAndNewFlagPathsAreConfined(t *testing.T) {
	e := setup(t)
	clip := filepath.Join(e.srv.Cfg.Uploads(), "clip.mp4")
	if err := os.MkdirAll(filepath.Dir(clip), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(clip, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	j := e.wait(e.submit(`{"type":"render","params":{"prompt":"rain","dub":"`+clip+`","format":"wav","name":"dubbed"}}`).ID, jobs.Completed)
	if len(j.Outputs) != 1 || filepath.Base(j.Outputs[0]) != "result.wav" {
		t.Errorf("outputs = %v", j.Outputs)
	}
	if !slices.Contains(j.Command, "--dub="+clip) || slices.Contains(j.Command, "--frames=1") {
		t.Errorf("command %v", j.Command)
	}
	// What the "Continue a video" card submits: no size, the clip's own sound dropped.
	ext := e.wait(e.submit(`{"type":"render","params":{"prompt":"rain stops","extend":["`+clip+`:no-audio"],"frames":"124","audio":"generate","seed":"5"}}`).ID, jobs.Completed)
	if !slices.Contains(ext.Command, "--extend="+clip+":no-audio") || !slices.Contains(ext.Command, "--audio=generate") {
		t.Errorf("extend command %v", ext.Command)
	}
	for _, p := range []string{
		`{"prompt":"x","extend":["/etc/clip.mp4:39"]}`,
		`{"prompt":"x","dub":"/etc/clip.mp4"}`,
		`{"prompt":"x","controlnet":"cn.safetensors","control":"/etc/depth.mp4"}`,
		`{"from":"/etc/a.png"}`,
		`{"prompt":"x","audio":"/etc/v.wav:0.4s-2.8s"}`,
		`{"prompt":"x","dial":["../../x.safetensors"]}`,
		`{"prompt":"x","controlnet":"../x.safetensors","control":"` + clip + `"}`,
	} {
		if code := e.json("POST", "/api/jobs", `{"type":"render","params":`+p+`}`, nil); code != 400 {
			t.Errorf("%s accepted: %d", p, code)
		}
	}
	if code := e.json("POST", "/api/jobs", `{"type":"render","params":{"prompt":"x","audio":"forced:0.4s-2.8s","extend":["`+clip+`:39:at=-1"]}}`, nil); code != 202 {
		t.Errorf("window on forced audio with an extend clip: %d", code)
	}
}

// The requests the Ideogram card makes: an edit follows its picture's size, a fusion names one.
func TestIdeogramRequests(t *testing.T) {
	e := setup(t)
	dir := e.srv.Cfg.Uploads()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	pic := func(name string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	a, b := pic("a.png"), pic("b.png")
	const ckpt = `"checkpoint":"ideogram_4.6_int8_convrot.safetensors","steps":"12","format":"png"`
	edit := e.wait(e.submit(`{"type":"render","params":{"prompt":"blazer",`+ckpt+`,"ref":["`+a+`"],"seed":"3"}}`).ID, jobs.Completed)
	if len(edit.Outputs) != 1 || filepath.Base(edit.Outputs[0]) != "result.png" ||
		slices.ContainsFunc(edit.Command, func(s string) bool { return strings.HasPrefix(s, "--size") || strings.HasPrefix(s, "--snapback") }) {
		t.Errorf("edit: outputs %v command %v", edit.Outputs, edit.Command)
	}
	fuse := e.wait(e.submit(`{"type":"render","params":{"prompt":"fusion",`+ckpt+`,"ref":["`+a+`","`+b+`"],"size":"1024x1280","snapback":"off"}}`).ID, jobs.Completed)
	if !slices.Contains(fuse.Command, "--snapback=off") || !slices.Contains(fuse.Command, "--size=1024x1280") {
		t.Errorf("fusion command %v", fuse.Command)
	}
}
