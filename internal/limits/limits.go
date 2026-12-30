// Package limits is the shared non-blocking semaphores from §16.8.
// A full semaphore skips optional work or becomes 429 at the call site.
package limits

import (
	"context"
	"sync"
	"time"
)

const (
	outboundSize = 16
	mediaSize    = 4
	webhookSize  = 16
	searchSize   = 4 // of the 20 database connections
	viewSize     = 1 // one large image can need a few hundred megabytes
	aiSize       = 16
	speechSize   = 2 // of the cores
)

var (
	outbound = newSem(outboundSize)
	media    = newSem(mediaSize)
	webhook  = newSem(webhookSize)
	search   = newSem(searchSize)
	view     = newSem(viewSize)
	ai       = newSem(aiSize)
	speech   = newSem(speechSize)
)

// TryOutbound takes one outbound slot. The release function is idempotent.
func TryOutbound() (func(), bool) { return outbound.tryAcquire() }

// TryMedia takes one media-processing slot. The release function is idempotent.
func TryMedia() (func(), bool) { return media.tryAcquire() }

// AcquireWebhook waits for a delivery slot. The release function is idempotent.
// Webhook workers use this instead of TryOutbound so a burst does not fail link previews.
func AcquireWebhook(ctx context.Context) (func(), error) { return webhook.acquire(ctx) }

// slotWait is how long a search, an image, a recording or a request to an AI provider waits for its turn, so that calls do not pile up. Tests shorten it.
var slotWait = 20 * time.Second

// AcquireSearch waits for one of the slots of the message search. False means that none was free for 20 seconds.
func AcquireSearch(ctx context.Context) (func(), bool) { return search.acquireSoon(ctx) }

// AcquireView waits for the slot in which an image is prepared for an agent. It is not one of the media slots, which
// other work gives up on when they are taken.
func AcquireView(ctx context.Context) (func(), bool) { return view.acquireSoon(ctx) }

// AcquireSpeech waits for one of the slots in which a recording is prepared for a provider. A long one takes seconds, so
// they are not the media slots either.
func AcquireSpeech(ctx context.Context) (func(), bool) { return speech.acquireSoon(ctx) }

// AcquireAI waits for one of the slots of the requests to AI providers. A provider can take a minute to answer, so these
// requests do not take the slots of TryOutbound.
func AcquireAI(ctx context.Context) (func(), bool) { return ai.acquireSoon(ctx) }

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

func (s *sem) acquireSoon(ctx context.Context) (func(), bool) {
	ctx, cancel := context.WithTimeout(ctx, slotWait)
	defer cancel()
	release, err := s.acquire(ctx)
	return release, err == nil
}

func (s *sem) release() func() {
	var once sync.Once
	return func() {
		once.Do(func() { <-s.slots })
	}
}
