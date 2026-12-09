package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"teladeck/internal/jobs"
	"teladeck/internal/schema"
)

// A template is a finished set of parameters kept under a name. A program
// pushes work by naming one and giving only what changes from run to run:
// the prompt, the reference pictures, the audio.

// maxRuns bounds what one call may queue.
const maxRuns = 200

var templateName = regexp.MustCompile(`^[\p{L}\p{N}][\p{L}\p{N}._-]{0,63}$`)

type template struct {
	Name        string        `json:"name"`
	Description string        `json:"description,omitempty"`
	Type        string        `json:"type"`
	Params      schema.Params `json:"params"`
	Extra       []string      `json:"extra,omitempty"`
	Updated     int64         `json:"updated"`
}

func (s *Server) templateDir() string { return filepath.Join(s.Cfg.DataDir, "templates") }

func (s *Server) templatePath(name string) (string, error) {
	if !templateName.MatchString(name) {
		return "", schema.Errf("template names use letters, digits, . _ - (at most 64)", "模板名称只能包含文字、数字和 . _ -（最多 64 个字符）")
	}
	return filepath.Join(s.templateDir(), name+".json"), nil
}

func (s *Server) loadTemplate(name string) (template, error) {
	var t template
	path, err := s.templatePath(name)
	if err != nil {
		return t, err
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return t, errors.New("template not found: " + name)
	}
	return t, json.Unmarshal(b, &t)
}

func (s *Server) listTemplates(w http.ResponseWriter, _ *http.Request) {
	out := []template{}
	entries, _ := os.ReadDir(s.templateDir())
	for _, e := range entries {
		if t, err := s.loadTemplate(strings.TrimSuffix(e.Name(), ".json")); err == nil {
			out = append(out, t)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Updated > out[j].Updated })
	writeJSON(w, 200, out)
}

func (s *Server) getTemplate(w http.ResponseWriter, r *http.Request) {
	t, err := s.loadTemplate(r.PathValue("name"))
	if err != nil {
		fail(w, 404, err)
		return
	}
	writeJSON(w, 200, t)
}

// saveTemplate stores a template, given in full or taken from a finished job
// ({"job": "<id>"}), whose seed and output name are left open.
func (s *Server) saveTemplate(w http.ResponseWriter, r *http.Request) {
	path, err := s.templatePath(r.PathValue("name"))
	if err != nil {
		fail(w, 400, err)
		return
	}
	var body struct {
		Job         string        `json:"job"`
		Description string        `json:"description"`
		Type        string        `json:"type"`
		Params      schema.Params `json:"params"`
		Extra       []string      `json:"extra"`
	}
	if err := decode(r, &body); err != nil {
		fail(w, 400, err)
		return
	}
	t := template{Name: r.PathValue("name"), Description: body.Description, Type: body.Type, Params: body.Params, Extra: body.Extra, Updated: time.Now().Unix()}
	if body.Job != "" {
		j, ok := s.Jobs.Get(body.Job)
		if !ok {
			fail(w, 404, errors.New("job not found"))
			return
		}
		t.Type, t.Params, t.Extra = j.Request.Type, j.Request.Params, j.Request.Extra
	}
	if t.Params == nil {
		t.Params = schema.Params{}
	}
	if t.Type == "" {
		fail(w, 400, errors.New("type is required"))
		return
	}
	copied := schema.Params{}
	for k, v := range t.Params {
		copied[k] = v
	}
	t.Params = copied
	delete(t.Params, "output")
	t.Params["seed"] = []string{"-1"}
	if schema.Fields(t.Type) == nil {
		fail(w, 400, fmt.Errorf("unknown type: %s", t.Type))
		return
	}
	if err := jobs.Validate(s.Cfg, jobs.Request{Type: t.Type, Params: t.Params, Extra: t.Extra}); err != nil {
		fail(w, 400, err)
		return
	}
	os.MkdirAll(s.templateDir(), 0o755)
	b, _ := json.MarshalIndent(t, "", "  ")
	if err := os.WriteFile(path, b, 0o644); err != nil {
		fail(w, 500, err)
		return
	}
	writeJSON(w, 200, t)
}

func (s *Server) deleteTemplate(w http.ResponseWriter, r *http.Request) {
	path, err := s.templatePath(r.PathValue("name"))
	if err != nil {
		fail(w, 400, err)
		return
	}
	if err := os.Remove(path); err != nil {
		fail(w, 404, errors.New("template not found"))
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// overrides turns one JSON object into parameter changes. Numbers and
// booleans become text, a list stays a list, null removes the parameter, and
// key spelling like first_frame is taken as first-frame. A bare file name that
// exists among the uploads stands for the uploaded file.
func (s *Server) overrides(typ string, in map[string]json.RawMessage) (map[string][]string, error) {
	fields := map[string]schema.Field{}
	for _, f := range schema.Fields(typ) {
		fields[f.K] = f
	}
	alias := map[string]string{"refs": "ref", "reference": "ref", "references": "ref", "image": "first-frame", "audio_file": "audio"}
	out := map[string][]string{}
	for key, raw := range in {
		k := strings.ReplaceAll(key, "_", "-")
		if a, ok := alias[key]; ok {
			k = a
		}
		f, ok := fields[k]
		if !ok {
			return nil, schema.Errf("unknown parameter: %s", "未知参数：%s", key)
		}
		var vals []string
		var generic any
		if err := json.Unmarshal(raw, &generic); err != nil {
			return nil, err
		}
		switch v := generic.(type) {
		case nil:
		case []any:
			for _, x := range v {
				vals = append(vals, scalar(x))
			}
		default:
			vals = []string{scalar(v)}
		}
		if f.T == "file" || f.T == "ref" || f.T == "mask" || f.T == "audio" {
			for i, v := range vals {
				vals[i] = s.uploaded(v)
			}
		}
		out[k] = vals
	}
	return out, nil
}

func scalar(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case bool:
		if x {
			return "on"
		}
		return "off"
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	return fmt.Sprint(v)
}

func (s *Server) uploaded(v string) string {
	if v == "" || strings.ContainsRune(v, '/') || strings.ContainsRune(v, ':') {
		return v
	}
	if p := filepath.Join(s.Cfg.Uploads(), v); fileExists(p) {
		return p
	}
	return v
}

func fileExists(p string) bool { st, err := os.Stat(p); return err == nil && !st.IsDir() }

// runTemplate queues one job per run. Everything is checked before the first
// job is queued, so a mistake in the last run queues nothing.
//
//	{"prompt": "...", "ref": ["a.png"]}                    one job
//	{"count": 4, "prompt": "..."}                          four versions, own seeds
//	{"runs": [{"prompt": "A"}, {"prompt": "B"}], "frames": 121}   shared + per run
func (s *Server) runTemplate(w http.ResponseWriter, r *http.Request) {
	t, err := s.loadTemplate(r.PathValue("name"))
	if err != nil {
		fail(w, 404, err)
		return
	}
	var body map[string]json.RawMessage
	if err := decode(r, &body); err != nil {
		fail(w, 400, err)
		return
	}
	var runs []map[string]json.RawMessage
	if raw, ok := body["runs"]; ok {
		if err := json.Unmarshal(raw, &runs); err != nil {
			fail(w, 400, errors.New(`"runs" must be a list of objects`))
			return
		}
		delete(body, "runs")
	}
	count := 1
	if raw, ok := body["count"]; ok {
		if err := json.Unmarshal(raw, &count); err != nil || count < 1 {
			fail(w, 400, errors.New(`"count" must be a positive number`))
			return
		}
		delete(body, "count")
	}
	if len(runs) == 0 {
		runs = []map[string]json.RawMessage{{}}
	}
	if len(runs)*count > maxRuns {
		fail(w, 400, fmt.Errorf("at most %d jobs per call", maxRuns))
		return
	}
	shared, err := s.overrides(t.Type, body)
	if err != nil {
		fail(w, 400, err)
		return
	}
	var reqs []jobs.Request
	for i, run := range runs {
		own, err := s.overrides(t.Type, run)
		if err != nil {
			fail(w, 400, fmt.Errorf("runs[%d]: %w", i, err))
			return
		}
		for c := 0; c < count; c++ {
			p := schema.Params{}
			for k, v := range t.Params {
				p[k] = v
			}
			for _, set := range []map[string][]string{shared, own} {
				for k, v := range set {
					if len(v) == 0 {
						delete(p, k)
					} else {
						p[k] = v
					}
				}
			}
			// One fixed seed still gives each version of a run its own.
			if seed, err := strconv.Atoi(p.Get("seed")); err == nil && seed >= 0 && c > 0 {
				p["seed"] = []string{strconv.Itoa(seed + c)}
			}
			req := jobs.Request{Type: t.Type, Params: p, Extra: t.Extra}
			if err := jobs.Validate(s.Cfg, req); err != nil {
				fail(w, 400, fmt.Errorf("run %d: %w", len(reqs), err))
				return
			}
			reqs = append(reqs, req)
		}
	}
	type queued struct {
		ID  string `json:"id"`
		URL string `json:"url"`
	}
	out := []queued{}
	for _, req := range reqs {
		j, err := s.Jobs.Submit(req, "api")
		if err != nil {
			writeJSON(w, 500, map[string]any{"error": map[string]any{"message": err.Error()}, "jobs": out})
			return
		}
		out = append(out, queued{j.ID, "/api/jobs/" + j.ID})
	}
	writeJSON(w, 202, map[string]any{"jobs": out})
}
