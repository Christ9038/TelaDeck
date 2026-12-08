package prompt

import (
	"context"
	"strings"

	"teladeck/internal/config"
)

type Writer struct {
	Skill *Skill
	Store *Store
	cfg   *config.Config
}

func NewWriter(cfg *config.Config) *Writer {
	return &Writer{Skill: NewSkill(cfg), Store: NewStore(cfg), cfg: cfg}
}

type Result struct {
	Mode     string   `json:"mode"`
	Text     string   `json:"text"`
	Issues   []Issue  `json:"issues"`
	Warnings []string `json:"warnings"`
}

func unfence(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "```") {
		if _, rest, ok := strings.Cut(s, "\n"); ok {
			s = strings.TrimSpace(strings.TrimSuffix(rest, "```"))
		}
	}
	return s
}

// Prepare validates a request; the returned function calls the model.
func (w *Writer) Prepare(r Request) (func(context.Context, func(string)) (Result, error), error) {
	profile, err := w.Store.Get(r.Profile)
	if err != nil {
		return nil, err
	}
	plan, err := newPlan(w.cfg, r)
	if err != nil {
		return nil, err
	}
	system, err := w.Skill.system(plan.Mode)
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context, emit func(string)) (Result, error) {
		res := Result{Mode: plan.Mode, Warnings: []string{}}
		var images []Image
		attached := map[string]bool{}
		if profile.Vision {
			images, attached, res.Warnings = plan.images(ctx)
			if res.Warnings == nil {
				res.Warnings = []string{}
			}
		}
		var text strings.Builder
		err := stream(ctx, profile, system, plan.user(r, attached), images, func(t string) {
			text.WriteString(t)
			emit(t)
		})
		res.Text = unfence(text.String())
		res.Issues = Check(res.Text, plan)
		return res, err
	}, nil
}

// Test sends a tiny request to confirm the endpoint, key and model work.
func (w *Writer) Test(ctx context.Context, name string) (string, error) {
	profile, err := w.Store.Get(name)
	if err != nil {
		return "", err
	}
	var text strings.Builder
	err = stream(ctx, profile, "You are a connection test.", "Reply with the single word OK.", nil, func(t string) { text.WriteString(t) })
	return strings.TrimSpace(text.String()), err
}
