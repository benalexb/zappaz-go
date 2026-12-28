// Package limits is the shared non-blocking semaphores from §16.8.
// A full semaphore skips optional work or becomes 429 at the call site.
package limits

import (
	"context"
	"sync"
)

const (
	outboundSize = 16
	mediaSize    = 4
	webhookSize  = 16
	searchSize   = 4 // of the 20 database connections
)

var (
	outbound = newSem(outboundSize)
	media    = newSem(mediaSize)
	webhook  = newSem(webhookSize)
	search   = newSem(searchSize)
)

// TryOutbound takes one outbound slot. The release function is idempotent.
func TryOutbound() (func(), bool) { return outbound.tryAcquire() }

// TryMedia takes one media-processing slot. The release function is idempotent.
func TryMedia() (func(), bool) { return media.tryAcquire() }

// AcquireWebhook waits for a delivery slot. The release function is idempotent.
// Webhook workers use this instead of TryOutbound so a burst does not fail link previews.
func AcquireWebhook(ctx context.Context) (func(), error) { return webhook.acquire(ctx) }

// AcquireSearch waits for one of the slots of the message search. The release function is idempotent.
func AcquireSearch(ctx context.Context) (func(), error) { return search.acquire(ctx) }

type sem struct{ slots chan struct{} }

func newSem(n int) *sem { return &sem{slots: make(chan struct{}, n)} }

func (s *sem) tryAcquire() (func(), bool) {
	select {
	case s.slots <- struct{}{}:
	default:
		return nil, false
	}
	return s.release(), true
}

func (s *sem) acquire(ctx context.Context) (func(), error) {
	select {
	case s.slots <- struct{}{}:
		return s.release(), nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (s *sem) release() func() {
	var once sync.Once
	return func() {
		once.Do(func() { <-s.slots })
	}
}
