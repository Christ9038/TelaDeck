package jobs

import (
	"cmp"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"teladeck/internal/config"
	"teladeck/internal/files"
	"teladeck/internal/schema"
)

// Request is what the UI and the compatibility API submit.
type Request struct {
	Type   string        `json:"type"` // render | refmod | quantize | enhance | pull
	Params schema.Params `json:"params"`
	Extra  []string      `json:"extra,omitempty"`
}

// checkPathValue validates the path part of a "path[:suffix...]" value.
// Bare names (and sub-folder names for model fields) are left for tela to resolve.
func checkPathValue(c *config.Config, v string, bareOK bool) error {
	path, _, _ := strings.Cut(v, ":")
	if path == "" || path == "none" || path == "off" {
		return nil
	}
	if bareOK && !filepath.IsAbs(path) {
		if !filepath.IsLocal(path) {
			return schema.Errf("invalid model name: %s", "模型名称无效：%s", path)
		}
		return nil
	}
	_, err := files.Check(c, path)
	return err
}

func checkPaths(c *config.Config, cmd string, p schema.Params) error {
	for _, f := range schema.Fields(cmd) {
		for _, v := range p[f.K] {
			var err error
			switch f.T {
			case "file", "ref", "mask", "path", "guides", "extend":
				err = checkPathValue(c, v, false)
			case "model", "lora", "refmod", "dial":
				err = checkPathValue(c, v, true)
			case "audio":
				if base, _ := schema.AudioBase(v); base != "forced" && base != "generate" && base != "none" {
					err = checkPathValue(c, base, false)
				}
			case "combo":
				// preset and image-vae accept either a keyword or a file path.
				if (f.K == "preset" || f.K == "image-vae") && strings.ContainsRune(v, '/') {
					err = checkPathValue(c, v, false)
				}
			}
			if err != nil {
				return err
			}
		}
	}
	return nil
}

func checkShots(c *config.Config, raw string) error {
	var shots []map[string]any
	if err := json.Unmarshal([]byte(raw), &shots); err != nil || len(shots) == 0 {
		return schema.Errf("storyboard must be a non-empty JSON array", "分镜必须是非空 JSON 数组")
	}
	for i, shot := range shots {
		if s, ok := shot["prompt"].(string); !ok || s == "" {
			return schema.Errf("shot %d needs a prompt", "第 %d 个镜头缺少提示词", i+1)
		}
		for _, key := range []string{"ref", "refmod", "first_frame", "last_frame"} {
			list, ok := shot[key].([]any)
			if !ok {
				list = []any{shot[key]}
			}
			for _, item := range list {
				v, _ := item.(string)
				if v == "" || v == "prev" || v == "chain" {
					continue
				}
				if err := checkPathValue(c, v, key == "refmod"); err != nil {
					return err
				}
			}
		}
	}
	return nil
}

// Validate rejects a request before it enters the queue.
func Validate(c *config.Config, r Request) error {
	if err := schema.Validate(r.Type, r.Params); err != nil {
		return err
	}
	if err := checkPaths(c, r.Type, r.Params); err != nil {
		return err
	}
	if s := r.Params.Get("shots"); s != "" {
		if err := checkShots(c, s); err != nil {
			return err
		}
	}
	if o := r.Params.Get("output"); o != "" && o != files.SafeName(o) {
		return schema.Errf("output name may only use letters, digits, . _ -", "输出名称只能包含文字、数字和 . _ -")
	}
	for _, e := range r.Extra {
		if !strings.HasPrefix(e, "--") || len(e) < 3 {
			return schema.Errf("extra arguments must look like --key=value", "额外参数需写成 --key=value")
		}
	}
	return nil
}

// Build produces the tela argv for a request, writing side files into dir.
func Build(c *config.Config, r Request, dir string) ([]string, error) {
	p := r.Params
	if r.Type == "pull" {
		// tela pull takes the recipe as a word, and asks nothing: there is no terminal to answer.
		argv := []string{"pull", p.Get("recipe"), "--yes", "--gpu=" + cmp.Or(p.Get("gpu"), "auto")}
		for _, q := range p["quant"] {
			argv = append(argv, "--quant="+q)
		}
		if m := p.Get("models"); m != "" {
			argv = append(argv, "--models="+m)
		}
		return append(argv, r.Extra...), nil
	}
	argv := []string{r.Type}
	argv = append(argv, schema.Args(r.Type, p)...)
	argv = append(argv, r.Extra...)
	out := filepath.Join(dir, "out")
	if err := os.MkdirAll(out, 0o700); err != nil {
		return nil, err
	}
	switch r.Type {
	case "refmod":
		name := strings.TrimSuffix(p.Get("output"), ".safetensors")
		return append(argv, "-o", name), nil
	case "quantize":
		target := filepath.Join(c.ModelsDir(), "diffusion_models")
		if m := p.Get("models"); m != "" {
			target = filepath.Join(m, "diffusion_models")
		}
		if err := os.MkdirAll(target, 0o755); err != nil {
			return nil, err
		}
		dst := filepath.Join(target, strings.TrimSuffix(p.Get("output"), ".safetensors")+".safetensors")
		if _, err := os.Stat(dst); err == nil {
			return nil, schema.Errf("%s already exists", "%s 已存在", dst)
		}
		return append(argv, "-o", dst, "--preview=on"), nil
	}
	if s := p.Get("shots"); s != "" {
		path := filepath.Join(dir, "shots.json")
		if err := os.WriteFile(path, []byte(s), 0o600); err != nil {
			return nil, err
		}
		argv = append(argv, "--shots=@"+path)
	}
	if g := p["guides"]; len(g) > 0 {
		path := filepath.Join(dir, "guides.txt")
		if err := os.WriteFile(path, []byte(strings.Join(g, "\n")+"\n"), 0o600); err != nil {
			return nil, err
		}
		argv = append(argv, "--guides="+path)
	}
	format := p.Get("format")
	if format == "" {
		format = "mp4"
	}
	still := format == "png" || format == "jpg" || format == "webp"
	audioOnly := format == "wav" || format == "flac" || format == "mp3"
	switch {
	case p.Get("stop-after-step") != "":
		// The half-finished latent, and for video a short preview of it to judge by.
		argv = append(argv, "-o", filepath.Join(out, "latent.safetensors"))
		if !still && !audioOnly {
			argv = append(argv, "--stop-preview="+filepath.Join(out, "preview.mp4"))
		}
	case p.Get("request") != "":
		argv = append(argv, "-o", filepath.Join(out, "latent.safetensors"))
	case (p.Get("name") != "" || len(p["guides"]) > 0) && !audioOnly:
		// A directory target lets tela name each file from the template.
		if still && p.Get("frames") == "" {
			argv = append(argv, "--frames=1")
		}
		argv = append(argv, "-o", out+string(filepath.Separator))
	default:
		argv = append(argv, "-o", filepath.Join(out, "result."+format))
	}
	if p.Get("save-request") == "on" {
		argv = append(argv, "--save-request="+filepath.Join(out, "request.safetensors"))
	}
	return append(argv, "--preview=on"), nil
}
