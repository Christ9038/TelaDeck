package prompt

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"teladeck/internal/config"
	"teladeck/internal/files"
	"teladeck/internal/schema"
)

const (
	T2VA   = "t2va"
	I2VA   = "i2va"
	L2VA   = "l2va"
	FL2VA  = "fl2va"
	Ref2VA = "ref2va"

	fps       = 24
	maxImages = 12
)

// Request is a short idea plus what the render form already contains.
type Request struct {
	Profile    string   `json:"profile"`
	Mode       string   `json:"mode"` // "" detects it
	Idea       string   `json:"idea"`
	Seconds    float64  `json:"seconds"`
	Refs       []string `json:"refs"`     // "path[:suffix...]" in tela's order
	RefNotes   []string `json:"refNotes"` // what the user says each of Refs is, same order
	RefMods    []string `json:"refmods"`
	FirstFrame string   `json:"firstFrame"`
	LastFrame  string   `json:"lastFrame"`
	Previous   string   `json:"previous"` // draft to revise
	Feedback   string   `json:"feedback"`
}

func isSet(v string) bool { return v != "" && v != "none" && v != "off" && v != "prev" && v != "chain" }

// DetectMode picks the skill's mode from the inputs.
func DetectMode(r Request) string {
	switch {
	case len(r.Refs) > 0 || len(r.RefMods) > 0:
		return Ref2VA
	case r.FirstFrame != "" && r.LastFrame != "":
		return FL2VA
	case r.FirstFrame != "":
		return I2VA
	case r.LastFrame != "":
		return L2VA
	}
	return T2VA
}

type asset struct {
	label, path, kind, note string
}

// Plan is everything derived from a request before calling the model.
type Plan struct {
	Mode    string
	Seconds float64
	assets  []asset
	counts  map[string]int // labels that may appear, per kind
	refmods []string
}

func newPlan(c *config.Config, r Request) (Plan, error) {
	p := Plan{Mode: r.Mode, Seconds: r.Seconds, counts: map[string]int{}}
	if p.Mode == "" {
		p.Mode = DetectMode(r)
	}
	switch p.Mode {
	case T2VA, I2VA, L2VA, FL2VA, Ref2VA:
	default:
		return p, schema.Errf("unknown mode %q", "未知模式 %q", p.Mode)
	}
	if strings.TrimSpace(r.Idea) == "" {
		return p, schema.Errf("describe what you want first", "请先描述你想要的内容")
	}
	if p.Seconds <= 0 || p.Seconds > 600 {
		return p, schema.Errf("duration must be between 0 and 600 seconds", "时长需在 0 到 600 秒之间")
	}
	add := func(label, value string) error {
		path, _, _ := strings.Cut(value, ":")
		if !isSet(path) {
			return nil
		}
		clean, err := files.Check(c, path)
		if err != nil {
			return err
		}
		p.assets = append(p.assets, asset{label: label, path: clean, kind: schema.MediaKind(clean)})
		return nil
	}
	if p.Mode == Ref2VA {
		names := map[string]string{"image": "Picture", "video": "Video", "audio": "Audio"}
		for i, ref := range r.Refs {
			path, _, _ := strings.Cut(ref, ":")
			name := names[schema.MediaKind(path)]
			if name == "" {
				continue
			}
			before := len(p.assets)
			if err := add(fmt.Sprintf("<%s %d>", name, p.counts[name]+1), path); err != nil {
				return p, err
			}
			if len(p.assets) > before {
				p.counts[name]++ // an unset value takes no number
			}
			// add skips unset values, so the note goes only to an asset this ref made.
			if i < len(r.RefNotes) && len(p.assets) > before {
				note := []rune(strings.Join(strings.Fields(r.RefNotes[i]), " "))
				if len(note) > 300 {
					note = note[:300]
				}
				p.assets[len(p.assets)-1].note = string(note)
			}
		}
		// A reference video's soundtrack may be given its own audio label.
		p.counts["Audio"] += p.counts["Video"]
		p.refmods = r.RefMods
		if err := add("First frame", r.FirstFrame); err != nil {
			return p, err
		}
		return p, add("Last frame", r.LastFrame)
	}
	var frames []string
	switch p.Mode {
	case I2VA:
		frames = []string{r.FirstFrame}
	case L2VA:
		frames = []string{r.LastFrame}
	case FL2VA:
		frames = []string{r.FirstFrame, r.LastFrame}
	}
	p.counts["Picture"] = len(frames)
	for i, f := range frames {
		if err := add(fmt.Sprintf("<Picture %d>", i+1), f); err != nil {
			return p, err
		}
	}
	return p, nil
}

var modeNames = map[string]string{
	T2VA: "T2VA (text only)", I2VA: "I2VA (<Picture 1> is the first frame)",
	L2VA: "L2VA (<Picture 1> is the last frame)", FL2VA: "FL2VA (<Picture 1> first frame, <Picture 2> last frame)",
	Ref2VA: "full-reference Ref2VA",
}

func (p Plan) user(r Request, attached map[string]bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Mode: %s\nTarget video duration: %.2f seconds\n", modeNames[p.Mode], p.Seconds)
	if len(p.assets) > 0 || len(p.refmods) > 0 {
		b.WriteString("\nReference assets, in the order the generator numbers them. Where the user says what an asset is or who it belongs to, follow that in subject_definitions, and never attach a reference to a different subject:\n")
		for _, a := range p.assets {
			note := "not shown to you; rely on the request"
			if attached[a.label] {
				note = "attached"
			}
			fmt.Fprintf(&b, "- %s: %s (%s)\n", a.label, a.kind, note)
			if a.note != "" {
				// The user's own word on who or what this is; the model cannot tell a close-up's owner, or hear a voice.
				fmt.Fprintf(&b, "  The user says: %s\n", a.note)
			}
		}
		for _, m := range p.refmods {
			name, _, _ := strings.Cut(m, ":")
			fmt.Fprintf(&b, "- pre-encoded reference module %q (not shown to you)\n", filepath.Base(name))
		}
	}
	fmt.Fprintf(&b, "\nRequest:\n%s\n", strings.TrimSpace(r.Idea))
	if r.Previous != "" && r.Feedback != "" {
		fmt.Fprintf(&b, "\nRevise this earlier draft:\n<draft>\n%s\n</draft>\nChanges wanted: %s\n", r.Previous, r.Feedback)
	}
	return b.String()
}

func ffmpeg(ctx context.Context, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ffmpeg", append([]string{"-nostdin", "-loglevel", "error", "-protocol_whitelist", "file,pipe"}, args...)...)
	return cmd.Output()
}

func still(ctx context.Context, path string, at float64) ([]byte, error) {
	var out bytes.Buffer
	b, err := ffmpeg(ctx, "-ss", strconv.FormatFloat(at, 'f', 2, 64), "-i", path, "-frames:v", "1",
		"-vf", "scale=w='min(1024,iw)':h='min(1024,ih)':force_original_aspect_ratio=decrease",
		"-f", "image2pipe", "-c:v", "mjpeg", "pipe:1")
	out.Write(b)
	if err == nil && out.Len() == 0 {
		err = fmt.Errorf("no frame at %.2fs", at)
	}
	return out.Bytes(), err
}

func videoLength(ctx context.Context, path string) float64 {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, _ := exec.CommandContext(ctx, "ffprobe", "-v", "error", "-protocol_whitelist", "file,pipe",
		"-show_entries", "format=duration", "-of", "csv=p=0", path).Output()
	n, _ := strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
	return n
}

// images renders what a vision model should see: pictures, and four frames of
// each video. Audio is never sent.
func (p Plan) images(ctx context.Context) ([]Image, map[string]bool, []string) {
	var out []Image
	var warnings []string
	attached := map[string]bool{}
	for _, a := range p.assets {
		var times []float64
		switch a.kind {
		case "image":
			times = []float64{0}
		case "video":
			length := videoLength(ctx, a.path)
			for i := range 4 {
				times = append(times, length*(float64(i)+0.5)/4)
			}
		}
		for i, at := range times {
			if len(out) == maxImages {
				return out, attached, append(warnings, "some references were not sent: too many images")
			}
			jpg, err := still(ctx, a.path, at)
			if err != nil {
				warnings = append(warnings, fmt.Sprintf("could not read %s (%s)", a.label, filepath.Base(a.path)))
				break
			}
			label := a.label
			if a.kind == "video" {
				label = fmt.Sprintf("%s, frame %d of 4", a.label, i+1)
			}
			out = append(out, Image{label, jpg})
			attached[a.label] = true
		}
	}
	return out, attached, warnings
}
