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
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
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

				want := []string{}
				for i := range 7 {
					id := fmt.Sprintf("b%d", i)
					h.emit(second, id, i == 6)
					want = append(want, "store "+id)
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

// A batch that is being stored is over before the data is cleared, and the waiting ones are dropped, except by a stop:
// the next start imports them. The engine is not stopped, so a worker that is left fails the test: synctest reports it.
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
				left := h.store.waiting()
				if name == "stop" && len(left) != 6 || name != "stop" && len(left) != 0 {
					t.Errorf("batches left: %v", left)
				}
			})
		})
	}
}

// A handler that passed the check in handle before a logout must not give the ended login a new worker, for which the
// logout would wait for good, and must not store anything.
func TestHistoryEventDuringLogout(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newHistory(t)
		h.connect(t, h.cli)
		rt := h.eng.runtime("s")
		gen := rt.gen
		if err := h.eng.Logout(t.Context(), "s"); err != nil {
			t.Fatal(err)
		}
		if !rt.dispatch(t.Context(), gen, batch("a1", true)) {
			t.Error("WhatsApp would send it to the ended login again")
		}
		synctest.Wait() // synctest reports a worker that is left
		if log, left := h.sink.events(), h.store.waiting(); !slices.Equal(log, []string{"clear"}) || len(left) != 0 || rt.history != nil {
			t.Fatalf("log %v, stored %v", log, left)
		}
	})
}

// A reconnect of the same login loses no batch: neither the one being stored, nor a waiting one, nor one that the old
// client delivers late. WhatsApp would not send any of them again.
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
				if got := h.progress(t); got.Phase != "complete" || got.Messages != 9 || h.sink.enriched() != 1 {
					t.Fatalf("progress %+v, enriched %d", got, h.sink.enriched())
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
	store  *rowStore

	emitting sync.WaitGroup
}

func newHistory(t *testing.T) *historyCase {
	t.Helper()
	h := &historyCase{cli: newFake(true), sink: &historySink{}}
	h.opener = &historyOpener{fakeOpener: &fakeOpener{}}
	h.store = &rowStore{memStore: memStore{rows: map[string]Row{
		"s": {ID: "s", UserID: "u", Enabled: true, Status: "close", DeviceJID: "device", Config: Config{SyncFullHistory: true}},
	}}}
	h.start()
	return h
}

// start makes a new engine on the stored data, as a restart does.
func (h *historyCase) start() {
	h.store.mu.Lock()
	row := h.store.rows["s"]
	row.Status = "close" // Engine.Start does not keep an open status from before a restart either
	h.store.rows["s"] = row
	h.store.mu.Unlock()
	h.eng = NewWith(Deps{Store: h.store, Devices: &recDevices{}, Opener: h.opener, Sink: h.sink, Forward: &recForward{}})
}

func (h *historyCase) connect(t *testing.T, cli *fakeClient) {
	t.Helper()
	h.open(t, cli, cli)
}

// open connects as, which wraps cli.
func (h *historyCase) open(t *testing.T, cli *fakeClient, as Client) {
	t.Helper()
	h.opener.queue(as)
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

// emit delivers a batch and waits until the import has done what it can.
func (h *historyCase) emit(cli *fakeClient, id string, complete bool) {
	cli.emit(batch(id, complete))
	synctest.Wait()
}

// fill emits one batch that the held sink is storing and five that wait.
func (h *historyCase) fill(t *testing.T) {
	t.Helper()
	for i := range 6 {
		if !h.cli.emit(batch(fmt.Sprintf("a%d", i), false)) {
			t.Fatal("a batch was not accepted")
		}
	}
	synctest.Wait()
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

func batch(id string, complete bool) *events.Message {
	return historyEvent(id, historyData(id, complete))
}

// historyData is a batch with one message, id.
func historyData(id string, complete bool) *waHistorySync.HistorySync {
	data := historyBatch(complete, 100)
	data.Conversations[0].Messages[0].Message.Key.ID = proto.String(id)
	return data
}

// fakeHistory is the media server of a fake client.
type fakeHistory struct {
	historyMu sync.Mutex
	// download runs before the batch id is returned. An error replaces the batch.
	download func(ctx context.Context, id string) error
	deleted  []string
}

func (f *fakeHistory) onDownload(fn func(ctx context.Context, id string) error) {
	f.historyMu.Lock()
	f.download = fn
	f.historyMu.Unlock()
}

func (f *fakeHistory) DownloadHistorySync(ctx context.Context, notif *waE2E.HistorySyncNotification) (*waHistorySync.HistorySync, error) {
	f.historyMu.Lock()
	download := f.download
	f.historyMu.Unlock()
	data := &waHistorySync.HistorySync{}
	if err := proto.Unmarshal(notif.GetInitialHistBootstrapInlinePayload(), data); err != nil {
		return nil, err
	}
	if download != nil {
		if err := download(ctx, notif.GetDirectPath()[1:]); errors.Is(err, errLostPart) {
			return data, err
		} else if err != nil {
			return nil, err
		}
	}
	return data, nil
}

// errLostPart is a download after which whatsmeow could not store its part.
var errLostPart = errors.New("store for whatsmeow")

func (f *fakeHistory) DeleteHistorySync(_ context.Context, notif *waE2E.HistorySyncNotification) error {
	f.historyMu.Lock()
	defer f.historyMu.Unlock()
	f.deleted = append(f.deleted, notif.GetDirectPath()[1:])
	return nil
}

func (f *fakeHistory) deletions() []string {
	f.historyMu.Lock()
	defer f.historyMu.Unlock()
	return slices.Clone(f.deleted)
}

// memHistory is the table of history batches.
type memHistory struct {
	historyMu sync.Mutex
	batches   []*memBatch
	addErr    error
}

type memBatch struct {
	HistoryBatch
	session, device, message string
	attempts                 int
	onDemand                 bool
}

func (s *memHistory) AddHistoryBatch(ctx context.Context, sessionID, deviceJID, messageID string, notification []byte, onDemand bool) error {
	s.historyMu.Lock()
	defer s.historyMu.Unlock()
	if err := errors.Join(ctx.Err(), s.addErr); err != nil {
		return err
	}
	for _, b := range s.batches {
		if b.session == sessionID && b.device == deviceJID && b.message == messageID {
			return nil
		}
	}
	s.batches = append(s.batches, &memBatch{
		HistoryBatch: HistoryBatch{ID: sessionID + " " + deviceJID + " " + messageID, Notification: notification},
		session:      sessionID, device: deviceJID, message: messageID, onDemand: onDemand,
	})
	return nil
}

func (s *memHistory) NextHistoryBatch(ctx context.Context, sessionID, deviceJID string, onDemand bool) (*HistoryBatch, error) {
	s.historyMu.Lock()
	defer s.historyMu.Unlock()
	for _, b := range s.batches {
		if b.session == sessionID && b.device == deviceJID && b.onDemand == onDemand && b.Notification != nil {
			next := b.HistoryBatch
			return &next, ctx.Err()
		}
	}
	return nil, ctx.Err()
}

func (s *memHistory) find(id string) *memBatch {
	for _, b := range s.batches {
		if b.ID == id {
			return b
		}
	}
	return nil
}

func (s *memHistory) StartHistoryBatch(ctx context.Context, id string) (int, error) {
	s.historyMu.Lock()
	defer s.historyMu.Unlock()
	b := s.find(id)
	if b == nil || ctx.Err() != nil {
		return 0, errors.Join(errStore, ctx.Err())
	}
	b.attempts++
	return b.attempts, nil
}

func (s *memHistory) FinishHistoryBatch(ctx context.Context, id string) error {
	s.historyMu.Lock()
	defer s.historyMu.Unlock()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if b := s.find(id); b != nil {
		b.Notification = nil
	}
	return nil
}

// keepHistory is the part of Persist that deletes the batches of the other logins.
func (s *memHistory) keepHistory(sessionID, deviceJID string) {
	s.historyMu.Lock()
	defer s.historyMu.Unlock()
	s.batches = slices.DeleteFunc(s.batches, func(b *memBatch) bool { return b.session == sessionID && b.device != deviceJID })
}

// waiting returns the messages whose batch is not finished.
func (s *memHistory) waiting() []string {
	s.historyMu.Lock()
	defer s.historyMu.Unlock()
	ids := []string{}
	for _, b := range s.batches {
		if b.Notification != nil {
			ids = append(ids, b.message)
		}
	}
	return ids
}

// raw is the stored form of a notification.
func (s *memHistory) raw(t *testing.T, evt *events.Message) []byte {
	t.Helper()
	raw, err := proto.Marshal(historyNotification(evt))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func (s *memHistory) failAdd(err error) {
	s.historyMu.Lock()
	s.addErr = err
	s.historyMu.Unlock()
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
	down   error // the result of every StoreMessage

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

// open ends a hold for the messages that come after it.
func (s *historySink) open() {
	s.logMu.Lock()
	s.gate = nil
	s.logMu.Unlock()
}

func (s *historySink) failWith(err error) {
	s.logMu.Lock()
	s.down = err
	s.logMu.Unlock()
}

func (s *historySink) setClearErr(err error) {
	s.logMu.Lock()
	s.clearErr = err
	s.logMu.Unlock()
}

func (s *historySink) StoreMessage(ctx context.Context, _ string, env *normalize.Envelope, _ appev.Source, _, _ string) (*StoredRef, error) {
	s.logMu.Lock()
	gate, commits, down := s.gate, s.commits, s.down
	s.logMu.Unlock()
	if err := errors.Join(ctx.Err(), down); err != nil {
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

// These logins end without a logout and the messages stay, so nothing waits for the
// batch that is being stored. The waiting batches and a late one are dropped, and no worker is left.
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
