package jobs

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"math"
	"os"
	"strconv"
	"strings"

	"teladeck/internal/schema"
)

// Enhance jobs upscale (SeedVR2 through stable-diffusion.cpp) and interpolate
// (RIFE) a finished video or image, then encode it again with ffmpeg.

//go:embed seedvr2.dgl
var seedvr2Script string

// Options is an enhance request with defaults applied.
type Options struct {
	Input     string
	UpHeight  int // 0 = no upscaling
	UpModel   string
	UpPasses  int // 0 = automatic
	Window    int
	Overlap   int
	Tile      string
	Seed      string
	FPS       float64 // 0 = no interpolation
	RifeModel string
	UHD, TTA  bool
	CRF       string
	Preset    string
	KeepAudio bool
	GPU       string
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
	passes := 0
	if p.Get("up-passes") == "1" || p.Get("up-passes") == "2" {
		passes = num("up-passes", 0)
	}
	return Options{
		Input: p.Get("input"), UpHeight: num("up-height", 0), UpModel: str("up-model", "7b"), UpPasses: passes,
		Window: max(num("up-window", 1), 1), Overlap: num("up-overlap", 0), Tile: str("up-tile", "auto"), Seed: str("up-seed", "42"),
		FPS: fps, RifeModel: str("rife-model", "rife-v4.26"), UHD: p.Get("rife-uhd") == "on", TTA: p.Get("rife-tta") == "on",
		CRF: str("crf", "16"), Preset: str("preset", "medium"), KeepAudio: p.Get("keep-audio") != "off", GPU: str("gpu", "0"),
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

// Pass is one SeedVR2 run's output size.
type Pass struct{ W, H int }

// Plan is the work an enhance job will do.
type Plan struct {
	Passes     []Pass
	OutW, OutH int
	FramesIn   int
	FramesOut  int
	FPSOut     float64
	RateOut    string
}

// bigFrame is the pixel count above which SeedVR2 needs its VAE decoded in tiles
// on a 32 GB card (3200x1800 fit; 3840x2160 did not).
const bigFrame = 3200 * 1800

func makePlan(m Media, o Options) (Plan, error) {
	pl := Plan{FramesIn: m.Frames, FramesOut: m.Frames, OutW: m.W, OutH: m.H, FPSOut: m.FPS, RateOut: m.Rate}
	if o.UpHeight > 0 {
		if o.UpHeight <= m.H {
			return pl, fmt.Errorf("the target height %d must exceed the source height %d / 目标高度 %d 必须大于原视频高度 %d", o.UpHeight, m.H, o.UpHeight, m.H)
		}
		ratio := float64(o.UpHeight) / float64(m.H)
		w := even(float64(m.W) * ratio)
		if w > 4096 {
			return pl, fmt.Errorf("the target width %d is above the 4096 limit / 目标宽度 %d 超过 4096 上限", w, w)
		}
		passes := o.UpPasses
		if passes == 0 {
			passes = 1
			if ratio > 2 {
				passes = 2
			}
		}
		if passes == 2 && ratio > 1.1 {
			// Two gentle steps look better than one big jump: 2x first when the target is
			// further away than that, otherwise the geometric middle.
			f := 2.0
			if ratio <= 2 {
				f = math.Sqrt(ratio)
			}
			pl.Passes = append(pl.Passes, Pass{even(float64(m.W) * f), even(float64(m.H) * f)})
		}
		pl.Passes = append(pl.Passes, Pass{w, even(float64(o.UpHeight))})
		pl.OutW, pl.OutH = w, even(float64(o.UpHeight))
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

// Chunk is a run of frames handed to SeedVR2 in one call.
type Chunk struct{ Start, N int }

func (c Chunk) End() int { return c.Start + c.N }

// chunks splits n frames into runs of size, each starting overlap frames before
// the previous one ended.
func chunks(n, size, overlap int) []Chunk {
	var out []Chunk
	for start := 0; ; {
		end := min(start+size, n)
		out = append(out, Chunk{start, end - start})
		if end >= n {
			return out
		}
		start = end - overlap
	}
}

// chunkSize is how many frames one SeedVR2 call takes. A window larger than one
// frame is a chunk of its own; single frames are batched under the 256 MiB limit
// on the input tensor (stable-diffusion.cpp docs/models/seedvr2.md).
func chunkSize(o Options, inW, inH int) int {
	if o.Window > 1 {
		return o.Window
	}
	return max(1, min(16, (200<<20)/(inW*inH*3)))
}

// scriptFor fills the embedded DGL script's tiling choices for one pass.
func scriptFor(o Options, w, h int) string {
	var enc, dec string
	switch {
	case o.Tile == "off":
	case o.Tile != "auto":
		t := fmt.Sprintf("tile_size_w = %s, tile_size_h = %s", o.Tile, o.Tile)
		if o.Window > 1 {
			t = "temporal_tiling = true, " + t
		}
		dec = ", tiling = tiling(" + t + ")"
		if o.Window > 1 {
			enc = dec
		}
	case o.Window > 1:
		enc = ", tiling = tiling(temporal_tiling = true)"
		dec = enc
	case w*h > bigFrame:
		dec = ", tiling = tiling(tile_size_w = 160, tile_size_h = 160)"
	}
	return strings.NewReplacer("%ENC%", enc, "%DEC%", dec).Replace(seedvr2Script)
}

// pngBytes is a rough size of one PNG frame, for the disk check.
func pngBytes(w, h int) int64 { return int64(float64(w*h*3) * 0.7) }

// diskNeeded is the peak space the job's frame folders occupy: a stage's input
// and output exist together, then the input is deleted.
func diskNeeded(m Media, pl Plan) int64 {
	type stage struct{ w, h, n int }
	stages := []stage{{m.W, m.H, pl.FramesIn}}
	for _, p := range pl.Passes {
		stages = append(stages, stage{p.W, p.H, pl.FramesIn})
	}
	if pl.FramesOut != pl.FramesIn {
		stages = append(stages, stage{pl.OutW, pl.OutH, pl.FramesOut})
	}
	var peak int64
	for i := 0; i < len(stages); i++ {
		cur := int64(stages[i].n) * pngBytes(stages[i].w, stages[i].h)
		if i+1 < len(stages) {
			cur += int64(stages[i+1].n) * pngBytes(stages[i+1].w, stages[i+1].h)
		}
		peak = max(peak, cur)
	}
	// One chunk of raw AVI output, plus headroom for the encoded file.
	last := pl.Passes
	chunk := int64(0)
	if len(last) > 0 {
		chunk = int64(16) * int64(last[len(last)-1].W*last[len(last)-1].H*3)
	}
	return peak + chunk + (512 << 20)
}

// Work units for the progress bar, in megapixels of work. SeedVR2 dominates.
func costUpscale(frames, w, h int) float64 { return float64(frames) * float64(w*h) / 1e6 * 3 }
func costRife(frames, w, h int) float64    { return float64(frames) * float64(w*h) / 1e6 * 0.2 }
func costIO(frames, w, h int) float64      { return float64(frames) * float64(w*h) / 1e6 * 0.1 }

// blend writes (1-t)*a + t*b to dst. All three are PNG files of equal size.
func blend(a, b, dst string, t float64) error {
	load := func(path string) (*image.NRGBA, error) {
		f, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		img, err := png.Decode(f)
		if err != nil {
			return nil, err
		}
		if n, ok := img.(*image.NRGBA); ok {
			return n, nil
		}
		n := image.NewNRGBA(img.Bounds())
		draw.Draw(n, n.Bounds(), img, img.Bounds().Min, draw.Src)
		return n, nil
	}
	x, err := load(a)
	if err != nil {
		return err
	}
	y, err := load(b)
	if err != nil {
		return err
	}
	if !x.Rect.Eq(y.Rect) {
		return fmt.Errorf("cannot blend frames of different sizes")
	}
	w0 := uint32(math.Round((1 - t) * 256))
	for i := range x.Pix {
		if i%4 == 3 {
			continue
		}
		x.Pix[i] = uint8((uint32(x.Pix[i])*w0 + uint32(y.Pix[i])*(256-w0) + 128) >> 8)
	}
	f, err := os.Create(dst)
	if err != nil {
		return err
	}
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(f, x); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// bilingual formats an error that reads in both UI languages.
func bilingual(en, zh string) error { return fmt.Errorf("%s / %s", en, zh) }
