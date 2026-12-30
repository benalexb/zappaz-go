//go:build load

package wa

import (
	"context"
	"errors"
	"sync"
	"time"

	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
)

// LoadSession is one paired fake client wired like the ingest tests.
// handle is unexported, and the test fake lives in package wa tests, so another package cannot call it.
type LoadSession struct {
	rt  *Runtime
	gen uint64
}

// LoadRow names a session row that already exists in the database the sink writes to.
type LoadRow struct {
	ID     string
	UserID string
}

// LoadEngine is one engine holding every load session, as one serve process does.
type LoadEngine struct {
	eng      *Engine
	sessions []*LoadSession
}

// OpenLoadSessions loads each row on an in-memory session store, each with its own paired fake client.
// sink is the production message path. fwd must return without retaining or logging the payload.
func OpenLoadSessions(rows []LoadRow, sink MessageSink, fwd Forwarder) (*LoadEngine, error) {
	if len(rows) == 0 {
		return nil, errors.New("no load sessions")
	}
	if sink == nil {
		return nil, errors.New("load session sink is nil")
	}
	store := &loadMemStore{rows: make(map[string]Row, len(rows))}
	for _, r := range rows {
		if r.ID == "" {
			return nil, errors.New("load session id is empty")
		}
		store.rows[r.ID] = Row{ID: r.ID, UserID: r.UserID, Enabled: true, Status: "close", DisplayName: "n"}
	}
	le := &LoadEngine{eng: NewWith(Deps{
		Store:   store,
		Opener:  loadOpener{},
		Sink:    sink,
		Forward: fwd,
	})}
	for _, r := range rows {
		s, err := le.adopt(r.ID)
		if err != nil {
			le.Close()
			return nil, err
		}
		le.sessions = append(le.sessions, s)
	}
	return le, nil
}

func (le *LoadEngine) adopt(id string) (*LoadSession, error) {
	if err := le.eng.Connect(context.Background(), id); err != nil {
		return nil, err
	}
	return adoptSession(le.eng, id)
}

// OpenReplay builds the engine of a real server, except that no session can reach WhatsApp: each one gets a paired fake
// client. It has the signature that app.serve wants.
func OpenReplay(db Store, sink MessageSink) *Engine {
	return NewWith(Deps{Store: db, Opener: loadOpener{}, Sink: sink})
}

// ReplaySession returns the driver of a session that the engine loaded from the database. The engine connects the
// sessions in the background, so it waits for the client.
func ReplaySession(ctx context.Context, e *Engine, id string) (*LoadSession, error) {
	for {
		s, err := adoptSession(e, id)
		if err == nil {
			return s, nil
		}
		select {
		case <-ctx.Done():
			return nil, errors.Join(ctx.Err(), err)
		case <-time.After(5 * time.Millisecond):
		}
	}
}

func adoptSession(e *Engine, id string) (*LoadSession, error) {
	rt := e.runtime(id)
	if rt == nil {
		return nil, errors.New("load session has no runtime")
	}
	rt.mu.Lock()
	gen := rt.gen
	ready := rt.client != nil && gen != 0
	rt.mu.Unlock()
	if !ready {
		return nil, errors.New("load session did not adopt a client")
	}
	return &LoadSession{rt: rt, gen: gen}, nil
}

// Sessions returns the sessions in the order of the rows given to OpenLoadSessions.
func (le *LoadEngine) Sessions() []*LoadSession { return le.sessions }

// Close stops the engine. It does not log any device out.
func (le *LoadEngine) Close() {
	if le == nil || le.eng == nil {
		return
	}
	le.eng.Stop(context.Background())
}

// Handle runs one event through Runtime.handle.
// clock.Now truncates to a millisecond, which would collapse handler p99, so this uses the monotonic clock.
func (s *LoadSession) Handle(evt any) (time.Duration, bool) {
	start := time.Now() //nolint:forbidigo // elapsed handler time, not a stored timestamp
	ok := s.rt.handle(s.gen, evt)
	return time.Since(start), ok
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

// GetProfilePictureInfo answers that there is no picture, as WhatsApp does for an account without one.
func (f *loadFake) GetProfilePictureInfo(context.Context, types.JID, *whatsmeow.GetProfilePictureParams) (*types.ProfilePictureInfo, error) {
	return nil, nil
}

func (f *loadFake) QR(context.Context) (<-chan QRItem, error) {
	if f.paired {
		return nil, ErrAlreadyPaired
	}
	return nil, errors.New("load client has no qr channel")
}

// loadOpener hands each session its own client, as meowOpener does.
type loadOpener struct{}

func (loadOpener) Open(context.Context, string, string, func() (string, bool), func(error) bool) (Client, string, error) {
	return &loadFake{paired: true}, "", nil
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
func (s *loadMemStore) MarkConnecting(context.Context) error  { return nil }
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

func (s *loadMemStore) AddHistoryBatch(context.Context, string, string, string, []byte, bool) error {
	return nil
}
func (s *loadMemStore) NextHistoryBatch(context.Context, string, string, bool) (*HistoryBatch, error) {
	return nil, nil
}
func (s *loadMemStore) StartHistoryBatch(context.Context, string) (int, error) { return 0, nil }
func (s *loadMemStore) FinishHistoryBatch(context.Context, string) error       { return nil }
