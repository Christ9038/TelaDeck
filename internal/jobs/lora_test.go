package jobs

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"teladeck/internal/config"
	"teladeck/internal/schema"
)

// writeLora writes a safetensors file whose tensors each hold one distinct float32.
func writeLora(t *testing.T, path string, names []string) {
	t.Helper()
	h := map[string]any{"__metadata__": map[string]string{"ss_output_name": "x"}}
	var data bytes.Buffer
	for i, n := range names {
		h[n] = tensorInfo{"F32", []int64{1}, [2]int64{int64(i * 4), int64(i*4 + 4)}}
		binary.Write(&data, binary.LittleEndian, float32(i))
	}
	header, _ := json.Marshal(h)
	var f bytes.Buffer
	binary.Write(&f, binary.LittleEndian, uint64(len(header)))
	f.Write(header)
	f.Write(data.Bytes())
	if err := os.WriteFile(path, f.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readTensors(t *testing.T, path string) map[string]float32 {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	h, base, err := readHeader(f)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]float32{}
	for name, raw := range h {
		if name == "__metadata__" {
			continue
		}
		var ti tensorInfo
		json.Unmarshal(raw, &ti)
		var v float32
		f.Seek(base+ti.DataOffsets[0], 0)
		binary.Read(f, binary.LittleEndian, &v)
		out[name] = v
	}
	return out
}

func TestLoraModule(t *testing.T) {
	for name, want := range map[string]string{
		"lora_unet_blocks_0_attn_qkv_proj.lora_down.weight":   "blocks_0_attn_qkv_proj",
		"diffusion_model.final_layer.audio_out.lora_A.weight": "final_layer_audio_out",
		"transformer.blocks.3.adaln_proj.linear.alpha":        "blocks_3_adaln_proj_linear",
		"diffusion_model.proj_out.basis_proj.lora_B.weight":   "proj_out_basis_proj",
		"dwd_head.weight": "",
		"lora_unet_token_refiner_blocks_1_adaln_proj_linear.lora_up.weight": "token_refiner_blocks_1_adaln_proj_linear",
	} {
		if got := loraModule(name); got != want {
			t.Errorf("%s: got %q, want %q", name, got, want)
		}
		if want == "" {
			continue
		}
		bad := strings.Contains(want, "audio_out") || strings.Contains(want, "adaln")
		if unpatchable.MatchString(want) != bad {
			t.Errorf("%s: unpatchable = %v", want, !bad)
		}
	}
}

func TestFixLoras(t *testing.T) {
	models := t.TempDir()
	t.Setenv("TELA_MODELS", models)
	t.Setenv("COMFYUI_MODELS", "off")
	c, err := config.New(t.TempDir(), "tela", nil)
	if err != nil {
		t.Fatal(err)
	}
	loras := filepath.Join(models, "loras")
	os.MkdirAll(loras, 0o755)
	good := []string{"lora_unet_blocks_0_attn_qkv_proj.alpha", "lora_unet_blocks_0_attn_qkv_proj.lora_down.weight", "lora_unet_blocks_0_attn_qkv_proj.lora_up.weight"}
	bad := []string{"lora_unet_audio_patch_proj.alpha", "lora_unet_audio_patch_proj.lora_down.weight", "lora_unet_final_layer_audio_out.lora_up.weight"}
	writeLora(t, filepath.Join(loras, "clean.safetensors"), good)
	writeLora(t, filepath.Join(loras, "mixed.safetensors"), append(slices.Clone(bad[:2]), append(slices.Clone(good), bad[2])...))

	p := schema.Params{"lora": {"turbo.safetensors:1.0", "clean.safetensors:0.7", "mixed.safetensors:0.5:fold"}, "prompt": {"x"}}
	out, notes, err := fixLoras(c, p)
	if err != nil {
		t.Fatal(err)
	}
	if len(notes) != 1 || !strings.Contains(notes[0], "audio_patch_proj, final_layer_audio_out") {
		t.Fatalf("notes = %q", notes)
	}
	if out["lora"][0] != "turbo.safetensors:1.0" || out["lora"][1] != "clean.safetensors:0.7" {
		t.Fatalf("untouched LoRAs changed: %q", out["lora"])
	}
	if p["lora"][2] != "mixed.safetensors:0.5:fold" {
		t.Fatal("the request's own params were modified")
	}
	path, spec, _ := strings.Cut(out["lora"][2], ":")
	if spec != "0.5:fold" || filepath.Base(path) != "mixed.safetensors" || !strings.HasPrefix(path, c.DataDir) {
		t.Fatalf("copy = %q", out["lora"][2])
	}
	got := readTensors(t, path)
	// The kept tensors keep their own data: good[i] was written at index 2+i.
	want := map[string]float32{good[0]: 2, good[1]: 3, good[2]: 4}
	if len(got) != len(want) {
		t.Fatalf("tensors = %v", got)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %v, want %v", k, got[k], v)
		}
	}

	// A second job reuses the copy.
	again, _, _ := fixLoras(c, p)
	if again["lora"][2] != out["lora"][2] {
		t.Fatalf("copy not reused: %q", again["lora"][2])
	}

	// A tela with the rewritten loader gets every file as it is.
	c.TelaBin = fakeTela(t, 0)
	same, notes, err := fixLoras(c, p)
	if err != nil || notes != nil || !slices.Equal(same["lora"], p["lora"]) {
		t.Fatalf("new tela: lora = %q, notes = %q, err = %v", same["lora"], notes, err)
	}
}

// fakeTela writes a stand-in binary, holding the rewritten loader's log text at
// offset at when at >= 0.
func fakeTela(t *testing.T, at int) string {
	t.Helper()
	b := bytes.Repeat([]byte{0x7f}, 3<<20)
	if at >= 0 {
		copy(b[at:], loraMarker)
	}
	path := filepath.Join(t.TempDir(), "tela")
	if err := os.WriteFile(path, b, 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestAppliesAnyLora(t *testing.T) {
	// Across the first read's end, at the start, at the end, and nowhere.
	for _, at := range []int{1<<20 + len(loraMarker) - 5, 0, 3<<20 - len(loraMarker), -1} {
		if got := appliesAnyLora(fakeTela(t, at)); got != (at >= 0) {
			t.Errorf("marker at %d: got %v", at, got)
		}
	}
	if appliesAnyLora(filepath.Join(t.TempDir(), "missing")) {
		t.Error("a missing binary counts as the new loader")
	}
}
