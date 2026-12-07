// Package config holds TelaDeck's directories and persisted settings.
package config

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
)

type Resident struct {
	Enabled bool     `json:"enabled"`
	Port    int      `json:"port"`
	Args    []string `json:"args"`
}

type Settings struct {
	Env      map[string]string `json:"env"`
	Resident Resident          `json:"resident"`
}

type Config struct {
	DataDir string
	TelaBin string
	Roots   []string // extra directories the UI may read

	mu       sync.RWMutex
	settings Settings
}

func New(dataDir, telaBin string, roots []string) (*Config, error) {
	abs, err := filepath.Abs(dataDir)
	if err != nil {
		return nil, err
	}
	c := &Config{DataDir: abs, TelaBin: telaBin, Roots: roots}
	for _, d := range []string{abs, c.Uploads(), c.Jobs()} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, err
		}
	}
	if c.TelaBin == "" {
		c.TelaBin = findTela()
	}
	c.settings = Settings{Env: map[string]string{}, Resident: Resident{Port: 8765}}
	if b, err := os.ReadFile(filepath.Join(abs, "settings.json")); err == nil {
		if err := json.Unmarshal(b, &c.settings); err != nil {
			return nil, err
		}
	}
	if c.settings.Env == nil {
		c.settings.Env = map[string]string{}
	}
	return c, nil
}

func findTela() string {
	if p, err := exec.LookPath("tela"); err == nil {
		return p
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "bin", "tela")
}

func (c *Config) Uploads() string { return filepath.Join(c.DataDir, "uploads") }
func (c *Config) Jobs() string    { return filepath.Join(c.DataDir, "jobs") }

func (c *Config) Settings() Settings {
	c.mu.RLock()
	defer c.mu.RUnlock()
	s := c.settings
	s.Env = map[string]string{}
	for k, v := range c.settings.Env {
		s.Env[k] = v
	}
	s.Resident.Args = append([]string{}, c.settings.Resident.Args...)
	return s
}

func (c *Config) Save(s Settings) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(c.DataDir, "settings.json"), b, 0o600); err != nil {
		return err
	}
	c.settings = s
	return nil
}

// Getenv reads a variable as tela subprocesses will see it.
func (c *Config) Getenv(k string) string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if v := c.settings.Env[k]; v != "" {
		return v
	}
	return os.Getenv(k)
}

// Environ is the environment for tela subprocesses.
func (c *Config) Environ(extra ...string) []string {
	env := os.Environ()
	for k, v := range c.Settings().Env {
		if v != "" {
			env = append(env, k+"="+v)
		}
	}
	return append(env, extra...)
}

func (c *Config) ModelsDir() string {
	if v := c.Getenv("TELA_MODELS"); v != "" {
		return v
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".tela", "models")
}

// ModelRoots mirrors tela's search order: primary root, then ComfyUI.
func (c *Config) ModelRoots() []string {
	roots := []string{c.ModelsDir()}
	comfy := c.Getenv("COMFYUI_MODELS")
	switch strings.ToLower(comfy) {
	case "off", "none":
		return roots
	case "":
		home, _ := os.UserHomeDir()
		comfy = filepath.Join(home, "ComfyUI", "models")
	default:
		if st, err := os.Stat(filepath.Join(comfy, "models")); err == nil && st.IsDir() {
			comfy = filepath.Join(comfy, "models")
		}
	}
	if st, err := os.Stat(comfy); err == nil && st.IsDir() {
		roots = append(roots, comfy)
	}
	return roots
}

func (c *Config) OutputDir() string {
	if v := c.Getenv("TELA_OUTPUT_DIR"); v != "" {
		return v
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "tela-output")
}

// AllowedRoots lists every directory the HTTP API may touch.
func (c *Config) AllowedRoots() []string {
	roots := []string{c.Uploads(), c.Jobs(), c.OutputDir()}
	roots = append(roots, c.ModelRoots()...)
	return append(roots, c.Roots...)
}

// Token loads the access token, creating it on first run.
func (c *Config) Token() (string, error) {
	path := filepath.Join(c.DataDir, "token")
	if b, err := os.ReadFile(path); err == nil {
		if t := strings.TrimSpace(string(b)); t != "" {
			return t, nil
		}
	}
	t := RandomHex(24)
	return t, os.WriteFile(path, []byte(t+"\n"), 0o600)
}

func RandomHex(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}
