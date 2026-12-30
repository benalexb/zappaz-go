package wa

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/socket"
	"go.mau.fi/whatsmeow/types/events"
)

// refused is what whatsmeow returns when WhatsApp answers the websocket request with an error status.
func refused(status int) error {
	return socket.ErrWithStatusCode{StatusCode: status}
}

// newRefused is a boot whose connects run at once. WhatsApp refuses the first ones.
func newRefused(t *testing.T, pause time.Duration, times int) *boot {
	t.Helper()
	b := newBoot(t, 1)
	b.eng.redialPause = pause
	var dials atomic.Int32
	b.refuse = func(string) error {
		if n := int(dials.Add(1)); n <= times {
			return refused([]int{403, 429}[n%2])
		}
		return nil
	}
	b.release()
	return b
}

// waitRefused waits until the startup is over and s0 waits for its next dial.
func (b *boot) waitRefused(t *testing.T) {
	t.Helper()
	b.turnsOver(t)
	b.wantStatus(t, "connecting")
	if b.opened("s0") != 1 || len(b.live()) != 0 {
		t.Fatalf("%d clients, connected %v", b.opened("s0"), b.live())
	}
}

// wantStatus checks the runtime and the row.
func (b *boot) wantStatus(t *testing.T, want string) {
	t.Helper()
	status, _ := b.eng.Status("s0")
	if row, _ := b.store.Get(t.Context(), "s0"); status != want || row.Status != want {
		t.Fatalf("status %q, stored %q, want %q", status, row.Status, want)
	}
}

// wantClients checks that no other dial follows, with pauses that are much shorter than this wait.
func (b *boot) wantClients(t *testing.T, want int) {
	t.Helper()
	time.Sleep(30 * time.Millisecond)
	if got := b.opened("s0"); got != want {
		t.Fatalf("%d clients, want %d", got, want)
	}
}

// context is the context of the last connection.
func (rt *Runtime) context() context.Context {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.bg
}

func (f *recForward) connections() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, len(f.items))
	for i, item := range f.items {
		out[i] = item.Connection
	}
	return out
}

func TestRefusedSessionConnectsLater(t *testing.T) {
	t.Parallel()
	b := newRefused(t, time.Millisecond, 3)
	b.fwd.on = func() { // global webhooks carry the status of this moment
		sent := b.fwd.connections()
		if status, _ := b.eng.Status("s0"); status != sent[len(sent)-1] {
			t.Errorf("%s was sent with the status %s", sent[len(sent)-1], status)
		}
	}
	b.start(t)
	eventually(t, "the session connects", func() bool { return len(b.live()) == 1 })
	b.client("s0").emit(&events.Connected{}) // an old client changes nothing
	b.mu.Lock()
	last := b.clients["s0"][len(b.clients["s0"])-1]
	b.mu.Unlock()
	last.emit(&events.Connected{})
	b.wantStatus(t, "open")
	if got := b.opened("s0"); got != 4 {
		t.Fatalf("%d clients", got)
	}
	if got := b.fwd.connections(); !slices.Equal(got, []string{"close", "connecting", "close", "connecting", "close", "connecting", "open"}) {
		t.Fatalf("webhooks %v", got)
	}
	for _, item := range b.fwd.closes() {
		if last := item.LastDisconnect; last == nil || last.Reason != "connect_failed" || last.StatusCode != nil {
			t.Fatalf("close %+v", last)
		}
	}
}

// After the last attempt the session stays closed. A person starts a new series.
func TestRefusedSessionGivesUp(t *testing.T) {
	t.Parallel()
	b := newRefused(t, time.Microsecond, 1000)
	b.start(t)
	dialed := func(times int) func() bool { return func() bool { return b.opened("s0") >= times } }
	eventually(t, "it gives up", dialed(1+redialLimit))
	b.wantClients(t, 1+redialLimit)
	b.wantStatus(t, "close")
	if got := b.fwd.connections(); len(got) != 2*redialLimit+1 || got[len(got)-1] != "close" {
		t.Fatalf("webhooks %v", got)
	}
	if err := b.eng.Connect(t.Context(), "s0"); err == nil {
		t.Fatal("the connect did not report the refusal")
	}
	eventually(t, "it gives up again", dialed(2*(1+redialLimit)))
	b.wantClients(t, 2*(1+redialLimit))
}

// Not only the socket can fail: the stored login comes from the database.
func TestFailedOpenIsRepeated(t *testing.T) {
	t.Parallel()
	b := newBoot(t, 1)
	b.eng.redialPause = time.Hour
	b.openErr = errors.New("database down")
	b.start(t)
	b.waitRefused(t)
}

// While the session waits, a connect dials at once. When it is refused too, the wait starts again from the beginning.
func TestConnectRefusedSession(t *testing.T) {
	t.Parallel()
	b := newRefused(t, time.Hour, 2)
	b.start(t)
	b.waitRefused(t)
	rt := b.eng.runtime("s0")
	first := rt.context()
	if err := b.eng.Connect(t.Context(), "s0"); err == nil {
		t.Fatal("the connect did not report the refusal")
	}
	b.wantStatus(t, "connecting")
	second := rt.context()
	rt.mu.Lock()
	redials := rt.redials
	rt.mu.Unlock()
	if redials != 1 {
		t.Fatalf("%d failed dials", redials)
	}
	if err := b.eng.Connect(t.Context(), "s0"); err != nil || len(b.live()) != 1 {
		t.Fatalf("connect %v, connected %v", err, b.live())
	}
	if first.Err() == nil || second.Err() == nil {
		t.Fatal("a wait goes on")
	}
	b.wantClients(t, 3)
}

// A logout, disable, archive or delete ends the wait.
func TestEndRefusedSession(t *testing.T) {
	t.Parallel()
	for name, tc := range endActions() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := newRefused(t, time.Hour, 1)
			b.start(t)
			b.waitRefused(t)
			if err := tc.run(t.Context(), b, "s0"); err != nil {
				t.Fatal(err)
			}
			b.wantClosedRow(t, "s0")
			if got := b.devices.list(); !slices.Equal(got, []string{"device-s0"}) {
				t.Fatalf("deleted devices %v", got)
			}
			if b.eng.Loaded("s0") != tc.stays || b.opened("s0") != 1 {
				t.Fatalf("loaded %v, %d clients", b.eng.Loaded("s0"), b.opened("s0"))
			}
		})
	}
}

// A logout that comes while the dial fails must not leave a wait behind.
func TestLogoutDuringRefusal(t *testing.T) {
	t.Parallel()
	for name, tc := range endActions() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := newBoot(t, 1)
			b.eng.redialPause = time.Hour
			b.refuse = func(string) error { return refused(403) }
			b.start(t)
			b.waitBlocked(t, 1)
			rt := b.eng.runtime("s0")
			done := make(chan error, 1)
			go func() { done <- tc.run(t.Context(), b, "s0") }()
			eventually(t, "the logout runs", func() bool {
				rt.mu.Lock()
				defer rt.mu.Unlock()
				return rt.logout != nil
			})
			b.release()
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			b.wantClosedRow(t, "s0")
		})
	}
}

// The request of an archive can end while the failed dial stores its state. Then the session stays as it was, and it has
// to dial again.
func TestArchiveGivesUpDuringRefusal(t *testing.T) {
	t.Parallel()
	for nth, event := range []string{"close", "connecting"} {
		t.Run(event, func(t *testing.T) {
			t.Parallel()
			b := newRefused(t, time.Millisecond, 1)
			archived := make(chan error, 1)
			events := 0
			b.fwd.on = func() {
				if events++; events != nth+1 {
					return
				}
				rt := b.eng.runtime("s0")
				ctx, cancel := context.WithCancel(context.Background())
				done := make(chan error, 1)
				go func() {
					done <- b.eng.Archive(ctx, "s0", func(context.Context) error { return errors.New("marked") })
				}()
				eventually(t, "the archive waits for the dial", func() bool {
					rt.mu.Lock()
					defer rt.mu.Unlock()
					return rt.logout != nil
				})
				cancel()
				archived <- <-done
			}
			b.start(t)
			eventually(t, "the session connects", func() bool { return len(b.live()) == 1 })
			if err := <-archived; !errors.Is(err, context.Canceled) {
				t.Fatalf("archive %v", err)
			}
			if got := b.opened("s0"); got != 2 {
				t.Fatalf("%d clients", got)
			}
		})
	}
}

// The shutdown signal and Stop end the wait. The row stays connecting: the next server connects the session.
func TestStopRefusedSession(t *testing.T) {
	t.Parallel()
	b := newRefused(t, time.Microsecond, 0)
	serving, cancel := context.WithCancel(t.Context())
	b.refuse = func(string) error {
		cancel()
		return refused(403)
	}
	if err := b.eng.Start(t.Context(), serving); err != nil {
		t.Fatal(err)
	}
	b.waitRefused(t)
	b.wantClients(t, 1)
	b.wantStatus(t, "connecting")

	b = newRefused(t, time.Hour, 1)
	b.start(t)
	b.waitRefused(t)
	begin := time.Now()
	b.eng.Stop(t.Context())
	if took := time.Since(begin); took > 5*time.Second {
		t.Fatalf("Stop took %s", took)
	}
	b.wantStatus(t, "connecting")
}

// What WhatsApp itself says over an open socket ends the connection, and so does a refused session without a login.
func TestFinalRefusalsAreNotRepeated(t *testing.T) {
	t.Parallel()
	loggedOut := func(reason events.ConnectFailureReason) any {
		return &events.LoggedOut{OnConnect: true, Reason: reason}
	}
	for name, evt := range map[string]any{
		"logged out":   loggedOut(events.ConnectFailureLoggedOut),
		"locked":       loggedOut(events.ConnectFailureMainDeviceGone),
		"banned":       loggedOut(events.ConnectFailureUnknownLogout),
		"temporary":    &events.TemporaryBan{},
		"outdated":     &events.ClientOutdated{},
		"replaced":     &events.StreamReplaced{},
		"other reason": &events.ConnectFailure{Reason: events.ConnectFailureGeneric},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := newRefused(t, time.Microsecond, 0)
			b.start(t)
			b.turnsOver(t)
			b.client("s0").emit(evt)
			b.wantClients(t, 1)
			b.wantStatus(t, "close")
		})
	}
	t.Run("no login", func(t *testing.T) {
		t.Parallel()
		b := newRefused(t, time.Microsecond, 1000)
		b.editRow("s0", func(row *Row) { row.DeviceJID, row.JID = "", "" })
		b.start(t)
		b.turnsOver(t)
		b.wantClients(t, 1)
		b.wantStatus(t, "close")
	})
}

func TestRedialDelay(t *testing.T) {
	t.Parallel()
	seen := map[time.Duration]bool{}
	for failed, minutes := range []int{1, 2, 4, 8, 16, 32, 60, 60, 60, 60} {
		least := time.Duration(minutes) * time.Minute
		for range 100 {
			if got := redialDelay(redialPause, failed); got < least || got > least*3/2 {
				t.Fatalf("after %d failed dials: %s", failed, got)
			} else if failed == 0 {
				seen[got] = true
			}
		}
	}
	if len(seen) < 2 {
		t.Fatal("the pause has no random part")
	}
}
