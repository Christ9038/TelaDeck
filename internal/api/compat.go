package api

// tela serve compatible routes. Every request goes through the shared queue.

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"teladeck/internal/files"
	"teladeck/internal/jobs"
	"teladeck/internal/schema"
)

const (
	maxBody   = 64 << 20
	videoFPS  = 24
	maxQueued = 64
)

func openaiError(w http.ResponseWriter, status int, msg, param string) {
	kind := map[int]string{400: "invalid_request_error", 404: "not_found_error", 409: "conflict_error", 503: "server_busy"}[status]
	if kind == "" {
		kind = "server_error"
	}
	var p any
	if param != "" {
		p = param
	}
	writeJSON(w, status, map[string]any{"error": map[string]any{"message": msg, "type": kind, "param": p, "code": status}})
}

func (s *Server) compatRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /health", s.health)
	m.HandleFunc("POST /free", s.free)
	m.HandleFunc("GET /v1/models", s.v1Models)
	m.HandleFunc("GET /v1/models/{id}", s.v1Models)
	m.HandleFunc("POST /v1/images/generations", func(w http.ResponseWriter, r *http.Request) { s.v1Image(w, r, false) })
	m.HandleFunc("POST /v1/images/edits", func(w http.ResponseWriter, r *http.Request) { s.v1Image(w, r, true) })
	m.HandleFunc("GET /v1/images/{id}/content", s.v1ImageContent)
	m.HandleFunc("POST /v1/videos", s.v1VideoCreate)
	m.HandleFunc("GET /v1/videos", s.v1VideoList)
	m.HandleFunc("GET /v1/videos/{id}", s.v1VideoGet)
	m.HandleFunc("GET /v1/videos/{id}/content", s.v1VideoContent)
	m.HandleFunc("DELETE /v1/videos/{id}", s.v1VideoDelete)
	m.HandleFunc("POST /render", s.legacyRender)
}

func (s *Server) gpuInfo(r *http.Request) (name string, free, total int64) {
	s.doctorMu.Lock()
	defer s.doctorMu.Unlock()
	if s.doctorCache == nil {
		out, err := s.runDoctor(r)
		if err != nil {
			return
		}
		s.doctorCache = out
	}
	var d struct {
		GPU struct {
			Name  string
			Free  int64 `json:"vram_free_mb"`
			Total int64 `json:"vram_total_mb"`
		}
	}
	json.Unmarshal(s.doctorCache, &d)
	return d.GPU.Name, d.GPU.Free, d.GPU.Total
}

func (s *Server) health(w http.ResponseWriter, r *http.Request) {
	name, free, total := s.gpuInfo(r)
	queued, running := s.Jobs.Counts()
	renders := 0
	for _, j := range s.Jobs.List() {
		if j.Request.Type == "render" && j.Status == jobs.Completed {
			renders++
		}
	}
	writeJSON(w, 200, map[string]any{"status": "ok", "ok": true, "ready": true, "version": schemaVersion(),
		"abi_version": 5, "gpu": name, "vram_free_mb": free, "vram_total_mb": total, "preload_codecs": false,
		"renders": renders, "jobs_queued": queued, "jobs_in_progress": running})
}

func schemaVersion() string {
	var v struct{ TelaVersion string }
	json.Unmarshal(schema.Raw, &v)
	return v.TelaVersion
}

func (s *Server) free(w http.ResponseWriter, r *http.Request) {
	// CLI jobs release VRAM on exit; only the resident server holds any.
	if _, running := s.Jobs.Counts(); running == 0 {
		s.Resident.Release()
	}
	s.doctorMu.Lock()
	s.doctorCache = nil
	s.doctorMu.Unlock()
	_, free, total := s.gpuInfo(r)
	writeJSON(w, 200, map[string]any{"ok": true, "status": "ok", "vram_free_mb": free, "vram_total_mb": total})
}

func (s *Server) v1Models(w http.ResponseWriter, r *http.Request) {
	data := []map[string]any{}
	for _, f := range s.Models.Installed() {
		if f.Folder != "diffusion_models" {
			continue
		}
		video := !strings.Contains(f.Name, "h3-image")
		data = append(data, map[string]any{"id": f.Name, "object": "model", "owned_by": "tela",
			"supports_video": video, "supports_audio": video, "default_fps": videoFPS})
	}
	if id := r.PathValue("id"); id != "" {
		for _, d := range data {
			if d["id"] == id {
				writeJSON(w, 200, d)
				return
			}
		}
		openaiError(w, 404, "model not found: "+id, "model")
		return
	}
	writeJSON(w, 200, map[string]any{"object": "list", "data": data})
}

type compatRequest struct {
	fields map[string]any
	refs   []string
	mask   string
}

func (s *Server) saveBytes(name string, data []byte) (string, error) {
	e, err := files.SaveUpload(s.Cfg, name, bytes.NewReader(data))
	return e.Path, err
}

var mimeExt = []struct{ prefix, ext string }{
	{"image/png", ".png"}, {"image/jpeg", ".jpg"}, {"image/jpg", ".jpg"}, {"image/webp", ".webp"},
	{"video/mp4", ".mp4"}, {"video/webm", ".webm"}, {"video/quicktime", ".mov"}, {"audio/wav", ".wav"},
	{"audio/x-wav", ".wav"}, {"audio/mpeg", ".mp3"}, {"audio/flac", ".flac"}, {"audio/ogg", ".ogg"}, {"audio/mp4", ".m4a"},
}

// inlineRef accepts a data: URI, a server path (with suffixes) or raw base64.
func (s *Server) inlineRef(v string) (string, error) {
	if meta, payload, ok := strings.Cut(v, ","); ok && strings.HasPrefix(meta, "data:") {
		raw, err := base64.StdEncoding.DecodeString(payload)
		if err != nil || !strings.Contains(meta, ";base64") {
			return "", errors.New("data: URI must be base64-encoded")
		}
		ext := ".png"
		for _, m := range mimeExt {
			if strings.HasPrefix(meta[5:], m.prefix) {
				ext = m.ext
			}
		}
		return s.saveBytes("inline"+ext, raw)
	}
	path, _, _ := strings.Cut(v, ":")
	if schema.MediaKind(path) != "" {
		return v, nil
	}
	raw, err := base64.StdEncoding.DecodeString(v)
	if err != nil {
		return "", errors.New("reference is neither a media path, a data: URI nor base64")
	}
	return s.saveBytes("inline.png", raw)
}

func strList(v any) []string {
	switch t := v.(type) {
	case string:
		if strings.HasPrefix(strings.TrimSpace(t), "[") {
			var out []string
			if json.Unmarshal([]byte(t), &out) == nil {
				return out
			}
		}
		return []string{t}
	case []any:
		out := []string{}
		for _, x := range t {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func (s *Server) parseCompat(w http.ResponseWriter, r *http.Request) (*compatRequest, error) {
	r.Body = http.MaxBytesReader(w, r.Body, maxBody)
	c := &compatRequest{fields: map[string]any{}}
	addRef := func(v string) error {
		p, err := s.inlineRef(v)
		if err == nil {
			c.refs = append(c.refs, p)
		}
		return err
	}
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		mr, err := r.MultipartReader()
		if err != nil {
			return nil, err
		}
		options := []any{}
		for {
			part, err := mr.NextPart()
			if err == io.EOF {
				break
			}
			if err != nil {
				return nil, err
			}
			data, err := io.ReadAll(part)
			if err != nil {
				return nil, err
			}
			name := strings.TrimSuffix(part.FormName(), "[]")
			isFile := part.FileName() != ""
			switch {
			case name == "image" || name == "ref" || name == "refs" || name == "video" || name == "input_reference" ||
				(name == "audio" && isFile):
				if isFile {
					p, err := s.saveBytes(part.FileName(), data)
					if err != nil {
						return nil, err
					}
					c.refs = append(c.refs, p)
				} else if err := addRef(string(data)); err != nil {
					return nil, err
				}
			case name == "mask":
				fn := part.FileName()
				if fn == "" {
					fn = "mask.png"
				}
				if c.mask, err = s.saveBytes(fn, data); err != nil {
					return nil, err
				}
			case name == "options":
				for _, o := range strList(string(data)) {
					options = append(options, o)
				}
			default:
				c.fields[name] = string(data)
			}
		}
		if len(options) > 0 {
			c.fields["options"] = options
		}
		return c, nil
	}
	dec := json.NewDecoder(r.Body)
	dec.UseNumber()
	if err := dec.Decode(&c.fields); err != nil {
		return nil, fmt.Errorf("invalid JSON: %w", err)
	}
	for _, key := range []string{"image", "ref", "input_reference", "images", "videos", "audios", "refs"} {
		for _, v := range strList(c.fields[key]) {
			if err := addRef(v); err != nil {
				return nil, err
			}
		}
	}
	if m, _ := c.fields["mask"].(string); m != "" {
		p, err := s.inlineRef(m)
		if err != nil {
			return nil, err
		}
		c.mask = p
	}
	return c, nil
}

func (c *compatRequest) str(keys ...string) string {
	for _, k := range keys {
		switch v := c.fields[k].(type) {
		case string:
			return v
		case json.Number:
			return v.String()
		case bool:
			return map[bool]string{true: "on", false: "off"}[v]
		}
	}
	return ""
}

var compatKeys = map[string]string{
	"prompt": "prompt", "prompt_neg": "prompt-neg", "negative_prompt": "prompt-neg", "cfg": "cfg",
	"guidance_scale": "cfg", "sampler": "sampler", "steps": "steps", "seed": "seed", "preset": "preset",
	"dwd_adapter": "dwd-adapter", "image_vae": "image-vae", "width": "width", "height": "height",
	"frames": "frames", "audio": "audio", "ref_mask": "ref-mask", "ref_cache": "ref-cache",
	"first_frame": "first-frame", "last_frame": "last-frame", "remake": "remake", "pins": "pins",
	"keyframe_until": "keyframe-until", "vram_budget": "vram-budget", "gpu_limit": "gpu-limit",
	"window_frames": "window-frames", "window_overlap": "window-overlap", "window_rope": "window-rope",
	"window_blend": "window-blend", "crf": "crf", "pix_fmt": "pix-fmt",
}

// toJob maps serve's request fields onto TelaDeck parameters.
func (s *Server) toJob(c *compatRequest, edit bool) (jobs.Request, error) {
	p := schema.Params{}
	for in, out := range compatKeys {
		if v := c.str(in); v != "" && v != "0" || (v == "0" && (in == "seed" || in == "cfg" || in == "crf")) {
			p.Set(out, v)
		}
	}
	if v := c.str("size"); v != "" && !strings.EqualFold(v, "auto") {
		p.Set("size", v)
	}
	if v := p.Get("seed"); v == "-1" {
		p.Set("seed", strconv.FormatUint(uint64(rand.Uint32()), 10))
	}
	for _, q := range strList(c.fields["quant"]) {
		for _, tok := range strings.Split(q, ",") {
			if tok = strings.TrimSpace(tok); tok != "" {
				if !strings.Contains(tok, "=") {
					tok = "dit=" + tok
				}
				p["quant"] = append(p["quant"], tok)
			}
		}
	}
	if m := c.str("model"); m != "" && m != "default" && m != "tela" {
		p.Set("checkpoint", m)
	}
	var extra []string
	for _, o := range strList(c.fields["options"]) {
		key, _, _ := strings.Cut(o, "=")
		key = strings.ReplaceAll(strings.ToLower(key), "_", "-")
		if key == "reset" || key == "device" || key == "models" {
			return jobs.Request{}, fmt.Errorf("'options' cannot set '%s' per request", key)
		}
		extra = append(extra, "--"+o)
		if key == "canvas" {
			_, v, _ := strings.Cut(o, "=")
			extra = extra[:len(extra)-1]
			p.Set("canvas", v)
		}
	}
	refs := c.refs
	if c.mask != "" {
		switch {
		case edit && p.Get("canvas") == "" && len(refs) > 0:
			canvas, _, _ := strings.Cut(refs[0], ":")
			p.Set("canvas", canvas)
			refs = refs[1:]
			p.Set("mask", c.mask)
		case edit || p.Get("canvas") != "":
			p.Set("mask", c.mask)
		default:
			p.Set("ref-mask", c.mask)
		}
	}
	if len(refs) > 0 {
		p["ref"] = refs
	}
	return jobs.Request{Type: "render", Params: p, Extra: extra}, nil
}

func (s *Server) enqueue(w http.ResponseWriter, req jobs.Request) (jobs.Job, bool) {
	if queued, running := s.Jobs.Counts(); queued+running >= maxQueued {
		openaiError(w, 503, "video job queue is full", "")
		return jobs.Job{}, false
	}
	j, err := s.Jobs.Submit(req, "v1")
	if err != nil {
		openaiError(w, 400, err.Error(), "")
		return jobs.Job{}, false
	}
	return j, true
}

// wait blocks until the job finishes; a disconnected client cancels it.
func (s *Server) wait(r *http.Request, id string) (jobs.Job, bool) {
	for {
		j, ok := s.Jobs.Get(id)
		if !ok || j.Done() {
			return j, ok
		}
		select {
		case <-r.Context().Done():
			s.Jobs.Cancel(id)
			return j, false
		case <-time.After(200 * time.Millisecond):
		}
	}
}

func firstOutput(j jobs.Job, kind string) string {
	for _, o := range j.Outputs {
		if schema.MediaKind(o) == kind {
			return o
		}
	}
	return ""
}

func (s *Server) v1Image(w http.ResponseWriter, r *http.Request, edit bool) {
	c, err := s.parseCompat(w, r)
	if err != nil {
		openaiError(w, 400, err.Error(), "")
		return
	}
	if n := c.str("n"); n != "" && n != "1" {
		openaiError(w, 400, "only n=1 is supported", "n")
		return
	}
	respFmt := strings.ToLower(c.str("response_format"))
	if respFmt == "" {
		respFmt = "b64_json"
	}
	if respFmt != "b64_json" && respFmt != "url" {
		openaiError(w, 400, "'response_format' must be 'b64_json' or 'url'", "response_format")
		return
	}
	format := strings.ToLower(c.str("output_format"))
	switch format {
	case "":
		format = "png"
	case "jpeg":
		format = "jpg"
	case "png", "jpg", "webp":
	default:
		openaiError(w, 400, "'output_format' must be png, jpeg, or webp", "output_format")
		return
	}
	req, err := s.toJob(c, edit)
	if err != nil {
		openaiError(w, 400, err.Error(), "options")
		return
	}
	if edit && len(req.Params["ref"]) == 0 && req.Params.Get("canvas") == "" {
		openaiError(w, 400, "at least one 'image' or 'ref' is required for edits", "image")
		return
	}
	req.Params.Set("format", format)
	req.Params.Set("frames", "1")
	j, ok := s.enqueue(w, req)
	if !ok {
		return
	}
	j, ok = s.wait(r, j.ID)
	if !ok {
		return
	}
	out := firstOutput(j, "image")
	if j.Status != jobs.Completed || out == "" {
		openaiError(w, 500, "render "+j.Status+": "+j.Error, "")
		return
	}
	item := map[string]any{}
	if respFmt == "url" {
		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		item["url"] = scheme + "://" + r.Host + "/v1/images/" + j.ID + "/content"
	} else {
		data, err := os.ReadFile(out)
		if err != nil {
			openaiError(w, 500, err.Error(), "")
			return
		}
		item["b64_json"] = base64.StdEncoding.EncodeToString(data)
	}
	seed, _ := strconv.ParseUint(req.Params.Get("seed"), 10, 64)
	writeJSON(w, 200, map[string]any{"created": time.Now().Unix(), "data": []any{item},
		"tela": map[string]any{"seed": seed, "wall_ms": (j.Finished - j.Started) * 1000}})
}

func (s *Server) v1ImageContent(w http.ResponseWriter, r *http.Request) {
	j, ok := s.Jobs.Get(r.PathValue("id"))
	if out := firstOutput(j, "image"); ok && out != "" {
		http.ServeFile(w, r, out)
		return
	}
	openaiError(w, 404, "image not found: "+r.PathValue("id"), "id")
}

func videoObject(j jobs.Job) map[string]any {
	status := map[string]string{jobs.Queued: "queued", jobs.Running: "in_progress", jobs.Completed: "completed",
		jobs.Failed: "failed", jobs.Canceled: "failed"}[j.Status]
	frames, _ := strconv.Atoi(j.Request.Params.Get("frames"))
	size := j.Request.Params.Get("size")
	if size == "" {
		size = "auto"
		if w := j.Request.Params.Get("width"); w != "" {
			size = w + "x" + j.Request.Params.Get("height")
		}
	}
	model := j.Request.Params.Get("checkpoint")
	if model == "" {
		model = "tela"
	}
	out := map[string]any{"id": j.ID, "object": "video", "model": model, "status": status, "progress": j.Progress,
		"created_at": j.Created, "completed_at": nil, "elapsed_s": 0, "size": size, "frames": frames,
		"seconds": math.Round(float64(frames)/videoFPS*100) / 100, "error": nil}
	if j.Done() {
		out["completed_at"] = j.Finished
	}
	if j.Started > 0 {
		end := j.Finished
		if end == 0 {
			end = time.Now().Unix()
		}
		out["elapsed_s"] = end - j.Started
	}
	if status == "failed" {
		msg := j.Error
		if msg == "" {
			msg = "canceled"
		}
		out["error"] = map[string]any{"message": msg, "type": "server_error", "code": 500}
	}
	return out
}

func (s *Server) v1VideoCreate(w http.ResponseWriter, r *http.Request) {
	c, err := s.parseCompat(w, r)
	if err != nil {
		openaiError(w, 400, err.Error(), "")
		return
	}
	req, err := s.toJob(c, false)
	if err != nil {
		openaiError(w, 400, err.Error(), "options")
		return
	}
	frames, _ := strconv.Atoi(req.Params.Get("frames"))
	if frames == 1 {
		openaiError(w, 400, "'frames' must be >= 2 for video generation", "frames")
		return
	}
	if v := c.str("seconds"); v != "" && frames == 0 {
		sec, err := strconv.ParseFloat(v, 64)
		if err != nil || !(sec > 0 && sec <= 120) {
			openaiError(w, 400, "'seconds' must be in (0, 120]", "seconds")
			return
		}
		req.Params.Set("frames", strconv.Itoa(max(2, int(math.Round(sec*videoFPS)))))
	}
	req.Params.Set("format", "mp4")
	if j, ok := s.enqueue(w, req); ok {
		writeJSON(w, 202, videoObject(j))
	}
}

func isVideoJob(j jobs.Job) bool {
	f := j.Request.Params.Get("format")
	return j.Request.Type == "render" && (f == "" || f == "mp4")
}

func (s *Server) v1VideoList(w http.ResponseWriter, _ *http.Request) {
	data := []any{}
	list := s.Jobs.List()
	slices.Reverse(list) // serve lists in creation order
	for _, j := range list {
		if j.Source == "v1" && isVideoJob(j) {
			data = append(data, videoObject(j))
		}
	}
	writeJSON(w, 200, map[string]any{"object": "list", "data": data})
}

func (s *Server) videoJob(w http.ResponseWriter, r *http.Request) (jobs.Job, bool) {
	j, ok := s.Jobs.Get(r.PathValue("id"))
	if !ok || !isVideoJob(j) {
		openaiError(w, 404, "video job not found: "+r.PathValue("id"), "id")
		return j, false
	}
	return j, true
}

func (s *Server) v1VideoGet(w http.ResponseWriter, r *http.Request) {
	if j, ok := s.videoJob(w, r); ok {
		writeJSON(w, 200, videoObject(j))
	}
}

func (s *Server) v1VideoContent(w http.ResponseWriter, r *http.Request) {
	j, ok := s.videoJob(w, r)
	if !ok {
		return
	}
	if j.Status != jobs.Completed {
		openaiError(w, 409, "video job is not completed yet (status="+videoObject(j)["status"].(string)+")", "id")
		return
	}
	out := firstOutput(j, "video")
	if out == "" {
		openaiError(w, 404, "video content missing on disk", "id")
		return
	}
	w.Header().Set("Content-Disposition", fmt.Sprintf("inline; filename=%q", j.ID+".mp4"))
	http.ServeFile(w, r, out)
}

func (s *Server) v1VideoDelete(w http.ResponseWriter, r *http.Request) {
	j, ok := s.videoJob(w, r)
	if !ok {
		return
	}
	if err := s.Jobs.Delete(j.ID); err != nil {
		openaiError(w, 409, "cannot delete a video job while in_progress", "id")
		return
	}
	writeJSON(w, 200, map[string]any{"id": j.ID, "object": "video.deleted", "deleted": true})
}

func (s *Server) legacyRender(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Deprecation", "true")
	bad := func(status int, err error) { writeJSON(w, status, map[string]any{"ok": false, "error": err.Error()}) }
	c, err := s.parseCompat(w, r)
	if err != nil {
		bad(400, err)
		return
	}
	out := c.str("out")
	if c.str("prompt") == "" || out == "" {
		bad(400, errors.New("'prompt' and 'out' are required"))
		return
	}
	out, err = files.Check(s.Cfg, out)
	kind := schema.MediaKind(out)
	if err != nil || (kind != "image" && kind != "video") {
		bad(400, errors.New("'out' must be an image or video path inside an allowed directory"))
		return
	}
	req, err := s.toJob(c, false)
	if err != nil {
		bad(400, err)
		return
	}
	format := strings.TrimPrefix(strings.ToLower(filepath.Ext(out)), ".")
	if format == "jpeg" {
		format = "jpg"
	}
	req.Params.Set("format", format)
	j, err := s.Jobs.Submit(req, "v1")
	if err != nil {
		bad(400, err)
		return
	}
	j, ok := s.wait(r, j.ID)
	if !ok {
		return
	}
	result := firstOutput(j, kind)
	if j.Status != jobs.Completed || result == "" {
		bad(500, errors.New("render "+j.Status+": "+j.Error))
		return
	}
	data, err := os.ReadFile(result)
	if err == nil {
		err = os.WriteFile(out, data, 0o644)
	}
	if err != nil {
		bad(500, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "out": out, "wall_ms": (j.Finished - j.Started) * 1000})
}
