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

// Tools is where TelaDeck keeps the programs it downloads itself.
func (c *Config) Tools() string { return filepath.Join(c.DataDir, "tools") }

func isExec(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir() && st.Mode()&0o111 != 0
}

// program resolves a helper: the setting, then the tools folder, then PATH.
// It returns "" when none is usable.
func (c *Config) program(env string, local []string, name string) string {
	if v := c.Getenv(env); v != "" {
		if isExec(v) {
			return v
		}
		return ""
	}
	for _, rel := range local {
		if p := filepath.Join(c.Tools(), rel); isExec(p) {
			return p
		}
	}
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	return ""
}

// Rife is the rife-ncnn-vulkan program; its model folders sit beside it.
func (c *Config) Rife() string {
	return c.program("TELADECK_RIFE", []string{"rife/ubuntu/rife-ncnn-vulkan", "rife/rife-ncnn-vulkan"}, "rife-ncnn-vulkan")
}

// OnnxRuntimeDir is the release the catalog installs: the CUDA 13 build.
const OnnxRuntimeDir = "onnxruntime-linux-x64-gpu_cuda13-1.32.0"

// OnnxRuntime is the GPU build of ONNX Runtime that background removal loads:
// the setting, then the copy downloaded on the Models page. "" when neither exists.
func (c *Config) OnnxRuntime() string {
	p := c.Getenv("TELADECK_ORT")
	if p == "" {
		p = filepath.Join(c.Tools(), "onnxruntime", OnnxRuntimeDir, "lib", "libonnxruntime.so")
	}
	if st, err := os.Stat(p); err != nil || st.IsDir() {
		return ""
	}
	return p
}

// MatteWeights is the BiRefNet file, relative to a models root.
const MatteWeights = "matte/birefnet/model_fp16.onnx"

// MatteModel finds the background removal weights, or returns "".
func (c *Config) MatteModel() string {
	for _, root := range c.ModelRoots() {
		p := filepath.Join(root, filepath.FromSlash(MatteWeights))
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}

func (c *Config) FFmpeg() string  { return c.program("", nil, "ffmpeg") }
func (c *Config) FFprobe() string { return c.program("", nil, "ffprobe") }

// UpscalerDirs lists where upscaler weights may sit, most specific first. It
// accepts TelaDeck's own folders and a ComfyUI layout.
func (c *Config) UpscalerDirs(kind string) []string {
	var dirs []string
	if v := c.Getenv("TELADECK_UPSCALERS"); v != "" {
		dirs = append(dirs, v)
	}
	for _, root := range c.ModelRoots() {
		dirs = append(dirs, filepath.Join(root, "seedvr2"), filepath.Join(root, "relayvsr"), filepath.Join(root, kind))
	}
	return dirs
}

// UpscalerFile finds a weight file by name, or returns "".
func (c *Config) UpscalerFile(kind, name string) string {
	for _, d := range c.UpscalerDirs(kind) {
		if st, err := os.Stat(filepath.Join(d, name)); err == nil && !st.IsDir() {
			return filepath.Join(d, name)
		}
	}
	return ""
}
