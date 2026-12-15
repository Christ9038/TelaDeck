package jobs

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"hash/crc32"
	"math/rand/v2"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// fixSeed replaces a random seed (-1) with a concrete one, so the job record
// and the result can name the seed that was actually used. A batch keeps -1,
// where every guide draws its own.
func fixSeed(r *Request) {
	if r.Type != "render" || len(r.Params["guides"]) > 0 {
		return
	}
	if v := r.Params["seed"]; len(v) == 1 && strings.TrimSpace(v[0]) == "-1" {
		r.Params["seed"] = []string{itoa(rand.Int64N(1 << 31))}
	}
}

func itoa(n int64) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// recipe is what travels inside a result: enough to make it again.
func recipe(j Job, version string) []byte {
	b, _ := json.MarshalIndent(map[string]any{
		"teladeck": version, "type": j.Request.Type, "params": j.Request.Params,
		"extra": j.Request.Extra, "created": time.Unix(j.Created, 0).UTC().Format(time.RFC3339),
	}, "", "  ")
	return b
}

// embedRecipe writes the generation parameters into each output: the comment
// tag of an MP4 (stream copy, so nothing is re-encoded) and a text chunk of a
// PNG. It is best effort; a result without the note is still a result.
func (m *Manager) embedRecipe(j Job, outputs []string) {
	text := recipe(j, m.Version)
	for _, p := range outputs {
		switch strings.ToLower(filepath.Ext(p)) {
		case ".mp4":
			m.embedMP4(p, text, telaEmbeds(j))
		case ".png":
			embedPNG(p, text)
		}
	}
}

// telaEmbeds reports whether tela itself writes its replayable RenderSpec into
// the MP4 comment tag (--metadata embed, the default), which must stay intact
// for --from to work.
func telaEmbeds(j Job) bool {
	mode := j.Request.Params.Get("metadata")
	return j.Request.Type == "render" && (mode == "" || mode == "embed")
}

// embedMP4 stores the recipe in a "teladeck" tag, and in the comment tag too
// unless tela has put its own there.
func (m *Manager) embedMP4(path string, text []byte, keepComment bool) {
	ffmpeg := m.cfg.FFmpeg()
	if ffmpeg == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	tmp := filepath.Join(filepath.Dir(path), ".recipe-"+filepath.Base(path))
	defer os.Remove(tmp)
	args := []string{"-v", "error", "-y", "-i", path, "-map", "0", "-map_metadata", "0", "-c", "copy", "-metadata", "teladeck=" + string(text)}
	if !keepComment {
		args = append(args, "-metadata", "comment="+string(text))
	}
	cmd := exec.CommandContext(ctx, ffmpeg, append(args, "-movflags", "+faststart+use_metadata_tags", tmp)...)
	if cmd.Run() != nil {
		return
	}
	if st, err := os.Stat(tmp); err == nil && st.Size() > 0 {
		os.Rename(tmp, path)
	}
}

// embedPNG inserts a tEXt chunk named "teladeck" right after the header.
func embedPNG(path string, text []byte) {
	data, err := os.ReadFile(path)
	if err != nil || len(data) < 33 || !bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")) {
		return
	}
	body := append([]byte("teladeck\x00"), bytes.ReplaceAll(text, []byte{0}, nil)...)
	chunk := make([]byte, 0, len(body)+12)
	chunk = binary.BigEndian.AppendUint32(chunk, uint32(len(body)))
	chunk = append(chunk, "tEXt"...)
	chunk = append(chunk, body...)
	chunk = binary.BigEndian.AppendUint32(chunk, crc32.ChecksumIEEE(chunk[4:]))
	out := append(append(append([]byte{}, data[:33]...), chunk...), data[33:]...)
	tmp := filepath.Join(filepath.Dir(path), ".recipe-"+filepath.Base(path))
	if os.WriteFile(tmp, out, 0o600) == nil {
		os.Rename(tmp, path)
	}
	os.Remove(tmp)
}
