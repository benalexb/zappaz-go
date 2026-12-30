package wa

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"go.mau.fi/whatsmeow/types/events"
)

// phoneLogout removes the device on the phone and returns once the webhook is sent and the cleanup hangs.
func (a *archiveCase) phoneLogout(t *testing.T) (release func(), handled <-chan error) {
	t.Helper()
	clearing, release := a.holdClear()
	done := make(chan error, 1)
	go func() {
		a.cli.emit(&events.LoggedOut{Reason: events.ConnectFailureLoggedOut})
		done <- nil
	}()
	<-clearing
	if got := a.eng.forward.(*recForward).lastReason(); got != "logged_out" {
		t.Fatalf("last webhook %q", got)
	}
	return release, done
}

func wantCode(t *testing.T, err error, code apperr.Code) {
	t.Helper()
	var app *apperr.Error
	if !errors.As(err, &app) || app.Code != code {
		t.Fatalf("got %v, want %s", err, code)
	}
}

// An app asks for a new QR code as soon as the webhook says that the phone logged the session out. The messages are
// still being deleted then. Every such connect gets the code, and they share one client.
func TestConnectAfterPhoneLogoutGetsQR(t *testing.T) {
	t.Parallel()
	a := newArchive(t)
	a.connect(t)
	release, handled := a.phoneLogout(t)
	fresh := newFake(false)
	fresh.qr <- QRItem{Event: "code", Code: "new-login"}
	a.opener.queue(fresh)
	connected := make(chan error, 3)
	for range cap(connected) {
		go func() { connected <- a.eng.Connect(context.Background(), "s") }()
	}
	wantBlocked(t, "connect", connected)
	if a.opener.count() != 1 {
		t.Fatal("dialed during the cleanup")
	}
	release()
	_ = wantEnd(t, "logout", handled)
	for range cap(connected) {
		if err := wantEnd(t, "connect", connected); err != nil {
			t.Fatal(err)
		}
	}
	if qr := a.eng.WaitForQR(t.Context(), "s", 5*time.Second); qr == nil {
		t.Fatal("no QR code")
	}
	if a.opener.count() != 2 || fresh.disconnects() != 0 {
		t.Fatalf("%d clients, the new one was closed %d times", a.opener.count(), fresh.disconnects())
	}
}

// The cleanup failed. The session is logged out all the same, so it can connect, as it could before.
func TestConnectAfterFailedCleanup(t *testing.T) {
	t.Parallel()
	a := newArchive(t)
	a.connect(t)
	clearing, gate := make(chan struct{}), make(chan struct{})
	a.sink.clear = func() error {
		close(clearing)
		<-gate
		return errors.New("storage down")
	}
	go a.cli.emit(&events.LoggedOut{Reason: events.ConnectFailureLoggedOut})
	<-clearing
	fresh := newFake(false)
	a.opener.queue(fresh)
	connected := make(chan error, 1)
	go func() { connected <- a.eng.Connect(context.Background(), "s") }()
	wantBlocked(t, "connect", connected)
	close(gate)
	if err := wantEnd(t, "connect", connected); err != nil || !fresh.didOpen() {
		t.Fatalf("connect %v opened %v", err, fresh.didOpen())
	}
}

// A connect that cannot wait any longer says so. It dials nothing, not even after the cleanup.
func TestConnectGivesUpDuringLogout(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		prepare func(a *archiveCase) context.Context
		want    func(t *testing.T, err error)
	}{
		"the cleanup takes too long": {
			func(a *archiveCase) context.Context { a.eng.logoutWait = time.Millisecond; return context.Background() },
			func(t *testing.T, err error) { wantCode(t, err, apperr.CodeSessionLoggingOut) },
		},
		"the server stops": {
			func(a *archiveCase) context.Context { a.eng.serving = canceled(); return context.Background() },
			func(t *testing.T, err error) { wantCode(t, err, apperr.CodeSessionLoggingOut) },
		},
		"the request ends": {
			func(*archiveCase) context.Context {
				ctx, cancel := context.WithCancel(context.Background())
				time.AfterFunc(20*time.Millisecond, cancel)
				return ctx
			},
			func(t *testing.T, err error) {
				if !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a := newArchive(t)
			a.connect(t)
			ctx := tc.prepare(a)
			release, handled := a.phoneLogout(t)
			connected := make(chan error, 1)
			go func() { connected <- a.eng.Connect(ctx, "s") }()
			tc.want(t, wantEnd(t, "connect", connected))
			release()
			_ = wantEnd(t, "logout", handled)
			if status, _ := a.eng.Status("s"); status != "close" || a.opener.count() != 1 {
				t.Fatalf("status %s, %d clients", status, a.opener.count())
			}
		})
	}
}

func canceled() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}

// While a phone logout is still cleaning up, a disable, an archive or a delete comes too. A connect that waits for the
// logout must not bring the session back.
func TestConnectWaitingForLogoutDoesNotUndoUnload(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"disable", "archive", "delete"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a := newArchive(t)
			a.connect(t)
			release, handled := a.phoneLogout(t)
			a.sink.mu.Lock()
			a.sink.clear = nil // only the first cleanup hangs
			a.sink.mu.Unlock()
			connected, unloaded := make(chan error, 1), make(chan error, 1)
			go func() { connected <- a.eng.Connect(context.Background(), "s") }()
			wantBlocked(t, "connect", connected)
			go func() { unloaded <- sessionEnds[name](a) }()
			wantBlocked(t, name, unloaded)
			release()
			_ = wantEnd(t, "logout", handled)
			if err := wantEnd(t, name, unloaded); err != nil {
				t.Fatal(err)
			}
			// The connect can win the race against the archive, whose row is still enabled then. The archive logs that
			// client out.
			if err := wantEnd(t, "connect", connected); err != nil {
				wantCode(t, err, apperr.CodeSessionNotEnabled)
			} else if name != "archive" {
				t.Fatal("the connect did not see the disabled row")
			}
			if a.eng.Loaded("s") {
				t.Fatal("the session is loaded")
			}
			if opens, drops := a.opener.count(), a.cli.disconnects(); opens > 1 && drops < opens {
				t.Fatalf("%d clients, %d disconnects", opens, drops)
			}
		})
	}
}

// A session that is being disabled answers at once. There is nothing to wait for.
func TestConnectDuringDisableDoesNotWait(t *testing.T) {
	t.Parallel()
	a := newArchive(t)
	a.connect(t)
	started, release := a.cli.holdLogout()
	unloaded := make(chan error, 1)
	go func() { unloaded <- a.unload(context.Background(), UnloadDisable) }()
	<-started
	connected := make(chan error, 1)
	go func() { connected <- a.eng.Connect(context.Background(), "s") }()
	wantCode(t, wantEnd(t, "connect", connected), apperr.CodeSessionNotEnabled)
	release()
	if err := wantEnd(t, "disable", unloaded); err != nil {
		t.Fatal(err)
	}
}

// deviceOpener reports a device as found until it is deleted, as the production opener does, and records what it is
// asked for.
type deviceOpener struct {
	*fakeOpener
	first *fakeClient
	asked []string
}

func (o *deviceOpener) Open(ctx context.Context, id, device string, payload func() (string, bool), reconnect func(error) bool) (Client, string, error) {
	o.asked = append(o.asked, device)
	cli, _, err := o.fakeOpener.Open(ctx, id, device, payload, reconnect)
	if o.first.deleted() {
		device = ""
	}
	return cli, device, err
}

// The row can still name the login that ended: the logout could not save it, or it started after the connect had read
// the row. The connect must not give that login back to the session.
func TestConnectDoesNotBringLoginBack(t *testing.T) {
	t.Parallel()
	for name, logout := range map[string]func(t *testing.T, a *archiveCase){
		"the database was down": func(_ *testing.T, a *archiveCase) {
			down := errors.New("database down")
			a.store.fail(down)
			a.cli.mu.Lock()
			a.cli.deleteErr = down
			a.cli.mu.Unlock()
			a.cli.emit(&events.LoggedOut{Reason: events.ConnectFailureLoggedOut})
			a.store.fail(nil)
		},
		"the row was read before": func(t *testing.T, a *archiveCase) {
			a.cli.emit(&events.StreamReplaced{})
			a.store.onGet = func() {
				a.store.onGet = nil
				if err := a.eng.Logout(context.Background(), "s"); err != nil {
					t.Error(err)
				}
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a := newArchive(t)
			opener := &deviceOpener{fakeOpener: a.opener, first: a.cli}
			a.eng = NewWith(Deps{Store: a.store, Devices: a.devices, Opener: opener, Sink: a.sink, Forward: &recForward{}})
			t.Cleanup(func() { a.eng.Stop(context.Background()) })
			a.cli.user = "1555@s.whatsapp.net"
			a.connect(t)
			logout(t, a)
			fresh := newFake(false)
			fresh.qr <- QRItem{Event: "code", Code: "new-login"}
			a.opener.queue(fresh)
			if err := a.eng.Connect(t.Context(), "s"); err != nil {
				t.Fatal(err)
			}
			if a.eng.WaitForQR(t.Context(), "s", 5*time.Second) == nil {
				t.Fatal("no QR code")
			}
			row, err := a.store.Get(t.Context(), "s")
			if err != nil {
				t.Fatal(err)
			}
			if _, jid := a.eng.Snapshot("s"); jid != nil || row.JID != "" || opener.asked[1] != "" {
				t.Fatalf("the runtime names %v, the row %q, devices asked for %q", jid, row.JID, opener.asked)
			}
		})
	}
}

// An enable that meets a running archive is not an error. The archive decides what becomes of the session.
func TestLoadDuringArchiveIsNoError(t *testing.T) {
	t.Parallel()
	a := newArchive(t)
	a.connect(t)
	clearing, release := a.holdClear()
	archived := make(chan error, 1)
	go func() { archived <- a.archive(context.Background()) }()
	<-clearing
	row, err := a.store.Get(t.Context(), "s")
	if err != nil {
		t.Fatal(err)
	}
	if err := a.eng.Load(t.Context(), row); err != nil {
		t.Fatal(err)
	}
	release()
	if err := wantEnd(t, "archive", archived); err != nil {
		t.Fatal(err)
	}
	if a.opener.count() != 1 || a.eng.Loaded("s") {
		t.Fatalf("%d clients, loaded %v", a.opener.count(), a.eng.Loaded("s"))
	}
}
