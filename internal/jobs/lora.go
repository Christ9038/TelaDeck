package jobs

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"teladeck/internal/config"
	"teladeck/internal/schema"
)

// tela before its LoRA rewrite (sfumato-ai/tela#219, after 0.5.18) applies
// LoRAs only to the DiT's attention and MLP linears, and refuses a whole file
// when any layer has no such target. Community LoRAs trained with
// ComfyUI-style tools often also carry layers on H3's patch, output and AdaLN
// projections. Those are real weights of the model that tela cannot patch, so
// they are dropped from a cached copy. Anything else, such as distillation
// adapters, is left for tela to judge.
var unpatchable = regexp.MustCompile(`^(audio_patch_proj|video_patch_proj|final_layer_(audio_out|video_out|adaln_proj_linear)|(token_refiner_)?blocks_\d+_adaln_proj_linear)$`)

var loraSuffixes = []string{".lora_down.weight", ".lora_up.weight", ".lora_A.weight", ".lora_B.weight", ".alpha", ".lokr_w1", ".lokr_w2"}

// loraModule returns the layer a LoRA tensor patches, in Kohya's underscore
// spelling, or "" when the tensor is not a plain LoRA factor.
func loraModule(name string) string {
	stem := ""
	for _, s := range loraSuffixes {
		if strings.HasSuffix(name, s) {
			stem = strings.TrimSuffix(name, s)
			break
		}
	}
	if stem == "" {
		return ""
	}
	for _, p := range []string{"base_model.", "model.", "diffusion_model.", "transformer."} {
		stem = strings.TrimPrefix(stem, p)
	}
	stem = strings.TrimPrefix(stem, "lora_unet_")
	return strings.ReplaceAll(stem, ".", "_")
}

type tensorInfo struct {
	Dtype       string   `json:"dtype"`
	Shape       []int64  `json:"shape"`
	DataOffsets [2]int64 `json:"data_offsets"`
}

const maxHeader = 100 << 20

func readHeader(f *os.File) (map[string]json.RawMessage, int64, error) {
	var n uint64
	if err := binary.Read(f, binary.LittleEndian, &n); err != nil {
		return nil, 0, err
	}
	if n > maxHeader {
		return nil, 0, fmt.Errorf("safetensors header of %d bytes", n)
	}
	raw := make([]byte, n)
	if _, err := io.ReadFull(f, raw); err != nil {
		return nil, 0, err
	}
	var h map[string]json.RawMessage
	if err := json.Unmarshal(raw, &h); err != nil {
		return nil, 0, err
	}
	return h, 8 + int64(n), nil
}

// findLora mirrors tela's lookup of a bare LoRA name.
func findLora(c *config.Config, name string) string {
	if filepath.IsAbs(name) {
		return name
	}
	for _, root := range c.ModelRoots() {
		p := filepath.Join(root, "loras", name)
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

// unpatchableLayers lists the layers of a LoRA file that tela cannot apply.
func unpatchableLayers(h map[string]json.RawMessage) []string {
	seen := map[string]bool{}
	for name := range h {
		if m := loraModule(name); m != "" && unpatchable.MatchString(m) {
			seen[m] = true
		}
	}
	out := make([]string, 0, len(seen))
	for m := range seen {
		out = append(out, m)
	}
	sort.Strings(out)
	return out
}

// filterLora writes src without the given layers to dst.
func filterLora(src *os.File, h map[string]json.RawMessage, base int64, dst string) error {
	type kept struct {
		name string
		info tensorInfo
	}
	var keep []kept
	out := map[string]any{}
	for name, raw := range h {
		if name == "__metadata__" {
			out[name] = raw
			continue
		}
		if m := loraModule(name); m != "" && unpatchable.MatchString(m) {
			continue
		}
		var t tensorInfo
		if err := json.Unmarshal(raw, &t); err != nil {
			return fmt.Errorf("tensor %s: %w", name, err)
		}
		keep = append(keep, kept{name, t})
	}
	sort.Slice(keep, func(i, j int) bool { return keep[i].info.DataOffsets[0] < keep[j].info.DataOffsets[0] })
	var off int64
	for i := range keep {
		t := &keep[i].info
		size := t.DataOffsets[1] - t.DataOffsets[0]
		out[keep[i].name] = tensorInfo{t.Dtype, t.Shape, [2]int64{off, off + size}}
		off += size
	}
	header, err := json.Marshal(out)
	if err != nil {
		return err
	}
	header = append(header, bytes.Repeat([]byte(" "), (8-len(header)%8)%8)...)

	tmp, err := os.CreateTemp(filepath.Dir(dst), ".lora-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	if err := binary.Write(tmp, binary.LittleEndian, uint64(len(header))); err != nil {
		return err
	}
	if _, err := tmp.Write(header); err != nil {
		return err
	}
	for _, k := range keep {
		t := k.info
		if _, err := io.Copy(tmp, io.NewSectionReader(src, base+t.DataOffsets[0], t.DataOffsets[1]-t.DataOffsets[0])); err != nil {
			return err
		}
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), dst)
}

// usableLora returns a path tela accepts for the LoRA at path: path itself, or
// a cached copy without the layers tela cannot apply.
func usableLora(c *config.Config, path string) (string, []string, error) {
	f, err := os.Open(path)
	if err != nil {
		return path, nil, nil // tela reports it
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || st.IsDir() {
		return path, nil, nil
	}
	h, base, err := readHeader(f)
	if err != nil {
		return path, nil, nil
	}
	dropped := unpatchableLayers(h)
	if len(dropped) == 0 {
		return path, nil, nil
	}
	// One folder per source file and version, keeping the file name tela sees.
	sum := sha256.Sum256(fmt.Appendf(nil, "%s\x00%d\x00%d", path, st.Size(), st.ModTime().UnixNano()))
	dir := filepath.Join(c.DataDir, "cache", "loras", hex.EncodeToString(sum[:8]))
	dst := filepath.Join(dir, filepath.Base(path))
	if _, err := os.Stat(dst); err == nil {
		return dst, dropped, nil
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", nil, err
	}
	if err := filterLora(f, h, base, dst); err != nil {
		return "", nil, fmt.Errorf("cannot prepare %s: %w", filepath.Base(path), err)
	}
	return dst, dropped, nil
}

// fixLoras swaps every LoRA of a request that tela would refuse for a copy it
// accepts. It returns the new params and a note for the log per changed file.
func fixLoras(c *config.Config, p schema.Params) (schema.Params, []string, error) {
	values := p["lora"]
	if len(values) == 0 || appliesAnyLora(c.TelaBin) {
		return p, nil, nil
	}
	var notes []string
	fixed := make([]string, len(values))
	for i, v := range values {
		fixed[i] = v
		name, rest, hasRest := strings.Cut(v, ":")
		if name == "" || name == "none" || name == "off" {
			continue
		}
		path := findLora(c, name)
		if path == "" {
			continue
		}
		usable, dropped, err := usableLora(c, path)
		if err != nil {
			return nil, nil, err
		}
		if usable == path {
			continue
		}
		if hasRest {
			usable += ":" + rest
		}
		fixed[i] = usable
		notes = append(notes, fmt.Sprintf("TelaDeck: %s: skipped %d layers tela cannot apply (%s) / 已跳过 tela 无法应用的 %d 个层",
			filepath.Base(path), len(dropped), strings.Join(dropped, ", "), len(dropped)))
	}
	if notes == nil {
		return p, nil, nil
	}
	out := make(schema.Params, len(p))
	for k, v := range p {
		out[k] = v
	}
	out["lora"] = fixed
	return out, notes, nil
}

// loraMarker is logged only by tela's rewritten LoRA loader, which patches every
// H3 linear and skips with a warning what it cannot match instead of failing.
// Builds of main between 0.5.18 and the next release report 0.5.18, so the
// version alone cannot tell the two loaders apart.
var loraMarker = []byte("unmatched tensor(s)")

var loraProbe struct {
	sync.Mutex
	key  string
	full bool
}

// appliesAnyLora reports whether the tela binary at bin takes community LoRAs
// as they are. An unreadable binary counts as the older loader.
func appliesAnyLora(bin string) bool {
	if !filepath.IsAbs(bin) {
		var err error
		if bin, err = exec.LookPath(bin); err != nil {
			return false
		}
	}
	st, err := os.Stat(bin)
	if err != nil {
		return false
	}
	key := fmt.Sprintf("%s\x00%d\x00%d", bin, st.Size(), st.ModTime().UnixNano())
	loraProbe.Lock()
	defer loraProbe.Unlock()
	if loraProbe.key != key {
		loraProbe.key, loraProbe.full = key, fileContains(bin, loraMarker)
	}
	return loraProbe.full
}

// fileContains scans path for needle without reading it all at once.
func fileContains(path string, needle []byte) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, 1<<20+len(needle))
	keep := 0
	for {
		n, err := io.ReadFull(f, buf[keep:])
		if bytes.Contains(buf[:keep+n], needle) {
			return true
		}
		if err != nil {
			return false
		}
		keep = copy(buf, buf[keep+n-len(needle)+1:keep+n])
	}
}
