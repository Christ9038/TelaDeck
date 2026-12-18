// Package matte cuts the foreground out of a video or a picture with BiRefNet
// and writes it over a flat color, with transparency, or both. TelaDeck runs it
// as a child process of itself, so a crash in the GPU libraries cannot take the
// server down.
package matte

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"teladeck/internal/matte/ort"
)

// Command is the hidden first argument that turns teladeck into the matting worker.
const Command = "__matte"

// Side is the square size BiRefNet works at.
const Side = 1024

// The outputs a request may ask for.
const (
	Green  = "green"
	WebM   = "webm"
	ProRes = "prores"
)

// Options describes one run.
type Options struct {
	Library, Model, FFmpeg string
	Input, Dir             string
	W, H                   int
	Rate                   string // frames per second, as a fraction
	Frames                 int
	Image                  bool
	Outputs                []string
	Background             string // #RRGGBB
	Audio                  bool
	CRF, Preset            string // of the green MP4
}

// Args is the command line Main reads back.
func (o Options) Args() []string {
	a := []string{Command, "-ort", o.Library, "-model", o.Model, "-ffmpeg", o.FFmpeg, "-in", o.Input, "-dir", o.Dir,
		"-width", fmt.Sprint(o.W), "-height", fmt.Sprint(o.H), "-rate", o.Rate, "-frames", fmt.Sprint(o.Frames),
		"-outputs", strings.Join(o.Outputs, ","), "-bg", o.Background, "-crf", o.CRF, "-preset", o.Preset}
	if o.Image {
		a = append(a, "-image")
	}
	if o.Audio {
		a = append(a, "-audio")
	}
	return a
}

// Main is the worker process. args follow Command.
func Main(args []string) int {
	var o Options
	var outputs string
	f := flag.NewFlagSet(Command, flag.ContinueOnError)
	f.StringVar(&o.Library, "ort", "", "")
	f.StringVar(&o.Model, "model", "", "")
	f.StringVar(&o.FFmpeg, "ffmpeg", "ffmpeg", "")
	f.StringVar(&o.Input, "in", "", "")
	f.StringVar(&o.Dir, "dir", "", "")
	f.IntVar(&o.W, "width", 0, "")
	f.IntVar(&o.H, "height", 0, "")
	f.StringVar(&o.Rate, "rate", "24/1", "")
	f.IntVar(&o.Frames, "frames", 0, "")
	f.StringVar(&outputs, "outputs", Green, "")
	f.StringVar(&o.Background, "bg", "#00FF00", "")
	f.StringVar(&o.CRF, "crf", "16", "")
	f.StringVar(&o.Preset, "preset", "medium", "")
	f.BoolVar(&o.Image, "image", false, "")
	f.BoolVar(&o.Audio, "audio", false, "")
	if f.Parse(args) != nil {
		return 2
	}
	o.Outputs = strings.Split(outputs, ",")
	session, err := ort.Open(o.Library, o.Model)
	if err == nil {
		err = Process(o, session.Run, os.Stdout)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		return 1
	}
	return 0
}

// Infer runs the model on one normalized NCHW frame and returns its logits.
type Infer func(ort.Tensor) (ort.Tensor, error)

var (
	mean = [3]float32{0.485, 0.456, 0.406}
	std  = [3]float32{0.229, 0.224, 0.225}
)

// Process mattes every frame and encodes the outputs, reporting "frame N/M" lines.
func Process(o Options, infer Infer, progress io.Writer) error {
	if o.W < 2 || o.H < 2 {
		return errors.New("the source size is unknown")
	}
	dec := exec.Command(o.FFmpeg, "-v", "error", "-i", o.Input, "-map", "0:v:0", "-fps_mode", "passthrough",
		"-vf", fmt.Sprintf("scale=%d:%d:flags=bicubic", Side, Side), "-f", "rawvideo", "-pix_fmt", "rgb24", "-")
	enc := exec.Command(o.FFmpeg, o.encodeArgs()...)
	dec.Stderr, enc.Stderr = os.Stderr, os.Stderr
	frames, err := dec.StdoutPipe()
	if err != nil {
		return err
	}
	alpha, err := enc.StdinPipe()
	if err != nil {
		return err
	}
	if err := dec.Start(); err != nil {
		return err
	}
	defer func() { dec.Process.Kill(); dec.Wait() }()
	if err := enc.Start(); err != nil {
		return err
	}
	encoded := false
	defer func() {
		if !encoded {
			enc.Process.Kill()
			enc.Wait()
		}
	}()

	const pixels = Side * Side
	raw := make([]byte, pixels*3)
	in := ort.Tensor{Data: make([]float32, pixels*3), Shape: []int64{1, 3, Side, Side}}
	mask := make([]byte, pixels)
	r := bufio.NewReaderSize(frames, len(raw))
	n := 0
	for {
		if _, err := io.ReadFull(r, raw); err == io.EOF {
			break
		} else if err != nil {
			return fmt.Errorf("cannot read frame %d: %w", n+1, err)
		}
		for i := range pixels {
			for c := range 3 {
				in.Data[c*pixels+i] = (float32(raw[i*3+c])/255 - mean[c]) / std[c]
			}
		}
		out, err := infer(in)
		if err != nil {
			return err
		}
		if len(out.Data) != pixels {
			return fmt.Errorf("the model returned %d values for %d pixels", len(out.Data), pixels)
		}
		for i, v := range out.Data {
			mask[i] = byte(255/(1+math.Exp(-float64(v))) + 0.5)
		}
		if _, err := alpha.Write(mask); err != nil {
			enc.Wait()
			encoded = true
			return fmt.Errorf("the encoder stopped: %w", err)
		}
		n++
		fmt.Fprintf(progress, "frame %d/%d\n", n, o.Frames)
	}
	if n == 0 {
		return errors.New("no frames could be read from the source")
	}
	alpha.Close()
	encoded = true
	if err := enc.Wait(); err != nil {
		return fmt.Errorf("encoding failed: %w", err)
	}
	return nil
}

// encodeArgs builds one ffmpeg run that lays the masks (on stdin) over the
// source and writes every output asked for.
func (o Options) encodeArgs() []string {
	rate := o.Rate
	if o.Image {
		rate = "1"
	}
	args := []string{"-v", "error", "-y", "-i", o.Input, "-f", "rawvideo", "-pix_fmt", "gray",
		"-s", fmt.Sprintf("%dx%d", Side, Side), "-r", rate, "-i", "-"}

	green := slices.Contains(o.Outputs, Green)
	webm := slices.Contains(o.Outputs, WebM)
	prores := slices.Contains(o.Outputs, ProRes)
	// A picture has one transparent form, whichever format was picked.
	if o.Image && (webm || prores) {
		webm, prores = true, false
	}
	var want []string
	if green {
		want = append(want, "g")
	}
	if webm {
		want = append(want, "w")
	}
	if prores {
		want = append(want, "p")
	}

	// Both inputs are retimed by frame number, so no frame can drift apart from its mask.
	graph := []string{
		fmt.Sprintf("[0:v:0]setpts=N/(%s)/TB,format=rgba[c]", rate),
		fmt.Sprintf("[1:v]scale=%d:%d:flags=bicubic,setpts=N/(%s)/TB,format=gray[a]", o.W, o.H, rate),
		"[c][a]alphamerge[cut]",
	}
	split := "[cut]split=" + fmt.Sprint(len(want))
	for _, k := range want {
		split += "[" + k + "0]"
	}
	graph = append(graph, split)
	// yuv420 needs even sides.
	const even = "crop=trunc(iw/2)*2:trunc(ih/2)*2,"
	const bt709 = "scale=out_color_matrix=bt709:out_range=tv,"
	for _, k := range want {
		switch k {
		case "g":
			color := "0x" + strings.TrimPrefix(o.Background, "#")
			graph = append(graph, fmt.Sprintf("color=c=%s:s=%dx%d:r=%s,format=rgba[bg]", color, o.W, o.H, rate),
				"[bg][g0]overlay=shortest=1:format=rgb[o]")
			if o.Image {
				graph = append(graph, "[o]format=rgb24[g]")
			} else {
				graph = append(graph, "[o]"+even+bt709+"format=yuv420p[g]")
			}
		case "w":
			if o.Image {
				graph = append(graph, "[w0]format=rgba[w]")
			} else {
				graph = append(graph, "[w0]"+even+bt709+"format=yuva420p[w]")
			}
		case "p":
			graph = append(graph, "[p0]"+bt709+"format=yuva444p10le[p]")
		}
	}
	args = append(args, "-filter_complex", strings.Join(graph, ";"))

	tags := []string{"-colorspace", "bt709", "-color_primaries", "bt709", "-color_trc", "bt709"}
	output := func(label, name string, audio []string, codec ...string) {
		args = append(args, "-map", "["+label+"]")
		if o.Image {
			args = append(args, "-frames:v", "1", filepath.Join(o.Dir, name+".png"))
			return
		}
		if o.Audio {
			args = append(args, "-map", "0:a?")
			args = append(args, audio...)
		}
		args = append(args, codec...)
	}
	if green {
		output("g", "result_green", []string{"-c:a", "aac", "-b:a", "192k"},
			append(tags, "-c:v", "libx264", "-preset", o.Preset, "-crf", o.CRF, "-movflags", "+faststart",
				filepath.Join(o.Dir, "result_green.mp4"))...)
	}
	if webm {
		output("w", "result_transparent", []string{"-c:a", "libopus", "-b:a", "128k"},
			append(tags, "-c:v", "libvpx-vp9", "-b:v", "0", "-crf", "24", "-row-mt", "1", "-deadline", "good", "-cpu-used", "2",
				filepath.Join(o.Dir, "result_transparent.webm"))...)
	}
	if prores {
		output("p", "result_transparent", []string{"-c:a", "pcm_s16le"},
			append(tags, "-c:v", "prores_ks", "-profile:v", "4444", filepath.Join(o.Dir, "result_transparent.mov"))...)
	}
	return args
}
