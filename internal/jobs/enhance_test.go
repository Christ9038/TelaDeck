package jobs

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"teladeck/internal/schema"
)

var h3 = Media{W: 1344, H: 768, Rate: "24/1", FPS: 24, Frames: 121}

func TestPlanSizesAndPasses(t *testing.T) {
	cases := []struct {
		height, passes int
		want           []Pass
	}{
		{1080, 0, []Pass{{1890, 1080}}},               // under 2x: one pass
		{1440, 0, []Pass{{2520, 1440}}},               // 1.875x
		{2160, 0, []Pass{{2688, 1536}, {3780, 2160}}}, // over 2x: 2x first, then the rest
		{1440, 2, []Pass{{1840, 1052}, {2520, 1440}}}, // forced two passes go by the square root
		{2160, 1, []Pass{{3780, 2160}}},               // forced single pass
	}
	for _, c := range cases {
		pl, err := makePlan(h3, Options{UpHeight: c.height, UpPasses: c.passes})
		if err != nil {
			t.Fatal(err)
		}
		if len(pl.Passes) != len(c.want) {
			t.Fatalf("%d/%d: passes %v, want %v", c.height, c.passes, pl.Passes, c.want)
		}
		for i := range c.want {
			if pl.Passes[i] != c.want[i] {
				t.Errorf("%d/%d: pass %d = %v, want %v", c.height, c.passes, i, pl.Passes[i], c.want[i])
			}
		}
		last := c.want[len(c.want)-1]
		if pl.OutW != last.W || pl.OutH != last.H || pl.OutW%2 != 0 {
			t.Errorf("%d: output %dx%d", c.height, pl.OutW, pl.OutH)
		}
	}
	if _, err := makePlan(h3, Options{UpHeight: 768}); err == nil {
		t.Error("an upscale to the source height must fail")
	}
	if _, err := makePlan(Media{W: 4000, H: 1000, FPS: 24, Frames: 10}, Options{UpHeight: 2000}); err == nil {
		t.Error("a width above 4096 must fail")
	}
}

func TestPlanInterpolation(t *testing.T) {
	pl, err := makePlan(h3, Options{FPS: 60})
	if err != nil || pl.FramesOut != 303 || pl.RateOut != "60" || len(pl.Passes) != 0 {
		t.Errorf("plan %+v err %v", pl, err)
	}
	if _, err := makePlan(h3, Options{FPS: 24}); err == nil {
		t.Error("no faster than the source must fail")
	}
	img := Media{W: 100, H: 100, Frames: 1, FPS: 1, Rate: "1/1", Image: true}
	if _, err := makePlan(img, Options{FPS: 60}); err == nil {
		t.Error("images cannot be interpolated")
	}
}

func TestChunks(t *testing.T) {
	cases := []struct {
		n, size, overlap int
		want             []Chunk
	}{
		{10, 4, 0, []Chunk{{0, 4}, {4, 4}, {8, 2}}},
		{25, 17, 8, []Chunk{{0, 17}, {9, 16}}},
		{5, 13, 0, []Chunk{{0, 5}}},
		{13, 13, 6, []Chunk{{0, 13}}},
		{20, 13, 6, []Chunk{{0, 13}, {7, 13}}},
	}
	for _, c := range cases {
		got := chunks(c.n, c.size, c.overlap)
		if len(got) != len(c.want) {
			t.Fatalf("%v: %v", c, got)
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("%v: chunk %d = %v", c, i, got[i])
			}
		}
		// Every frame is covered, and no two chunks overlap by more than asked.
		cover := make([]int, c.n)
		for _, ch := range got {
			for g := ch.Start; g < ch.End(); g++ {
				cover[g]++
			}
		}
		for g, n := range cover {
			if n == 0 || n > 2 {
				t.Errorf("%v: frame %d covered %d times", c, g, n)
			}
		}
	}
}

func TestChunkSizeKeepsInputUnderTheTensorLimit(t *testing.T) {
	if n := chunkSize(Options{Window: 1}, 2688, 1536); n < 1 || n*2688*1536*3 > 256<<20 {
		t.Errorf("chunk of %d frames at 2688x1536", n)
	}
	if n := chunkSize(Options{Window: 1}, 640, 360); n != 16 {
		t.Errorf("small frames should batch at 16, got %d", n)
	}
	if n := chunkSize(Options{Window: 13}, 1344, 768); n != 13 {
		t.Errorf("a window is its own chunk, got %d", n)
	}
}

func TestScriptTiling(t *testing.T) {
	has := func(s, sub string) bool { return strings.Contains(s, sub) }
	plain := scriptFor(Options{Window: 1, Tile: "auto"}, 1920, 1080)
	if has(plain, "tiling(") || has(plain, "%ENC%") || has(plain, "%DEC%") {
		t.Error("a 1080p single frame needs no tiling")
	}
	big := scriptFor(Options{Window: 1, Tile: "auto"}, 3840, 2160)
	if !has(big, "tile_size_w = 160") || has(big, "temporal") {
		t.Error("4K decodes in tiles")
	}
	win := scriptFor(Options{Window: 13, Tile: "auto"}, 1920, 1080)
	if strings.Count(win, "temporal_tiling = true") != 2 {
		t.Error("windows tile the encode and the decode in time")
	}
	if has(scriptFor(Options{Window: 1, Tile: "off"}, 3840, 2160), "tiling(") {
		t.Error("off means no tiling")
	}
	if !has(scriptFor(Options{Window: 1, Tile: "96"}, 1920, 1080), "tile_size_w = 96") {
		t.Error("an explicit tile size is used")
	}
	if !has(plain, `codec = "rgb"`) {
		t.Error("intermediate video must be lossless")
	}
}

func TestParseProbe(t *testing.T) {
	raw := `{"streams":[{"codec_type":"video","width":1344,"height":768,"r_frame_rate":"24/1","avg_frame_rate":"24/1","nb_frames":"362","color_space":"bt709"}]}`
	m, err := parseProbe([]byte(raw), false)
	if err != nil || m.W != 1344 || m.Frames != 362 || m.FPS != 24 || m.Matrix != "bt709" {
		t.Errorf("%+v %v", m, err)
	}
	raw = `{"streams":[{"codec_type":"video","width":640,"height":360,"r_frame_rate":"30000/1001","avg_frame_rate":"0/0","duration":"2.0"}]}`
	m, err = parseProbe([]byte(raw), false)
	if err != nil || m.Frames != 60 || m.Rate != "30000/1001" {
		t.Errorf("duration fallback: %+v %v", m, err)
	}
	if m, err = parseProbe([]byte(`{"streams":[{"codec_type":"video","width":10,"height":20}]}`), true); err != nil || m.Frames != 1 {
		t.Errorf("image: %+v %v", m, err)
	}
	if _, err = parseProbe([]byte(`{"streams":[]}`), false); err == nil {
		t.Error("no stream must fail")
	}
}

func writePNG(t *testing.T, path string, c color.NRGBA) {
	img := image.NewNRGBA(image.Rect(0, 0, 4, 2))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = c.R, c.G, c.B, 255
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}

func TestBlendIsLinear(t *testing.T) {
	dir := t.TempDir()
	a, b, out := filepath.Join(dir, "a.png"), filepath.Join(dir, "b.png"), filepath.Join(dir, "o.png")
	writePNG(t, a, color.NRGBA{R: 0, G: 100, B: 200})
	writePNG(t, b, color.NRGBA{R: 200, G: 100, B: 0})
	for _, c := range []struct {
		t    float64
		want uint8
	}{{0.25, 50}, {0.5, 100}, {0.75, 150}} {
		if err := blend(a, b, out, c.t); err != nil {
			t.Fatal(err)
		}
		f, _ := os.Open(out)
		img, err := png.Decode(f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		r, g, _, _ := img.At(1, 1).RGBA()
		if d := int(r>>8) - int(c.want); d < -1 || d > 1 || g>>8 != 100 {
			t.Errorf("t=%v: red %d, want %d (green %d)", c.t, r>>8, c.want, g>>8)
		}
	}
}

func TestDiskNeededCoversTheLargestStagePair(t *testing.T) {
	pl, _ := makePlan(h3, Options{UpHeight: 2160})
	short := diskNeeded(h3, pl)
	long := h3
	long.Frames = 1210
	pl2, _ := makePlan(long, Options{UpHeight: 2160})
	if diskNeeded(long, pl2) < 7*short {
		t.Error("ten times the frames should need roughly ten times the space")
	}
	if diskNeeded(h3, pl) < 121*pngBytes(3780, 2160) {
		t.Error("the final pass alone must fit")
	}
}

func TestEnhanceValidation(t *testing.T) {
	ok := func(json string) error {
		var p schema.Params
		if err := p.UnmarshalJSON([]byte(json)); err != nil {
			t.Fatal(err)
		}
		return schema.Validate("enhance", p)
	}
	if err := ok(`{"input":"/a/b.mp4","up-height":1440}`); err != nil {
		t.Error(err)
	}
	if err := ok(`{"input":"/a/b.mp4","fps":60,"up-height":2160,"up-window":13,"up-overlap":6}`); err != nil {
		t.Error(err)
	}
	for name, body := range map[string]string{
		"no work":         `{"input":"/a/b.mp4"}`,
		"no input":        `{"up-height":1440}`,
		"not media":       `{"input":"/a/b.txt","up-height":1440}`,
		"image interp":    `{"input":"/a/b.png","fps":60}`,
		"bad window":      `{"input":"/a/b.mp4","up-height":1440,"up-window":6}`,
		"overlap vs win":  `{"input":"/a/b.mp4","up-height":1440,"up-window":5,"up-overlap":3}`,
		"overlap, win 1":  `{"input":"/a/b.mp4","up-height":1440,"up-overlap":1}`,
		"bad tile":        `{"input":"/a/b.mp4","up-height":1440,"up-tile":"huge"}`,
		"bad model dir":   `{"input":"/a/b.mp4","fps":60,"rife-model":"../x"}`,
		"too tall":        `{"input":"/a/b.mp4","up-height":5000}`,
		"unknown setting": `{"input":"/a/b.mp4","up-height":1440,"bogus":1}`,
	} {
		if ok(body) == nil {
			t.Errorf("%s: should be rejected", name)
		}
	}
}
