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
