package prompt

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"teladeck/internal/config"
)

func testConfig(t *testing.T) *config.Config {
	t.Helper()
	cfg, err := config.New(t.TempDir(), "tela", nil)
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func sse(events ...string) string {
	var b strings.Builder
	for _, e := range events {
		b.WriteString(e + "\n\n")
	}
	return b.String()
}

func openAIReply(text, finish string) string {
	return sse(`data: {"choices":[{"delta":{"content":"`+text+`"}}]}`,
		`data: {"choices":[{"delta":{},"finish_reason":"`+finish+`"}]}`, `data: [DONE]`)
}

func anthropicReply(text, stop string) string {
	return sse(
		"event: message_start\ndata: "+`{"type":"message_start","message":{"id":"m","type":"message","role":"assistant","model":"x","content":[],"usage":{"input_tokens":1,"output_tokens":1}}}`,
		"event: content_block_start\ndata: "+`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		"event: content_block_delta\ndata: "+`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"`+text+`"}}`,
		"event: content_block_stop\ndata: "+`{"type":"content_block_stop","index":0}`,
		"event: message_delta\ndata: "+`{"type":"message_delta","delta":{"stop_reason":"`+stop+`"},"usage":{"output_tokens":2}}`,
		"event: message_stop\ndata: "+`{"type":"message_stop"}`)
}

func TestStreamFormats(t *testing.T) {
	// The server's own environment must never supply credentials.
	t.Setenv("ANTHROPIC_API_KEY", "env-key")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "env-token")
	var reply, path, auth, key, body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		path, auth, key, body = r.URL.Path, r.Header.Get("Authorization"), r.Header.Get("X-Api-Key"), string(b)
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, reply)
	}))
	defer srv.Close()
	run := func(p Profile) (string, error) {
		var got strings.Builder
		err := stream(context.Background(), p, "sys", "hi", []Image{{"<Picture 1>", []byte("jpg")}}, func(s string) { got.WriteString(s) })
		return got.String(), err
	}

	oa := Profile{Format: OpenAI, BaseURL: srv.URL + "/v1", Model: "m", MaxTokens: 100, APIKey: "k"}
	reply = openAIReply("hello", "stop")
	if got, err := run(oa); err != nil || got != "hello" || path != "/v1/chat/completions" || auth != "Bearer k" || !strings.Contains(body, "image_url") {
		t.Errorf("openai: %q %v %s %s", got, err, path, auth)
	}
	reply = openAIReply("half", "length")
	if _, err := run(oa); err != errTruncated {
		t.Errorf("openai length: %v", err)
	}

	an := Profile{Format: Anthropic, BaseURL: srv.URL + "/v1", Model: "m", MaxTokens: 100, APIKey: "k"}
	reply = anthropicReply("hello", "end_turn")
	if got, err := run(an); err != nil || got != "hello" || path != "/v1/messages" || key != "k" || auth != "" || !strings.Contains(body, `"image/jpeg"`) {
		t.Errorf("anthropic: %q %v %s key=%s auth=%s", got, err, path, key, auth)
	}
	for stop, want := range map[string]error{"max_tokens": errTruncated, "refusal": errRefused} {
		reply = anthropicReply("x", stop)
		if _, err := run(an); err != want {
			t.Errorf("anthropic %s: %v", stop, err)
		}
	}
	an.APIKey = ""
	reply = anthropicReply("hello", "end_turn")
	if _, err := run(an); err != nil || key != "" || auth != "" {
		t.Errorf("environment credentials leaked: %v key=%q auth=%q", err, key, auth)
	}
}

func TestKeysStayWithTheirEndpoint(t *testing.T) {
	s := NewStore(testConfig(t))
	p := Profile{Name: "a", Format: OpenAI, BaseURL: "https://one.example/v1", Model: "m", APIKey: "secret"}
	if err := s.Save(Profiles{List: []Profile{p}}); err != nil {
		t.Fatal(err)
	}
	pub, _ := s.Public()
	if pub.List[0].APIKey != "" || !pub.List[0].HasKey || pub.Default != "a" {
		t.Errorf("public: %+v", pub)
	}
	p.APIKey, p.Model = "", "m2"
	if err := s.Save(Profiles{List: []Profile{p}}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Get(""); got.APIKey != "secret" || got.Model != "m2" {
		t.Errorf("key not kept: %+v", got)
	}
	p.BaseURL = "https://attacker.example/v1"
	if s.Save(Profiles{List: []Profile{p}}) == nil {
		t.Error("kept the key for a new endpoint")
	}
}

func TestPlanAndCheck(t *testing.T) {
	cfg := testConfig(t)
	up := cfg.Uploads() + "/"
	r := Request{Idea: "x", Seconds: 6, Refs: []string{up + "a.png:1mp", up + "v.mp4", up + "b.png"}}
	p, err := newPlan(cfg, r)
	if err != nil || p.Mode != Ref2VA {
		t.Fatalf("%v %v", p.Mode, err)
	}
	var labels []string
	for _, a := range p.assets {
		labels = append(labels, a.label)
	}
	if strings.Join(labels, " ") != "<Picture 1> <Video 1> <Picture 2>" {
		t.Errorf("labels %v", labels)
	}
	if _, err := newPlan(cfg, Request{Idea: "x", Seconds: 5, FirstFrame: "/etc/passwd.png"}); err == nil {
		t.Error("read a file outside the allowed roots")
	}
	if m := DetectMode(Request{FirstFrame: "a", LastFrame: "b"}); m != FL2VA {
		t.Errorf("mode %s", m)
	}

	good := "integrated_multimodal_description: [Shot 1] a. [Shot 2] At 00:03.000, cut.\n\noverall_soundscape: rain.\n\nnon_diegetic_music: N/A"
	base := Plan{Mode: T2VA, Seconds: 5, counts: map[string]int{}}
	if got := Check(good, base); len(got) != 0 {
		t.Errorf("good prompt: %v", got)
	}
	bad := "overall_soundscape: x <Picture 3>\nintegrated_multimodal_description: [Shot 2] At 00:09.000, cut."
	if got := Check(bad, base); len(got) != 4 { // order, missing music, label, timing
		t.Errorf("bad prompt: %v", got)
	}
}

func TestSkillIsPinned(t *testing.T) {
	content := "guide"
	sum := sha256.Sum256([]byte(content))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, content) }))
	defer srv.Close()
	t.Setenv("H3_SKILL_ENDPOINT", srv.URL)
	s := NewSkill(testConfig(t))
	s.files = []struct{ Path, SHA string }{{"SKILL.md", strings.Repeat("0", 64)}}
	if s.Download(context.Background()) == nil || s.Status().Installed {
		t.Error("accepted a changed file")
	}
	s.files[0].SHA = hex.EncodeToString(sum[:])
	if err := s.Download(context.Background()); err != nil || !s.Status().Installed {
		t.Fatalf("download: %v", err)
	}
	os.Remove(s.path("SKILL.md"))
	if s.Import([]byte("other")) == nil || s.Import([]byte(content)) != nil || !s.Status().Installed {
		t.Error("import")
	}
}

func TestUserMessageCarriesRefNotes(t *testing.T) {
	dir := t.TempDir()
	cfg := &config.Config{DataDir: dir, Roots: []string{dir}}
	for _, n := range []string{"a.png", "b.png", "v.wav"} {
		os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o600)
	}
	r := Request{Idea: "x", Seconds: 5, Refs: []string{filepath.Join(dir, "a.png"), filepath.Join(dir, "b.png"), filepath.Join(dir, "v.wav")},
		RefNotes: []string{"the man", "close-up of the man's hand", "the woman's voice"}}
	p, err := newPlan(cfg, r)
	if err != nil {
		t.Fatal(err)
	}
	u := p.user(r, nil)
	for _, want := range []string{"<Picture 2>: image", "The user says: close-up of the man's hand", "<Audio 1>: audio", "The user says: the woman's voice"} {
		if !strings.Contains(u, want) {
			t.Errorf("missing %q in\n%s", want, u)
		}
	}
}

func TestRefNoteStaysWithItsAsset(t *testing.T) {
	dir := t.TempDir()
	cfg, err := config.New(dir, "tela", []string{dir})
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "a.png"), []byte("x"), 0o600)
	r := Request{Idea: "x", Seconds: 5, Refs: []string{filepath.Join(dir, "a.png"), "none"}, RefNotes: []string{"the man", "the woman"}}
	p, err := newPlan(cfg, r)
	if err != nil {
		t.Fatal(err)
	}
	if u := p.user(r, nil); !strings.Contains(u, "The user says: the man") || strings.Contains(u, "the woman") {
		t.Errorf("note moved to the wrong asset:\n%s", u)
	}
}
