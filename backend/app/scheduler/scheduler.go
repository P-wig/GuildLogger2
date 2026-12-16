// Package scheduler runs named background jobs on fixed intervals.
package scheduler

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"
)

// Logger is the minimal logging surface the scheduler needs; echo.Logger satisfies it.
type Logger interface {
	Errorf(format string, args ...interface{})
}

// Job is one unit of recurring work. Run must be safe to repeat and to run concurrently with
// other instances of the app: the scheduler keeps no state a restart would lose.
type Job struct {
	Name     string
	Interval time.Duration
	Run      func(ctx context.Context) error
}

// JobStatus is a point-in-time snapshot of a job. LastRunAt is zero until the first run ends.
type JobStatus struct {
	Name      string
	Interval  time.Duration
	LastRunAt time.Time
	LastError string
}

// staleAfterIntervals is how many missed intervals mean a job has stopped running.
const staleAfterIntervals = 3

// Stale reports whether the job has not finished a run recently enough. It is a liveness check:
// a job that keeps failing is still running, so it is not stale.
func (s JobStatus) Stale(now time.Time) bool {
	return s.LastRunAt.IsZero() || now.Sub(s.LastRunAt) > staleAfterIntervals*s.Interval
}

type entry struct {
	job Job
	mu  sync.Mutex
	st  JobStatus
}

// Scheduler runs registered jobs, each on its own goroutine, so a slow or failing job cannot
// delay or crash the others.
type Scheduler struct {
	logger  Logger
	mu      sync.Mutex
	entries []*entry
	started bool
	wg      sync.WaitGroup
}

func New(logger Logger) *Scheduler {
	return &Scheduler{logger: logger}
}

// Register adds a job. It must be called before Start.
func (s *Scheduler) Register(job Job) error {
	if job.Name == "" || job.Run == nil || job.Interval <= 0 {
		return errors.New("scheduler: job needs a name, a run func and a positive interval")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.started {
		return errors.New("scheduler: cannot register a job after Start")
	}
	for _, e := range s.entries {
		if e.job.Name == job.Name {
			return fmt.Errorf("scheduler: job %q already registered", job.Name)
		}
	}
	s.entries = append(s.entries, &entry{job: job, st: JobStatus{Name: job.Name, Interval: job.Interval}})
	return nil
}

// Start launches every job: one run immediately, so a restart catches up on interrupted work,
// then one per interval until ctx is cancelled. A run that outlasts its interval delays the
// next tick rather than overlapping with it.
func (s *Scheduler) Start(ctx context.Context) {
	s.mu.Lock()
	s.started = true
	entries := append([]*entry(nil), s.entries...)
	s.mu.Unlock()

	for _, e := range entries {
		s.wg.Add(1)
		go func() {
			defer s.wg.Done()
			s.runLoop(ctx, e)
		}()
	}
}

// Wait blocks until every job goroutine has returned, which happens after ctx is cancelled.
func (s *Scheduler) Wait() { s.wg.Wait() }

// Status returns a snapshot of every job in registration order.
func (s *Scheduler) Status() []JobStatus {
	s.mu.Lock()
	entries := append([]*entry(nil), s.entries...)
	s.mu.Unlock()

	out := make([]JobStatus, 0, len(entries))
	for _, e := range entries {
		e.mu.Lock()
		out = append(out, e.st)
		e.mu.Unlock()
	}
	return out
}

func (s *Scheduler) runLoop(ctx context.Context, e *entry) {
	s.runOnce(ctx, e)
	ticker := time.NewTicker(e.job.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.runOnce(ctx, e)
		}
	}
}

func (s *Scheduler) runOnce(ctx context.Context, e *entry) {
	err := safeRun(ctx, e.job.Run)

	e.mu.Lock()
	e.st.LastRunAt = time.Now().UTC()
	e.st.LastError = ""
	if err != nil {
		e.st.LastError = err.Error()
	}
	e.mu.Unlock()

	// A cancelled context during shutdown is not a job failure.
	if err != nil && ctx.Err() == nil {
		s.logger.Errorf("scheduler: job %s: %v", e.job.Name, err)
	}
}

// safeRun turns a panic into an error: unlike one inside a request handler, it would otherwise
// take down the whole process.
func safeRun(ctx context.Context, run func(context.Context) error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("panic: %v", r)
		}
	}()
	return run(ctx)
}
