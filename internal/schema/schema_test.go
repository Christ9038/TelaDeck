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
