//go:build unix

package jobs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/creack/pty"

	"teladeck/internal/matte"
	"teladeck/internal/schema"
)

type tools struct{ ffmpeg, ffprobe, tela, rife, ckpt, vae, rifeModel, matte, ort, birefnet string }

var upscalerSupport sync.Map // "path\x00mtime" -> bool

// HasUpscaler tells whether this tela knows --upscaler (0.5.19 and later). The
// answer is kept per binary, so a rebuilt tela is asked again.
func HasUpscaler(bin string) bool {
	st, err := os.Stat(bin)
	if err != nil {
		return false
	}
	key := bin + "\x00" + st.ModTime().String()
	if v, ok := upscalerSupport.Load(key); ok {
		return v.(bool)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	out, _ := exec.CommandContext(ctx, bin, "render", "--help").CombinedOutput()
	ok := strings.Contains(string(out), "--upscaler")
	upscalerSupport.Store(key, ok)
	return ok
}

// resolveTools finds every program and weight the request needs, and names all
// that are missing at once.
func (m *Manager) resolveTools(o Options) (tools, error) {
	t := tools{ffmpeg: m.cfg.FFmpeg(), ffprobe: m.cfg.FFprobe()}
	var missing []string
	add := func(en, zh string) { missing = append(missing, zh+" / "+en) }
	if t.ffmpeg == "" || t.ffprobe == "" {
		add("ffmpeg and ffprobe are not installed", "未找到 ffmpeg 和 ffprobe")
	}
	if o.UpHeight > 0 {
		if bin, err := exec.LookPath(m.cfg.TelaBin); err != nil {
			add("tela was not found: "+m.cfg.TelaBin, "未找到 tela："+m.cfg.TelaBin)
		} else if t.tela = bin; !HasUpscaler(bin) {
			add("this tela has no --upscaler; update it to 0.5.19 or later", "这个 tela 不支持 --upscaler，请升级到 0.5.19 或更新版本")
		}
		up, ok := Upscalers[o.UpModel]
		if !ok {
			add("unknown upscaler model "+o.UpModel, "未知的放大模型 "+o.UpModel)
		} else {
			if t.ckpt = m.cfg.UpscalerFile("diffusion_models", up.File); t.ckpt == "" {
				add("upscaler weights "+up.File+" are missing; download them on the Models page", "缺少放大模型权重 "+up.File+"，请在模型页下载")
			}
			if t.vae = m.cfg.UpscalerFile("vae", up.VAE); t.vae == "" {
				add("upscaler weights "+up.VAE+" are missing; download them on the Models page", "缺少放大模型权重 "+up.VAE+"，请在模型页下载")
			}
			// tela splits its upscaler spec at colons.
			if strings.Contains(t.ckpt+t.vae, ":") {
				add("the upscaler weights must not sit in a folder with ':' in its name", "放大模型权重所在的路径不能含有冒号")
			}
		}
	}
	if o.FPS > 0 {
		if t.rife = m.cfg.Rife(); t.rife == "" {
			add("rife-ncnn-vulkan was not found; download it on the Models page or set TELADECK_RIFE", "未找到 rife-ncnn-vulkan；请在模型页下载，或设置 TELADECK_RIFE")
		} else {
			t.rifeModel = filepath.Join(filepath.Dir(t.rife), o.RifeModel)
			if st, err := os.Stat(t.rifeModel); err != nil || !st.IsDir() {
				add("the RIFE model "+o.RifeModel+" is not next to the program", "RIFE 程序旁没有模型目录 "+o.RifeModel)
			}
		}
	}
	if o.Matte {
		// The worker is this program; TELADECK_MATTE replaces it, as tests do.
		if t.matte = m.cfg.Getenv("TELADECK_MATTE"); t.matte == "" {
			var err error
			if t.matte, err = os.Executable(); err != nil {
				add("cannot find the TelaDeck program itself", "找不到 TelaDeck 自身的程序文件")
			}
		}
		if t.ort = m.cfg.OnnxRuntime(); t.ort == "" {
			add("ONNX Runtime is missing; download it on the Models page or set TELADECK_ORT", "缺少 ONNX Runtime；请在模型页下载，或设置 TELADECK_ORT")
		}
		if t.birefnet = m.cfg.MatteModel(); t.birefnet == "" {
			add("the BiRefNet weights are missing; download them on the Models page", "缺少 BiRefNet 权重，请在模型页下载")
		}
	}
	if len(missing) > 0 {
		return t, fmt.Errorf("%s", strings.Join(missing, "; "))
	}
	return t, nil
}

// tail keeps the last bytes a tool printed.
type tail struct {
	mu  sync.Mutex
	buf []byte
}

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.buf = append(t.buf, p...)
	if len(t.buf) > 32<<10 {
		t.buf = t.buf[len(t.buf)-16<<10:]
	}
	return len(p), nil
}

func (t *tail) String() string { t.mu.Lock(); defer t.mu.Unlock(); return string(t.buf) }

const oomHint = " — 显存不足：请降低放大目标、减小分块或显存预算，或关闭其他占用显存的程序 / out of GPU memory: lower the target size, use tiles or a smaller VRAM budget, or close other GPU programs"

var barLine = regexp.MustCompile(`[|=>\s]{6,}`)

// reason picks the lines of a failed tool's output that explain it.
func reason(out string) string {
	lines := strings.FieldsFunc(Strip(out), func(r rune) bool { return r == '\n' || r == '\r' })
	var errs, last []string
	for _, l := range lines {
		l = strings.TrimSpace(barLine.ReplaceAllString(l, " "))
		if l == "" {
			continue
		}
		if strings.Contains(l, "[E]") || strings.Contains(strings.ToLower(l), "error") {
			errs = append(errs, l)
		}
		last = append(last, l)
	}
	pick := errs
	if len(pick) == 0 {
		pick = last
	}
	if len(pick) > 3 {
		pick = pick[len(pick)-3:]
	}
	msg := strings.Join(pick, " | ")
	if len(msg) > 600 {
		msg = msg[:600] + "…"
	}
	if strings.Contains(out, "out of memory") {
		msg += oomHint
	}
	return msg
}

type runner struct {
	m     *Manager
	ctx   context.Context
	job   Job
	dir   string
	work  string
	log   *os.File
	tools tools
	opts  Options
	gpu   []string

	total, done float64
}

func (r *runner) say(format string, a ...any) {
	line := []byte(fmt.Sprintf(format, a...) + "\r\n")
	r.log.Write(line)
	r.m.mu.Lock()
	r.m.publish(Event{ID: r.job.ID, Log: line})
	r.m.mu.Unlock()
}

func (r *runner) stage(s string) {
	r.m.update(r.job.ID, false, func(j *Job) { j.Stage = s })
}

func (r *runner) advance(cost float64) { r.advanceTo(r.done + cost) }

func (r *runner) advanceTo(done float64) {
	r.done = max(r.done, done)
	pct := min(int(100*r.done/max(r.total, 1)), 99)
	r.m.update(r.job.ID, false, func(j *Job) { j.Progress = pct })
}

// run executes a tool, killing its process group on cancellation.
func (r *runner) run(name string, args ...string) error { return r.watch(nil, name, args...) }

// watch is run with the tool's standard output also going to stdout.
func (r *runner) watch(stdout io.Writer, name string, args ...string) error {
	r.say("$ %s %s", filepath.Base(name), strings.Join(args, " "))
	cmd := exec.Command(name, args...)
	cmd.Dir = r.work
	cmd.Env = append(r.m.cfg.Environ(), r.gpu...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var out tail
	cmd.Stdout, cmd.Stderr = &out, &out
	if stdout != nil {
		cmd.Stdout = stdout
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("cannot start %s: %w", filepath.Base(name), err)
	}
	exited := make(chan struct{})
	go func() {
		select {
		case <-exited:
			return
		case <-r.ctx.Done():
		}
		syscall.Kill(-cmd.Process.Pid, syscall.SIGINT)
		select {
		case <-exited:
		case <-time.After(5 * time.Second):
			syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
	}()
	err := cmd.Wait()
	close(exited)
	if r.ctx.Err() != nil {
		return r.ctx.Err()
	}
	if err != nil {
		return fmt.Errorf("%s failed: %s", filepath.Base(name), reason(out.String()))
	}
	return nil
}

func (r *runner) probe(input string, image bool) (Media, error) {
	return probeMedia(r.ctx, r.tools.ffprobe, input, image)
}

// Probe reads a source's size, frame rate and length for the UI.
func Probe(ctx context.Context, ffprobe, input string) (Media, error) {
	return probeMedia(ctx, ffprobe, input, schema.MediaKind(input) == "image")
}

func probeMedia(ctx context.Context, ffprobe, input string, image bool) (Media, error) {
	out, err := exec.CommandContext(ctx, ffprobe, "-v", "error", "-select_streams", "v:0", "-show_entries",
		"stream=codec_type,width,height,r_frame_rate,avg_frame_rate,nb_frames,duration,color_space", "-of", "json", input).Output()
	if err != nil {
		return Media{}, fmt.Errorf("cannot read %s: ffprobe failed", filepath.Base(input))
	}
	m, err := parseProbe(out, image)
	if err != nil {
		return m, fmt.Errorf("cannot read %s: %w", filepath.Base(input), err)
	}
	audio, _ := exec.CommandContext(ctx, ffprobe, "-v", "error", "-select_streams", "a:0", "-show_entries",
		"stream=codec_type,codec_name", "-of", "json", input).Output()
	if a, err := parseAudio(audio); err == nil {
		m.AudioCodec = a
	}
	if m.Frames == 0 && !image {
		out, err := exec.CommandContext(ctx, ffprobe, "-v", "error", "-count_frames", "-select_streams", "v:0",
			"-show_entries", "stream=nb_read_frames", "-of", "csv=p=0", input).Output()
		if n, e := strconv.Atoi(strings.TrimSpace(string(out))); err == nil && e == nil {
			m.Frames = n
		}
	}
	if m.Frames == 0 || m.FPS == 0 {
		return m, fmt.Errorf("cannot tell the length or frame rate of %s", filepath.Base(input))
	}
	return m, nil
}

func countFiles(dir string) int {
	list, _ := os.ReadDir(dir)
	n := 0
	for _, e := range list {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".png") {
			n++
		}
	}
	return n
}

func freeBytes(dir string) (int64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, err
	}
	return int64(st.Bavail) * int64(st.Bsize), nil
}

func gib(n int64) string { return fmt.Sprintf("%.1f GB", float64(n)/(1<<30)) }

// runEnhance performs an enhance job: upscale with tela, then interpolate and
// encode, or only fit the result to the target.
func (m *Manager) runEnhance(ctx context.Context, job Job, dir string) error {
	log, err := os.OpenFile(filepath.Join(dir, "log"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer log.Close()
	o := parseOptions(job.Request.Params)
	r := &runner{m: m, ctx: ctx, job: job, dir: dir, work: filepath.Join(dir, "work"), log: log, opts: o}
	m.update(job.ID, true, func(j *Job) { j.Command = append([]string{"enhance"}, schema.Args("enhance", job.Request.Params)...) })
	if o.GPU != "0" {
		r.gpu = []string{"CUDA_VISIBLE_DEVICES=" + o.GPU}
	}
	if r.tools, err = m.resolveTools(o); err != nil {
		return err
	}
	if err := os.MkdirAll(r.work, 0o700); err != nil {
		return err
	}
	// Intermediate clips and frames are large; never leave them behind.
	defer os.RemoveAll(r.work)
	out := filepath.Join(dir, "out")
	if err := os.MkdirAll(out, 0o700); err != nil {
		return err
	}

	input := o.Input
	image := schema.MediaKind(input) == "image"
	media, err := r.probe(input, image)
	if err != nil {
		return err
	}
	r.say("source: %dx%d, %.3f fps, %d frames", media.W, media.H, media.FPS, media.Frames)
	plan, err := makePlan(media, o)
	if err != nil {
		return err
	}
	need := diskNeeded(media, plan) + matteBytes(o, plan)
	if free, err := freeBytes(dir); err == nil && free < need {
		return bilingual(fmt.Sprintf("not enough disk space: about %s needed, %s free", gib(need), gib(free)),
			fmt.Sprintf("磁盘空间不足：约需 %s，可用 %s", gib(need), gib(free)))
	}

	// Progress is weighted by the work each stage does.
	family := Upscalers[o.UpModel].Family
	r.total = costIO(media.Frames, media.W, media.H)
	for _, p := range plan.Passes {
		r.total += costUpscale(family, media.Frames, p.W, p.H)
	}
	if plan.FramesOut != plan.FramesIn {
		r.total += costIO(media.Frames, media.W, media.H) + costRife(plan.FramesOut, plan.OutW, plan.OutH)
	}

	if o.Matte {
		r.total += costMatte(plan.FramesOut, plan.OutW, plan.OutH)
	}

	// Matting alone reads the source itself and leaves it untouched.
	if len(plan.Passes) == 0 && o.FPS == 0 && o.Matte {
		return r.matte(input, out, image)
	}

	// Upscale. Every run takes a whole clip, and tela keeps its frame rate and audio.
	cur, cm := input, media
	ext := ".mp4"
	if image {
		ext = ".png"
	}
	// The last run's file is the result when nothing re-encodes it afterwards (dropping the audio only copies the video).
	deliver := !plan.Fit && o.FPS == 0
	for i, pass := range plan.Passes {
		dst := filepath.Join(r.work, fmt.Sprintf("up%d%s", i+1, ext))
		crf := "10"
		if i == len(plan.Passes)-1 && deliver {
			crf = o.CRF
		}
		r.stage(fmt.Sprintf("upscale:%d/%d", i+1, len(plan.Passes)))
		r.say("upscale pass %d/%d: %dx%d → %dx%d", i+1, len(plan.Passes), cm.W, cm.H, pass.W, pass.H)
		if err := r.upscale(cur, dst, crf, image, costUpscale(family, cm.Frames, pass.W, pass.H)); err != nil {
			return err
		}
		if cur != input {
			os.Remove(cur)
		}
		cur = dst
		if cm, err = r.probe(cur, image); err != nil {
			return err
		}
	}
	if len(plan.Passes) > 0 {
		// Judge the real size: tela may round it.
		plan.Fit = cm.W != plan.OutW || cm.H != plan.OutH
		r.say("upscaled: %dx%d", cm.W, cm.H)
	}

	result := filepath.Join(out, "result"+ext)
	switch {
	case o.FPS > 0 && !image:
		err = r.interpolateClip(cur, input, media, cm, plan, result)
	case plan.Fit || (!image && !o.KeepAudio):
		r.stage("encode")
		err = r.finish(cur, result, plan, image)
	default:
		r.stage("encode")
		err = os.Rename(cur, result)
	}
	if err != nil || !o.Matte {
		return err
	}
	// The masks are made from the finished picture, so edges match its resolution.
	return r.matte(result, out, image)
}

// matteProgress turns the worker's "frame N/M" lines into job progress.
type matteProgress struct {
	r          *runner
	base, cost float64
	line       []byte
}

var frameRe = regexp.MustCompile(`^frame (\d+)/(\d+)$`)

func (p *matteProgress) Write(b []byte) (int, error) {
	p.line = append(p.line, b...)
	for {
		i := bytes.IndexByte(p.line, '\n')
		if i < 0 {
			return len(b), nil
		}
		if f := frameRe.FindSubmatch(bytes.TrimSpace(p.line[:i])); f != nil {
			n, _ := strconv.Atoi(string(f[1]))
			total, _ := strconv.Atoi(string(f[2]))
			if total > 0 {
				p.r.advanceTo(p.base + p.cost*float64(min(n, total))/float64(total))
			}
		}
		p.line = p.line[i+1:]
	}
}

// matte cuts the subject out of src and writes the outputs asked for into dir.
func (r *runner) matte(src, dir string, image bool) error {
	o := r.opts
	m, err := r.probe(src, image)
	if err != nil {
		return err
	}
	r.stage("matte")
	r.say("removing the background: %d frames at %dx%d", m.Frames, m.W, m.H)
	w := matte.Options{Library: r.tools.ort, Model: r.tools.birefnet, FFmpeg: r.tools.ffmpeg, Input: src, Dir: dir,
		W: m.W, H: m.H, Rate: m.Rate, Frames: m.Frames, Image: image, Outputs: o.MatteOut, Background: o.MatteBG,
		Audio: o.KeepAudio && m.AudioCodec != "", CRF: o.CRF, Preset: o.Preset}
	cost := costMatte(m.Frames, m.W, m.H)
	return r.watch(&matteProgress{r: r, base: r.done, cost: cost}, r.tools.matte, w.Args()...)
}

// upscale runs tela over a clip or an image under a pseudo terminal, reading
// its live HUD for progress.
func (r *runner) upscale(in, dst, crf string, image bool, cost float64) error {
	o := r.opts
	args := []string{"render", "-i", in, "--upscaler", r.upscalerSpec(), "-o", dst, "--preview", "on"}
	if !image {
		args = append(args, "--crf", crf)
	}
	if o.VRAM != "" && o.VRAM != "auto" {
		args = append(args, "--vram-budget", o.VRAM)
	}
	r.say("$ tela %s", strings.Join(args, " "))
	cmd := exec.Command(r.tools.tela, args...)
	cmd.Dir = r.work
	cmd.Env = append(r.m.cfg.Environ("TERM=xterm-256color", "TELA_PREVIEW_PROTO=ansi", "COLORTERM=truecolor"), r.gpu...)
	tty, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: TermCols, Rows: TermRows})
	if err != nil {
		return fmt.Errorf("cannot start %s: %w", r.tools.tela, err)
	}
	defer tty.Close()
	exited := make(chan struct{})
	go func() {
		select {
		case <-exited:
			return
		case <-r.ctx.Done():
		}
		// pty.Start makes the child a session leader, so -pid reaches ffmpeg too.
		syscall.Kill(-cmd.Process.Pid, syscall.SIGINT)
		select {
		case <-exited:
		case <-time.After(5 * time.Second):
			syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
	}()

	base := r.done
	buf := make([]byte, 32<<10)
	tailText := ""
	written := 0
	for {
		n, rerr := tty.Read(buf)
		if n > 0 {
			chunk := append([]byte(nil), buf[:n]...)
			if written < maxLog {
				r.log.Write(chunk)
				written += n
			}
			r.m.mu.Lock()
			r.m.publish(Event{ID: r.job.ID, Log: chunk})
			r.m.mu.Unlock()
			tailText += string(chunk)
			if len(tailText) > 64<<10 {
				tailText = tailText[len(tailText)-32<<10:]
			}
			if found := stepRe.FindAllStringSubmatch(Strip(tailText), -1); found != nil {
				last := found[len(found)-1]
				step, _ := strconv.Atoi(last[1])
				steps, _ := strconv.Atoi(last[2])
				if steps > 0 {
					// The HUD shows the step in progress, so count finished ones.
					r.advanceTo(base + cost*float64(max(step-1, 0))/float64(steps))
				}
			}
		}
		if rerr != nil {
			break
		}
	}
	err = cmd.Wait()
	close(exited)
	if r.ctx.Err() != nil {
		return r.ctx.Err()
	}
	if err != nil {
		msg := failureReason(Strip(tailText), err)
		if strings.Contains(strings.ToLower(tailText), "out of memory") {
			msg += oomHint
		}
		return errors.New(msg)
	}
	r.advanceTo(base + cost)
	return nil
}

// upscalerSpec is the --upscaler value: the checkpoint and VAE by path, the scale
// and the model's own knobs.
func (r *runner) upscalerSpec() string {
	o := r.opts
	up := Upscalers[o.UpModel]
	spec := []string{r.tools.ckpt, "x2", "vae=" + r.tools.vae}
	if o.Seed != "" {
		spec = append(spec, "seed="+o.Seed)
	}
	if up.Family == "relayvsr" {
		if d, err := strconv.ParseFloat(o.Detail, 64); err == nil && d != 1 {
			spec = append(spec, "detail="+strconv.FormatFloat(d, 'f', -1, 64))
		}
	} else {
		if o.ColorFix != "" && o.ColorFix != "lab" {
			spec = append(spec, "color-fix="+o.ColorFix)
		}
		if o.Batch > 0 {
			spec = append(spec, "batch="+strconv.Itoa(o.Batch))
		}
		if o.Overlap > 0 {
			spec = append(spec, "overlap="+strconv.Itoa(o.Overlap))
		}
		if n, err := strconv.Atoi(o.Tile); err == nil && n > 0 {
			spec = append(spec, "tile="+strconv.Itoa(n))
		}
	}
	return strings.Join(spec, ":")
}

// finish writes the result from an upscaled file: scaled to the exact target when
// the passes landed elsewhere, and without audio when asked.
func (r *runner) finish(src, dst string, pl Plan, image bool) error {
	o := r.opts
	args := []string{"-v", "error", "-y", "-i", src}
	if pl.Fit {
		args = append(args, "-vf", fmt.Sprintf("scale=%d:%d:flags=lanczos", pl.OutW, pl.OutH))
	}
	switch {
	case image:
	case pl.Fit:
		args = append(args, "-map", "0:v:0")
		if o.KeepAudio {
			args = append(args, "-map", "0:a?", "-c:a", "copy")
		}
		args = append(args, "-c:v", "libx264", "-preset", o.Preset, "-crf", o.CRF, "-pix_fmt", "yuv420p", "-movflags", "+faststart")
	default:
		args = append(args, "-map", "0:v:0", "-c:v", "copy", "-movflags", "+faststart")
		if o.KeepAudio {
			args = append(args, "-map", "0:a?", "-c:a", "copy")
		}
	}
	return r.run(r.tools.ffmpeg, append(args, dst)...)
}

// interpolateClip unpacks a clip into frames, runs RIFE and encodes the result,
// with the audio of the original.
func (r *runner) interpolateClip(clip, original string, media, cm Media, pl Plan, dst string) error {
	r.stage("extract")
	frames := filepath.Join(r.work, "f0")
	if err := os.MkdirAll(frames, 0o700); err != nil {
		return err
	}
	if err := r.run(r.tools.ffmpeg, "-v", "error", "-y", "-i", clip, "-an", "-fps_mode", "passthrough",
		"-pix_fmt", "rgb24", "-compression_level", "1", filepath.Join(frames, "%06d.png")); err != nil {
		return err
	}
	n := countFiles(frames)
	if n == 0 {
		return fmt.Errorf("no frames could be read from the source / 无法从来源读出画面")
	}
	if n != pl.FramesIn {
		media.Frames = n
		var err error
		if pl, err = makePlan(media, r.opts); err != nil {
			return err
		}
		pl.Fit = cm.W != pl.OutW || cm.H != pl.OutH
	}
	r.advance(costIO(n, cm.W, cm.H))
	next := filepath.Join(r.work, "fi")
	if err := os.MkdirAll(next, 0o700); err != nil {
		return err
	}
	if err := r.interpolate(frames, next, pl.FramesOut, cm.W, cm.H); err != nil {
		return err
	}
	os.RemoveAll(frames)

	r.stage("encode")
	r.say("encoding %d frames at %s fps", pl.FramesOut, pl.RateOut)
	// The frames came out of the clip, with its color matrix, not the original's.
	enc := media
	enc.Matrix = cm.Matrix
	if err := r.encode(filepath.Join(next, "%08d.png"), original, enc, pl, dst); err != nil {
		return err
	}
	r.advance(costIO(pl.FramesOut, pl.OutW, pl.OutH))
	return nil
}

// interpolate runs RIFE for the whole clip, polling the output folder for progress.
func (r *runner) interpolate(in, out string, target, w, h int) error {
	r.stage("interpolate")
	r.say("interpolating to %d frames", target)
	args := []string{"-i", in, "-o", out, "-m", r.tools.rifeModel, "-n", strconv.Itoa(target), "-g", r.opts.GPU}
	if r.opts.UHD {
		args = append(args, "-u")
	}
	if r.opts.TTA {
		args = append(args, "-x")
	}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		seen := 0
		for {
			select {
			case <-stop:
				return
			case <-time.After(700 * time.Millisecond):
			}
			if c := min(countFiles(out), target); c > seen {
				r.advance(costRife(c-seen, w, h))
				seen = c
			}
		}
	}()
	err := r.run(r.tools.rife, args...)
	close(stop)
	wg.Wait()
	if err != nil {
		return err
	}
	if got := countFiles(out); got != target {
		return fmt.Errorf("the interpolator returned %d frames, expected %d / 补帧程序返回了 %d 帧，应为 %d 帧", got, target, got, target)
	}
	return nil
}

func (r *runner) encode(pattern, input string, m Media, pl Plan, dst string) error {
	o := r.opts
	args := []string{"-v", "error", "-y", "-framerate", pl.RateOut, "-i", pattern}
	audio := o.KeepAudio && m.AudioCodec != ""
	if audio {
		args = append(args, "-i", input)
	}
	args = append(args, "-map", "0:v:0")
	if audio {
		codec := []string{"-c:a", "aac", "-b:a", "192k"}
		switch m.AudioCodec {
		case "aac", "mp3", "ac3", "eac3":
			codec = []string{"-c:a", "copy"}
		}
		args = append(args, "-map", "1:a:0")
		args = append(args, codec...)
	}
	var filters []string
	if pl.Fit {
		filters = append(filters, fmt.Sprintf("scale=%d:%d:flags=lanczos", pl.OutW, pl.OutH))
	} else if pl.OutW%2 == 1 || pl.OutH%2 == 1 {
		filters = append(filters, "scale=trunc(iw/2)*2:trunc(ih/2)*2")
	}
	// Frames were decoded with the source's own matrix; write them back the same way.
	if m.Matrix == "bt709" {
		filters = append(filters, "scale=out_color_matrix=bt709:out_range=tv")
		args = append(args, "-colorspace", "bt709", "-color_primaries", "bt709", "-color_trc", "bt709")
	}
	if len(filters) > 0 {
		args = append(args, "-vf", strings.Join(filters, ","))
	}
	args = append(args, "-c:v", "libx264", "-preset", o.Preset, "-crf", o.CRF, "-pix_fmt", "yuv420p", "-movflags", "+faststart", dst)
	return r.run(r.tools.ffmpeg, args...)
}

func parseAudio(raw []byte) (string, error) {
	var pr probeJSON
	if err := json.Unmarshal(raw, &pr); err != nil {
		return "", err
	}
	for _, s := range pr.Streams {
		if s.Type == "audio" {
			return s.Codec, nil
		}
	}
	return "", nil
}
