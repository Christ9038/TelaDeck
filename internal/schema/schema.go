// Package schema describes every tela flag once; the UI renders forms from it
// and the backend builds argv from it.
package schema

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

//go:embed schema.json
var Raw []byte

type Field struct {
	K       string   `json:"k"`
	T       string   `json:"t"`
	O       []string `json:"o"`
	Min     *float64 `json:"min"`
	Max     *float64 `json:"max"`
	Repeat  bool     `json:"repeat"`
	Virtual bool     `json:"virtual"`
	Dir     string   `json:"dir"`
}

type Schema struct {
	QuantParts map[string][]string `json:"quantParts"`
	Render     []Field             `json:"render"`
	Refmod     []Field             `json:"refmod"`
	Quantize   []Field             `json:"quantize"`
	Enhance    []Field             `json:"enhance"`
	Pull       []Field             `json:"pull"`
	Env        []struct {
		K string `json:"k"`
	} `json:"env"`
}

var S = func() Schema {
	var s Schema
	if err := json.Unmarshal(Raw, &s); err != nil {
		panic(err)
	}
	return s
}()

func Fields(cmd string) []Field {
	switch cmd {
	case "render":
		return S.Render
	case "refmod":
		return S.Refmod
	case "quantize":
		return S.Quantize
	case "enhance":
		return S.Enhance
	case "pull":
		return S.Pull
	}
	return nil
}

// Params maps a flag name to its values; scalar flags carry one value.
type Params map[string][]string

func (p Params) Get(k string) string {
	if v := p[k]; len(v) > 0 {
		return v[0]
	}
	return ""
}

func (p Params) Set(k string, v ...string) { p[k] = v }

// UnmarshalJSON accepts strings, numbers, booleans and arrays of them.
func (p *Params) UnmarshalJSON(b []byte) error {
	var raw map[string]any
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	out := Params{}
	for k, v := range raw {
		list, ok := v.([]any)
		if !ok {
			list = []any{v}
		}
		for _, item := range list {
			var s string
			switch t := item.(type) {
			case nil:
				continue
			case string:
				s = t
			case bool:
				s = map[bool]string{true: "on", false: "off"}[t]
			case float64:
				s = strconv.FormatFloat(t, 'f', -1, 64)
			default:
				return fmt.Errorf("parameter %q has an unsupported value", k)
			}
			if s != "" {
				out[k] = append(out[k], s)
			}
		}
	}
	*p = out
	return nil
}

// Error carries both UI languages.
type Error struct {
	En string `json:"message"`
	Zh string `json:"message_zh"`
}

func (e *Error) Error() string { return e.En }

func Errf(en, zh string, args ...any) *Error {
	return &Error{En: fmt.Sprintf(en, args...), Zh: fmt.Sprintf(zh, args...)}
}

// Validate checks types, ranges and the combinations tela rejects up front.
func Validate(cmd string, p Params) error {
	fields := Fields(cmd)
	if fields == nil {
		return Errf("unknown job type %q", "未知任务类型 %q", cmd)
	}
	known := map[string]Field{}
	for _, f := range fields {
		known[f.K] = f
	}
	for k, vals := range p {
		f, ok := known[k]
		if !ok {
			return Errf("unknown parameter %q", "未知参数 %q", k)
		}
		if !f.Repeat && len(vals) > 1 {
			return Errf("%s takes a single value", "%s 只能填一个值", k)
		}
		for _, v := range vals {
			if strings.ContainsRune(v, 0) {
				return Errf("%s contains a NUL byte", "%s 含有非法字符", k)
			}
			switch f.T {
			case "int", "float":
				n, err := strconv.ParseFloat(v, 64)
				if err == nil && f.T == "int" {
					_, err = strconv.ParseInt(v, 10, 64)
				}
				if err != nil {
					return Errf("%s must be a number", "%s 必须是数字", k)
				}
				if (f.Min != nil && n < *f.Min) || (f.Max != nil && n > *f.Max) {
					return Errf("%s is out of range", "%s 超出范围", k)
				}
			case "enum", "onoff":
				opts := f.O
				if f.T == "onoff" {
					opts = []string{"on", "off"}
				}
				found := false
				for _, o := range opts {
					found = found || o == v
				}
				if !found {
					return Errf("%s: unsupported value %q", "%s：不支持的取值 %q", k, v)
				}
			}
		}
	}
	switch cmd {
	case "refmod":
		if len(p["ref"]) == 0 || p.Get("output") == "" {
			return Errf("a source file and a module name are required", "需要至少一个来源素材和模块名称")
		}
	case "quantize":
		if p.Get("in") == "" || p.Get("output") == "" {
			return Errf("source checkpoint and output name are required", "需要源模型和输出文件名")
		}
		if v := p.Get("keep-int8-blocks"); v != "" && !intRanges.MatchString(v) {
			return Errf("blocks look like 0,1,48,49 or 1,31-37", "块序号的格式如 0,1,48,49 或 1,31-37")
		}
	case "render":
		return validateRender(p)
	case "enhance":
		return validateEnhance(p)
	case "pull":
		return validatePull(p)
	}
	return nil
}

var (
	recipeName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)
	pullQuant  = regexp.MustCompile(`^[a-z0-9-]+=[A-Za-z0-9_.-]+$`)
)

// validatePull checks a tela pull request: a recipe, and optionally another weight file per component.
func validatePull(p Params) error {
	if !recipeName.MatchString(p.Get("recipe")) {
		return Errf("choose a recipe", "请选择一个配方")
	}
	for _, q := range p["quant"] {
		if !pullQuant.MatchString(q) {
			return Errf("a weight choice looks like dit=w4a8", "权重选择的格式如 dit=w4a8")
		}
	}
	return nil
}

var (
	hexColor     = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)
	matteOutputs = regexp.MustCompile(`^(green|webm|prores)(,(green|webm|prores))*$`)
)

var modelDir = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// validateEnhance checks the post-processing request: upscaling, interpolation or both.
func validateEnhance(p Params) error {
	num := func(k string) float64 { n, _ := strconv.ParseFloat(p.Get(k), 64); return n }
	input := p.Get("input")
	if input == "" {
		return Errf("a source video or image is required", "需要选择来源视频或图片")
	}
	kind := MediaKind(input)
	if kind != "video" && kind != "image" {
		return Errf("the source must be a video or an image", "来源必须是视频或图片")
	}
	up, fps := num("up-height") > 0, num("fps") > 0
	matte := p.Get("matte") == "on"
	if !up && !fps && !matte {
		return Errf("choose upscaling, frame interpolation or background removal", "请至少选择超分辨率、补帧或抠像之一")
	}
	if matte {
		if c := p.Get("matte-bg"); c != "" && !hexColor.MatchString(c) {
			return Errf("the key color looks like #00FF00", "背景颜色格式如 #00FF00")
		}
		if v := p.Get("matte-out"); v != "" && !matteOutputs.MatchString(v) {
			return Errf("matte outputs are green, webm and prores, separated by commas", "抠像输出可选 green、webm、prores，用逗号分隔")
		}
	}
	if up && num("up-height") < 64 {
		return Errf("the upscale height is too small", "放大高度太小")
	}
	if kind == "image" && fps {
		return Errf("an image cannot be interpolated", "图片无法补帧")
	}
	if batch := int(num("up-batch")); batch != 0 && (batch < 5 || (batch-1)%4 != 0) {
		return Errf("the SeedVR2 chunk must be 0 (automatic) or 4n+1 frames (5, 9, 13, 17 ...)", "SeedVR2 分段帧数必须是 0（自动）或 4n+1（5、9、13、17……）")
	}
	if tile := p.Get("up-tile"); tile != "" && tile != "auto" && tile != "off" {
		if n, err := strconv.Atoi(tile); err != nil || n < 64 || n > 4096 {
			return Errf("the tile size must be auto, off or 64-4096 pixels", "分块大小须为 auto、off 或 64–4096 像素")
		}
	}
	if m := p.Get("rife-model"); m != "" && !modelDir.MatchString(m) {
		return Errf("invalid RIFE model name", "RIFE 模型名称无效")
	}
	return nil
}

func validateRender(p Params) error {
	has := func(k string) bool { v := p.Get(k); return v != "" && v != "off" && v != "none" }
	num := func(k string) float64 { n, _ := strconv.ParseFloat(p.Get(k), 64); return n }
	if p.Get("prompt") == "" && !has("shots") && !has("request") && !has("from") {
		return Errf("prompt is required", "请填写提示词")
	}
	if (p.Get("width") == "") != (p.Get("height") == "") {
		return Errf("set both width and height", "宽和高需要同时设置")
	}
	if !has("canvas") && (has("mask") || has("facefix") || (p.Get("denoise") != "" && num("denoise") < 1)) {
		return Errf("mask, FaceFix and denoise < 1 need a canvas", "遮罩、修脸和重绘强度 < 1 需要指定底图")
	}
	if has("facefix") && !has("mask") {
		return Errf("FaceFix needs a mask", "修脸需要指定遮罩")
	}
	if has("facefix") && (has("remake") || has("first-frame") || has("last-frame") || has("pins")) {
		return Errf("FaceFix cannot be combined with Remake, first/last frame or pins",
			"修脸不能与 Remake、首尾帧或固定关键帧同时使用")
	}
	if has("spectral") {
		if err := checkSpectral(p); err != nil {
			return err
		}
	}
	if err := checkEncoder(p); err != nil {
		return err
	}
	if err := checkStepSplit(p); err != nil {
		return err
	}
	if p.Get("step-cache") == "liteca" {
		if p.Get("steps") != "" && num("steps") < 10 {
			return Errf("liteca needs 10 or more steps", "liteca 需要 10 步以上")
		}
		if liteStochastic[p.Get("sampler")] {
			return Errf("liteca needs a deterministic sampler such as euler, res_multistep, dpmpp_2m or piflow", "liteca 需要确定性采样器，如 euler、res_multistep、dpmpp_2m 或 piflow")
		}
	}
	if has("controlnet") && !has("control") {
		return Errf("ControlNet needs a control image or video", "ControlNet 需要同时指定控制图或视频")
	}
	if g := p.Get("guidance"); g != "" && g != "off" && g != "linear" && p.Get("cfg") != "" && num("cfg") <= 1 {
		return Errf("guidance stages need CFG > 1", "引导方式需要 CFG > 1")
	}
	if has("slg") {
		if err := checkSLG(p.Get("slg")); err != nil {
			return err
		}
	}
	if err := checkAudio(p.Get("audio")); err != nil {
		return err
	}
	switch f := p.Get("format"); f {
	case "wav", "flac", "mp3":
		if !has("dub") {
			return Errf("audio-only output needs Dub a video", "纯音频输出需要配合“视频配音”")
		}
	case "png", "jpg", "webp":
		if has("dub") {
			return Errf("dubbing produces a video or an audio file, not an image", "配音只能输出视频或音频，不能输出图片")
		}
	}
	if has("dwd-adapter") && num("cfg") > 1 {
		return Errf("DWD adapter needs CFG <= 1", "DWD 适配器要求 CFG <= 1")
	}
	videoRef := false
	for _, r := range p["ref"] {
		path, _, _ := strings.Cut(r, ":")
		videoRef = videoRef || MediaKind(path) == "video"
	}
	if len(p["guides"]) > 0 && videoRef {
		return Errf("batch mode cannot be combined with a video reference", "批量模式不能同时添加视频参考")
	}
	if num("window-frames") > 0 {
		if num("cfg") > 1 {
			return Errf("windowed renders need CFG <= 1", "分窗生成要求 CFG <= 1")
		}
		blend := p.Get("window-blend")
		multistep := map[string]bool{"res_multistep": true, "dpmpp_2m": true, "dpmpp_2m_sde": true, "er_sde": true, "dpmpp_3m_sde": true}
		if multistep[p.Get("sampler")] && (blend == "average" || strings.HasPrefix(blend, "warmup")) {
			return Errf("multistep samplers need window blend \"pin\"", "多步采样器分窗时需使用 pin 融合")
		}
		if has("dwd-adapter") {
			return Errf("DWD adapter cannot be windowed", "DWD 适配器不支持分窗")
		}
	}
	return nil
}

var (
	slgBlocks = regexp.MustCompile(`^\d+(\.\.\d+)?(,\d+(\.\.\d+)?)*$`)
	slgMod    = regexp.MustCompile(`^(scale=\d+(\.\d+)?|range=\d+(\.\d+)?\.\.\d+(\.\d+)?|rescale=\d+(\.\d+)?)$`)
	audioSpan = regexp.MustCompile(`^\d+(\.\d+)?(ms|s)-\d+(\.\d+)?(ms|s)$`)
)

var (
	intRanges = regexp.MustCompile(`^\d+(-\d+)?(,\d+(-\d+)?)*$`)
	// spectral is off, on or speed, with either "<delta>[:<min_scale>]" or a schedule such as
	// 30x52@0,46x80@2 / 0.65@0,1.0@2. tela before 0.5.26 wrote the schedule as fixed:<schedule>.
	spectralMode  = regexp.MustCompile(`^(on|1|speed)(:(\d*\.?\d+(:\d*\.?\d+)?|(\d+x\d+|\d*\.?\d+)@\d+(,(\d+x\d+|\d*\.?\d+)@\d+)*))?$`)
	spectralOld   = regexp.MustCompile(`^fixed:((\d+x\d+|\d*\.?\d+)@\d+(,(\d+x\d+|\d*\.?\d+)@\d+)*)$`)
	spectralDelta = regexp.MustCompile(`^(on|1|speed):(\d*\.?\d+)(:|$)`)
	spectralWith  = map[string]bool{"lcm": true, "euler": true, "piflow": true, "res_multistep": true, "dpmpp_2m": true}
)

// spectralArg turns the older fixed:<schedule> into the form tela 0.5.26 reads.
func spectralArg(v string) string {
	if m := spectralOld.FindStringSubmatch(v); m != nil {
		return "on:" + m[1]
	}
	return v
}

// checkSpectral validates --spectral and the combinations tela rejects with it.
func checkSpectral(p Params) error {
	v := spectralArg(p.Get("spectral"))
	if !spectralMode.MatchString(v) {
		return Errf("spectral looks like on, speed, on:0.01:0.5 or on:0.65@0,1.0@2", "频谱追踪的格式如 on、speed、on:0.01:0.5 或 on:0.65@0,1.0@2")
	}
	if m := spectralDelta.FindStringSubmatch(v); m != nil {
		if d, _ := strconv.ParseFloat(m[2], 64); d <= 0 || d > 0.25 {
			return Errf("the spectral delta must be above 0 and at most 0.25", "频谱追踪的 delta 必须大于 0 且不超过 0.25")
		}
	}
	if s := p.Get("sampler"); s != "" && !spectralWith[s] {
		return Errf("spectral works with lcm, euler, piflow, res_multistep and dpmpp_2m", "频谱追踪支持 lcm、euler、piflow、res_multistep 和 dpmpp_2m 采样器")
	}
	on := func(k string) bool { x := p.Get(k); return x != "" && x != "off" && x != "none" }
	num := func(k string) float64 { n, _ := strconv.ParseFloat(p.Get(k), 64); return n }
	for _, k := range []string{"window-frames", "remake", "dub", "extend", "slg", "canvas", "mask", "facefix", "controlnet", "latent-upscaler", "stop-after-step", "resume-step"} {
		if (k == "window-frames" && num(k) > 0) || (k == "resume-step" && num(k) > 0) || (k != "window-frames" && k != "resume-step" && on(k)) {
			return Errf("spectral cannot be combined with %s", "频谱追踪不能与 %s 同用", k)
		}
	}
	if g := p.Get("guidance"); g != "" && g != "off" && g != "linear" {
		return Errf("spectral cannot be combined with guidance stages", "频谱追踪不能与引导阶段同用")
	}
	if p.Get("diff-diffusion") == "on" || num("keyframe-until") > 0 || (p.Get("denoise") != "" && num("denoise") < 1) {
		return Errf("spectral cannot be combined with diff-diffusion, keyframe-until or denoise < 1", "频谱追踪不能与 diff-diffusion、keyframe-until 或 denoise < 1 同用")
	}
	return nil
}

var (
	x264Preset  = regexp.MustCompile(`^(ultrafast|superfast|veryfast|faster|fast|medium|slow|slower|veryslow|placebo)$`)
	nvencPreset = regexp.MustCompile(`^p[1-7]$`)
	// Samplers that add noise on the way: tela turns liteca off for them.
	liteStochastic = map[string]bool{"lcm": true, "euler_ancestral": true, "er_sde": true, "dpmpp_2m_sde": true, "dpmpp_3m_sde": true}
)

// checkStepSplit validates stopping a render at a step, resuming from that step, and
// saving the encoded request, with the combinations tela rejects up front.
func checkStepSplit(p Params) error {
	num := func(k string) float64 { n, _ := strconv.ParseFloat(p.Get(k), 64); return n }
	on := func(k string) bool { x := p.Get(k); return x != "" && x != "off" && x != "none" }
	steps := num("steps")
	if stop := num("stop-after-step"); stop > 0 {
		if steps > 0 && stop >= steps {
			return Errf("stop-after-step must be below the step count", "停止步数必须小于总步数")
		}
		for _, k := range []string{"request", "shots", "guides", "latent-upscaler", "resume-step"} {
			if on(k) && !(k == "resume-step" && num(k) == 0) {
				return Errf("stopping at a step cannot be combined with %s", "在某一步停止不能与 %s 同用", k)
			}
		}
		if num("window-frames") > 0 {
			return Errf("stopping at a step cannot be combined with windows", "在某一步停止不能与分窗生成同用")
		}
	}
	if resume := num("resume-step"); resume > 0 {
		if !strings.HasSuffix(strings.ToLower(p.Get("canvas")), ".safetensors") {
			return Errf("resuming needs the latent saved by the stopped run as the canvas", "从某一步继续需要把停止那次保存的潜变量设为底图")
		}
		if steps > 0 && resume >= steps {
			return Errf("resume-step must be below the step count", "继续的步数必须小于总步数")
		}
		if on("latent-upscaler") || (p.Get("denoise") != "" && num("denoise") < 1) {
			return Errf("resuming cannot be combined with a latent upscaler or denoise < 1", "继续生成不能与潜变量放大或重绘强度 < 1 同用")
		}
	}
	if on("save-request") {
		for _, k := range []string{"request", "shots", "guides"} {
			if on(k) {
				return Errf("saving the request cannot be combined with %s", "保存请求不能与 %s 同用", k)
			}
		}
		if num("window-frames") > 0 {
			return Errf("saving the request cannot be combined with windows", "保存请求不能与分窗生成同用")
		}
	}
	return nil
}

// checkEncoder validates the mp4 encoder preset against the encoder it is for.
func checkEncoder(p Params) error {
	v := p.Get("video-preset")
	if v == "" {
		return nil
	}
	switch p.Get("video-codec") {
	case "h264_nvenc":
		if !nvencPreset.MatchString(v) {
			return Errf("h264_nvenc presets are p1 (fastest) to p7", "h264_nvenc 的预设是 p1（最快）到 p7")
		}
	case "auto":
		if !x264Preset.MatchString(v) && !nvencPreset.MatchString(v) {
			return Errf("the preset is ultrafast to placebo, or p1 to p7 for NVENC", "预设为 ultrafast 到 placebo，或 NVENC 的 p1 到 p7")
		}
	default:
		if !x264Preset.MatchString(v) {
			return Errf("libx264 presets are ultrafast to placebo", "libx264 的预设是 ultrafast 到 placebo")
		}
	}
	return nil
}

// checkSLG validates "<blocks>[:scale=f][:range=a..b][:rescale=f]" with blocks 0..49.
func checkSLG(v string) error {
	bad := Errf("skip-layer guidance looks like 7,8,9:scale=2.5:range=0.1..0.5 (blocks 0-49)",
		"跳层引导的格式如 7,8,9:scale=2.5:range=0.1..0.5（块序号 0–49）")
	parts := strings.Split(v, ":")
	if !slgBlocks.MatchString(parts[0]) {
		return bad
	}
	for _, r := range strings.FieldsFunc(parts[0], func(c rune) bool { return c == ',' }) {
		lo, hi, _ := strings.Cut(r, "..")
		a, _ := strconv.Atoi(lo)
		b := a
		if hi != "" {
			b, _ = strconv.Atoi(hi)
		}
		if a > 49 || b > 49 || b < a {
			return bad
		}
	}
	for _, m := range parts[1:] {
		if !slgMod.MatchString(m) {
			return bad
		}
	}
	return nil
}

// AudioBase splits "<mode|path>[:<start>-<end>]" into its two parts.
func AudioBase(v string) (base, span string) {
	base, span, _ = strings.Cut(v, ":")
	return
}

// checkAudio validates the optional time window of --audio, which locks only
// that part of the input track. It needs a real track, not generate or none.
func checkAudio(v string) error {
	base, span := AudioBase(v)
	if span == "" {
		return nil
	}
	if !audioSpan.MatchString(span) {
		return Errf("the audio window looks like 0.4s-2.8s or 400ms-2800ms", "音频时间窗的格式如 0.4s-2.8s 或 400ms-2800ms")
	}
	if base == "generate" || base == "none" {
		return Errf("an audio window needs an audio file or forced", "音频时间窗需要配合音频文件或 forced 使用")
	}
	return nil
}

// MediaKind classifies a path the way tela's --ref does.
// EntryKind is MediaKind, plus "safetensors" so pickers can offer weight and
// latent files. It is for listings only: such files are never served inline.
func EntryKind(path string) string {
	if k := MediaKind(path); k != "" {
		return k
	}
	if strings.HasSuffix(strings.ToLower(path), ".safetensors") {
		return "safetensors"
	}
	return ""
}

func MediaKind(path string) string {
	i := strings.LastIndexByte(path, '.')
	if i < 0 {
		return ""
	}
	switch strings.ToLower(path[i+1:]) {
	case "png", "jpg", "jpeg", "webp", "bmp":
		return "image"
	case "mp4", "mov", "mkv", "webm", "avi":
		return "video"
	case "wav", "mp3", "flac", "ogg", "m4a":
		return "audio"
	}
	return ""
}

// Args turns validated parameters into argv in schema order, which keeps
// "preset first, then overrides". Virtual and output fields are left to the caller.
func Args(cmd string, p Params) []string {
	var out []string
	for _, f := range Fields(cmd) {
		if f.Virtual || f.T == "outname" || f.T == "shots" || f.T == "guides" {
			continue
		}
		for _, v := range p[f.K] {
			if f.K == "spectral" {
				v = spectralArg(v)
			}
			out = append(out, "--"+f.K+"="+v)
		}
	}
	return out
}
