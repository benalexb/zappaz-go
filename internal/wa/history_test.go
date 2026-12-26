package wa

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"testing/synctest"

	appev "github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

var errStore = errors.New("store down")

// Whatever ended the login, the next one imports its history like a first one, and the progress starts from zero.
func TestHistoryAfterNewLogin(t *testing.T) {
	t.Parallel()
	loggedOut := &events.LoggedOut{Reason: events.ConnectFailureLoggedOut}
	locked := &events.LoggedOut{OnConnect: true, Reason: events.ConnectFailureMainDeviceGone}
	cases := map[string]func(t *testing.T, h *historyCase){
		"logout": func(t *testing.T, h *historyCase) {
			if err := h.eng.Logout(t.Context(), "s"); err != nil {
				t.Fatal(err)
			}
		},
		"remote logout":  func(_ *testing.T, h *historyCase) { h.cli.emit(loggedOut) },
		"temporary ban":  func(_ *testing.T, h *historyCase) { h.cli.emit(&events.TemporaryBan{}) },
		"locked account": func(_ *testing.T, h *historyCase) { h.cli.emit(locked) },
		"archive that cannot clear the data": func(t *testing.T, h *historyCase) {
			h.sink.setClearErr(errStore)
			if err := h.archive(t.Context()); !errors.Is(err, errStore) {
				t.Fatalf("archive: %v", err)
			}
		},
		"archive that cannot delete the device": func(t *testing.T, h *historyCase) {
			h.cli.deleteErr = errStore
			if err := h.archive(t.Context()); !errors.Is(err, errStore) {
				t.Fatalf("archive: %v", err)
			}
		},
		"stored device missing at the next connect": func(_ *testing.T, h *historyCase) {
			h.cli.emit(&events.StreamReplaced{})
			h.opener.missing = true
		},
	}
	for name, end := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				h := newHistory(t)
				t.Cleanup(func() { h.eng.Stop(context.Background()) })
				h.connect(t, h.cli)
				h.sink.failOn = "a2"
				h.emit(h.cli, "a1", true)
				h.emit(h.cli, "a2", false)
				if got := h.progress(t); got.Phase != "error" || got.Messages != 1 || h.sink.enriched() != 1 {
					t.Fatalf("first login: %+v, enriched %d", got, h.sink.enriched())
				}

				end(t, h)
				second := newFake(true)
				h.connect(t, second)
				synctest.Wait()
				if state := h.eng.SyncState("s"); state.Status != "idle" || state.Progress != nil {
					t.Errorf("after the new login: %s %s", state.Status, state.Progress)
				}

				// More than the queue holds, so without a worker a handler would block.
				want := []string{}
				for i := range 7 {
					id := fmt.Sprintf("b%d", i)
					h.emit(second, id, i == 6)
					want = append(want, "store "+id)
				}
				if n := h.blocked(); n != 0 {
					t.Errorf("%d handlers are blocked", n)
				}
				log := h.sink.events()
				if got := log[len(log)-min(len(log), 7):]; !slices.Equal(got, want) {
					t.Fatalf("log %v", log)
				}
				if got := h.progress(t); got.Phase != "complete" || got.Messages != 7 || got.ErrorID != "" || h.sink.enriched() != 2 {
					t.Fatalf("second login: %+v, enriched %d", got, h.sink.enriched())
				}
			})
		})
	}
}

// A batch that is being stored is over before the data is cleared, and the waiting ones are dropped. The engine is not
// stopped, so a worker or a handler that is left fails the test: synctest reports it.
func TestHistoryEndsWithLogin(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		run    func(ctx context.Context, h *historyCase) error
		clears bool
	}{
		"logout": {clears: true, run: func(ctx context.Context, h *historyCase) error { return h.eng.Logout(ctx, "s") }},
		"remote logout": {clears: true, run: func(_ context.Context, h *historyCase) error {
			h.cli.emit(&events.LoggedOut{Reason: events.ConnectFailureLoggedOut})
			return nil
		}},
		"archive": {clears: true, run: func(ctx context.Context, h *historyCase) error { return h.archive(ctx) }},
		"disable": {clears: true, run: func(ctx context.Context, h *historyCase) error { return h.eng.Unload(ctx, "s", UnloadDisable) }},
		"delete":  {run: func(ctx context.Context, h *historyCase) error { return h.eng.Unload(ctx, "s", UnloadDelete) }},
		"stop":    {run: func(ctx context.Context, h *historyCase) error { h.eng.Stop(ctx); return nil }},
	}
	for name, end := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				h := newHistory(t)
				h.connect(t, h.cli)
				release := h.sink.hold(true)
				h.fill(t)

				done := make(chan error, 1)
				go func() { done <- end.run(t.Context(), h) }()
				synctest.Wait()
				if n := h.blocked(); n != 0 {
					t.Errorf("%d handlers are still blocked", n)
				}
				if log := h.sink.events(); len(done) != 0 || len(log) != 0 {
					t.Errorf("did not wait for the batch: ended %v, log %v", len(done) != 0, log)
				}
				release()
				if err := <-done; err != nil {
					t.Error(err)
				}
				synctest.Wait()
				want := []string{"store a0"}
				if end.clears {
					want = append(want, "clear")
				}
				if log := h.sink.events(); !slices.Equal(log, want) {
					t.Errorf("log %v, want %v", log, want)
				}
			})
		})
	}
}

// A handler that passed the check in handle before a logout must not give the ended login a new worker. The logout
// would wait for it for good.
func TestHistoryEventDuringLogout(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newHistory(t)
		h.connect(t, h.cli)
		gate := make(chan struct{})
		h.eng.SetForwarder(gateForward{event: "messaging-history.set", gate: gate})
		h.emit(h.cli, "a1", true)
		done := make(chan error, 1)
		go func() { done <- h.eng.Logout(t.Context(), "s") }()
		synctest.Wait()
		close(gate)
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if log := h.sink.events(); !slices.Equal(log, []string{"clear"}) || h.blocked() != 0 {
			t.Fatalf("log %v, blocked %d", log, h.blocked())
		}
	})
}

// A reconnect of the same login loses no batch that whatsmeow has delivered: neither the one being stored, nor a waiting one, nor one that the old
// client delivers late. whatsmeow would not deliver any of them again.
func TestHistorySurvivesReconnect(t *testing.T) {
	t.Parallel()
	cases := map[string]func(t *testing.T, h *historyCase) *fakeClient{
		"by whatsmeow": func(_ *testing.T, h *historyCase) *fakeClient {
			h.cli.emit(&events.Disconnected{})
			h.cli.emit(&events.Connected{})
			return h.cli
		},
		"by a new client": func(t *testing.T, h *historyCase) *fakeClient {
			h.cli.emit(&events.StreamReplaced{})
			next := newFake(true)
			h.connect(t, next)
			return next
		},
		"after a connect that failed": func(t *testing.T, h *historyCase) *fakeClient {
			h.cli.emit(&events.StreamReplaced{})
			h.opener.queue(refusedClient{newFake(true)})
			if err := h.eng.Connect(t.Context(), "s"); err == nil {
				t.Fatal("the connect did not fail")
			}
			next := newFake(true)
			h.connect(t, next)
			return next
		},
	}
	for name, reconnect := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				h := newHistory(t)
				t.Cleanup(func() { h.eng.Stop(context.Background()) })
				h.connect(t, h.cli)
				h.emit(h.cli, "first", false)
				release := h.sink.hold(false)
				h.fill(t)
				next := reconnect(t, h)
				synctest.Wait()
				if got := h.progress(t); got.Phase != "saving" || got.Messages != 1 {
					t.Fatalf("progress %+v", got)
				}
				h.emit(h.cli, "late", false)
				h.emit(next, "last", true)
				release()
				synctest.Wait()
				want := []string{"store first", "store a0", "store a1", "store a2", "store a3", "store a4", "store a5", "store late", "store last"}
				if log := h.sink.events(); !slices.Equal(log, want) {
					t.Fatalf("log %v", log)
				}
				if got := h.progress(t); got.Phase != "complete" || got.Messages != 9 || h.blocked() != 0 || h.sink.enriched() != 1 {
					t.Fatalf("progress %+v, blocked %d, enriched %d", got, h.blocked(), h.sink.enriched())
				}
			})
		})
	}
}

// The race detector checks these.
func TestHistoryRacesLifecycle(t *testing.T) {
	t.Parallel()
	for range 50 {
		for _, end := range []func(h *historyCase) error{
			func(h *historyCase) error { return h.eng.Logout(t.Context(), "s") },
			func(h *historyCase) error { h.eng.Stop(t.Context()); return nil },
			func(h *historyCase) error {
				h.cli.emit(&events.StreamReplaced{})
				h.opener.queue(newFake(true))
				return h.eng.Connect(t.Context(), "s")
			},
		} {
			h := newHistory(t)
			h.connect(t, h.cli)
			for i := range 3 {
				h.emitting.Go(func() {
					for j := range 5 {
						h.cli.emit(batch(fmt.Sprintf("a%d-%d", i, j), false))
					}
				})
			}
			if err := end(h); err != nil {
				t.Fatal(err)
			}
			h.emitting.Wait()
			h.eng.Stop(t.Context())
		}
	}
}

// historyCase is an enabled session "s" with syncFullHistory that is linked to the stored device "device".
type historyCase struct {
	eng    *Engine
	cli    *fakeClient
	opener *historyOpener
	sink   *historySink

	emitting sync.WaitGroup
	mu       sync.Mutex
	inside   int
}

func newHistory(t *testing.T) *historyCase {
	t.Helper()
	h := &historyCase{cli: newFake(true), sink: &historySink{}}
	h.opener = &historyOpener{fakeOpener: &fakeOpener{}}
	h.eng = NewWith(Deps{
		Store: &rowStore{memStore: memStore{rows: map[string]Row{
			"s": {ID: "s", UserID: "u", Enabled: true, Status: "close", DeviceJID: "device", Config: Config{SyncFullHistory: true}},
		}}},
		Devices: &recDevices{}, Opener: h.opener, Sink: h.sink, Forward: &recForward{},
	})
	return h
}

func (h *historyCase) connect(t *testing.T, cli *fakeClient) {
	t.Helper()
	h.opener.queue(cli)
	if err := h.eng.Connect(t.Context(), "s"); err != nil {
		t.Fatal(err)
	}
	if !cli.hasHandler() {
		t.Fatal("the connect did not open this client")
	}
	cli.emit(&events.Connected{})
}

func (h *historyCase) archive(ctx context.Context) error {
	return h.eng.Archive(ctx, "s", func(context.Context) error { return nil })
}

// emit delivers a batch as whatsmeow does and waits until its handler returned or blocks.
func (h *historyCase) emit(cli *fakeClient, id string, complete bool) {
	h.count(1)
	go func() {
		defer h.count(-1)
		cli.emit(batch(id, complete))
	}()
	synctest.Wait()
}

// fill emits one batch that the held sink is storing, the four that the queue holds, and one whose handler waits.
func (h *historyCase) fill(t *testing.T) {
	t.Helper()
	for i := range 6 {
		h.emit(h.cli, fmt.Sprintf("a%d", i), false)
	}
	if n := h.blocked(); n != 1 {
		t.Fatalf("%d handlers are blocked", n)
	}
}

func (h *historyCase) count(n int) {
	h.mu.Lock()
	h.inside += n
	h.mu.Unlock()
}

func (h *historyCase) blocked() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.inside
}

func (h *historyCase) progress(t *testing.T) historyProgress {
	t.Helper()
	state := h.eng.SyncState("s")
	var out historyProgress
	if err := json.Unmarshal(state.Progress, &out); err != nil {
		t.Fatalf("status %s progress %q: %v", state.Status, state.Progress, err)
	}
	return out
}

func batch(id string, complete bool) *events.HistorySync {
	evt := historyEvent(complete, 100)
	evt.Data.Conversations[0].Messages[0].Message.Key.ID = proto.String(id)
	return evt
}

// historyOpener finds the stored device, as the production opener does, unless missing is set.
type historyOpener struct {
	*fakeOpener
	missing bool
}

func (o *historyOpener) Open(ctx context.Context, id, device string, payload func() (string, bool), reconnect func(error) bool) (Client, string, error) {
	cli, _, err := o.fakeOpener.Open(ctx, id, device, payload, reconnect)
	if o.missing {
		device = ""
	}
	return cli, device, err
}

// historySink logs what is stored and cleared, in order.
type historySink struct {
	memSink
	failOn string

	logMu    sync.Mutex
	log      []string
	enriches int
	clearErr error
	gate     chan struct{}
	commits  bool // a held message is stored even when its context ended, as a statement that was already running
}

// hold makes StoreMessage wait until release is called.
func (s *historySink) hold(commits bool) (release func()) {
	s.logMu.Lock()
	defer s.logMu.Unlock()
	gate := make(chan struct{})
	s.gate, s.commits = gate, commits
	return func() { close(gate) }
}

func (s *historySink) setClearErr(err error) {
	s.logMu.Lock()
	s.clearErr = err
	s.logMu.Unlock()
}

func (s *historySink) StoreMessage(ctx context.Context, _ string, env *normalize.Envelope, _ appev.Source, _, _ string) (*StoredRef, error) {
	s.logMu.Lock()
	gate, commits := s.gate, s.commits
	s.logMu.Unlock()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if gate != nil {
		<-gate
	}
	if err := ctx.Err(); err != nil && !commits {
		return nil, err
	}
	id := env.Key().ID
	if id == s.failOn {
		return nil, errStore
	}
	s.logMu.Lock()
	s.log = append(s.log, "store "+id)
	s.logMu.Unlock()
	return &StoredRef{MessageID: id}, nil
}

func (s *historySink) ClearSessionMessages(context.Context, string) error {
	s.logMu.Lock()
	defer s.logMu.Unlock()
	s.log = append(s.log, "clear")
	return s.clearErr
}

func (s *historySink) EnrichContactPhones(context.Context, string, func(context.Context, string) (string, error), []string) error {
	s.logMu.Lock()
	s.enriches++
	s.logMu.Unlock()
	return nil
}

func (s *historySink) events() []string {
	s.logMu.Lock()
	defer s.logMu.Unlock()
	return slices.Clone(s.log)
}

func (s *historySink) enriched() int {
	s.logMu.Lock()
	defer s.logMu.Unlock()
	return s.enriches
}

type gateForward struct {
	event string
	gate  <-chan struct{}
}

func (f gateForward) Forward(_, event string, _ any) {
	if event == f.event {
		<-f.gate
	}
}

// These logins end without a logout and the messages stay, so nothing waits for the
// batch that is being stored. The waiting batches and a late one are dropped, and no worker or handler is left.
func TestHistoryEndsWithoutLogout(t *testing.T) {
	t.Parallel()
	cases := map[string]func(h *historyCase){
		"temporary ban": func(h *historyCase) { h.cli.emit(&events.TemporaryBan{}) },
		"locked account": func(h *historyCase) {
			h.cli.emit(&events.LoggedOut{OnConnect: true, Reason: events.ConnectFailureMainDeviceGone})
		},
		"stored device missing at the next connect": func(h *historyCase) {
			h.cli.emit(&events.StreamReplaced{})
			h.opener.missing = true
		},
	}
	for name, end := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				h := newHistory(t)
				h.connect(t, h.cli)
				release := h.sink.hold(true)
				h.fill(t)
				end(h)
				second := newFake(true)
				h.connect(t, second)
				synctest.Wait()
				if n := h.blocked(); n != 0 {
					t.Errorf("%d handlers are still blocked", n)
				}
				h.emit(h.cli, "late", false)
				release()
				synctest.Wait()
				if log := h.sink.events(); !slices.Equal(log, []string{"store a0"}) {
					t.Errorf("after the end: log %v", log)
				}
				if state := h.eng.SyncState("s"); state.Status != "idle" || state.Progress != nil {
					t.Errorf("after the end: %s %s", state.Status, state.Progress)
				}
				h.emit(second, "b0", true)
				if got := h.progress(t); got.Phase != "complete" || got.Messages != 1 {
					t.Errorf("second login: %+v", got)
				}
				if err := h.eng.Logout(t.Context(), "s"); err != nil { // hangs when a worker of the first login is left
					t.Error(err)
				}
				if log := h.sink.events(); !slices.Equal(log, []string{"store a0", "store b0", "clear"}) {
					t.Errorf("log %v", log)
				}
			})
		})
	}
}

// The web app is told that the progress is gone when a connect finds the stored device missing.
func TestHistoryMissingDevicePublishesState(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h := newHistory(t)
		h.connect(t, h.cli)
		h.emit(h.cli, "a1", false)
		h.cli.emit(&events.StreamReplaced{})
		var mu sync.Mutex
		var last *appev.SessionState
		stop := appev.Default().SubscribeChat(func(change appev.ChatChange) {
			if change.State != nil {
				mu.Lock()
				last = change.State
				mu.Unlock()
			}
		})
		defer stop()
		h.opener.missing = true
		h.opener.queue(newFake(false))
		if err := h.eng.Connect(t.Context(), "s"); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		mu.Lock()
		defer mu.Unlock()
		if last == nil || last.SyncStatus != "idle" || last.SyncProgress != nil {
			t.Errorf("last published state: %+v", last)
		}
		h.eng.Stop(t.Context())
	})
}
