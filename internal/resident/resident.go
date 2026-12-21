// Package resident manages a loopback-only `tela serve` that keeps models warm
// for the plain renders it can express.
package resident

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"teladeck/internal/config"
	"teladeck/internal/jobs"
)

type Resident struct {
	cfg *config.Config

	mu    sync.Mutex
	cmd   *exec.Cmd
	done  chan struct{}
	log   ring
	ready bool
	// strict: the server rejects some options per request (tela >= 0.5.14).
	strict bool
	args   []string // start arguments of the running server
}

// ring keeps the tail of the server log.
type ring struct {
	mu sync.Mutex
	b  []byte
}

func (r *ring) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.b = append(r.b, p...)
	if len(r.b) > 64<<10 {
		r.b = r.b[len(r.b)-32<<10:]
	}
	return len(p), nil
}

func (r *ring) reset() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.b = nil
}

func (r *ring) String() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return string(r.b)
}

type Status struct {
	Running bool            `json:"running"`
	Ready   bool            `json:"ready"`
	Health  json.RawMessage `json:"health,omitempty"`
	Log     string          `json:"log"`
}

func New(cfg *config.Config) *Resident { return &Resident{cfg: cfg} }

func (r *Resident) url(path string) string {
	return "http://127.0.0.1:" + strconv.Itoa(r.cfg.Settings().Resident.Port) + path
}

func (r *Resident) running() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.cmd == nil {
		return false
	}
	select {
	case <-r.done:
		return false
	default:
		return true
	}
}

// Start launches tela serve if enabled and not already running.
func (r *Resident) Start() error {
	s := r.cfg.Settings().Resident
	if !s.Enabled || r.running() {
		return nil
	}
	if c, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", s.Port), 300*time.Millisecond); err == nil {
		c.Close()
		return fmt.Errorf("port %d is already in use", s.Port)
	}
	args := append([]string{"serve"}, s.Args...)
	// Newer servers refuse file paths unless told otherwise; ours is loopback only.
	strict := strictHTTP(r.cfg.TelaBin)
	if strict {
		args = append(args, "--allow-local-paths")
	}
	// Listen last so user arguments cannot expose it beyond loopback.
	args = append(args, fmt.Sprintf("--listen=127.0.0.1:%d", s.Port))
	cmd := exec.Command(r.cfg.TelaBin, args...)
	// An inherited API key would lock TelaDeck out of its own server.
	cmd.Env = slices.DeleteFunc(r.cfg.Environ(), func(e string) bool { return strings.HasPrefix(e, "TELA_API_KEY=") })
	r.mu.Lock()
	defer r.mu.Unlock()
	r.log.reset()
	cmd.Stdout, cmd.Stderr = &r.log, &r.log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan struct{})
	r.cmd, r.done, r.strict, r.args = cmd, done, strict, s.Args
	go func() {
		cmd.Wait()
		close(done)
	}()
	return nil
}

func (r *Resident) Stop() {
	r.mu.Lock()
	cmd, done := r.cmd, r.done
	r.cmd = nil
	r.mu.Unlock()
	if cmd == nil {
		return
	}
	syscall.Kill(-cmd.Process.Pid, syscall.SIGINT)
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		<-done
	}
}

func (r *Resident) Restart() {
	r.Stop()
	if err := r.Start(); err != nil {
		fmt.Fprintln(&r.log, "teladeck:", err)
	}
}

func (r *Resident) call(ctx context.Context, method, path string, body any) ([]byte, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, r.url(path), rd)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(res.Body)
	if err == nil && res.StatusCode >= 300 {
		var e struct {
			Error struct{ Message string } `json:"error"`
		}
		json.Unmarshal(data, &e)
		err = fmt.Errorf("tela serve: %d %s", res.StatusCode, e.Error.Message)
	}
	return data, err
}

// readyPath: newer servers answer /health while still loading weights.
func (r *Resident) readyPath() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.strict {
		return "/readyz"
	}
	return "/health"
}

func (r *Resident) Status() Status {
	st := Status{Running: r.running(), Log: r.log.String()}
	if st.Running {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if b, err := r.call(ctx, "GET", "/health", nil); err == nil {
			st.Health = b
			_, err = r.call(ctx, "GET", r.readyPath(), nil)
			st.Ready = err == nil
		}
	}
	return st
}

// Release parks VRAM before a CLI job needs the GPU.
func (r *Resident) Release() {
	if !r.running() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := r.call(ctx, "POST", "/free", nil); err != nil {
		// A server that cannot release VRAM must not share the GPU.
		r.Stop()
	}
}

var versionRe = regexp.MustCompile(`tela (\d+)\.(\d+)\.(\d+)`)

// strictHTTP assumes the newer rules when the version cannot be read.
func strictHTTP(bin string) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, _ := exec.CommandContext(ctx, bin, "--version").Output()
	m := versionRe.FindSubmatch(out)
	if m == nil {
		return true
	}
	var v [3]int
	for i := range v {
		v[i], _ = strconv.Atoi(string(m[i+1]))
	}
	return slices.Compare(v[:], []int{0, 5, 14}) >= 0
}

// startOnly are options a strict server takes only on its command line.
var startOnly = []string{"preset", "quant", "vram-budget", "gpu-limit", "image-vae", "dwd-adapter", "video-vae", "video-vae-decode", "audio-vae"}

// startValues collects the values of --key=v or --key v in args.
func startValues(args []string, key string) []string {
	var out []string
	for i, a := range args {
		if v, ok := strings.CutPrefix(a, "--"+key+"="); ok {
			out = append(out, v)
		} else if a == "--"+key && i+1 < len(args) {
			out = append(out, args[i+1])
		}
	}
	return out
}

// translate builds the serve request. On a strict server a start-only option is
// accepted only when the server already runs with the same value.
func translate(r jobs.Request, strict bool, args []string) (map[string]any, bool) {
	if strict {
		params := maps.Clone(r.Params)
		for _, k := range startOnly {
			v, ok := params[k]
			if !ok {
				continue
			}
			if !slices.Equal(v, startValues(args, k)) {
				return nil, false
			}
			delete(params, k)
		}
		r.Params = params
	}
	return body(r)
}

func (r *Resident) translate(req jobs.Request) (map[string]any, bool) {
	r.mu.Lock()
	strict, args := r.strict, r.args
	r.mu.Unlock()
	return translate(req, strict, args)
}

// fields that map one-to-one onto serve's JSON request.
var direct = map[string]string{
	"prompt": "prompt", "prompt-neg": "prompt_neg", "preset": "preset", "sampler": "sampler", "size": "size",
	"audio": "audio", "dwd-adapter": "dwd_adapter", "image-vae": "image_vae", "ref-mask": "ref_mask",
	"ref-cache": "ref_cache", "first-frame": "first_frame", "last-frame": "last_frame", "remake": "remake",
	"pins": "pins", "vram-budget": "vram_budget", "gpu-limit": "gpu_limit", "window-rope": "window_rope",
	"window-blend": "window_blend", "pix-fmt": "pix_fmt", "video-codec": "video_codec", "video-preset": "video_preset",
}

var numeric = map[string]string{
	"cfg": "cfg", "steps": "steps", "seed": "seed", "width": "width", "height": "height", "frames": "frames",
	"crf": "crf", "window-frames": "window_frames", "window-overlap": "window_overlap", "keyframe-until": "keyframe_until",
}

// body translates a request, or reports false if serve cannot express it.
func body(r jobs.Request) (map[string]any, bool) {
	if r.Type != "render" || len(r.Extra) > 0 {
		return nil, false
	}
	out := map[string]any{}
	for k, v := range r.Params {
		switch {
		case k == "format":
		case k == "ref":
			out["refs"] = v
		case k == "quant":
			out["quant"] = v
		case k == "checkpoint":
			out["model"] = v[0]
		case k == "audio" && v[0] != "forced" && v[0] != "generate" && v[0] != "none":
			return nil, false
		case direct[k] != "":
			out[direct[k]] = v[0]
		case numeric[k] != "":
			out[numeric[k]] = json.Number(v[0])
		default:
			return nil, false
		}
	}
	return out, true
}

func (r *Resident) Accepts(req jobs.Request) bool {
	_, ok := r.translate(req)
	// serve's video route rejects a single frame; stills need an image format.
	if !isImage(req) && req.Params.Get("frames") == "1" {
		return false
	}
	return ok && r.running()
}

func isImage(p jobs.Request) bool {
	f := p.Params.Get("format")
	return f == "png" || f == "jpg" || f == "webp"
}

func (r *Resident) waitReady(ctx context.Context) error {
	deadline := time.Now().Add(10 * time.Minute)
	for time.Now().Before(deadline) {
		if _, err := r.call(ctx, "GET", r.readyPath(), nil); err == nil {
			return nil
		}
		if !r.running() {
			return fmt.Errorf("tela serve exited: %s", strings.TrimSpace(r.log.String()))
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
	return errors.New("tela serve did not become ready")
}

func (r *Resident) Run(ctx context.Context, j jobs.Job, dir string, progress func(int)) error {
	req, ok := r.translate(j.Request)
	if !ok {
		return errors.New("resident server settings changed; submit the job again")
	}
	if err := r.waitReady(ctx); err != nil {
		return err
	}
	out := filepath.Join(dir, "out")
	if err := os.MkdirAll(out, 0o700); err != nil {
		return err
	}
	if isImage(j.Request) {
		delete(req, "frames")
		format := j.Request.Params.Get("format")
		req["output_format"], req["response_format"] = format, "b64_json"
		data, err := r.call(ctx, "POST", "/v1/images/generations", req)
		if err != nil {
			return err
		}
		var res struct {
			Data []struct {
				B64 string `json:"b64_json"`
			}
		}
		if err := json.Unmarshal(data, &res); err != nil || len(res.Data) == 0 {
			return errors.New("tela serve returned no image")
		}
		img, err := base64.StdEncoding.DecodeString(res.Data[0].B64)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(out, "result."+format), img, 0o600)
	}
	data, err := r.call(ctx, "POST", "/v1/videos", req)
	if err != nil {
		return err
	}
	var v struct {
		ID, Status string
		Progress   int
		Error      *struct{ Message string }
	}
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	id := v.ID
	for v.Status != "completed" {
		if v.Status == "failed" {
			if v.Error != nil {
				return errors.New(v.Error.Message)
			}
			return errors.New("render failed")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
		data, err = r.call(ctx, "GET", "/v1/videos/"+id, nil)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(data, &v); err != nil {
			return err
		}
		progress(v.Progress)
	}
	video, err := r.call(ctx, "GET", "/v1/videos/"+id+"/content", nil)
	if err != nil {
		return err
	}
	r.call(ctx, "DELETE", "/v1/videos/"+id, nil)
	return os.WriteFile(filepath.Join(out, "result.mp4"), video, 0o600)
}
