//go:build load

package wa

import (
	"context"
	"errors"
	"sync"
	"time"
)

// LoadSession is one paired fake client wired like the ingest tests.
// handle is unexported, and the test fake lives in package wa tests, so another package cannot call it.
type LoadSession struct {
	eng *Engine
	rt  *Runtime
	gen uint64
}

// OpenLoadSession loads id on an in-memory session row and a paired fake client.
// sink is the production message path. fwd must return without retaining or logging the payload.
func OpenLoadSession(id, userID string, sink MessageSink, fwd Forwarder) (*LoadSession, error) {
	if id == "" {
		return nil, errors.New("load session id is empty")
	}
	if sink == nil {
		return nil, errors.New("load session sink is nil")
	}
	eng := NewWith(Deps{
		Store: &loadMemStore{rows: map[string]Row{
			id: {ID: id, UserID: userID, Enabled: true, Status: "close", DisplayName: "n"},
		}},
		Opener:  loadOpener{cli: &loadFake{paired: true}},
		Sink:    sink,
		Forward: fwd,
	})
	if err := eng.Connect(context.Background(), id); err != nil {
		eng.Stop(context.Background())
		return nil, err
	}
	rt := eng.runtime(id)
	if rt == nil {
		eng.Stop(context.Background())
		return nil, errors.New("load session has no runtime")
	}
	rt.mu.Lock()
	gen := rt.gen
	ready := rt.client != nil && gen != 0
	rt.mu.Unlock()
	if !ready {
		eng.Stop(context.Background())
		return nil, errors.New("load session did not adopt a client")
	}
	return &LoadSession{eng: eng, rt: rt, gen: gen}, nil
}

// Handle runs one event through Runtime.handle.
// clock.Now truncates to a millisecond, which would collapse handler p99, so this uses the monotonic clock.
func (s *LoadSession) Handle(evt any) (time.Duration, bool) {
	start := time.Now() //nolint:forbidigo // elapsed handler time, not a stored timestamp
	ok := s.rt.handle(s.gen, evt)
	return time.Since(start), ok
}

// Close stops the runtime. It does not log the device out.
func (s *LoadSession) Close() {
	if s == nil || s.eng == nil {
		return
	}
	s.eng.Stop(context.Background())
}

// loadFake stays paired so connect does not start a QR goroutine or a WhatsApp socket.
type loadFake struct {
	paired bool
}

func (f *loadFake) Connect() error                                   { return nil }
func (f *loadFake) Disconnect()                                      {}
func (f *loadFake) Logout(context.Context) error                     { return nil }
func (f *loadFake) Paired() bool                                     { return f.paired }
func (f *loadFake) DeviceJID() string                                { return "" }
func (f *loadFake) UserJID() string                                  { return "" }
func (f *loadFake) LID() string                                      { return "" }
func (f *loadFake) Delete(context.Context) error                     { return nil }
func (f *loadFake) OnEvent(func(any) bool)                           {}
func (f *loadFake) SendPresence(context.Context, bool) error         { return nil }
func (f *loadFake) SubscribePresence(context.Context, string) error  { return nil }
func (f *loadFake) SetAutoReconnect(bool)                            {}
func (f *loadFake) RejectCall(context.Context, string, string) error { return nil }

func (f *loadFake) QR(context.Context) (<-chan QRItem, error) {
	if f.paired {
		return nil, ErrAlreadyPaired
	}
	return nil, errors.New("load client has no qr channel")
}

type loadOpener struct{ cli Client }

func (o loadOpener) Open(context.Context, string, string, func() (string, bool), func(error) bool) (Client, string, error) {
	return o.cli, "", nil
}

// loadMemStore absorbs connect-time status writes.
// The measured work is the message sink's Postgres transaction, including the session advisory lock.
type loadMemStore struct {
	mu   sync.Mutex
	rows map[string]Row
}

func (s *loadMemStore) Persist(context.Context, string, Persisted) error { return nil }
func (s *loadMemStore) UpdatePicture(context.Context, string, *string) (bool, error) {
	return false, nil
}
func (s *loadMemStore) DeviceJIDs(context.Context) (map[string]struct{}, error) {
	return map[string]struct{}{}, nil
}
func (s *loadMemStore) Active(context.Context) ([]Row, error) { return nil, nil }
func (s *loadMemStore) Conversation(context.Context, string, string) (string, bool, bool, error) {
	return "", false, false, nil
}
func (s *loadMemStore) PrivateConversation(context.Context, string, string) (string, bool, error) {
	return "", false, nil
}

func (s *loadMemStore) Get(_ context.Context, id string) (Row, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	row, ok := s.rows[id]
	if !ok {
		return Row{}, ErrNotFound
	}
	return row, nil
}
