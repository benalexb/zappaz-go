// Package clock is the single source of UTC timestamps.
// Domain code calls Now so tests can replace the clock and stored times stay millisecond-aligned with JavaScript.
package clock

import (
	"sync/atomic"
	"testing"
	"time"
)

type nowFunc func() time.Time

var current atomic.Pointer[nowFunc]

func init() {
	f := nowFunc(time.Now)
	current.Store(&f)
}

// Now returns the current time in UTC, truncated to a millisecond.
func Now() time.Time {
	return (*current.Load())().UTC().Truncate(time.Millisecond)
}

// Set installs fn as the clock until t finishes.
// t must not call Parallel: the clock is process-wide.
func Set(t testing.TB, fn func() time.Time) {
	t.Helper()
	wrapped := nowFunc(fn)
	prev := current.Load()
	current.Store(&wrapped)
	t.Cleanup(func() { current.Store(prev) })
}
