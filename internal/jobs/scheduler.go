package jobs

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"github.com/benalexb/zappaz-go/internal/clock"
)

// Schedule is a hourly boundary or a fixed interval.
type Schedule struct {
	hourly bool
	every  time.Duration
}

// Hourly fires at the next minute 0 in the local zone, then every hour.
func Hourly() Schedule { return Schedule{hourly: true} }

// Every fires on a fixed interval. The interval is not aligned to the clock.
func Every(d time.Duration) Schedule { return Schedule{every: d} }

// Job is one named task. Run owns its errors: the jobs in this package log the
// TypeScript sentence and return nil. A canceled context is returned as ctx.Err().
type Job struct {
	Name       string
	Schedule   Schedule
	RunAtStart bool
	Timeout    time.Duration
	Run        func(ctx context.Context) error
}

// loggedFailure is an error whose sentence is already in the log.
// Conversation cleanup returns the worker error after logging it, and the
// scheduler must not add a second "Job failed".
type loggedFailure struct{ error }

func (e loggedFailure) Unwrap() error { return e.error }

type jobState struct {
	job     Job
	running atomic.Bool
}

// Scheduler runs each job on its own goroutine.
// Tests replace now and after before Start. Production now is clock.Now, never time.Now.
type Scheduler struct {
	now     func() time.Time
	after   func(time.Duration) <-chan time.Time
	jobs    []*jobState
	started atomic.Bool
	cancel  context.CancelFunc
	loopWG  sync.WaitGroup
	runWG   sync.WaitGroup
}

// New returns a scheduler that reads clock.Now and sleeps with time.After.
func New() *Scheduler {
	return &Scheduler{now: clock.Now, after: time.After}
}

// Add registers a job. Call it before Start.
func (s *Scheduler) Add(j Job) {
	s.jobs = append(s.jobs, &jobState{job: j})
}

// Start launches one loop per job. The loops stop when ctx is canceled or Stop runs.
func (s *Scheduler) Start(ctx context.Context) {
	if !s.started.CompareAndSwap(false, true) {
		return
	}
	root, cancel := context.WithCancel(ctx)
	s.cancel = cancel
	for _, st := range s.jobs {
		s.loopWG.Add(1)
		go s.loop(root, st)
	}
}

// Stop cancels in-flight runs and waits for them.
// A bare Stop cannot see the shutdown deadline (§8.12), so the caller passes that
// context. Stop returns when the runs finish or ctx ends, whichever comes first.
func (s *Scheduler) Stop(ctx context.Context) {
	if s.cancel != nil {
		s.cancel()
	}
	done := make(chan struct{})
	go func() {
		s.loopWG.Wait()
		s.runWG.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
}

func (s *Scheduler) loop(ctx context.Context, st *jobState) {
	defer s.loopWG.Done()
	if st.job.RunAtStart {
		s.kick(ctx, st)
	}
	for {
		delay := st.job.Schedule.every
		if st.job.Schedule.hourly {
			delay = s.untilNextHour()
		}
		if !s.sleep(ctx, delay) {
			return
		}
		s.kick(ctx, st)
	}
}

// untilNextHour is the wait until the next local minute 0.
// Truncate(time.Hour) cuts the absolute instant, so a zone whose offset is not a
// whole hour would fire at :30. @hourly means the wall-clock hour in time.Local.
func (s *Scheduler) untilNextHour() time.Duration {
	local := s.now().In(time.Local)
	next := time.Date(local.Year(), local.Month(), local.Day(), local.Hour(), 0, 0, 0, time.Local).Add(time.Hour)
	delay := next.Sub(local)
	if delay < 0 {
		return 0
	}
	return delay
}

func (s *Scheduler) sleep(ctx context.Context, d time.Duration) bool {
	if ctx.Err() != nil {
		return false
	}
	if d < 0 {
		d = 0
	}
	timer := s.after(d)
	select {
	case <-ctx.Done():
		return false
	case <-timer:
		return ctx.Err() == nil
	}
}

// kick starts a run unless the previous one is still in progress.
// The loop keeps scheduling; it does not wait for the run, so the next tick can skip.
func (s *Scheduler) kick(ctx context.Context, st *jobState) {
	if ctx.Err() != nil {
		return
	}
	if !st.running.CompareAndSwap(false, true) {
		slog.Debug("Job still running, skipping tick", "job", st.job.Name)
		return
	}
	s.runWG.Add(1)
	go func() {
		defer s.runWG.Done()
		defer st.running.Store(false)
		s.execute(ctx, st.job)
	}()
}

func (s *Scheduler) execute(ctx context.Context, job Job) {
	defer func() {
		rec := recover()
		if rec == nil {
			return
		}
		// "trace", not "stack": the redacting handler drops a stack attribute.
		slog.Error("Job panicked", "job", job.Name, "panic", fmt.Sprint(rec), "trace", string(debug.Stack()))
	}()
	if job.Run == nil {
		return
	}
	runCtx, cancel := context.WithTimeout(ctx, job.Timeout)
	defer cancel()
	err := job.Run(runCtx)
	if err == nil {
		return
	}
	var logged loggedFailure
	if errors.As(err, &logged) {
		return
	}
	slog.Error("Job failed", "job", job.Name, "error", err)
}
