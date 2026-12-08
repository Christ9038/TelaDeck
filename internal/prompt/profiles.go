package prompt

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"teladeck/internal/config"
	"teladeck/internal/schema"
)

const (
	OpenAI    = "openai"
	Anthropic = "anthropic"
)

func b64(b []byte) string { return base64.StdEncoding.EncodeToString(b) }

// Profile is one configured LLM. The key is written by clients, never returned.
type Profile struct {
	Name      string `json:"name"`
	Format    string `json:"format"`
	BaseURL   string `json:"baseURL"`
	Model     string `json:"model"`
	MaxTokens int    `json:"maxTokens"`
	Vision    bool   `json:"vision"`
	APIKey    string `json:"apiKey,omitempty"`
	HasKey    bool   `json:"hasKey,omitempty"`
	ClearKey  bool   `json:"clearKey,omitempty"`
}

type Profiles struct {
	Default string    `json:"default"`
	List    []Profile `json:"profiles"`
}

// Store keeps profiles apart from settings.json so that saving settings can
// never drop them.
type Store struct {
	mu   sync.Mutex
	path string
}

func NewStore(cfg *config.Config) *Store { return &Store{path: filepath.Join(cfg.DataDir, "llm.json")} }

func (s *Store) load() (Profiles, error) {
	p := Profiles{List: []Profile{}}
	b, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return p, nil
	}
	if err != nil {
		return p, err
	}
	return p, json.Unmarshal(b, &p)
}

// Public returns the profiles without their keys.
func (s *Store) Public() (Profiles, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.load()
	for i := range p.List {
		p.List[i].HasKey, p.List[i].APIKey = p.List[i].APIKey != "", ""
	}
	return p, err
}

// Get returns a profile with its key; "" means the default one.
func (s *Store) Get(name string) (Profile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, err := s.load()
	if err != nil {
		return Profile{}, err
	}
	if name == "" {
		name = p.Default
	}
	for _, v := range p.List {
		if v.Name == name {
			return v, nil
		}
	}
	return Profile{}, schema.Errf("configure an LLM first (System page)", "请先在系统页配置大模型")
}

// Save replaces all profiles. A stored key is kept only while the profile still
// points at the same endpoint, so nobody can redirect it elsewhere.
func (s *Store) Save(in Profiles) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	old, err := s.load()
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for i := range in.List {
		v := &in.List[i]
		v.Name, v.Model, v.BaseURL = strings.TrimSpace(v.Name), strings.TrimSpace(v.Model), strings.TrimRight(strings.TrimSpace(v.BaseURL), "/")
		switch {
		case v.Name == "" || seen[v.Name]:
			return schema.Errf("every LLM needs a unique name", "每个大模型配置需要一个不重复的名称")
		case v.Model == "":
			return schema.Errf("%s: model name is required", "%s：请填写模型名称", v.Name)
		case v.Format != OpenAI && v.Format != Anthropic:
			return schema.Errf("%s: unknown API format", "%s：未知的接口格式", v.Name)
		}
		if v.BaseURL != "" {
			if u, err := url.Parse(v.BaseURL); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
				return schema.Errf("%s: base URL must start with http:// or https://", "%s：接口地址需以 http:// 或 https:// 开头", v.Name)
			}
		}
		if v.MaxTokens <= 0 {
			v.MaxTokens = 16000
		}
		seen[v.Name] = true
		if v.APIKey == "" && !v.ClearKey {
			j := slices.IndexFunc(old.List, func(o Profile) bool { return o.Name == v.Name })
			if j >= 0 && old.List[j].APIKey != "" {
				if old.List[j].BaseURL != v.BaseURL || old.List[j].Format != v.Format {
					return schema.Errf("%s: enter the API key again after changing the endpoint", "%s：修改接口地址或格式后需要重新填写 API Key", v.Name)
				}
				v.APIKey = old.List[j].APIKey
			}
		}
		v.HasKey, v.ClearKey = false, false
	}
	if !seen[in.Default] {
		in.Default = ""
		if len(in.List) > 0 {
			in.Default = in.List[0].Name
		}
	}
	b, err := json.MarshalIndent(in, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(s.path, b, 0o600)
}
