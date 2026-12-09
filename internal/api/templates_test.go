package api

import (
	"os"
	"path/filepath"
	"testing"

	"teladeck/internal/jobs"
)

func TestTemplateRuns(t *testing.T) {
	e := setup(t)
	// An uploaded picture is named by its file name alone.
	up := e.srv.Cfg.Uploads()
	if err := os.WriteFile(filepath.Join(up, "cat.png"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code := e.json("PUT", "/api/templates/base", `{"type":"render","description":"d","params":{"prompt":"base","seed":5,"format":"png"}}`, nil); code != 200 {
		t.Fatalf("save: %d", code)
	}
	if code := e.json("PUT", "/api/templates/..bad", `{"type":"render","params":{"prompt":"x"}}`, nil); code != 400 {
		t.Errorf("bad name: %d", code)
	}

	var res struct{ Jobs []struct{ ID string } }
	body := `{"seed": 7, "format": "png", "first_frame": "cat.png", "runs": [{"prompt":"A"},{"prompt":"B"}], "count": 2}`
	if code := e.json("POST", "/api/templates/base/run", body, &res); code != 202 || len(res.Jobs) != 4 {
		t.Fatalf("run: %d %+v", code, res)
	}
	var seeds, prompts []string
	for _, q := range res.Jobs {
		j := e.wait(q.ID, jobs.Completed)
		seeds = append(seeds, j.Request.Params.Get("seed"))
		prompts = append(prompts, j.Request.Params.Get("prompt"))
		if got := j.Request.Params.Get("first-frame"); got != filepath.Join(up, "cat.png") {
			t.Errorf("first-frame %q", got)
		}
	}
	if want := []string{"7", "8", "7", "8"}; !equal(seeds, want) {
		t.Errorf("seeds %v want %v", seeds, want)
	}
	if want := []string{"A", "A", "B", "B"}; !equal(prompts, want) {
		t.Errorf("prompts %v want %v", prompts, want)
	}

	// A mistake anywhere queues nothing.
	before := len(e.srv.Jobs.List())
	if code := e.json("POST", "/api/templates/base/run", `{"runs":[{"prompt":"ok"},{"nonsense":1}]}`, nil); code != 400 {
		t.Errorf("unknown key: %d", code)
	}
	if code := e.json("POST", "/api/templates/missing/run", `{}`, nil); code != 404 {
		t.Errorf("missing template: %d", code)
	}
	if after := len(e.srv.Jobs.List()); after != before {
		t.Errorf("queued %d jobs despite the error", after-before)
	}

	// A finished job becomes a template, its seed left open.
	var tpl template
	if code := e.json("PUT", "/api/templates/from-job", `{"job":"`+res.Jobs[0].ID+`"}`, &tpl); code != 200 || tpl.Params.Get("seed") != "-1" {
		t.Errorf("from job: %d %+v", code, tpl)
	}
	var list []template
	if e.json("GET", "/api/templates", "", &list); len(list) != 2 {
		t.Errorf("list %d", len(list))
	}
	if code := e.json("DELETE", "/api/templates/base", "", nil); code != 200 {
		t.Errorf("delete: %d", code)
	}
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
