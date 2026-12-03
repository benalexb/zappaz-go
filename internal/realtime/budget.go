package realtime

import (
	"sync"
	"time"

	"github.com/benalexb/zappaz-go/internal/clock"
)

const (
	budgetWindow   = 10 * time.Second
	budgetMaxOps   = 30
	budgetInFlight = 4
	budgetConns    = 5
	budgetIdle     = 60 * time.Second
	budgetMaxIDs   = 10000
)

// Store is the process-wide realtime budget. One mutex guards every identity.
type Store struct {
	mu        sync.Mutex
	items     map[string]*budget
	nextSweep time.Time
}

type budget struct {
	windowStart time.Time
	attempts    int
	inFlight    int
	connections int
	lastUsed    time.Time
}

// NewStore builds an empty budget map.
func NewStore() *Store {
	return &Store{items: map[string]*budget{}}
}

// Begin counts one operation. inFlight also takes a work slot.
// The release function is nil when the identity is over its limit or the map is full.
func (s *Store) Begin(identity string, inFlight bool) func() {
	s.mu.Lock()
	defer s.mu.Unlock()
	item := s.get(identity)
	if item == nil {
		return nil
	}
	return item.begin(s, inFlight)
}

// Acquire takes a work slot without counting a new operation window hit.
func (s *Store) Acquire(item *budget) func() {
	if item == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return item.acquire(s)
}

// Connect takes a connection slot. Five connections per identity.
func (s *Store) Connect(identity string) (*budget, func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	item := s.get(identity)
	if item == nil {
		return nil, nil
	}
	release := item.connect(s)
	if release == nil {
		return nil, nil
	}
	return item, release
}

func (s *Store) get(identity string) *budget {
	now := clock.Now()
	if s.nextSweep.IsZero() || !now.Before(s.nextSweep) {
		for key, item := range s.items {
			if item.connections == 0 && item.inFlight == 0 && !now.Before(item.lastUsed.Add(budgetIdle)) {
				delete(s.items, key)
			}
		}
		s.nextSweep = now.Add(budgetIdle)
	}
	if item := s.items[identity]; item != nil {
		return item
	}
	if len(s.items) >= budgetMaxIDs {
		return nil
	}
	item := &budget{windowStart: now, lastUsed: now}
	s.items[identity] = item
	return item
}

func (b *budget) begin(s *Store, inFlight bool) func() {
	now := clock.Now()
	b.lastUsed = now
	if !now.Before(b.windowStart.Add(budgetWindow)) {
		b.windowStart = now
		b.attempts = 0
	}
	b.attempts++
	if b.attempts > budgetMaxOps {
		return nil
	}
	if inFlight {
		return b.acquire(s)
	}
	return func() {
		s.mu.Lock()
		b.lastUsed = clock.Now()
		s.mu.Unlock()
	}
}

func (b *budget) acquire(s *Store) func() {
	b.lastUsed = clock.Now()
	if b.inFlight >= budgetInFlight {
		return nil
	}
	b.inFlight++
	released := false
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if released {
			return
		}
		released = true
		b.inFlight--
		b.lastUsed = clock.Now()
	}
}

func (b *budget) connect(s *Store) func() {
	b.lastUsed = clock.Now()
	if b.connections >= budgetConns {
		return nil
	}
	b.connections++
	released := false
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if released {
			return
		}
		released = true
		b.connections--
		b.lastUsed = clock.Now()
	}
}
