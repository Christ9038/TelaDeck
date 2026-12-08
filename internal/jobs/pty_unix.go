//go:build unix

package jobs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/creack/pty"
)

const (
	TermCols = 110
	TermRows = 40
	maxLog   = 32 << 20
)

// runCLI runs tela under a pseudo terminal so its live HUD renders.
func (m *Manager) runCLI(ctx context.Context, job Job, dir string) error {
	log, err := os.OpenFile(filepath.Join(dir, "log"), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer log.Close()
	params, notes, err := fixLoras(m.cfg, job.Request.Params)
	if err != nil {
		return err
	}
	for _, n := range notes {
		line := []byte(n + "\r\n")
		log.Write(line)
		m.mu.Lock()
		m.publish(Event{ID: job.ID, Log: line})
		m.mu.Unlock()
	}
	req := job.Request
	req.Params = params
	argv, err := Build(m.cfg, req, dir)
	if err != nil {
		return err
	}
	m.update(job.ID, true, func(j *Job) { j.Command = append([]string{"tela"}, argv...) })

	cmd := exec.Command(m.cfg.TelaBin, argv...)
	cmd.Dir = dir
	cmd.Env = m.cfg.Environ("TERM=xterm-256color", "TELA_PREVIEW_PROTO=ansi", "COLORTERM=truecolor")
	tty, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: TermCols, Rows: TermRows})
	if err != nil {
		return fmt.Errorf("cannot start %s: %w", m.cfg.TelaBin, err)
	}
	defer tty.Close()

	exited := make(chan struct{})
	go func() {
		select {
		case <-exited:
			return
		case <-ctx.Done():
		}
		// pty.Start makes the child a session leader, so -pid reaches ffmpeg too.
		syscall.Kill(-cmd.Process.Pid, syscall.SIGINT)
		select {
		case <-exited:
		case <-time.After(5 * time.Second):
			syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
	}()

	buf := make([]byte, 32<<10)
	tail := ""
	written := 0
	for {
		n, rerr := tty.Read(buf)
		if n > 0 {
			chunk := append([]byte(nil), buf[:n]...)
			if written < maxLog {
				log.Write(chunk)
				written += n
			}
			m.mu.Lock()
			m.publish(Event{ID: job.ID, Log: chunk})
			m.mu.Unlock()
			tail += string(chunk)
			if len(tail) > 64<<10 {
				tail = tail[len(tail)-32<<10:]
			}
			if found := stepRe.FindAllStringSubmatch(Strip(tail), -1); found != nil {
				last := found[len(found)-1]
				step, _ := strconv.Atoi(last[1])
				steps, _ := strconv.Atoi(last[2])
				if cur, _ := m.Get(job.ID); steps > 0 && (cur.Step != step || cur.Steps != steps) {
					m.update(job.ID, false, func(j *Job) {
						// The HUD shows the step in progress, so count finished ones.
						j.Step, j.Steps, j.Progress = step, steps, 10+80*max(step-1, 0)/steps
					})
				}
			}
		}
		if rerr != nil {
			break
		}
	}
	err = cmd.Wait()
	close(exited)
	if err == nil {
		return nil
	}
	return errors.New(failureReason(Strip(tail), err))
}

// failureReason prefers tela's own "tela: <message>" line.
func failureReason(out string, err error) string {
	lines := strings.FieldsFunc(out, func(r rune) bool { return r == '\n' || r == '\r' })
	for i := len(lines) - 1; i >= 0; i-- {
		if at := strings.Index(lines[i], "tela: "); at >= 0 {
			return strings.TrimSpace(lines[i][at+6:])
		}
	}
	return err.Error()
}
