// Package api serves the web UI, the TelaDeck API and tela serve's routes.
package api

import (
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"teladeck/internal/config"
	"teladeck/internal/files"
	"teladeck/internal/jobs"
	"teladeck/internal/models"
	"teladeck/internal/resident"
	"teladeck/internal/schema"
)

type Server struct {
	Cfg      *config.Config
	Jobs     *jobs.Manager
	Resident *resident.Resident
	Models   *models.Store
	Web      fs.FS
	Token    string // empty disables authentication
	OpenV1   bool
	Version  string

	doctorMu    sync.Mutex
	doctorCache []byte
}

const cookieName = "teladeck_token"

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, status int, err error) {
	var se *schema.Error
	if errors.As(err, &se) {
		writeJSON(w, status, map[string]any{"error": se})
		return
	}
	writeJSON(w, status, map[string]any{"error": map[string]any{"message": err.Error()}})
}

func decode(r *http.Request, v any) error {
	return json.NewDecoder(io.LimitReader(r.Body, 8<<20)).Decode(v)
}

func (s *Server) tokenOK(t string) bool {
	return subtle.ConstantTimeCompare([]byte(t), []byte(s.Token)) == 1
}

func (s *Server) authorized(r *http.Request) bool {
	if s.Token == "" {
		return true
	}
	if t, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer "); ok && s.tokenOK(t) {
		return true
	}
	c, err := r.Cookie(cookieName)
	return err == nil && s.tokenOK(c.Value)
}

func isCompat(p string) bool {
	return p == "/health" || p == "/free" || p == "/render" || strings.HasPrefix(p, "/v1/")
}

// guard enforces the token and refuses cross-origin writes from browsers.
func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if origin := r.Header.Get("Origin"); origin != "" && r.Method != "GET" && r.Method != "HEAD" {
			if u, err := url.Parse(origin); err != nil || u.Host != r.Host {
				fail(w, 403, errors.New("cross-origin request refused"))
				return
			}
		}
		open := p == "/api/login" || (!strings.HasPrefix(p, "/api/") && !isCompat(p)) || (s.OpenV1 && isCompat(p))
		if !open && !s.authorized(r) {
			fail(w, 401, schema.Errf("access token required", "需要访问令牌"))
			return
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		next.ServeHTTP(w, r)
	})
}

func (s *Server) Handler() http.Handler {
	m := http.NewServeMux()
	m.HandleFunc("POST /api/login", s.login)
	m.HandleFunc("GET /api/schema", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Write(schema.Raw)
	})
	m.HandleFunc("GET /api/system", s.system)
	m.HandleFunc("GET /api/doctor", s.doctor)
	m.HandleFunc("GET /api/settings", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, s.Cfg.Settings()) })
	m.HandleFunc("PUT /api/settings", s.saveSettings)

	m.HandleFunc("GET /api/jobs", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, s.Jobs.List()) })
	m.HandleFunc("POST /api/jobs", s.submit)
	m.HandleFunc("POST /api/preview", s.preview)
	m.HandleFunc("GET /api/templates", s.listTemplates)
	m.HandleFunc("GET /api/templates/{name}", s.getTemplate)
	m.HandleFunc("PUT /api/templates/{name}", s.saveTemplate)
	m.HandleFunc("DELETE /api/templates/{name}", s.deleteTemplate)
	m.HandleFunc("POST /api/templates/{name}/run", s.runTemplate)
	m.HandleFunc("GET /api/jobs/{id}", s.getJob)
	m.HandleFunc("GET /api/jobs/{id}/log", s.jobLog)
	m.HandleFunc("POST /api/jobs/{id}/cancel", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]bool{"canceled": s.Jobs.Cancel(r.PathValue("id"))})
	})
	m.HandleFunc("DELETE /api/jobs/{id}", s.deleteJob)
	m.HandleFunc("GET /api/events", s.events)

	m.HandleFunc("GET /api/thumb", s.thumb)
	m.HandleFunc("GET /api/files", s.listFiles)
	m.HandleFunc("POST /api/files", s.upload)
	m.HandleFunc("DELETE /api/files", s.deleteFile)
	m.HandleFunc("GET /api/file", s.serveFile)

	m.HandleFunc("GET /api/models", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 200, map[string]any{"installed": s.Models.Installed(), "catalog": s.Models.Catalog(),
			"dir": s.Cfg.ModelsDir()})
	})
	m.HandleFunc("POST /api/models/download", s.download)
	m.HandleFunc("GET /api/models/recipes", s.recipes)
	m.HandleFunc("GET /api/enhance/status", s.enhanceStatus)
	m.HandleFunc("GET /api/enhance/probe", s.enhanceProbe)
	m.HandleFunc("GET /api/refmods", s.refmods)
	m.HandleFunc("DELETE /api/refmods", s.deleteRefmod)

	m.HandleFunc("GET /api/resident", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, s.Resident.Status()) })
	m.HandleFunc("POST /api/resident/{action}", s.residentAction)

	s.promptRoutes(m)
	s.compatRoutes(m)
	m.Handle("/", s.static())
	return s.guard(m)
}

func (s *Server) static() http.Handler {
	fileServer := http.FileServerFS(s.Web)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			fail(w, 404, errors.New("no such route"))
			return
		}
		if _, err := fs.Stat(s.Web, strings.TrimPrefix(r.URL.Path, "/")); err != nil && r.URL.Path != "/" {
			r.URL.Path = "/" // client-side routes
		}
		fileServer.ServeHTTP(w, r)
	})
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var body struct{ Token string }
	if err := decode(r, &body); err != nil || (s.Token != "" && !s.tokenOK(body.Token)) {
		time.Sleep(500 * time.Millisecond)
		fail(w, 401, schema.Errf("wrong token", "令牌错误"))
		return
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: body.Token, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil, MaxAge: 90 * 86400})
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// runDoctor returns tela's JSON report; exit code 1 still carries a report.
func (s *Server) runDoctor(r *http.Request, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(r.Context(), s.Cfg.TelaBin, append([]string{"doctor", "--json"}, args...)...)
	cmd.Env = s.Cfg.Environ()
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if json.Valid(out) {
		return out, nil
	}
	if err == nil {
		err = errors.New("tela doctor returned no JSON")
	}
	return nil, fmt.Errorf("%w %s", err, strings.TrimSpace(stderr.String()))
}

func (s *Server) doctor(w http.ResponseWriter, r *http.Request) {
	var args []string
	if d := r.URL.Query().Get("device"); d != "" {
		args = append(args, "--device="+d)
	}
	if d := r.URL.Query().Get("models"); d != "" {
		args = append(args, "--models="+d)
	}
	out, err := s.runDoctor(r, args...)
	if err != nil {
		fail(w, 502, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(out)
}

func (s *Server) system(w http.ResponseWriter, r *http.Request) {
	cmd := exec.CommandContext(r.Context(), s.Cfg.TelaBin, "--version")
	out, err := cmd.Output()
	queued, running := s.Jobs.Counts()
	writeJSON(w, 200, map[string]any{
		"teladeck": s.Version, "tela": strings.TrimSpace(string(out)), "telaOK": err == nil, "telaPath": s.Cfg.TelaBin,
		"dataDir": s.Cfg.DataDir, "uploads": s.Cfg.Uploads(), "outputDir": s.Cfg.OutputDir(),
		"modelsDir": s.Cfg.ModelsDir(), "roots": s.Cfg.AllowedRoots(), "queued": queued, "running": running,
	})
}

func (s *Server) saveSettings(w http.ResponseWriter, r *http.Request) {
	var in config.Settings
	if err := decode(r, &in); err != nil {
		fail(w, 400, err)
		return
	}
	allowed := map[string]bool{}
	for _, e := range schema.S.Env {
		allowed[e.K] = true
	}
	for k := range in.Env {
		if !allowed[k] {
			fail(w, 400, schema.Errf("unsupported variable %s", "不支持的环境变量 %s", k))
			return
		}
	}
	if in.Resident.Port < 1 || in.Resident.Port > 65535 {
		fail(w, 400, schema.Errf("invalid port", "端口无效"))
		return
	}
	old := s.Cfg.Settings().Resident
	if err := s.Cfg.Save(in); err != nil {
		fail(w, 500, err)
		return
	}
	if fmt.Sprint(old) != fmt.Sprint(in.Resident) {
		s.Resident.Stop()
		if err := s.Resident.Start(); err != nil {
			fail(w, 500, err)
			return
		}
	}
	writeJSON(w, 200, s.Cfg.Settings())
}

func (s *Server) submit(w http.ResponseWriter, r *http.Request) {
	var req jobs.Request
	if err := decode(r, &req); err != nil {
		fail(w, 400, err)
		return
	}
	j, err := s.Jobs.Submit(req, "ui")
	if err != nil {
		fail(w, 400, err)
		return
	}
	writeJSON(w, 202, j)
}

// preview shows the command a request would run.
func (s *Server) preview(w http.ResponseWriter, r *http.Request) {
	var req jobs.Request
	if err := decode(r, &req); err != nil {
		fail(w, 400, err)
		return
	}
	if err := jobs.Validate(s.Cfg, req); err != nil {
		fail(w, 400, err)
		return
	}
	argv := append([]string{"tela", req.Type}, schema.Args(req.Type, req.Params)...)
	writeJSON(w, 200, map[string]any{"command": append(argv, req.Extra...)})
}

func (s *Server) getJob(w http.ResponseWriter, r *http.Request) {
	j, ok := s.Jobs.Get(r.PathValue("id"))
	if !ok {
		fail(w, 404, errors.New("job not found"))
		return
	}
	writeJSON(w, 200, j)
}

func (s *Server) jobLog(w http.ResponseWriter, r *http.Request) {
	j, ok := s.Jobs.Get(r.PathValue("id"))
	if !ok {
		fail(w, 404, errors.New("job not found"))
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	b, _ := os.ReadFile(filepath.Join(s.Jobs.Dir(j.ID), "log"))
	w.Write(b)
}

func (s *Server) deleteJob(w http.ResponseWriter, r *http.Request) {
	if err := s.Jobs.Delete(r.PathValue("id")); err != nil {
		fail(w, 409, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"deleted": true})
}

// events streams job updates (and one job's terminal output) as SSE.
func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		fail(w, 500, errors.New("streaming unsupported"))
		return
	}
	watch := r.URL.Query().Get("log")
	ch, done := s.Jobs.Subscribe()
	defer done()
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-store")
	send := func(name string, v any) {
		b, _ := json.Marshal(v)
		fmt.Fprintf(w, "event: %s\ndata: %s\n\n", name, b)
		flusher.Flush()
	}
	if j, ok := s.Jobs.Get(watch); ok {
		backlog, _ := os.ReadFile(filepath.Join(s.Jobs.Dir(j.ID), "log"))
		send("reset", base64.StdEncoding.EncodeToString(backlog))
		send("job", j)
	} else {
		send("hello", true)
	}
	ping := time.NewTicker(20 * time.Second)
	defer ping.Stop()
	// Events are dropped for slow clients, so resend the watched job's state.
	refresh := time.NewTicker(3 * time.Second)
	defer refresh.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-refresh.C:
			if j, ok := s.Jobs.Get(watch); ok {
				send("job", j)
			}
		case <-ping.C:
			fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		case ev := <-ch:
			if ev.Job != nil {
				send("job", ev.Job)
			} else if ev.ID == watch {
				send("log", base64.StdEncoding.EncodeToString(ev.Log))
			}
		}
	}
}

func (s *Server) listFiles(w http.ResponseWriter, r *http.Request) {
	dir := r.URL.Query().Get("dir")
	if dir == "" {
		dir = s.Cfg.Uploads()
	}
	list, err := files.List(s.Cfg, dir)
	if err != nil {
		fail(w, 400, err)
		return
	}
	writeJSON(w, 200, map[string]any{"dir": dir, "entries": list, "roots": s.Cfg.AllowedRoots()})
}

func (s *Server) upload(w http.ResponseWriter, r *http.Request) {
	mr, err := r.MultipartReader()
	if err != nil {
		fail(w, 400, err)
		return
	}
	out := []files.Entry{}
	for {
		part, err := mr.NextPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			fail(w, 400, err)
			return
		}
		if part.FileName() == "" {
			continue
		}
		e, err := files.SaveUpload(s.Cfg, part.FileName(), part)
		if err != nil {
			fail(w, 500, err)
			return
		}
		out = append(out, e)
	}
	writeJSON(w, 200, out)
}

// deleteFile only removes uploaded files.
func (s *Server) deleteFile(w http.ResponseWriter, r *http.Request) {
	path := filepath.Clean(r.URL.Query().Get("path"))
	if filepath.Dir(path) != s.Cfg.Uploads() {
		fail(w, 403, schema.Errf("only uploaded files can be deleted", "只能删除上传的文件"))
		return
	}
	if err := os.Remove(path); err != nil {
		fail(w, 404, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"deleted": true})
}

func (s *Server) serveFile(w http.ResponseWriter, r *http.Request) {
	path, err := files.Check(s.Cfg, r.URL.Query().Get("path"))
	if err != nil {
		fail(w, 403, err)
		return
	}
	// Only media renders inline; anything else (e.g. uploaded HTML) downloads.
	if schema.MediaKind(path) == "" || r.URL.Query().Get("download") != "" {
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%q", filepath.Base(path)))
		w.Header().Set("Content-Type", "application/octet-stream")
	}
	http.ServeFile(w, r, path)
}

func (s *Server) download(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID     string
		Source string // huggingface (default) | modelscope
		Cancel bool
	}
	if err := decode(r, &body); err != nil {
		fail(w, 400, err)
		return
	}
	if body.Cancel {
		s.Models.Cancel(body.ID)
	} else if err := s.Models.Download(body.ID, body.Source); err != nil {
		fail(w, 400, err)
		return
	}
	writeJSON(w, 202, map[string]bool{"ok": true})
}

func (s *Server) refmods(w http.ResponseWriter, _ *http.Request) {
	out := []models.File{}
	for _, f := range s.Models.Installed() {
		if f.Folder == "refmods" {
			out = append(out, f)
		}
	}
	writeJSON(w, 200, out)
}

func (s *Server) deleteRefmod(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("name")
	if !filepath.IsLocal(name) {
		fail(w, 400, errors.New("invalid name"))
		return
	}
	// Only the writable root; ComfyUI folders are read-only for tela.
	if err := os.Remove(filepath.Join(s.Cfg.ModelsDir(), "refmods", name+".safetensors")); err != nil {
		fail(w, 404, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"deleted": true})
}

func (s *Server) residentAction(w http.ResponseWriter, r *http.Request) {
	_, running := s.Jobs.Counts()
	if running > 0 {
		fail(w, 409, schema.Errf("a job is running", "有任务正在运行"))
		return
	}
	switch r.PathValue("action") {
	case "restart":
		s.Resident.Restart()
	case "free":
		s.Resident.Release()
	default:
		fail(w, 404, errors.New("unknown action"))
		return
	}
	writeJSON(w, 200, s.Resident.Status())
}
