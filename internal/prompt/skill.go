// Package prompt writes MiniMax H3 prompts with a user-configured LLM, following
// MiniMax's h3-prompt-writing skill.
package prompt

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"teladeck/internal/config"
	"teladeck/internal/schema"
)

// The skill is under the MiniMax H3 Community License, so it is fetched by the
// user instead of being shipped. Files are pinned to one upstream commit.
const (
	Commit     = "199b7d0e1fd95e7b3eafa8c15eca692534142427"
	LicenseURL = "https://huggingface.co/MiniMaxAI/MiniMax-H3/blob/main/LICENSE"
	skillBase  = "https://raw.githubusercontent.com/MiniMax-AI/MiniMax-H3/" + Commit + "/skills/h3-prompt-writing"
)

var skillFiles = []struct{ Path, SHA string }{
	{"SKILL.md", "a7000443588ca3f145e3b3fd8900f14e0325dc460bd811268fac89a9dc8e56d0"},
	{"references/base-en.txt", "2cfebc096a6e08370f288d468d90b60f7f9bcb938f94bf090816e910e48e75fc"},
	{"references/ref-en.txt", "1e574f356716ad55612247ffb7bbccbcdb484ad96599d63c7dca1af186b1fab7"},
}

type Skill struct {
	cfg   *config.Config
	files []struct{ Path, SHA string }
}

func NewSkill(cfg *config.Config) *Skill { return &Skill{cfg: cfg, files: skillFiles} }

func (s *Skill) path(rel string) string {
	return filepath.Join(s.cfg.DataDir, "skills", "h3-prompt-writing", filepath.FromSlash(rel))
}

func matches(b []byte, sha string) bool {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]) == sha
}

func (s *Skill) read(rel, sha string) (string, bool) {
	b, err := os.ReadFile(s.path(rel))
	if err != nil || !matches(b, sha) {
		return "", false
	}
	return string(b), true
}

type SkillStatus struct {
	Installed bool     `json:"installed"`
	Missing   []string `json:"missing"`
	Commit    string   `json:"commit"`
	License   string   `json:"license"`
	Source    string   `json:"source"`
}

func (s *Skill) Status() SkillStatus {
	st := SkillStatus{Missing: []string{}, Commit: Commit, License: LicenseURL, Source: s.source()}
	for _, f := range s.files {
		if _, ok := s.read(f.Path, f.SHA); !ok {
			st.Missing = append(st.Missing, f.Path)
		}
	}
	st.Installed = len(st.Missing) == 0
	return st
}

func (s *Skill) source() string {
	if v := s.cfg.Getenv("H3_SKILL_ENDPOINT"); v != "" {
		return strings.TrimRight(v, "/")
	}
	return skillBase
}

func (s *Skill) save(rel string, b []byte) error {
	p := s.path(rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	return os.WriteFile(p, b, 0o600)
}

// Download fetches the missing files.
func (s *Skill) Download(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	for _, f := range s.files {
		if _, ok := s.read(f.Path, f.SHA); ok {
			continue
		}
		req, err := http.NewRequestWithContext(ctx, "GET", s.source()+"/"+f.Path, nil)
		if err != nil {
			return err
		}
		req.Header.Set("User-Agent", "teladeck")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return err
		}
		b, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
		res.Body.Close()
		if err != nil {
			return err
		}
		if res.StatusCode != http.StatusOK {
			return fmt.Errorf("%s: %s", f.Path, res.Status)
		}
		if !matches(b, f.SHA) {
			return schema.Errf("%s does not match the pinned version", "%s 与固定版本不一致", f.Path)
		}
		if err := s.save(f.Path, b); err != nil {
			return err
		}
	}
	return nil
}

// Import stores a file obtained by other means, recognised by its content.
func (s *Skill) Import(b []byte) error {
	for _, f := range s.files {
		if matches(b, f.SHA) {
			return s.save(f.Path, b)
		}
	}
	return schema.Errf("not one of the pinned skill files", "不是固定版本中的 skill 文件")
}

// system builds the instructions for one mode.
func (s *Skill) system(mode string) (string, error) {
	guide := 1
	if mode == Ref2VA {
		guide = 2
	}
	var parts [2]string
	for i, idx := range []int{0, guide} {
		text, ok := s.read(s.files[idx].Path, s.files[idx].SHA)
		if !ok {
			return "", schema.Errf("the H3 prompt skill is not downloaded yet", "尚未下载 H3 提示词 skill")
		}
		parts[i] = text
	}
	return parts[0] + "\n\n---\n\n" + parts[1] + "\n\n---\n\n" +
		"You are writing one prompt for a video generator. The guide you need is already included above. " +
		"Reply with the final prompt only: no preamble, no explanation, no Markdown code fence.", nil
}
