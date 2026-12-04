package jobs

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/logging"
)

// lockedLog is a log buffer the test can read while a job writes.
// bytes.Buffer is not safe for that, and the race detector fails the panic test.
type lockedLog struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func captureLocked(t *testing.T) *lockedLog {
	t.Helper()
	buf := &lockedLog{}
	prev := slog.Default()
	handler := logging.Redacting(slog.NewJSONHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	slog.SetDefault(slog.New(handler))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return buf
}

type manualWait struct {
	d  time.Duration
	ch chan time.Time
}

type manualClock struct {
	mu    sync.Mutex
	at    time.Time
	waits chan manualWait
}

func newManualClock(at time.Time) *manualClock {
	return &manualClock{at: at, waits: make(chan manualWait, 16)}
}

func (c *manualClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

func (c *manualClock) after(d time.Duration) <-chan time.Time {
	ch := make(chan time.Time, 1)
	c.waits <- manualWait{d: d, ch: ch}
	return ch
}

func (c *manualClock) wait(t *testing.T) manualWait {
	t.Helper()
	select {
	case w := <-c.waits:
		return w
	case <-time.After(2 * time.Second):
		t.Fatal("scheduler did not schedule")
	}
	return manualWait{}
}

func (c *manualClock) advance(w manualWait) {
	c.mu.Lock()
	c.at = c.at.Add(w.d)
	at := c.at
	c.mu.Unlock()
	w.ch <- at
}

func newTestScheduler(t *testing.T, clock *manualClock) *Scheduler {
	t.Helper()
	s := New()
	s.now = clock.now
	s.after = clock.after
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		s.Stop(ctx)
	})
	return s
}

func TestSchedulerHourlyAlignment(t *testing.T) {
	start := time.Date(2026, 12, 4, 10, 59, 30, 0, time.Local)
	clock := newManualClock(start)
	s := newTestScheduler(t, clock)
	ran := make(chan time.Time, 1)
	s.Add(Job{
		Name:     "hourly",
		Schedule: Hourly(),
		Timeout:  time.Hour,
		Run: func(context.Context) error {
			ran <- clock.now()
			return nil
		},
	})
	s.Start(context.Background())
	w := clock.wait(t)
	if w.d != 30*time.Second {
		t.Fatalf("delay %s", w.d)
	}
	select {
	case got := <-ran:
		t.Fatalf("early %s", got)
	default:
	}
	clock.advance(w)
	select {
	case got := <-ran:
		want := time.Date(2026, 12, 4, 11, 0, 0, 0, time.Local)
		if !got.Equal(want) {
			t.Fatalf("fired at %s", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("did not fire at 11:00")
	}
	next := clock.wait(t)
	if next.d != time.Hour {
		t.Fatalf("next delay %s", next.d)
	}
}

func TestSchedulerSkipsOverlap(t *testing.T) {
	buf := captureLocked(t)
	clock := newManualClock(time.Date(2026, 12, 4, 10, 0, 0, 0, time.Local))
	s := newTestScheduler(t, clock)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	started := make(chan struct{})
	var runs atomic.Int32
	s.Add(Job{
		Name:     "slow",
		Schedule: Every(time.Hour),
		Timeout:  time.Hour,
		Run: func(ctx context.Context) error {
			if runs.Add(1) == 1 {
				close(started)
				select {
				case <-release:
				case <-ctx.Done():
					return ctx.Err()
				}
				return nil
			}
			return nil
		},
	})
	s.Start(context.Background())
	first := clock.wait(t)
	if first.d != time.Hour {
		t.Fatalf("delay %s", first.d)
	}
	clock.advance(first)
	select {
	case <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("job did not start")
	}
	clock.advance(clock.wait(t))
	clock.wait(t)
	if runs.Load() != 1 {
		t.Fatalf("runs %d", runs.Load())
	}
	if !strings.Contains(buf.String(), "Job still running, skipping tick") || !strings.Contains(buf.String(), `"job":"slow"`) {
		t.Fatal(buf.String())
	}
}

func TestSchedulerPanicRecovered(t *testing.T) {
	buf := captureLocked(t)
	clock := newManualClock(time.Date(2026, 12, 4, 10, 0, 0, 0, time.Local))
	s := newTestScheduler(t, clock)
	var runs atomic.Int32
	s.Add(Job{
		Name:       "panic",
		Schedule:   Every(time.Hour),
		RunAtStart: true,
		Timeout:    time.Hour,
		Run: func(context.Context) error {
			runs.Add(1)
			panic("boom")
		},
	})
	s.Start(context.Background())
	deadline := time.Now().Add(2 * time.Second)
	for !strings.Contains(buf.String(), "Job panicked") {
		if time.Now().After(deadline) {
			t.Fatal(buf.String())
		}
		time.Sleep(5 * time.Millisecond)
	}
	if !strings.Contains(buf.String(), "goroutine") {
		t.Fatal(buf.String())
	}
	deadline = time.Now().Add(2 * time.Second)
	for runs.Load() < 2 {
		if time.Now().After(deadline) {
			t.Fatalf("runs %d", runs.Load())
		}
		clock.advance(clock.wait(t))
	}
}

func TestSchedulerStopCancels(t *testing.T) {
	clock := newManualClock(time.Date(2026, 12, 4, 10, 0, 0, 0, time.Local))
	s := newTestScheduler(t, clock)
	entered := make(chan struct{})
	var stage atomic.Int32
	var runErr atomic.Value
	s.Add(Job{
		Name:       "stop",
		Schedule:   Every(time.Hour),
		RunAtStart: true,
		Timeout:    time.Hour,
		Run: func(ctx context.Context) error {
			close(entered)
			<-ctx.Done()
			runErr.Store(ctx.Err())
			stage.Store(1)
			return ctx.Err()
		},
	})
	s.Start(context.Background())
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("job did not start")
	}
	done := make(chan struct{})
	go func() {
		s.Stop(context.Background())
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("Stop did not finish")
	}
	if stage.Load() != 1 {
		t.Fatal("Stop returned before the job finished")
	}
	err, _ := runErr.Load().(error)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err %v", err)
	}
}

func TestSchedulerStopBounded(t *testing.T) {
	clock := newManualClock(time.Date(2026, 12, 4, 10, 0, 0, 0, time.Local))
	s := newTestScheduler(t, clock)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	entered := make(chan struct{})
	s.Add(Job{
		Name:       "bound",
		Schedule:   Every(time.Hour),
		RunAtStart: true,
		Timeout:    time.Hour,
		Run: func(context.Context) error {
			close(entered)
			<-release
			return nil
		},
	})
	s.Start(context.Background())
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("job did not start")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	done := make(chan struct{})
	start := time.Now()
	go func() {
		s.Stop(ctx)
		close(done)
	}()
	select {
	case <-done:
		if time.Since(start) < 50*time.Millisecond {
			t.Fatal("Stop returned before its deadline")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Stop was not bounded by its context")
	}
}

func TestSchedulerJobFailed(t *testing.T) {
	buf := logging.Capture(t)
	New().execute(t.Context(), Job{
		Name:    "explode",
		Timeout: time.Second,
		Run: func(context.Context) error {
			return errors.New("nope")
		},
	})
	if !strings.Contains(buf.String(), "Job failed") || !strings.Contains(buf.String(), `"job":"explode"`) {
		t.Fatal(buf.String())
	}
	buf.Reset()
	New().execute(t.Context(), Job{
		Name:    "reported",
		Timeout: time.Second,
		Run: func(context.Context) error {
			return loggedFailure{errors.New("already logged")}
		},
	})
	if strings.Contains(buf.String(), "Job failed") {
		t.Fatal(buf.String())
	}
}
