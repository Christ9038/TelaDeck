// Package jobs runs tela work one job at a time and persists the results.
package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"teladeck/internal/config"
	"teladeck/internal/schema"
)

const (
	Queued    = "queued"
	Running   = "running"
	Completed = "completed"
	Failed    = "failed"
	Canceled  = "canceled"
)

type Job struct {
	ID       string   `json:"id"`
	Request  Request  `json:"request"`
	Status   string   `json:"status"`
	Executor string   `json:"executor,omitempty"` // cli | resident
	Progress int      `json:"progress"`
	Step     int      `json:"step"`
	Stage    string   `json:"stage,omitempty"` // enhance jobs: extract | upscale:pass/passes:run/runs | interpolate | encode
	Steps    int      `json:"steps"`
	Created  int64    `json:"created"`
	Started  int64    `json:"started,omitempty"`
	Finished int64    `json:"finished,omitempty"`
	Error    string   `json:"error,omitempty"`
	Command  []string `json:"command,omitempty"`
	Outputs  []string `json:"outputs"`
	Source   string   `json:"source,omitempty"` // ui | v1
}

func (j Job) Done() bool { return j.Status == Completed || j.Status == Failed || j.Status == Canceled }

// Event is pushed to live subscribers: either a job update or raw terminal bytes.
type Event struct {
	Job *Job   `json:"job,omitempty"`
	ID  string `json:"id"`
	Log []byte `json:"log,omitempty"`
}

// Executor can take a job over from the CLI (resident mode).
type Executor interface {
	Accepts(Request) bool
	Run(ctx context.Context, j Job, dir string, progress func(int)) error
	Release()
	Restart()
}

type Manager struct {
	cfg      *config.Config
	resident Executor

	mu     sync.Mutex
	jobs   map[string]*Job
	queue  []string
	cancel map[string]context.CancelFunc
	subs   map[chan Event]struct{}
	wake   chan struct{}
	seq    int

	// Version is stamped into the notes carried by results.
	Version string
}

func NewManager(cfg *config.Config, resident Executor) (*Manager, error) {
	m := &Manager{cfg: cfg, resident: resident, jobs: map[string]*Job{}, cancel: map[string]context.CancelFunc{},
		subs: map[chan Event]struct{}{}, wake: make(chan struct{}, 1)}
	entries, err := os.ReadDir(cfg.Jobs())
	if err != nil {
		return nil, err
	}
	for _, e := range entries {
		b, err := os.ReadFile(filepath.Join(cfg.Jobs(), e.Name(), "job.json"))
		if err != nil {
			continue
		}
		var j Job
		if json.Unmarshal(b, &j) != nil || j.ID != e.Name() {
			continue
		}
		if j.Status == Running {
			j.Status, j.Error, j.Finished = Failed, "interrupted by a TelaDeck restart", time.Now().Unix()
			m.save(&j)
		}
		m.jobs[j.ID] = &j
		if j.Status == Queued {
			m.queue = append(m.queue, j.ID)
		}
	}
	sort.Strings(m.queue)
	return m, nil
}

func (m *Manager) Dir(id string) string { return filepath.Join(m.cfg.Jobs(), id) }

func (m *Manager) save(j *Job) {
	b, err := json.MarshalIndent(j, "", "  ")
	if err != nil {
		return
	}
	path := filepath.Join(m.Dir(j.ID), "job.json")
	if os.WriteFile(path+".tmp", b, 0o600) == nil {
		os.Rename(path+".tmp", path)
	}
}

// publish must be called with m.mu held. Slow subscribers drop events.
func (m *Manager) publish(ev Event) {
	for ch := range m.subs {
		select {
		case ch <- ev:
		default:
		}
	}
}

func (m *Manager) Subscribe() (<-chan Event, func()) {
	ch := make(chan Event, 256)
	m.mu.Lock()
	m.subs[ch] = struct{}{}
	m.mu.Unlock()
	return ch, func() {
		m.mu.Lock()
		delete(m.subs, ch)
		m.mu.Unlock()
	}
}

func (m *Manager) update(id string, persist bool, fn func(*Job)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	j := m.jobs[id]
	if j == nil {
		return
	}
	fn(j)
	if persist {
		m.save(j)
	}
	cp := *j
	m.publish(Event{ID: id, Job: &cp})
}

// Submit validates and queues a request.
func (m *Manager) Submit(r Request, source string) (Job, error) {
	if r.Params == nil {
		r.Params = schema.Params{}
	}
	if err := Validate(m.cfg, r); err != nil {
		return Job{}, err
	}
	fixSeed(&r)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.seq++
	// Time-ordered IDs keep the persisted queue in submission order.
	id := time.Now().UTC().Format("20060102-150405") + "-" + strconv.Itoa(1000+m.seq%9000) + "-" + config.RandomHex(3)
	if err := os.MkdirAll(m.Dir(id), 0o700); err != nil {
		return Job{}, err
	}
	j := &Job{ID: id, Request: r, Status: Queued, Created: time.Now().Unix(), Outputs: []string{}, Source: source}
	m.jobs[id] = j
	m.queue = append(m.queue, id)
	m.save(j)
	cp := *j
	m.publish(Event{ID: id, Job: &cp})
	select {
	case m.wake <- struct{}{}:
	default:
	}
	return cp, nil
}

func (m *Manager) Get(id string) (Job, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	j := m.jobs[id]
	if j == nil {
		return Job{}, false
	}
	return *j, true
}

// List returns jobs newest first.
func (m *Manager) List() []Job {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]Job, 0, len(m.jobs))
	for _, j := range m.jobs {
		out = append(out, *j)
	}
	sort.Slice(out, func(a, b int) bool { return out[a].ID > out[b].ID })
	return out
}

func (m *Manager) Counts() (queued, running int) {
	for _, j := range m.List() {
		switch j.Status {
		case Queued:
			queued++
		case Running:
			running++
		}
	}
	return
}

func (m *Manager) Cancel(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	j := m.jobs[id]
	if j == nil || j.Done() {
		return false
	}
	if j.Status == Queued {
		j.Status, j.Finished = Canceled, time.Now().Unix()
		m.save(j)
		cp := *j
		m.publish(Event{ID: id, Job: &cp})
		return true
	}
	if cancel := m.cancel[id]; cancel != nil {
		cancel()
	}
	return true
}

// Delete removes a finished or queued job together with its files.
func (m *Manager) Delete(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	j := m.jobs[id]
	if j == nil {
		return fs.ErrNotExist
	}
	if j.Status == Running {
		return errors.New("cannot delete a running job; cancel it first")
	}
	delete(m.jobs, id)
	return os.RemoveAll(m.Dir(id))
}

func (m *Manager) next() (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for len(m.queue) > 0 {
		id := m.queue[0]
		m.queue = m.queue[1:]
		if j := m.jobs[id]; j != nil && j.Status == Queued {
			return id, true
		}
	}
	return "", false
}

// Run is the single GPU worker.
func (m *Manager) Run(ctx context.Context) {
	for ctx.Err() == nil {
		id, ok := m.next()
		if !ok {
			select {
			case <-ctx.Done():
				return
			case <-m.wake:
			}
			continue
		}
		m.execute(ctx, id)
	}
}

func (m *Manager) execute(parent context.Context, id string) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	job, ok := m.Get(id)
	if !ok {
		return
	}
	m.mu.Lock()
	m.cancel[id] = cancel
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		delete(m.cancel, id)
		m.mu.Unlock()
	}()

	enhance := job.Request.Type == "enhance"
	useResident := !enhance && m.resident != nil && m.resident.Accepts(job.Request)
	started := false
	m.update(id, true, func(j *Job) {
		if j.Status != Queued {
			return // canceled between dequeue and start
		}
		started = true
		j.Status, j.Started = Running, time.Now().Unix()
		j.Executor = map[bool]string{true: "resident", false: "cli"}[useResident]
	})
	if !started {
		return
	}
	dir := m.Dir(id)
	var err error
	if useResident {
		job.Status = Running
		err = m.resident.Run(ctx, job, dir, func(pct int) {
			m.update(id, false, func(j *Job) { j.Progress = pct })
		})
		if ctx.Err() != nil {
			m.resident.Restart() // serve has no cancel endpoint
		}
	} else {
		if m.resident != nil && job.Request.Type != "pull" {
			m.resident.Release() // free the GPU for this job; a download does not need it
		}
		if enhance {
			err = m.runEnhance(ctx, job, dir)
		} else {
			err = m.runCLI(ctx, job, dir)
		}
	}
	outputs := collect(filepath.Join(dir, "out"))
	if err == nil && ctx.Err() == nil {
		m.embedRecipe(job, outputs)
	}
	m.update(id, true, func(j *Job) {
		j.Outputs, j.Finished, j.Stage = outputs, time.Now().Unix(), ""
		switch {
		case parent.Err() != nil:
			j.Status, j.Error = Failed, "TelaDeck stopped"
		case ctx.Err() != nil:
			j.Status = Canceled
		case err != nil:
			j.Status, j.Error = Failed, err.Error()
		default:
			j.Status, j.Progress = Completed, 100
		}
	})
}

func collect(dir string) []string {
	out := []string{}
	filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && !strings.HasPrefix(d.Name(), ".") {
			if st, e := d.Info(); e == nil && st.Size() > 0 {
				out = append(out, path)
			}
		}
		return nil
	})
	return out
}

var (
	ansi   = regexp.MustCompile(`\x1b(\[[0-9;?]*[ -/]*[@-~]|_[^\x1b]*\x1b\\|\][^\x07]*\x07)`)
	stepRe = regexp.MustCompile(`step (\d+)/(\d+)`)
)

// Strip removes terminal escape sequences.
func Strip(s string) string { return ansi.ReplaceAllString(s, "") }
