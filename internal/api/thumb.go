package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"

	"teladeck/internal/files"
	"teladeck/internal/schema"
)

// thumb serves the first frame of a video as a small JPEG, made once by ffmpeg
// and kept under the data folder. It lets pickers show videos without the
// browser fetching and decoding each one.
func (s *Server) thumb(w http.ResponseWriter, r *http.Request) {
	path, err := files.Check(s.Cfg, r.URL.Query().Get("path"))
	if err != nil {
		fail(w, 403, err)
		return
	}
	if schema.MediaKind(path) != "video" {
		fail(w, 400, schema.Errf("not a video", "不是视频"))
		return
	}
	st, err := os.Stat(path)
	if err != nil {
		fail(w, 404, err)
		return
	}
	sum := sha256.Sum256([]byte(path + "|" + strconv.FormatInt(st.Size(), 10) + "|" + strconv.FormatInt(st.ModTime().UnixNano(), 10)))
	dir := filepath.Join(s.Cfg.DataDir, "thumbs")
	cached := filepath.Join(dir, hex.EncodeToString(sum[:12])+".jpg")
	if _, err := os.Stat(cached); err != nil {
		ffmpeg := s.Cfg.FFmpeg()
		if ffmpeg == "" {
			fail(w, 501, schema.Errf("ffmpeg is not installed", "没有安装 ffmpeg"))
			return
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			fail(w, 500, err)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		tmp := cached + ".tmp.jpg"
		defer os.Remove(tmp)
		args := []string{"-v", "error", "-y", "-ss", "0.1"}
		filter := "scale=-2:240"
		// A thumbnail is a JPEG: put a transparent matte on gray, or what was cut
		// away comes back. Only libvpx's own decoder returns VP9 alpha.
		if filepath.Base(path) == "result_transparent.webm" {
			args = append(args, "-c:v", "libvpx-vp9")
			filter += ",format=rgba,split[a][b];[a]drawbox=c=0xcccccc:t=fill:replace=1[bg];[bg][b]overlay=format=rgb"
		}
		args = append(args, "-i", path, "-frames:v", "1", "-vf", filter, "-q:v", "4", tmp)
		out, err := exec.CommandContext(ctx, ffmpeg, args...).CombinedOutput()
		if err != nil {
			fail(w, 500, schema.Errf("could not read a frame: %s", "无法读取画面：%s", string(out)))
			return
		}
		if err := os.Rename(tmp, cached); err != nil {
			fail(w, 500, err)
			return
		}
	}
	w.Header().Set("Cache-Control", "private, max-age=86400")
	http.ServeFile(w, r, cached)
}
