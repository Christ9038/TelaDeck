package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"teladeck/internal/prompt"
	"teladeck/internal/schema"
)

func (s *Server) promptRoutes(m *http.ServeMux) {
	w := prompt.NewWriter(s.Cfg)
	m.HandleFunc("GET /api/llm", func(rw http.ResponseWriter, _ *http.Request) {
		p, err := w.Store.Public()
		if err != nil {
			fail(rw, 500, err)
			return
		}
		writeJSON(rw, 200, p)
	})
	m.HandleFunc("PUT /api/llm", func(rw http.ResponseWriter, r *http.Request) {
		var in prompt.Profiles
		if err := decode(r, &in); err != nil {
			fail(rw, 400, err)
			return
		}
		if err := w.Store.Save(in); err != nil {
			fail(rw, 400, err)
			return
		}
		p, _ := w.Store.Public()
		writeJSON(rw, 200, p)
	})
	m.HandleFunc("POST /api/llm/test", func(rw http.ResponseWriter, r *http.Request) {
		var in struct{ Name string }
		if err := decode(r, &in); err != nil {
			fail(rw, 400, err)
			return
		}
		reply, err := w.Test(r.Context(), in.Name)
		if err != nil {
			fail(rw, 502, err)
			return
		}
		writeJSON(rw, 200, map[string]string{"reply": reply})
	})
	m.HandleFunc("GET /api/skill", func(rw http.ResponseWriter, _ *http.Request) { writeJSON(rw, 200, w.Skill.Status()) })
	// An empty body downloads; a file body imports it.
	m.HandleFunc("POST /api/skill", func(rw http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if err == nil {
			if len(b) == 0 {
				err = w.Skill.Download(r.Context())
			} else {
				err = w.Skill.Import(b)
			}
		}
		if err != nil {
			fail(rw, 502, err)
			return
		}
		writeJSON(rw, 200, w.Skill.Status())
	})
	// Streams {"delta"} events, then {"result"} and possibly {"error"}.
	m.HandleFunc("POST /api/prompt", func(rw http.ResponseWriter, r *http.Request) {
		var in prompt.Request
		if err := decode(r, &in); err != nil {
			fail(rw, 400, err)
			return
		}
		run, err := w.Prepare(in)
		if err != nil {
			fail(rw, 400, err)
			return
		}
		rw.Header().Set("Content-Type", "text/event-stream")
		rw.Header().Set("Cache-Control", "no-cache")
		send := func(v any) {
			b, _ := json.Marshal(v)
			fmt.Fprintf(rw, "data: %s\n\n", b)
			http.NewResponseController(rw).Flush()
		}
		result, err := run(r.Context(), func(t string) { send(map[string]string{"delta": t}) })
		send(map[string]any{"result": result})
		if err != nil {
			var bilingual *schema.Error
			if !errors.As(err, &bilingual) {
				bilingual = &schema.Error{En: err.Error(), Zh: err.Error()}
			}
			send(map[string]any{"error": bilingual})
		}
	})
}
