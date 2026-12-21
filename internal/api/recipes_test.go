package api

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// What tela 0.5.26 prints for `tela pull --list`.
const pullList = `ref2va
  MiniMax-H3 Ref2VA core stack: DiT, Qwen3-VL 32B text encoder, Video VAE, BigVGAN Audio VAE.
  license: MiniMax-H3 Community License (https://huggingface.co/sfumato-ai/MiniMax-H3-INT4/raw/main/licenses/MiniMax-H3-LICENSE.txt)
  dit        int8       20.97 GB  diffusion_models/minimax_h3_ref2va_pruned_int8_convrot.safetensors  (default)
  dit        w4a8       11.77 GB  diffusion_models/minimax-h3-ref2va-int4.safetensors
  dit        auto: ada=w4a8, ampere=w4a8
  vae-audio  fp32       605.3 MB  vae/minimax_h3_audio_vae_fp32.safetensors  (default)

fetch with: tela pull <recipe> [--quant <component>=<format> ...] [--gpu auto|off|sm_<n>]
`

func TestParseRecipes(t *testing.T) {
	got := parseRecipes(pullList)
	if len(got) != 1 {
		t.Fatalf("recipes %+v", got)
	}
	r := got[0]
	if r.Name != "ref2va" || r.Description[:15] != "MiniMax-H3 Ref2" || r.License != "MiniMax-H3 Community License" ||
		r.LicenseURL != "https://huggingface.co/sfumato-ai/MiniMax-H3-INT4/raw/main/licenses/MiniMax-H3-LICENSE.txt" {
		t.Errorf("header %+v", r)
	}
	if len(r.Components) != 2 || r.Components[0].Name != "dit" || r.Components[1].Name != "vae-audio" {
		t.Fatalf("components %+v", r.Components)
	}
	dit := r.Components[0]
	if len(dit.Variants) != 2 || !dit.Variants[0].Default || dit.Variants[1].Default || dit.Variants[1].Format != "w4a8" ||
		dit.Variants[0].Size != "20.97 GB" || dit.Variants[1].File != "diffusion_models/minimax-h3-ref2va-int4.safetensors" {
		t.Errorf("variants %+v", dit.Variants)
	}
	if !reflect.DeepEqual(dit.Auto, map[string]string{"ada": "w4a8", "ampere": "w4a8"}) {
		t.Errorf("auto %v", dit.Auto)
	}
	if v := r.Components[1].Variants[0]; v.Size != "605.3 MB" || !v.Default {
		t.Errorf("audio %+v", v)
	}
	if list := parseRecipes(""); list == nil || len(list) != 0 {
		t.Errorf("empty output must give an empty list, got %#v", list)
	}
}

func TestRecipesEndpoint(t *testing.T) {
	e := setup(t)
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		os.WriteFile(p, []byte(body), 0o755)
		return p
	}
	var out struct {
		Supported bool     `json:"supported"`
		Recipes   []recipe `json:"recipes"`
	}
	e.srv.Cfg.TelaBin = write("tela", "#!/bin/bash\n[ \"$1 $2\" = \"pull --list\" ] && cat <<'EOF'\n"+pullList+"EOF\n")
	if code := e.json("GET", "/api/models/recipes", "", &out); code != 200 || !out.Supported || len(out.Recipes) != 1 || out.Recipes[0].Name != "ref2va" {
		t.Errorf("recipes: %d %+v", code, out)
	}
	// A tela from before 0.5.25 has no pull: an empty list, not an error.
	e.srv.Cfg.TelaBin = write("tela-old", "#!/bin/bash\necho 'tela: unknown command pull' >&2\nexit 2\n")
	out.Recipes = nil
	if code := e.json("GET", "/api/models/recipes", "", &out); code != 200 || out.Supported || len(out.Recipes) != 0 {
		t.Errorf("old tela: %d %+v", code, out)
	}
}
