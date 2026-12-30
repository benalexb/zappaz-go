package wa

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
)

// A close that keeps its client (stream replaced) leaves a device that cannot be unlinked, because the
// socket is gone. The login and the data are still deleted, and that is a success.
func TestArchiveClosedClient(t *testing.T) {
	t.Parallel()
	a := newArchive(t)
	a.connect(t)
	a.cli.emit(&events.StreamReplaced{})
	a.cli.logoutErr = errors.New("not connected")
	if err := a.archive(t.Context()); err != nil {
		t.Fatal(err)
	}
	if a.cli.logouts != 1 || !a.cli.deleted() || a.sink.count() != 1 || a.eng.Loaded("s") {
		t.Fatalf("logouts %d deleted %v cleared %d loaded %v", a.cli.logouts, a.cli.deleted(), a.sink.count(), a.eng.Loaded("s"))
	}
	a.wantClosedRow(t, "")
}

// The unlink fails and so does the cleanup. The first error must not hide the second.
func TestArchiveReportsCleanupAfterFailedUnlink(t *testing.T) {
	t.Parallel()
	a := newArchive(t)
	a.connect(t)
	down := errors.New("storage down")
	a.cli.logoutErr = errors.New("not connected")
	a.sink.clear = func() error { return down }
	if err := a.archive(t.Context()); !errors.Is(err, down) || errors.Is(err, a.cli.logoutErr) {
		t.Fatalf("archive %v", err)
	}
	// The runtime stays, logged out, so the session can still connect and keeps its webhooks.
	if status, ok := a.eng.Status("s"); !ok || status != "close" {
		t.Fatalf("status %s loaded %v", status, ok)
	}
	a.wantClosedRow(t, "")
	fresh := newFake(true)
	a.opener.queue(fresh)
	if err := a.eng.Connect(t.Context(), "s"); err != nil || !fresh.didOpen() {
		t.Fatalf("connect after a failed archive: %v opened %v", err, fresh.didOpen())
	}
	a.sink.clear = nil
	if err := a.archive(t.Context()); err != nil {
		t.Fatal(err)
	}
	if !fresh.deleted() || a.sink.count() != 2 || a.eng.Loaded("s") {
		t.Fatalf("deleted %v cleared %d loaded %v", fresh.deleted(), a.sink.count(), a.eng.Loaded("s"))
	}
}

// A login that could not be deleted stays named in the row, so that the retry finds it without a client.
func TestArchiveRetriesLoginDeletion(t *testing.T) {
	t.Parallel()
	for _, restart := range []bool{false, true} {
		a := newArchive(t)
		a.connect(t)
		a.cli.deleteErr = errors.New("database down")
		if err := a.archive(t.Context()); !errors.Is(err, a.cli.deleteErr) {
			t.Fatalf("archive %v", err)
		}
		a.wantClosedRow(t, "device")
		eng := a.eng
		if restart {
			eng = a.engine(t)
		}
		if err := eng.Archive(t.Context(), "s", a.mark); err != nil {
			t.Fatal(err)
		}
		if got := a.devices.list(); !slices.Equal(got, []string{"device"}) {
			t.Fatalf("restart %v: deleted %v", restart, got)
		}
		a.wantClosedRow(t, "")
	}
}

func TestArchiveReportsUnsavedRow(t *testing.T) {
	t.Parallel()
	a := newArchive(t)
	a.connect(t)
	down := errors.New("database down")
	a.store.fail(down)
	if err := a.archive(t.Context()); !errors.Is(err, down) {
		t.Fatalf("archive %v", err)
	}
	a.store.fail(nil)
	if err := a.archive(t.Context()); err != nil {
		t.Fatal(err)
	}
	a.wantClosedRow(t, "")
}

func TestArchiveUnknownSession(t *testing.T) {
	t.Parallel()
	a := newArchive(t)
	var app *apperr.Error
	if err := a.eng.Archive(t.Context(), "gone", a.mark); !errors.As(err, &app) || app.Code != apperr.CodeSessionNotFound {
		t.Fatalf("archive %v", err)
	}
	if a.sink.count() != 0 || a.eng.Loaded("gone") {
		t.Fatalf("cleared %d loaded %v", a.sink.count(), a.eng.Loaded("gone"))
	}
}

// An enable starts the session after the archive has read the disabled row. The archive must not make that runtime count
// as disabled: a failed archive would drop it, and a disable would not find it.
func TestArchiveKeepsRuntimeOfEnable(t *testing.T) {
	t.Parallel()
	a := newArchive(t)
	if err := a.mark(t.Context()); err != nil {
		t.Fatal(err)
	}
	a.store.onGet = func() {
		a.store.onGet = nil
		a.store.mu.Lock()
		row := a.store.rows["s"]
		row.Enabled, row.DisplayName = true, "Vendas"
		a.store.rows["s"] = row
		a.store.mu.Unlock()
		if err := a.eng.Load(t.Context(), row); err != nil {
			t.Error(err)
		}
	}
	down := errors.New("storage down")
	a.sink.clear = func() error { return down }
	if err := a.archive(t.Context()); !errors.Is(err, down) {
		t.Fatalf("archive %v", err)
	}
	if !a.eng.Enabled("s") || a.eng.runtime("s").displayName != "Vendas" {
		t.Fatalf("loaded %v, runs as enabled %v", a.eng.Loaded("s"), a.eng.Enabled("s"))
	}
}

// Connect during the cleanup must not bring back a session that is about to be archived.
func TestConnectDuringArchiveDoesNotDial(t *testing.T) {
	t.Parallel()
	for name, load := range map[string]bool{"loaded": true, "never loaded": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a := newArchive(t)
			if load {
				a.connect(t)
			}
			opens := a.opener.count()
			clearing, release := a.holdClear()
			done := make(chan error, 1)
			go func() { done <- a.archive(context.Background()) }()
			<-clearing
			connected := make(chan error, 1)
			go func() { connected <- a.eng.Connect(context.Background(), "s") }()
			wantBlocked(t, "connect", connected)
			release()
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			wantCode(t, wantEnd(t, "connect", connected), apperr.CodeSessionNotEnabled)
			if a.opener.count() != opens || a.eng.Loaded("s") {
				t.Fatalf("opens %d, before %d, loaded %v", a.opener.count(), opens, a.eng.Loaded("s"))
			}
		})
	}
}

func TestArchiveDuringDial(t *testing.T) {
	t.Parallel()
	t.Run("logs out the new client", func(t *testing.T) {
		t.Parallel()
		a := newArchive(t)
		entered, release := a.opener.holdOpen()
		connected, archived := make(chan error, 1), make(chan error, 1)
		go func() { connected <- a.eng.Connect(context.Background(), "s") }()
		<-entered
		go func() { archived <- a.archive(context.Background()) }()
		select {
		case err := <-archived:
			t.Errorf("archive returned while a dial was running: %v", err)
			archived <- err
		case <-time.After(50 * time.Millisecond):
		}
		release()
		if err := errors.Join(<-connected, <-archived); err != nil {
			t.Fatal(err)
		}
		if !a.cli.deleted() || a.cli.disconnects() == 0 || a.eng.Loaded("s") {
			t.Fatalf("deleted %v disconnects %d loaded %v", a.cli.deleted(), a.cli.disconnects(), a.eng.Loaded("s"))
		}
	})
	t.Run("keeps the session when the request ends first", func(t *testing.T) {
		t.Parallel()
		a := newArchive(t)
		entered, release := a.opener.holdOpen()
		connected := make(chan error, 1)
		go func() { connected <- a.eng.Connect(context.Background(), "s") }()
		<-entered
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		err := a.archive(ctx)
		release()
		if !errors.Is(err, context.Canceled) {
			t.Errorf("archive %v", err)
		}
		if err := <-connected; err != nil {
			t.Fatal(err)
		}
		a.cli.emit(&events.Connected{})
		if status, _ := a.eng.Status("s"); status != "open" || a.sink.count() != 0 || a.cli.deleted() {
			t.Fatalf("status %s cleared %d deleted %v", status, a.sink.count(), a.cli.deleted())
		}
	})
}

// A logout only logs a login that it could not delete, so an archive that waited for it cleans up again.
func TestArchiveAfterRunningLogout(t *testing.T) {
	t.Parallel()
	a := newArchive(t)
	a.connect(t)
	a.cli.deleteErr = errors.New("database down")
	started, release := a.cli.holdLogout()
	loggedOut, archived := make(chan error, 1), make(chan error, 1)
	go func() { loggedOut <- a.eng.Logout(context.Background(), "s") }()
	<-started
	go func() { archived <- a.archive(context.Background()) }()
	time.Sleep(50 * time.Millisecond) // let the archive find the running logout
	release()
	if err := errors.Join(<-loggedOut, <-archived); err != nil {
		t.Fatal(err)
	}
	if got := a.devices.list(); !slices.Equal(got, []string{"device"}) || a.sink.count() != 2 || a.eng.Loaded("s") {
		t.Fatalf("deleted %v cleared %d loaded %v", got, a.sink.count(), a.eng.Loaded("s"))
	}
}

// The row no longer names the login after a logout or a ban, but a later archive still deletes it.
func TestArchiveDeletesLoginLeftBefore(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]func(*testing.T, *archiveCase){
		"logout": func(t *testing.T, a *archiveCase) {
			if err := a.eng.Logout(t.Context(), "s"); err != nil {
				t.Fatal(err)
			}
		},
		"ban": func(_ *testing.T, a *archiveCase) {
			a.cli.emit(&events.TemporaryBan{Code: events.TempBanBlockedByUsers, Expire: time.Hour})
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a := newArchive(t)
			a.connect(t)
			a.cli.deleteErr = errors.New("database down")
			end(t, a)
			a.wantClosedRow(t, "")
			a.devices.fail(errors.New("still down"))
			if err := a.archive(t.Context()); err == nil || a.marked() {
				t.Fatalf("archive %v marked %v", err, a.marked())
			}
			a.devices.fail(nil)
			if err := a.archive(t.Context()); err != nil {
				t.Fatal(err)
			}
			if got := a.devices.list(); !slices.Equal(got, []string{"device"}) {
				t.Fatalf("deleted %v", got)
			}
		})
	}
}

// The request ends while the data is being deleted. The row must still be marked, or the session would
// come back empty.
func TestArchiveFinishesAfterRequestEnds(t *testing.T) {
	t.Parallel()
	a := newArchive(t)
	a.connect(t)
	clearing, release := a.holdClear()
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- a.archive(ctx) }()
	<-clearing
	cancel()
	release()
	if err := <-done; err != nil || !a.marked() || a.eng.Loaded("s") {
		t.Fatalf("archive %v marked %v loaded %v", err, a.marked(), a.eng.Loaded("s"))
	}
}

func TestArchiveRequestEndsWhileWaitingForLogout(t *testing.T) {
	t.Parallel()
	a := newArchive(t)
	a.connect(t)
	started, release := a.cli.holdLogout()
	loggedOut := make(chan error, 1)
	go func() { loggedOut <- a.eng.Logout(context.Background(), "s") }()
	<-started
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err := a.archive(ctx)
	release()
	if !errors.Is(err, context.Canceled) || a.marked() {
		t.Errorf("archive %v marked %v", err, a.marked())
	}
	if err := <-loggedOut; err != nil {
		t.Fatal(err)
	}
}

func TestArchiveRowNotMarked(t *testing.T) {
	t.Parallel()
	a := newArchive(t)
	a.connect(t)
	down := errors.New("database down")
	if err := a.eng.Archive(t.Context(), "s", func(context.Context) error { return down }); !errors.Is(err, down) {
		t.Fatalf("archive %v", err)
	}
	if !a.eng.Loaded("s") {
		t.Fatal("a session that is still enabled lost its runtime")
	}
	if err := a.archive(t.Context()); err != nil || !a.marked() {
		t.Fatalf("archive %v marked %v", err, a.marked())
	}
}

func TestArchiveUnreadableRow(t *testing.T) {
	t.Parallel()
	a := newArchive(t)
	down := errors.New("database down")
	a.store.getErr = down
	if err := a.archive(t.Context()); !errors.Is(err, down) || a.sink.count() != 0 {
		t.Fatalf("archive %v cleared %d", err, a.sink.count())
	}
}

// A connect that took the runtime before the archive must not dial it, while the archive drops it or later.
func TestArchivedRuntimeDoesNotDial(t *testing.T) {
	t.Parallel()
	a := newArchive(t)
	a.connect(t)
	rt := a.eng.runtime("s")
	opens := a.opener.count()
	a.eng.WatchSessions(nil, func(string) { _ = rt.beginConnect(context.Background()) })
	if err := a.archive(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := rt.beginConnect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if a.opener.count() != opens {
		t.Fatalf("an archived runtime dialed: opens %d, before %d", a.opener.count(), opens)
	}
}

// A connect that read the row before the archive marked it adds a new runtime. It must notice and not dial.
func TestConnectReadsRowBeforeArchive(t *testing.T) {
	t.Parallel()
	a := newArchive(t)
	a.store.onGet = func() { // after the read, before Connect gets the row
		a.store.onGet = nil
		if err := a.archive(context.Background()); err != nil {
			t.Error(err)
		}
	}
	err := a.eng.Connect(t.Context(), "s")
	var app *apperr.Error
	if !errors.As(err, &app) || app.Code != apperr.CodeSessionNotEnabled {
		t.Fatalf("connect %v", err)
	}
	if a.opener.count() != 0 || a.eng.Loaded("s") {
		t.Fatalf("opens %d loaded %v", a.opener.count(), a.eng.Loaded("s"))
	}
}

func TestConcurrentArchives(t *testing.T) {
	t.Parallel()
	a := newArchive(t)
	a.connect(t)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			if err := a.archive(context.Background()); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if a.cli.logouts != 1 || a.eng.Loaded("s") {
		t.Fatalf("logouts %d loaded %v", a.cli.logouts, a.eng.Loaded("s"))
	}
	a.wantClosedRow(t, "")
}

// A session whose connection failed has a stored device and no client. The next startup deleted it before.
func TestLogoutWithoutClientDeletesDevice(t *testing.T) {
	t.Parallel()
	a := newArchive(t)
	row, _ := a.store.Get(t.Context(), "s")
	a.eng.add(row)
	if err := a.eng.Logout(t.Context(), "s"); err != nil {
		t.Fatal(err)
	}
	if got := a.devices.list(); !slices.Equal(got, []string{"device"}) {
		t.Fatalf("deleted %v", got)
	}
}

// An archive while the QR code is on screen has no device to delete. whatsmeow reports that as an error.
func TestDeleteUnpairedDevice(t *testing.T) {
	t.Parallel()
	cli := &meowClient{cli: whatsmeow.NewClient(&store.Device{}, waLog.Noop)}
	if err := cli.Delete(t.Context()); err != nil {
		t.Fatal(err)
	}
}

type archiveCase struct {
	eng     *Engine
	cli     *fakeClient
	opener  *fakeOpener
	sink    *recSink
	store   *rowStore
	devices *recDevices
}

// newArchive is an enabled, closed session "s" that is linked to the stored device "device".
func newArchive(t *testing.T) *archiveCase {
	t.Helper()
	a := &archiveCase{
		cli: newFake(true), sink: &recSink{}, devices: &recDevices{},
		store: &rowStore{memStore: memStore{rows: map[string]Row{
			"s": {ID: "s", UserID: "u", Enabled: true, Status: "close", JID: "1555@s.whatsapp.net", DeviceJID: "device"},
		}}},
	}
	a.opener = &fakeOpener{cli: a.cli}
	a.eng = a.engine(t)
	return a
}

func (a *archiveCase) engine(t *testing.T) *Engine {
	t.Helper()
	eng := NewWith(Deps{Store: a.store, Devices: a.devices, Opener: keepDevice{a.opener}, Sink: a.sink, Forward: &recForward{}})
	t.Cleanup(func() { eng.Stop(context.Background()) })
	return eng
}

func (a *archiveCase) archive(ctx context.Context) error { return a.eng.Archive(ctx, "s", a.mark) }

func (a *archiveCase) mark(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	a.store.mu.Lock()
	defer a.store.mu.Unlock()
	row := a.store.rows["s"]
	row.Enabled = false
	a.store.rows["s"] = row
	return nil
}

func (a *archiveCase) marked() bool {
	a.store.mu.Lock()
	defer a.store.mu.Unlock()
	return !a.store.rows["s"].Enabled
}

func (a *archiveCase) connect(t *testing.T) {
	t.Helper()
	if err := a.eng.Connect(t.Context(), "s"); err != nil {
		t.Fatal(err)
	}
	a.cli.emit(&events.Connected{})
}

// holdClear makes the cleanup block until release is called.
func (a *archiveCase) holdClear() (clearing <-chan struct{}, release func()) {
	entered, gate := make(chan struct{}), make(chan struct{})
	a.sink.clear = func() error {
		close(entered)
		<-gate
		return nil
	}
	return entered, func() { close(gate) }
}

func (a *archiveCase) wantClosedRow(t *testing.T, device string) {
	t.Helper()
	row, err := a.store.Get(t.Context(), "s")
	if err != nil {
		t.Fatal(err)
	}
	if row.Status != "close" || row.JID != "" || row.DeviceJID != device {
		t.Fatalf("status %s jid %q device %q", row.Status, row.JID, row.DeviceJID)
	}
}

// keepDevice reports the stored device as found, as the production opener does.
type keepDevice struct{ *fakeOpener }

func (o keepDevice) Open(ctx context.Context, id, device string, payload func() (string, bool), reconnect func(error) bool) (Client, string, error) {
	cli, _, err := o.fakeOpener.Open(ctx, id, device, payload, reconnect)
	return cli, device, err
}

// rowStore writes Persist back to the row.
type rowStore struct {
	memStore
	err    error
	getErr error
	onGet  func()
}

func (s *rowStore) Get(ctx context.Context, id string) (Row, error) {
	row, err := s.memStore.Get(ctx, id)
	if s.onGet != nil {
		s.onGet()
	}
	if s.getErr != nil {
		return Row{}, s.getErr
	}
	return row, err
}

func (s *rowStore) fail(err error) {
	s.mu.Lock()
	s.err = err
	s.mu.Unlock()
}

func (s *rowStore) Persist(_ context.Context, id string, state Persisted) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.err != nil {
		return s.err
	}
	row := s.rows[id]
	row.Status, row.JID, row.DeviceJID = deref(state.Status), deref(state.JID), deref(state.DeviceJID)
	s.rows[id] = row
	s.keepHistory(id, row.DeviceJID)
	return nil
}

type recDevices struct {
	mu  sync.Mutex
	ids []string
	err error
}

func (d *recDevices) fail(err error) {
	d.mu.Lock()
	d.err = err
	d.mu.Unlock()
}

func (d *recDevices) IDs(context.Context) ([]string, error) { return nil, nil }

func (d *recDevices) Delete(_ context.Context, id string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.err != nil {
		return d.err
	}
	d.ids = append(d.ids, id)
	return nil
}

func (d *recDevices) list() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return slices.Clone(d.ids)
}
