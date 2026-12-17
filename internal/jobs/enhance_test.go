package jobs

import (
	"strings"
	"testing"

	"teladeck/internal/schema"
)

var h3 = Media{W: 1344, H: 768, Rate: "24/1", FPS: 24, Frames: 121}

func TestPlanSizesAndPasses(t *testing.T) {
	cases := []struct {
		height int
		want   []Pass
		fit    bool
	}{
		{1080, []Pass{{2688, 1536}}, true},               // under 2x: one native pass, then scaled down
		{1440, []Pass{{2688, 1536}}, true},               // 1.875x
		{1536, []Pass{{2688, 1536}}, false},              // exactly 2x lands on the target
		{2160, []Pass{{2688, 1536}, {5376, 3072}}, true}, // over 2x: two passes of 2x, scaled to the target
	}
	for _, c := range cases {
		pl, err := makePlan(h3, Options{UpHeight: c.height})
		if err != nil {
			t.Fatal(err)
		}
		if len(pl.Passes) != len(c.want) {
			t.Fatalf("%d: passes %v, want %v", c.height, pl.Passes, c.want)
		}
		for i := range c.want {
			if pl.Passes[i] != c.want[i] {
				t.Errorf("%d: pass %d = %v, want %v", c.height, i, pl.Passes[i], c.want[i])
			}
		}
		if pl.OutH != c.height || pl.OutW%2 != 0 || pl.Fit != c.fit {
			t.Errorf("%d: output %dx%d fit=%v", c.height, pl.OutW, pl.OutH, pl.Fit)
		}
	}
	// A portrait 4K (2160 on the short side) is 2160 wide and 3780 high for a 768x1344 source: two 2x runs, not the single run 2160 high would give.
	portrait, err := makePlan(Media{W: 768, H: 1344, FPS: 24, Frames: 10}, Options{UpHeight: 3780})
	if err != nil || len(portrait.Passes) != 2 || portrait.OutW != 2160 || portrait.OutH != 3780 {
		t.Errorf("portrait 4K: %+v, %v", portrait, err)
	}
	if _, err := makePlan(Media{W: 768, H: 1344, FPS: 24, Frames: 10}, Options{UpHeight: 4100}); err == nil {
		t.Error("a height above 4096 must fail")
	}
	if _, err := makePlan(h3, Options{UpHeight: 768}); err == nil {
		t.Error("an upscale to the source height must fail")
	}
	if _, err := makePlan(Media{W: 4000, H: 1000, FPS: 24, Frames: 10}, Options{UpHeight: 2000}); err == nil {
		t.Error("a width above 4096 must fail")
	}
	if _, err := makePlan(Media{W: 640, H: 360, FPS: 24, Frames: 10}, Options{UpHeight: 1600}); err == nil {
		t.Error("more than 4x must fail")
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

func TestDiskNeededCoversTheLargestStagePair(t *testing.T) {
	pl, _ := makePlan(h3, Options{UpHeight: 2160})
	short := diskNeeded(h3, pl)
	long := h3
	long.Frames = 1210
	pl2, _ := makePlan(long, Options{UpHeight: 2160})
	const headroom = 512 << 20
	if diskNeeded(long, pl2)-headroom < 9*(short-headroom) {
		t.Error("ten times the frames should need ten times the space")
	}
	// Interpolation unpacks the upscaled clip into frames and writes new ones.
	both, _ := makePlan(h3, Options{UpHeight: 2160, FPS: 60})
	if diskNeeded(h3, both) < int64(121+303)*pngBytes(5376, 3072) {
		t.Error("the frames of an interpolated 2x clip must fit")
	}
}

func spec(o Options) string {
	r := &runner{opts: o, tools: tools{ckpt: "/m/ckpt.safetensors", vae: "/m/vae.safetensors"}}
	return r.upscalerSpec()
}

func TestUpscalerSpecPassesOnlyWhatTheModelUnderstands(t *testing.T) {
	// Defaults: tela's own for everything but the seed.
	if got := spec(Options{UpModel: "relayvsr", Detail: "1", ColorFix: "lab", Seed: "42", Tile: "auto"}); got != "/m/ckpt.safetensors:x2:vae=/m/vae.safetensors:seed=42" {
		t.Errorf("relayvsr defaults: %s", got)
	}
	got := spec(Options{UpModel: "relayvsr", Detail: "0.85", Seed: "7", ColorFix: "wavelet", Batch: 9, Tile: "512"})
	if !strings.Contains(got, ":detail=0.85") || strings.Contains(got, "color-fix") || strings.Contains(got, "batch") || strings.Contains(got, "tile") {
		t.Errorf("relayvsr takes only detail and seed: %s", got)
	}
	got = spec(Options{UpModel: "7b", Detail: "0.5", ColorFix: "wavelet", Batch: 9, Overlap: 4, Tile: "512", Seed: "1"})
	for _, want := range []string{":color-fix=wavelet", ":batch=9", ":overlap=4", ":tile=512", ":seed=1"} {
		if !strings.Contains(got, want) {
			t.Errorf("seedvr2 spec %s lacks %s", got, want)
		}
	}
	if strings.Contains(got, "detail") {
		t.Errorf("seedvr2 has no detail: %s", got)
	}
	if got = spec(Options{UpModel: "3b", ColorFix: "lab", Tile: "off", Seed: "42"}); strings.Contains(got, "tile") || strings.Contains(got, "color-fix") {
		t.Errorf("defaults and tiling off are left out: %s", got)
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
	if err := ok(`{"input":"/a/b.mp4","fps":60,"up-height":2160,"up-model":"7b","up-batch":13,"up-overlap":2,"up-tile":"512"}`); err != nil {
		t.Error(err)
	}
	for name, body := range map[string]string{
		"no work":         `{"input":"/a/b.mp4"}`,
		"no input":        `{"up-height":1440}`,
		"not media":       `{"input":"/a/b.txt","up-height":1440}`,
		"image interp":    `{"input":"/a/b.png","fps":60}`,
		"bad chunk":       `{"input":"/a/b.mp4","up-height":1440,"up-batch":6}`,
		"bad tile":        `{"input":"/a/b.mp4","up-height":1440,"up-tile":"huge"}`,
		"tile too small":  `{"input":"/a/b.mp4","up-height":1440,"up-tile":"8"}`,
		"bad model dir":   `{"input":"/a/b.mp4","fps":60,"rife-model":"../x"}`,
		"too tall":        `{"input":"/a/b.mp4","up-height":5000}`,
		"unknown model":   `{"input":"/a/b.mp4","up-height":1440,"up-model":"nope"}`,
		"unknown setting": `{"input":"/a/b.mp4","up-height":1440,"bogus":1}`,
		"removed passes":  `{"input":"/a/b.mp4","up-height":1440,"up-passes":"2"}`,
	} {
		if ok(body) == nil {
			t.Errorf("%s: should be rejected", name)
		}
	}
}
