package ai

import (
	"context"
	"errors"
	"sync"

	"github.com/benalexb/zappaz-go/internal/apperr"
)

// flight is one message that is being translated. Two tabs with the same chat ask for the same messages at the same
// time, and the second one waits for the first instead of paying again.
type flight struct {
	done chan struct{}
	code apperr.Code // why it failed. It is set before done closes.
}

type flightKey struct{ userID, language, messageID string }

type flights struct {
	mu   sync.Mutex
	open map[flightKey]*flight
}

// claim starts a flight for each message that has none. The caller has to land all of mine before it waits for others.
func (f *flights) claim(userID, language string, ids []string) (mine, others map[string]*flight) {
	mine, others = map[string]*flight{}, map[string]*flight{}
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, id := range ids {
		key := flightKey{userID, language, id}
		if item, ok := f.open[key]; ok {
			others[id] = item
			continue
		}
		mine[id] = &flight{done: make(chan struct{})}
		f.open[key] = mine[id]
	}
	return mine, others
}

func (f *flights) land(userID, language, id string, item *flight, code apperr.Code) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.open, flightKey{userID, language, id})
	item.code = code
	close(item.done)
}

// turns limits how many requests of one kind run at once for one user. The others wait.
type turns struct {
	size  int
	most  int // that hold or wait for a slot at once, or 0
	mu    sync.Mutex
	users map[string]*turn
}

var errTooManyWait = errors.New("too many requests of one user wait")

type turn struct {
	slots chan struct{}
	users int // that hold or wait for a slot
}

func (t *turns) wait(ctx context.Context, userID string) (func(), error) {
	return t.enter(ctx, userID, t.most)
}

// now takes a slot only when it is free at once.
func (t *turns) now(ctx context.Context, userID string) (func(), error) {
	return t.enter(ctx, userID, t.size)
}

func (t *turns) enter(ctx context.Context, userID string, most int) (func(), error) {
	t.mu.Lock()
	item := t.users[userID]
	if most > 0 && item != nil && item.users >= most {
		t.mu.Unlock()
		return nil, errTooManyWait
	}
	if item == nil {
		item = &turn{slots: make(chan struct{}, t.size)}
		t.users[userID] = item
	}
	item.users++
	t.mu.Unlock()
	leave := func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		item.users--
		if item.users == 0 {
			delete(t.users, userID)
		}
	}
	select {
	case item.slots <- struct{}{}:
		return func() { <-item.slots; leave() }, nil
	case <-ctx.Done():
		leave()
		return nil, ctx.Err()
	}
}
