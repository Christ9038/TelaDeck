package jobs

import (
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"teladeck/internal/schema"
)

// Enhance jobs upscale (tela's native RelayVSR and SeedVR2) and interpolate
// (RIFE) a finished video or image.

// Upscaler is one native model: the checkpoint and the VAE it needs, which tela
// finds by the file names below.
type Upscaler struct{ Family, File, VAE string }

const seedvr2VAE = "seedvr2_ema_vae_fp16.safetensors"

// Upscalers is keyed by the up-model value.
var Upscalers = map[string]Upscaler{
	"relayvsr": {"relayvsr", "relayvsr_x2_lightx2v_int8_convrot.safetensors", "relayvsr_flash_vae_x2_fp32.safetensors"},
	"7b":       {"seedvr2", "seedvr2_7b_int8_convrot.safetensors", seedvr2VAE},
	"7b-sharp": {"seedvr2", "seedvr2_7b_sharp_int8_convrot.safetensors", seedvr2VAE},
	"3b":       {"seedvr2", "seedvr2_3b_int8_convrot.safetensors", seedvr2VAE},
}

// Options is an enhance request with defaults applied.
type Options struct {
	Input     string
	UpHeight  int // 0 = no upscaling
	UpModel   string
	Detail    string // RelayVSR residual sharpness, 0..1
	ColorFix  string // SeedVR2
	Batch     int    // SeedVR2 temporal chunk, 0 = automatic
	Overlap   int    // SeedVR2 chunk overlap, 0 = tela's own
	Tile      string
	Seed      string
	VRAM      string
	FPS       float64 // 0 = no interpolation
	RifeModel string
	UHD, TTA  bool
	CRF       string
	Preset    string
	KeepAudio bool
	GPU       string
	Matte     bool     // cut out the subject after everything else
	MatteBG   string   // #RRGGBB of the green-screen output
	MatteOut  []string // green, webm, prores
}

func parseOptions(p schema.Params) Options {
	num := func(k string, def int) int {
		if n, err := strconv.Atoi(p.Get(k)); err == nil {
			return n
		}
		return def
	}
	str := func(k, def string) string {
		if v := p.Get(k); v != "" {
			return v
		}
		return def
	}
	fps, _ := strconv.ParseFloat(p.Get("fps"), 64)
	return Options{
		Input: p.Get("input"), UpHeight: num("up-height", 0), UpModel: str("up-model", "relayvsr"),
		Detail: str("up-detail", "1"), ColorFix: str("up-color-fix", "lab"), Batch: num("up-batch", 0), Overlap: num("up-overlap", 0),
		Tile: str("up-tile", "auto"), Seed: str("up-seed", "42"), VRAM: str("up-vram", "auto"),
		FPS: fps, RifeModel: str("rife-model", "rife-v4.26"), UHD: p.Get("rife-uhd") == "on", TTA: p.Get("rife-tta") == "on",
		CRF: str("crf", "16"), Preset: str("preset", "medium"), KeepAudio: p.Get("keep-audio") != "off", GPU: str("gpu", "0"),
		Matte: p.Get("matte") == "on", MatteBG: str("matte-bg", "#00FF00"), MatteOut: strings.Split(str("matte-out", "green,webm"), ","),
	}
}

// Media is what ffprobe reports about the source.
type Media struct {
	W          int     `json:"width"`
	H          int     `json:"height"`
	Rate       string  `json:"rate"` // frame rate as a fraction, e.g. 24/1
	FPS        float64 `json:"fps"`
	Frames     int     `json:"frames"`
	Image      bool    `json:"image"`
	AudioCodec string  `json:"audio,omitempty"` // "" when there is no audio
	Matrix     string  `json:"-"`               // the source's color_space, when tagged
}

type probeJSON struct {
	Streams []struct {
		Type      string `json:"codec_type"`
		Codec     string `json:"codec_name"`
		W         int    `json:"width"`
		H         int    `json:"height"`
		Rate      string `json:"r_frame_rate"`
		Avg       string `json:"avg_frame_rate"`
		NbFrames  string `json:"nb_frames"`
		NbRead    string `json:"nb_read_frames"`
		Duration  string `json:"duration"`
		ColorSpac string `json:"color_space"`
	} `json:"streams"`
}

func fraction(s string) (float64, bool) {
	a, b, ok := strings.Cut(s, "/")
	if !ok {
		f, err := strconv.ParseFloat(s, 64)
		return f, err == nil && f > 0
	}
	n, e1 := strconv.ParseFloat(a, 64)
	d, e2 := strconv.ParseFloat(b, 64)
	if e1 != nil || e2 != nil || d == 0 || n <= 0 {
		return 0, false
	}
	return n / d, true
}

// parseProbe reads ffprobe -of json output.
func parseProbe(raw []byte, image bool) (Media, error) {
	var pr probeJSON
	if err := json.Unmarshal(raw, &pr); err != nil {
		return Media{}, err
	}
	var m Media
	m.Image = image
	for _, s := range pr.Streams {
		switch {
		case s.Type == "video" && m.W == 0:
			m.W, m.H, m.Matrix = s.W, s.H, s.ColorSpac
			if f, ok := fraction(s.Avg); ok {
				m.Rate, m.FPS = s.Avg, f
			} else if f, ok := fraction(s.Rate); ok {
				m.Rate, m.FPS = s.Rate, f
			}
			for _, c := range []string{s.NbRead, s.NbFrames} {
				if n, err := strconv.Atoi(c); err == nil && n > 0 && m.Frames == 0 {
					m.Frames = n
				}
			}
			if d, err := strconv.ParseFloat(s.Duration, 64); err == nil && m.Frames == 0 && m.FPS > 0 {
				m.Frames = int(math.Round(d * m.FPS))
			}
		case s.Type == "audio" && m.AudioCodec == "":
			m.AudioCodec = s.Codec
		}
	}
	if m.W == 0 || m.H == 0 {
		return m, fmt.Errorf("no video stream found")
	}
	if image {
		m.Frames, m.Rate, m.FPS = 1, "1/1", 1
	}
	return m, nil
}

func even(n float64) int { return max(int(math.Round(n/2))*2, 2) }

// Pass is one upscaling run's output size.
type Pass struct{ W, H int }

// Plan is the work an enhance job will do.
type Plan struct {
	Passes     []Pass
	OutW, OutH int
	Fit        bool // the passes do not land on the target size, so it is scaled after
	FramesIn   int
	FramesOut  int
	FPSOut     float64
	RateOut    string
}

// maxScale is what two native 2x passes give.
const maxScale = 4

func makePlan(m Media, o Options) (Plan, error) {
	pl := Plan{FramesIn: m.Frames, FramesOut: m.Frames, OutW: m.W, OutH: m.H, FPSOut: m.FPS, RateOut: m.Rate}
	if o.UpHeight > 0 {
		if o.UpHeight <= m.H {
			return pl, fmt.Errorf("the target height %d must exceed the source height %d / 目标高度 %d 必须大于原视频高度 %d", o.UpHeight, m.H, o.UpHeight, m.H)
		}
		ratio := float64(o.UpHeight) / float64(m.H)
		if ratio > maxScale {
			return pl, fmt.Errorf("the target is more than %dx the source height / 目标高度超过原视频的 %d 倍", maxScale, maxScale)
		}
		w := even(float64(m.W) * ratio)
		if w > 4096 || o.UpHeight > 4096 {
			return pl, fmt.Errorf("the target %dx%d has a side above the 4096 limit / 目标 %dx%d 有一边超过 4096 上限", w, o.UpHeight, w, o.UpHeight)
		}
		// The native models scale by 2; a target further away takes a second run.
		passes := 1
		if ratio > 2 {
			passes = 2
		}
		for k, f := 1, 2; k <= passes; k, f = k+1, f*2 {
			pl.Passes = append(pl.Passes, Pass{m.W * f, m.H * f})
		}
		pl.OutW, pl.OutH = w, even(float64(o.UpHeight))
		last := pl.Passes[len(pl.Passes)-1]
		pl.Fit = last.W != pl.OutW || last.H != pl.OutH
	}
	if o.FPS > 0 {
		if m.Image {
			return pl, fmt.Errorf("an image cannot be interpolated / 图片无法补帧")
		}
		if o.FPS <= m.FPS*1.05 {
			return pl, fmt.Errorf("the target %.2f fps must exceed the source %.2f fps / 目标帧率 %.2f 必须高于原视频 %.2f fps", o.FPS, m.FPS, o.FPS, m.FPS)
		}
		pl.FPSOut = o.FPS
		pl.RateOut = strconv.FormatFloat(o.FPS, 'f', -1, 64)
		pl.FramesOut = int(math.Round(float64(m.Frames) * o.FPS / m.FPS))
	}
	return pl, nil
}

// pngBytes is a rough size of one PNG frame, for the disk check.
func pngBytes(w, h int) int64 { return int64(float64(w*h*3) * 0.7) }

// videoBytes is a generous size of an encoded clip.
func videoBytes(w, h, n int) int64 { return int64(float64(n) * float64(w*h) * 0.05) }

// matteBytes is a generous size of the matting outputs; ProRes 4444 is by far the largest.
func matteBytes(o Options, pl Plan) int64 {
	if !o.Matte {
		return 0
	}
	per := 0.15
	if slices.Contains(o.MatteOut, "prores") {
		per = 2
	}
	return int64(float64(pl.FramesOut) * float64(pl.OutW*pl.OutH) * per)
}

// diskNeeded is the peak space the job's files occupy: one run's input and
// output exist together, and interpolation unpacks the clip into frames.
func diskNeeded(m Media, pl Plan) int64 {
	var peak int64
	w, h := m.W, m.H
	for _, p := range pl.Passes {
		peak = max(peak, videoBytes(w, h, pl.FramesIn)+videoBytes(p.W, p.H, pl.FramesIn))
		w, h = p.W, p.H
	}
	if pl.FramesOut != pl.FramesIn {
		// The frames of the clip being interpolated, and the new ones beside them.
		peak = max(peak, int64(pl.FramesIn+pl.FramesOut)*pngBytes(w, h))
	}
	return peak + videoBytes(pl.OutW, pl.OutH, pl.FramesOut) + (512 << 20)
}

// Work units for the progress bar, in megapixels of work. RelayVSR is about
// twenty times lighter than SeedVR2.
func costUpscale(family string, frames, w, h int) float64 {
	per := 3.0
	if family == "relayvsr" {
		per = 0.15
	}
	return float64(frames) * float64(w*h) / 1e6 * per
}
func costMatte(frames, w, h int) float64 { return float64(frames) * float64(w*h) / 1e6 * 0.6 }
func costRife(frames, w, h int) float64  { return float64(frames) * float64(w*h) / 1e6 * 0.2 }
func costIO(frames, w, h int) float64    { return float64(frames) * float64(w*h) / 1e6 * 0.1 }

// bilingual formats an error that reads in both UI languages.
func bilingual(en, zh string) error { return fmt.Errorf("%s / %s", en, zh) }
