package api

import (
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"teladeck/internal/files"
	"teladeck/internal/jobs"
	"teladeck/internal/schema"
)

// enhanceStatus tells the UI what upscaling and interpolation still need.
func (s *Server) enhanceStatus(w http.ResponseWriter, _ *http.Request) {
	c := s.Cfg
	weights := map[string]bool{"vae": c.SeedVR2File("vae", "seedvr2_ema_vae_fp16.safetensors") != ""}
	for key, name := range map[string]string{"7b": "seedvr2_7b_int8_convrot.safetensors",
		"7b-sharp": "seedvr2_7b_sharp_int8_convrot.safetensors", "3b": "seedvr2_3b_int8_convrot.safetensors"} {
		weights[key] = c.SeedVR2File("diffusion_models", name) != ""
	}
	rife := c.Rife()
	var rifeModels []string
	if rife != "" {
		list, _ := os.ReadDir(filepath.Dir(rife))
		for _, e := range list {
			if e.IsDir() && strings.HasPrefix(e.Name(), "rife") {
				if _, err := os.Stat(filepath.Join(filepath.Dir(rife), e.Name(), "flownet.param")); err == nil {
					rifeModels = append(rifeModels, e.Name())
				}
			}
		}
		sort.Strings(rifeModels)
	}
	writeJSON(w, 200, map[string]any{
		"ffmpeg": c.FFmpeg() != "" && c.FFprobe() != "", "sdcli": c.SDCli(), "rife": rife, "rifeModels": rifeModels,
		"weights": weights, "toolsDir": c.Tools(),
	})
}

// enhanceProbe describes a source file so the UI can size its estimates.
func (s *Server) enhanceProbe(w http.ResponseWriter, r *http.Request) {
	path, err := files.Check(s.Cfg, r.URL.Query().Get("path"))
	if err != nil {
		fail(w, 400, err)
		return
	}
	probe := s.Cfg.FFprobe()
	if probe == "" {
		fail(w, 502, schema.Errf("ffprobe is not installed", "未找到 ffprobe"))
		return
	}
	m, err := jobs.Probe(r.Context(), probe, path)
	if err != nil {
		fail(w, 422, err)
		return
	}
	writeJSON(w, 200, m)
}
