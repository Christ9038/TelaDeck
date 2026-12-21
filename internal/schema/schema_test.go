package schema

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"
)

// Every flag in tela's documented flag table must be reachable from the UI.
func TestCoversDocumentedFlags(t *testing.T) {
	raw, err := os.ReadFile("testdata/cli_flags.txt")
	if err != nil {
		t.Fatal(err)
	}
	have := map[string]bool{"-o": true, "preview": true} // set by TelaDeck itself
	for _, cmd := range []string{"render", "refmod", "quantize"} {
		for _, f := range Fields(cmd) {
			have[f.K] = true
		}
	}
	for _, flag := range strings.Fields(string(raw)) {
		if !have[flag] {
			t.Errorf("flag --%s is not in the schema", flag)
		}
	}
}

func TestEveryLabelIsBilingual(t *testing.T) {
	var doc map[string]any
	if err := json.Unmarshal(Raw, &doc); err != nil {
		t.Fatal(err)
	}
	var walk func(v any)
	walk = func(v any) {
		switch x := v.(type) {
		case map[string]any:
			for k, child := range x {
				if k == "l" || k == "h" {
					pair, ok := child.([]any)
					if !ok || len(pair) != 2 || pair[0] == "" || pair[1] == "" {
						t.Errorf("%v: %q is not an [en, zh] pair", x["k"], k)
					}
					continue
				}
				walk(child)
			}
		case []any:
			for _, child := range x {
				walk(child)
			}
		}
	}
	walk(doc)
}

func TestValidateAndArgs(t *testing.T) {
	var p Params
	if err := json.Unmarshal([]byte(`{"prompt":"a --b","seed":42,"spark":true,"lora":["none","x:1"],"preset":"default","format":"png"}`), &p); err != nil {
		t.Fatal(err)
	}
	if err := Validate("render", p); err != nil {
		t.Fatal(err)
	}
	got := Args("render", p)
	want := []string{"--prompt=a --b", "--preset=default", "--lora=none", "--lora=x:1", "--seed=42", "--spark=on"}
	if !slices.Equal(got, want) {
		t.Errorf("args = %q", got)
	}

	if err := Validate("render", Params{"prompt": {"x"}, "first-frame": {"/a.png"}, "ref": {"/b.png:1mp"}, "pins": {"12"}}); err != nil {
		t.Errorf("keyframes with references: %v", err)
	}

	bad := []Params{
		{},
		{"prompt": {"x"}, "width": {"64"}},
		{"prompt": {"x"}, "mask": {"/m.png"}},
		{"prompt": {"x"}, "canvas": {"/c.png"}, "mask": {"/m.png"}, "facefix": {"on"}, "pins": {"0"}},
		{"prompt": {"x"}, "dwd-adapter": {"d.safetensors"}, "cfg": {"4"}},
		{"prompt": {"x"}, "window-frames": {"90"}, "cfg": {"4"}},
		{"prompt": {"x"}, "window-frames": {"90"}, "sampler": {"er_sde"}, "window-blend": {"average"}},
		{"prompt": {"x"}, "crf": {"99"}},
		{"prompt": {"x"}, "sampler": {"nope"}},
		{"prompt": {"x"}, "bogus": {"1"}},
	}
	for _, p := range bad {
		if Validate("render", p) == nil {
			t.Errorf("accepted %v", p)
		}
	}
}

func TestValidateNewTelaFlags(t *testing.T) {
	ok := []Params{
		{"prompt": {"x"}, "extend": {"/a.mp4:39:at=-1:no-audio"}, "frames": {"124"}},
		{"prompt": {"x"}, "dub": {"/a.mp4"}, "format": {"wav"}},
		{"prompt": {"x"}, "dub": {"/a.mp4"}},
		{"prompt": {"x"}, "cfg": {"4"}, "guidance": {"zero-star,tcfg,norm=1.0"}, "slg": {"7,8,9:scale=2.5:range=0.1..0.5"}},
		{"prompt": {"x"}, "slg": {"7..9"}, "cfg": {"1"}, "guidance": {"linear"}},
		{"prompt": {"x"}, "controlnet": {"cn.safetensors:1.5:0:0.75"}, "control": {"/d.mp4"}},
		{"prompt": {"x"}, "audio": {"/v.wav:0.4s-2.8s"}},
		{"prompt": {"x"}, "audio": {"forced:400ms-2800ms"}},
		{"from": {"/a.png"}, "seed": {"7"}}, // the saved settings carry the prompt
		{"prompt": {"x"}, "metadata": {"sidecar"}, "offline": {"on"}, "swiglu-quant": {"off"}, "sampler": {"res_2s"}, "refiner-residency": {"host"}},
		{"prompt": {"x"}, "dial": {"none", "warm:0.8:hold"}},
		{"prompt": {"x"}, "checkpoint": {"ideogram_4.6_int8_convrot.safetensors"}, "ref": {"/a.png"}, "snapback": {"off"}, "vae": {"flux2-vae.safetensors"}},
	}
	for _, p := range ok {
		if err := Validate("render", p); err != nil {
			t.Errorf("rejected %v: %v", p, err)
		}
	}
	bad := map[string]Params{
		"controlnet without control": {"prompt": {"x"}, "controlnet": {"cn.safetensors"}},
		"guidance with cfg 1":        {"prompt": {"x"}, "cfg": {"1"}, "guidance": {"apg"}},
		"slg block past 49":          {"prompt": {"x"}, "slg": {"7,50"}},
		"slg reversed range":         {"prompt": {"x"}, "slg": {"9..7"}},
		"slg unknown modifier":       {"prompt": {"x"}, "slg": {"7:power=2"}},
		"audio window format":        {"prompt": {"x"}, "audio": {"/v.wav:1-2"}},
		"audio window with generate": {"prompt": {"x"}, "audio": {"generate:0.4s-2.8s"}},
		"audio file without dub":     {"prompt": {"x"}, "format": {"wav"}},
		"dub into an image":          {"prompt": {"x"}, "dub": {"/a.mp4"}, "format": {"png"}},
		"no prompt and no replay":    {"seed": {"7"}},
	}
	for name, p := range bad {
		if Validate("render", p) == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	got := Args("render", Params{"extend": {"/a.mp4:39", "/b.mp4"}, "dub": {"/c.mp4"}, "audio": {"/v.wav:0.4s-2.8s"}})
	want := []string{"--extend=/a.mp4:39", "--extend=/b.mp4", "--audio=/v.wav:0.4s-2.8s", "--dub=/c.mp4"}
	if !slices.Equal(got, want) {
		t.Errorf("args = %q", got)
	}
}

// tela 0.5.26 reads a schedule as on:<schedule>; saved templates and drafts still hold fixed:<schedule>.
func TestSpectralOldScheduleIsRewritten(t *testing.T) {
	for in, want := range map[string]string{
		"fixed:0.65@0,1.0@2": "--spectral=on:0.65@0,1.0@2", "fixed:30x52@0,46x80@2": "--spectral=on:30x52@0,46x80@2",
		"on": "--spectral=on", "speed:0.02": "--spectral=speed:0.02", "off": "--spectral=off",
	} {
		got := Args("render", Params{"prompt": {"x"}, "spectral": {in}})
		if !slices.Contains(got, want) {
			t.Errorf("%s: args %q lack %q", in, got, want)
		}
	}
}

func TestSpectralAndQuantizeOptions(t *testing.T) {
	for _, v := range []string{"on", "speed", "on:0.01", "on:0.02:0.5", "speed:0.02", "on:30x52@0,46x80@2", "speed:0.65@0,1.0@2", "fixed:30x52@0,46x80@2", "fixed:0.65@0,1.0@2"} {
		if err := Validate("render", Params{"prompt": {"x"}, "spectral": {v}, "sampler": {"euler"}}); err != nil {
			t.Errorf("spectral %s: %v", v, err)
		}
	}
	if err := Validate("render", Params{"prompt": {"x"}, "spectral": {"off"}, "window-frames": {"90"}}); err != nil {
		t.Errorf("spectral off with windows: %v", err)
	}
	bad := map[string]Params{
		"unknown form":       {"prompt": {"x"}, "spectral": {"maybe"}},
		"bad schedule":       {"prompt": {"x"}, "spectral": {"fixed:abc"}},
		"delta too large":    {"prompt": {"x"}, "spectral": {"on:0.5"}},
		"zero delta":         {"prompt": {"x"}, "spectral": {"speed:0"}},
		"with stop":          {"prompt": {"x"}, "spectral": {"on"}, "stop-after-step": {"4"}},
		"with resume":        {"prompt": {"x"}, "spectral": {"on"}, "resume-step": {"4"}},
		"other sampler":      {"prompt": {"x"}, "spectral": {"on"}, "sampler": {"er_sde"}},
		"with windows":       {"prompt": {"x"}, "spectral": {"on"}, "window-frames": {"90"}},
		"with extend":        {"prompt": {"x"}, "spectral": {"on"}, "extend": {"/a.mp4"}},
		"with slg":           {"prompt": {"x"}, "spectral": {"on"}, "slg": {"7"}},
		"with guidance":      {"prompt": {"x"}, "spectral": {"on"}, "guidance": {"apg"}},
		"with a low denoise": {"prompt": {"x"}, "spectral": {"on"}, "canvas": {"/a.png"}, "denoise": {"0.5"}},
	}
	for name, p := range bad {
		if Validate("render", p) == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	q := Params{"in": {"/m.safetensors"}, "output": {"out"}, "av-lambda": {"0.3"}, "keep-int8-blocks": {"0,1,48,49"}}
	if err := Validate("quantize", q); err != nil {
		t.Errorf("quantize: %v", err)
	}
	for _, p := range []Params{
		{"in": {"/m"}, "output": {"o"}, "keep-int8-blocks": {"1;2"}},
		{"in": {"/m"}, "output": {"o"}, "av-lambda": {"-1"}},
	} {
		if Validate("quantize", p) == nil {
			t.Errorf("accepted %v", p)
		}
	}
	for _, part := range [][2]string{{"vae-video-dec", "fp16"}, {"text", "w4a16"}, {"text", "bf16"}} {
		if err := Validate("render", Params{"prompt": {"x"}, "quant": {part[0] + "=" + part[1]}}); err != nil {
			t.Errorf("quant %v: %v", part, err)
		}
		found := false
		for _, o := range S.QuantParts[part[0]] {
			found = found || o == part[1]
		}
		if !found {
			t.Errorf("quantParts lacks %v", part)
		}
	}
}

func TestEncoderAndLiteca(t *testing.T) {
	ok := []Params{
		{"prompt": {"x"}, "video-codec": {"h264_nvenc"}, "video-preset": {"p4"}},
		{"prompt": {"x"}, "video-preset": {"slow"}},
		{"prompt": {"x"}, "video-codec": {"auto"}, "video-preset": {"p7"}},
		{"prompt": {"x"}, "step-cache": {"liteca"}, "sampler": {"euler"}, "steps": {"20"}},
		{"prompt": {"x"}, "step-cache": {"liteca"}},
		{"prompt": {"x"}, "step-cache": {"reuse+tea"}, "strict-fastpath": {"on"}},
	}
	for _, p := range ok {
		if err := Validate("render", p); err != nil {
			t.Errorf("%v: %v", p, err)
		}
	}
	bad := map[string]Params{
		"nvenc with a x264 preset": {"prompt": {"x"}, "video-codec": {"h264_nvenc"}, "video-preset": {"slow"}},
		"x264 with a p preset":     {"prompt": {"x"}, "video-preset": {"p4"}},
		"unknown codec":            {"prompt": {"x"}, "video-codec": {"av1"}},
		"liteca with few steps":    {"prompt": {"x"}, "step-cache": {"liteca"}, "steps": {"8"}},
		"liteca with lcm":          {"prompt": {"x"}, "step-cache": {"liteca"}, "sampler": {"lcm"}, "steps": {"12"}},
		"liteca with ancestral":    {"prompt": {"x"}, "step-cache": {"liteca"}, "sampler": {"euler_ancestral"}},
	}
	for name, p := range bad {
		if Validate("render", p) == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestStopAndResumeAtAStep(t *testing.T) {
	ok := []Params{
		{"prompt": {"x"}, "steps": {"20"}, "stop-after-step": {"8"}},
		{"prompt": {"x"}, "steps": {"20"}, "resume-step": {"8"}, "canvas": {"/j/out/latent.safetensors"}},
		{"prompt": {"x"}, "resume-step": {"0"}},
		{"prompt": {"x"}, "save-request": {"on"}},
		{"prompt": {"x"}, "save-request": {"off"}, "window-frames": {"90"}},
	}
	for _, p := range ok {
		if err := Validate("render", p); err != nil {
			t.Errorf("%v: %v", p, err)
		}
	}
	bad := map[string]Params{
		"stop at the last step":     {"prompt": {"x"}, "steps": {"8"}, "stop-after-step": {"8"}},
		"stop with windows":         {"prompt": {"x"}, "stop-after-step": {"4"}, "window-frames": {"90"}},
		"stop with an upscaler":     {"prompt": {"x"}, "stop-after-step": {"4"}, "latent-upscaler": {"up.safetensors:x2"}},
		"stop with storyboard":      {"prompt": {"x"}, "stop-after-step": {"4"}, "shots": {"[]"}},
		"resume without a latent":   {"prompt": {"x"}, "resume-step": {"4"}},
		"resume from a picture":     {"prompt": {"x"}, "resume-step": {"4"}, "canvas": {"/a.png"}},
		"resume past the end":       {"prompt": {"x"}, "steps": {"8"}, "resume-step": {"8"}, "canvas": {"/l.safetensors"}},
		"resume with low denoise":   {"prompt": {"x"}, "resume-step": {"4"}, "canvas": {"/l.safetensors"}, "denoise": {"0.5"}},
		"save request with windows": {"prompt": {"x"}, "save-request": {"on"}, "window-frames": {"90"}},
	}
	for name, p := range bad {
		if Validate("render", p) == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// save-request is only for Build; tela gets it with a path.
	if slices.Contains(Args("render", Params{"prompt": {"x"}, "save-request": {"on"}}), "--save-request=on") {
		t.Error("save-request leaked into the arguments")
	}
}

func TestPullRequest(t *testing.T) {
	if err := Validate("pull", Params{"recipe": {"ref2va"}, "gpu": {"auto"}, "quant": {"dit=w4a8", "text=int8"}}); err != nil {
		t.Error(err)
	}
	for name, p := range map[string]Params{
		"no recipe":        {},
		"option as recipe": {"recipe": {"--list"}},
		"path as recipe":   {"recipe": {"../x"}},
		"bad quant":        {"recipe": {"ref2va"}, "quant": {"dit"}},
		"option as quant":  {"recipe": {"ref2va"}, "quant": {"dit=a --models=/"}},
		"bad gpu":          {"recipe": {"ref2va"}, "gpu": {"sm_89"}},
		"unknown field":    {"recipe": {"ref2va"}, "yes": {"on"}},
	} {
		if Validate("pull", p) == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
