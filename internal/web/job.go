package web

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/TheCacophonyProject/cac-helper-hat/internal/prog"
)

// Job is one run of something that programs a board. Only one runs at a time,
// because they all fight over the same cable.
type Job struct {
	ID       int       `json:"id"`
	Name     string    `json:"name"`
	Started  time.Time `json:"started"`
	Lines    []string  `json:"lines"`
	Progress float64   `json:"progress"`
	Running  bool      `json:"running"`
	Error    string    `json:"error"`
}

// Runner owns the currently running job and lets the browser watch it.
type Runner struct {
	mu      sync.Mutex
	job     Job
	cancel  context.CancelFunc
	nextID  int
	waiters []chan struct{}
}

func NewRunner() *Runner {
	return &Runner{}
}

// ErrBusy is returned when something is already being programmed.
var ErrBusy = fmt.Errorf("another job is already running")

// Start runs fn in the background. Only one job runs at a time.
func (r *Runner) Start(name string, fn func(ctx context.Context, status prog.StatusFunc, progress prog.Progress) error) error {
	r.mu.Lock()
	if r.job.Running {
		r.mu.Unlock()
		return ErrBusy
	}
	r.nextID++
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	r.job = Job{
		ID:       r.nextID,
		Name:     name,
		Started:  time.Now(),
		Lines:    []string{},
		Progress: -1,
		Running:  true,
	}
	r.mu.Unlock()
	r.notify()

	go func() {
		defer cancel()
		err := fn(ctx, r.status, r.progress)
		r.mu.Lock()
		r.job.Running = false
		r.job.Progress = 1
		if err != nil {
			if ctx.Err() != nil {
				err = fmt.Errorf("cancelled")
			}
			r.job.Error = err.Error()
			r.job.Progress = -1
		}
		r.mu.Unlock()
		r.notify()
	}()
	return nil
}

// Cancel stops the running job, if there is one.
func (r *Runner) Cancel() {
	r.mu.Lock()
	cancel := r.cancel
	running := r.job.Running
	r.mu.Unlock()
	if running && cancel != nil {
		cancel()
		r.status("Cancelling...")
	}
}

// Snapshot is a copy of the current job, safe to hand to the JSON encoder.
func (r *Runner) Snapshot() Job {
	r.mu.Lock()
	defer r.mu.Unlock()
	job := r.job
	job.Lines = append([]string{}, r.job.Lines...)
	return job
}

func (r *Runner) status(format string, args ...interface{}) {
	line := fmt.Sprintf(format, args...)
	r.mu.Lock()
	r.job.Lines = append(r.job.Lines, line)
	// Keep the log bounded, a pymcuprog run can be chatty.
	if len(r.job.Lines) > 200 {
		r.job.Lines = r.job.Lines[len(r.job.Lines)-200:]
	}
	r.mu.Unlock()
	r.notify()
}

func (r *Runner) progress(f float64) {
	r.mu.Lock()
	r.job.Progress = f
	r.mu.Unlock()
	r.notify()
}

// Changed returns a channel closed the next time the job changes, so the event
// stream can wait rather than poll.
func (r *Runner) Changed() <-chan struct{} {
	r.mu.Lock()
	defer r.mu.Unlock()
	ch := make(chan struct{})
	r.waiters = append(r.waiters, ch)
	return ch
}

func (r *Runner) notify() {
	r.mu.Lock()
	waiters := r.waiters
	r.waiters = nil
	r.mu.Unlock()
	for _, ch := range waiters {
		close(ch)
	}
}
