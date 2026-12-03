// Package limits is the shared non-blocking semaphores from §16.8.
// A full semaphore skips optional work or becomes 429 at the call site.
package limits

import "sync"

const (
	outboundSize = 16
	mediaSize    = 4
)

var (
	outbound = newSem(outboundSize)
	media    = newSem(mediaSize)
)

// TryOutbound takes one outbound slot. The release function is idempotent.
func TryOutbound() (func(), bool) { return outbound.tryAcquire() }

// TryMedia takes one media-processing slot. The release function is idempotent.
func TryMedia() (func(), bool) { return media.tryAcquire() }

type sem struct{ slots chan struct{} }

func newSem(n int) *sem { return &sem{slots: make(chan struct{}, n)} }

func (s *sem) tryAcquire() (func(), bool) {
	select {
	case s.slots <- struct{}{}:
	default:
		return nil, false
	}
	var once sync.Once
	return func() {
		once.Do(func() { <-s.slots })
	}, true
}
