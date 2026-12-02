package limits

import (
	"context"
	"errors"
	"sync"
	"time"
)

// ErrCapacity means a semaphore has no free slot.
var ErrCapacity = errors.New("resource capacity exceeded")

// ErrBodyTooLarge means the request body passed the route limit while being read.
var ErrBodyTooLarge = errors.New("request body too large")

// ErrBodyTimeout means the body reader exceeded its deadline.
var ErrBodyTimeout = errors.New("request body read timed out")

// Password hashing costs about 19 MiB. Two at a time is the cap from §9.1.
var passwordSlots = make(chan struct{}, 2)

// AcquirePassword waits up to 10 seconds for a hashing slot.
func AcquirePassword(ctx context.Context) (func(), error) {
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	select {
	case passwordSlots <- struct{}{}:
		return releasePassword, nil
	case <-timer.C:
		return nil, ErrCapacity
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func releasePassword() { <-passwordSlots }

var (
	bodyMu     sync.Mutex
	bodyActive int
)

// AcquireBody takes one of four body-read slots. It does not wait:
// the TypeScript limiter rejects immediately when all four are busy.
func AcquireBody() (func(), error) {
	bodyMu.Lock()
	defer bodyMu.Unlock()
	if bodyActive >= 4 {
		return nil, ErrCapacity
	}
	bodyActive++
	var once sync.Once
	return func() {
		once.Do(func() {
			bodyMu.Lock()
			bodyActive--
			bodyMu.Unlock()
		})
	}, nil
}
