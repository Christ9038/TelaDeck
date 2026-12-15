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
