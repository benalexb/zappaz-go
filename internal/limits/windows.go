package limits

import (
	"context"
	"sync"
	"time"

	"github.com/benalexb/zappaz-go/internal/clock"
)

const windowCap = 100000

// Hit is one pass through a fixed window.
type Hit struct {
	Remaining int
	Reset     time.Time
	Limited   bool
	Refused   bool
}

type bucket struct {
	count int
	reset time.Time
}

// Windows is an in-memory fixed-window counter shared by the HTTP limiter and auth.
type Windows struct {
	mu   sync.Mutex
	keys map[string]*bucket
}

// NewWindows starts the 30 second sweep. The sweep stops when ctx is cancelled.
func NewWindows(ctx context.Context) *Windows {
	w := &Windows{keys: map[string]*bucket{}}
	go w.sweep(ctx)
	return w
}

// Hit counts key inside span. A full map refuses a new key (fail closed).
func (w *Windows) Hit(key string, limit int, span time.Duration) Hit {
	now := clock.Now()
	w.mu.Lock()
	defer w.mu.Unlock()
	b := w.keys[key]
	if b != nil && !now.Before(b.reset) {
		delete(w.keys, key)
		b = nil
	}
	if b == nil {
		if len(w.keys) >= windowCap {
			w.evict(now)
		}
		if len(w.keys) >= windowCap {
			return Hit{Reset: now.Add(span), Limited: true, Refused: true}
		}
		b = &bucket{reset: now.Add(span)}
		w.keys[key] = b
	}
	b.count++
	remaining := limit - b.count
	if remaining < 0 {
		remaining = 0
	}
	return Hit{Remaining: remaining, Reset: b.reset, Limited: b.count > limit}
}

func (w *Windows) evict(now time.Time) {
	for key, b := range w.keys {
		if !now.Before(b.reset) {
			delete(w.keys, key)
		}
	}
}

func (w *Windows) sweep(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			now := clock.Now()
			w.mu.Lock()
			w.evict(now)
			w.mu.Unlock()
		}
	}
}

// ResetSeconds is the number of whole seconds until reset, rounded up.
// Zero means the window has already ended, and the RateLimit-Reset header is omitted.
func ResetSeconds(now, reset time.Time) int {
	d := reset.Sub(now)
	if d <= 0 {
		return 0
	}
	secs := int((d + time.Second - 1) / time.Second)
	return secs
}
