//go:build unix

package jobs

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"teladeck/internal/schema"
)

var seedvr2Weights = map[string]string{
	"7b": "seedvr2_7b_int8_convrot.safetensors", "7b-sharp": "seedvr2_7b_sharp_int8_convrot.safetensors",
	"3b": "seedvr2_3b_int8_convrot.safetensors",
}

const seedvr2VAE = "seedvr2_ema_vae_fp16.safetensors"

type tools struct{ ffmpeg, ffprobe, sdcli, rife, dit, vae, rifeModel string }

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
		if t.sdcli = m.cfg.SDCli(); t.sdcli == "" {
			add("sd-cli (stable-diffusion.cpp) was not found; set TELADECK_SDCLI or place it in "+m.cfg.Tools(),
				"未找到 sd-cli（stable-diffusion.cpp）；请设置 TELADECK_SDCLI，或放到 "+m.cfg.Tools())
		}
		name, ok := seedvr2Weights[o.UpModel]
		if !ok {
			add("unknown upscaler model "+o.UpModel, "未知的放大模型 "+o.UpModel)
		} else if t.dit = m.cfg.SeedVR2File("diffusion_models", name); t.dit == "" {
			add("SeedVR2 weights "+name+" are missing; download them on the Models page", "缺少 SeedVR2 权重 "+name+"，请在模型页下载")
		}
		if t.vae = m.cfg.SeedVR2File("vae", seedvr2VAE); t.vae == "" {
			add("SeedVR2 weights "+seedvr2VAE+" are missing; download them on the Models page", "缺少 SeedVR2 权重 "+seedvr2VAE+"，请在模型页下载")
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
		msg += " — 显存不足：请降低放大目标、时间窗口，或关闭其他占用显存的程序 / out of GPU memory: lower the target size or window, or close other GPU programs"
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

func (r *runner) advance(cost float64) {
	r.done += cost
	pct := min(int(100*r.done/max(r.total, 1)), 99)
	r.m.update(r.job.ID, false, func(j *Job) { j.Progress = pct })
}

// run executes a tool, killing its process group on cancellation.
func (r *runner) run(name string, args ...string) error {
	r.say("$ %s %s", filepath.Base(name), strings.Join(args, " "))
	cmd := exec.Command(name, args...)
	cmd.Dir = r.work
	cmd.Env = append(r.m.cfg.Environ(), r.gpu...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var out tail
	cmd.Stdout, cmd.Stderr = &out, &out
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

// runEnhance performs an enhance job: extract, upscale, interpolate, encode.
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
	// Frames are large; never leave them behind, whatever happens.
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

	// Extract.
	r.stage("extract")
	cur := filepath.Join(r.work, "f0")
	if err := os.MkdirAll(cur, 0o700); err != nil {
		return err
	}
	plan, err := makePlan(media, o)
	if err != nil {
		return err
	}
	need := diskNeeded(media, plan)
	if free, err := freeBytes(dir); err == nil && free < need {
		return bilingual(fmt.Sprintf("not enough disk space: about %s needed, %s free", gib(need), gib(free)),
			fmt.Sprintf("磁盘空间不足：约需 %s，可用 %s", gib(need), gib(free)))
	}
	if err := r.run(r.tools.ffmpeg, "-v", "error", "-y", "-i", input, "-an", "-fps_mode", "passthrough",
		"-pix_fmt", "rgb24", "-compression_level", "1", filepath.Join(cur, "%06d.png")); err != nil {
		return err
	}
	n := countFiles(cur)
	if n == 0 {
		return fmt.Errorf("no frames could be read from the source / 无法从来源读出画面")
	}
	if n != media.Frames {
		media.Frames = n
		if plan, err = makePlan(media, o); err != nil {
			return err
		}
	}

	// Progress is weighted by the work each stage does.
	w, h := media.W, media.H
	r.total = costIO(n, w, h) * 2
	for _, p := range plan.Passes {
		r.total += costUpscale(n, p.W, p.H)
	}
	if plan.FramesOut != n {
		r.total += costRife(plan.FramesOut, plan.OutW, plan.OutH)
	}
	r.advance(costIO(n, w, h))

	for i, p := range plan.Passes {
		next := filepath.Join(r.work, fmt.Sprintf("f%d", i+1))
		if err := os.MkdirAll(next, 0o700); err != nil {
			return err
		}
		if err := r.upscale(cur, next, n, w, h, p, i+1, len(plan.Passes)); err != nil {
			return err
		}
		os.RemoveAll(cur)
		cur, w, h = next, p.W, p.H
	}

	pattern := filepath.Join(cur, "%06d.png")
	if plan.FramesOut != n {
		next := filepath.Join(r.work, "fi")
		if err := os.MkdirAll(next, 0o700); err != nil {
			return err
		}
		if err := r.interpolate(cur, next, plan.FramesOut, w, h); err != nil {
			return err
		}
		os.RemoveAll(cur)
		cur, pattern = next, filepath.Join(next, "%08d.png")
	}

	r.stage("encode")
	r.say("encoding %d frames at %s fps", plan.FramesOut, plan.RateOut)
	if image {
		return os.Rename(filepath.Join(cur, "000001.png"), filepath.Join(out, "result.png"))
	}
	if err := r.encode(pattern, input, media, plan, filepath.Join(out, "result.mp4")); err != nil {
		return err
	}
	r.advance(costIO(plan.FramesOut, plan.OutW, plan.OutH))
	return nil
}

func linkOrCopy(src, dst string) error {
	if err := os.Link(src, dst); err == nil {
		return nil
	}
	b, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, b, 0o600)
}

// upscale runs SeedVR2 over a folder of frames in chunks and writes the result
// frames, blending any overlap between chunks linearly.
func (r *runner) upscale(in, out string, n, inW, inH int, pass Pass, k, passes int) error {
	o := r.opts
	script := filepath.Join(r.dir, fmt.Sprintf("upscale-%d.dgl", k))
	if err := os.WriteFile(script, []byte(scriptFor(o, pass.W, pass.H)), 0o600); err != nil {
		return err
	}
	list := chunks(n, chunkSize(o, inW, inH), o.Overlap)
	r.say("upscale pass %d/%d: %dx%d → %dx%d, %d frames in %d runs", k, passes, inW, inH, pass.W, pass.H, n, len(list))
	frame := func(dir string, i int) string { return filepath.Join(dir, fmt.Sprintf("%06d.png", i)) }
	var prev Chunk
	var prevDir string
	written := 0
	for ci, c := range list {
		r.stage(fmt.Sprintf("upscale:%d/%d:%d/%d", k, passes, ci+1, len(list)))
		src := filepath.Join(r.work, "chunk-in")
		os.RemoveAll(src)
		if err := os.MkdirAll(src, 0o700); err != nil {
			return err
		}
		for i := 0; i < c.N; i++ {
			if err := linkOrCopy(frame(in, c.Start+i+1), frame(src, i+1)); err != nil {
				return err
			}
		}
		avi := filepath.Join(r.work, "chunk.avi")
		os.Remove(avi)
		if err := r.run(r.tools.sdcli, "-M", "dgl", "--script", script,
			"--dgl-arg", "dit_path="+r.tools.dit, "--dgl-arg", "vae_path="+r.tools.vae,
			"--dgl-arg", "input_path="+src, "--dgl-arg", "output_path="+avi,
			"--dgl-arg", "window_size="+strconv.Itoa(o.Window), "--dgl-arg", "seed="+o.Seed,
			"--dgl-arg", "out_w="+strconv.Itoa(pass.W), "--dgl-arg", "out_h="+strconv.Itoa(pass.H)); err != nil {
			return err
		}
		cdir := filepath.Join(r.work, fmt.Sprintf("c%d-%d", k, ci))
		if err := os.MkdirAll(cdir, 0o700); err != nil {
			return err
		}
		if err := r.run(r.tools.ffmpeg, "-v", "error", "-y", "-i", avi, "-compression_level", "1", filepath.Join(cdir, "%06d.png")); err != nil {
			return err
		}
		os.Remove(avi)
		os.RemoveAll(src)
		// ffmpeg numbers from 1; a result of the wrong length would shift every later frame.
		if got := countFiles(cdir); got != c.N {
			return fmt.Errorf("the upscaler returned %d frames, expected %d / 放大程序返回了 %d 帧，应为 %d 帧", got, c.N, got, c.N)
		}
		if ci > 0 {
			for g := written; g < c.Start; g++ {
				if err := os.Rename(frame(prevDir, g-prev.Start+1), frame(out, g+1)); err != nil {
					return err
				}
			}
			overlap := prev.End() - c.Start
			for g := c.Start; g < prev.End(); g++ {
				t := float64(g-c.Start+1) / float64(overlap+1)
				if err := blend(frame(prevDir, g-prev.Start+1), frame(cdir, g-c.Start+1), frame(out, g+1), t); err != nil {
					return err
				}
			}
			written = prev.End()
			os.RemoveAll(prevDir)
		}
		prev, prevDir = c, cdir
		r.advance(costUpscale(c.N, pass.W, pass.H))
	}
	for g := written; g < prev.End(); g++ {
		if err := os.Rename(frame(prevDir, g-prev.Start+1), frame(out, g+1)); err != nil {
			return err
		}
	}
	os.RemoveAll(prevDir)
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
	if pl.OutW%2 == 1 || pl.OutH%2 == 1 {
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
