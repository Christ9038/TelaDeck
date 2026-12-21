package api

import (
	"context"
	"net/http"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

// A recipe is what `tela pull --list` offers: a named set of weight files.
type recipe struct {
	Name        string      `json:"name"`
	Description string      `json:"description"`
	License     string      `json:"license,omitempty"`
	LicenseURL  string      `json:"licenseUrl,omitempty"`
	Components  []component `json:"components"`
}

type component struct {
	Name     string            `json:"name"`
	Variants []variant         `json:"variants"`
	Auto     map[string]string `json:"auto,omitempty"` // GPU class -> format, for --gpu auto
}

type variant struct {
	Format  string `json:"format"`
	Size    string `json:"size"`
	File    string `json:"file"`
	Default bool   `json:"default,omitempty"`
}

var (
	recipeRow     = regexp.MustCompile(`^\s+(\S+)\s+(\S+)\s+(\d[\d.]*\s*[KMGT]?B)\s+(\S+?)(\s+\(default\))?\s*$`)
	recipeAuto    = regexp.MustCompile(`^\s+(\S+)\s+auto:\s*(.+?)\s*$`)
	recipeLicense = regexp.MustCompile(`^\s+license:\s*(.*?)(?:\s*\((https?://[^)\s]+)\))?\s*$`)
)

// parseRecipes reads the text of `tela pull --list`:
//
//	ref2va
//	  description
//	  license: Name (https://...)
//	  dit   int8   20.97 GB  diffusion_models/x.safetensors  (default)
//	  dit   auto: ada=w4a8, ampere=w4a8
func parseRecipes(out string) []recipe {
	list := []recipe{}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, " \t\r")
		if line == "" || strings.HasPrefix(line, "fetch with:") {
			continue
		}
		if line[0] != ' ' && line[0] != '\t' {
			list = append(list, recipe{Name: line, Components: []component{}})
			continue
		}
		if len(list) == 0 {
			continue
		}
		r := &list[len(list)-1]
		if m := recipeLicense.FindStringSubmatch(line); m != nil {
			r.License, r.LicenseURL = m[1], m[2]
			continue
		}
		if m := recipeAuto.FindStringSubmatch(line); m != nil {
			c := r.component(m[1])
			c.Auto = map[string]string{}
			for _, pair := range strings.Split(m[2], ",") {
				if k, v, ok := strings.Cut(strings.TrimSpace(pair), "="); ok {
					c.Auto[k] = v
				}
			}
			continue
		}
		if m := recipeRow.FindStringSubmatch(line); m != nil {
			c := r.component(m[1])
			c.Variants = append(c.Variants, variant{Format: m[2], Size: m[3], File: m[4], Default: m[5] != ""})
			continue
		}
		if r.Description == "" {
			r.Description = strings.TrimSpace(line)
		}
	}
	return list
}

// component finds or adds a component by name.
func (r *recipe) component(name string) *component {
	for i := range r.Components {
		if r.Components[i].Name == name {
			return &r.Components[i]
		}
	}
	r.Components = append(r.Components, component{Name: name, Variants: []variant{}})
	return &r.Components[len(r.Components)-1]
}

// recipes lists what this tela can fetch with `tela pull`; a tela from before it has none.
func (s *Server) recipes(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, s.Cfg.TelaBin, "pull", "--list")
	cmd.Env = s.Cfg.Environ()
	out, err := cmd.Output()
	list := []recipe{}
	if err == nil {
		list = parseRecipes(string(out))
	}
	writeJSON(w, 200, map[string]any{"supported": err == nil, "recipes": list})
}
