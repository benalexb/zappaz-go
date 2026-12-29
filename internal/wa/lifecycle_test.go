package wa

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image/png"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	appev "github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"github.com/skip2/go-qrcode"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

func TestQRCodePNGSize(t *testing.T) {
	t.Parallel()
	raw, err := QRCodePNG("pairing-code")
	if err != nil {
		t.Fatal(err)
	}
	buf, err := base64.StdEncoding.DecodeString(raw)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(buf))
	if err != nil {
		t.Fatal(err)
	}
	q, err := qrcode.New("pairing-code", qrcode.Highest)
	if err != nil {
		t.Fatal(err)
	}
	q.DisableBorder = true
	want := (len(q.Bitmap()) + 6) * 4
	if img.Bounds().Dx() != want || img.Bounds().Dy() != want {
		t.Fatalf("size %d want %d", img.Bounds().Dx(), want)
	}
}

func TestLifecycle(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("connected and disconnect", func(t *testing.T) {
		t.Parallel()
		cli := newFake(true)
		eng, fwd := testEngine(t, cli)
		if err := eng.Connect(ctx, "s"); err != nil {
			t.Fatal(err)
		}
		cli.emit(&events.Connected{})
		if status, _ := eng.Status("s"); status != "open" {
			t.Fatalf("status %s", status)
		}
		cli.emit(&events.Disconnected{})
		if status, _ := eng.Status("s"); status != "connecting" {
			t.Fatalf("after disconnect %s", status)
		}
		reasons := fwd.reasons()
		if len(reasons) < 2 || reasons[len(reasons)-2] != "connection_closed" || reasons[len(reasons)-1] != "" {
			t.Fatalf("reasons %v", reasons)
		}
	})

	t.Run("remote logout clears messages", func(t *testing.T) {
		t.Parallel()
		cli := newFake(true)
		eng, _ := testEngine(t, cli)
		sink := eng.sink.(*recSink)
		if err := eng.Connect(ctx, "s"); err != nil {
			t.Fatal(err)
		}
		cli.emit(&events.Connected{})
		cli.emit(&events.LoggedOut{OnConnect: true, Reason: events.ConnectFailureLoggedOut})
		if status, _ := eng.Status("s"); status != "close" {
			t.Fatalf("status %s", status)
		}
		if sink.count() != 1 || !cli.deleted() {
			t.Fatalf("cleared %d deleted %v", sink.count(), cli.deleted())
		}
		cli.emit(&events.Connected{})
		if status, _ := eng.Status("s"); status != "close" {
			t.Fatalf("stale connected %s", status)
		}
		if sink.count() != 1 {
			t.Fatalf("cleared again %d", sink.count())
		}
	})

	t.Run("locked keeps messages", func(t *testing.T) {
		t.Parallel()
		cli := newFake(true)
		eng, fwd := testEngine(t, cli)
		sink := eng.sink.(*recSink)
		if err := eng.Connect(ctx, "s"); err != nil {
			t.Fatal(err)
		}
		cli.user = "1555@s.whatsapp.net"
		cli.emit(&events.Connected{})
		cli.emit(&events.LoggedOut{OnConnect: true, Reason: events.ConnectFailureMainDeviceGone})
		if status, _ := eng.Status("s"); status != "close" {
			t.Fatalf("status %s", status)
		}
		if sink.count() != 0 || cli.deleted() {
			t.Fatalf("cleared %d deleted %v", sink.count(), cli.deleted())
		}
		if got := fwd.lastReason(); got != "locked" {
			t.Fatalf("reason %s", got)
		}
	})

	t.Run("temporary ban deletes the device", func(t *testing.T) {
		t.Parallel()
		cli := newFake(true)
		eng, fwd := testEngine(t, cli)
		if err := eng.Connect(ctx, "s"); err != nil {
			t.Fatal(err)
		}
		cli.emit(&events.TemporaryBan{Code: events.TempBanBlockedByUsers, Expire: time.Hour})
		if !cli.deleted() || fwd.lastReason() != "temporary_ban" {
			t.Fatalf("deleted %v reason %s", cli.deleted(), fwd.lastReason())
		}
	})

	t.Run("stream replaced keeps the device", func(t *testing.T) {
		t.Parallel()
		cli := newFake(true)
		eng, fwd := testEngine(t, cli)
		if err := eng.Connect(ctx, "s"); err != nil {
			t.Fatal(err)
		}
		cli.emit(&events.StreamReplaced{})
		if cli.deleted() || cli.reconnect || fwd.lastReason() != "replaced" {
			t.Fatalf("deleted %v reconnect %v reason %s", cli.deleted(), cli.reconnect, fwd.lastReason())
		}
	})

	t.Run("seventh qr closes", func(t *testing.T) {
		t.Parallel()
		cli := newFake(false)
		eng, fwd := testEngine(t, cli)
		if err := eng.Connect(ctx, "s"); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 7; i++ {
			cli.qr <- QRItem{Event: "code", Code: "pairing-code"}
		}
		waitStatus(t, eng, "close")
		waitReason(t, fwd, "qr_timeout")
		if eng.QRCodeBase64("s") != nil {
			t.Fatal("qr still set")
		}
	})

	t.Run("qr timeout clears the code", func(t *testing.T) {
		t.Parallel()
		cli := newFake(false)
		eng, fwd := testEngine(t, cli)
		if err := eng.Connect(ctx, "s"); err != nil {
			t.Fatal(err)
		}
		cli.qr <- QRItem{Event: "code", Code: "pairing-code"}
		waitQR(t, eng)
		cli.qr <- QRItem{Event: "timeout"}
		waitStatus(t, eng, "close")
		waitReason(t, fwd, "qr_timeout")
		if eng.QRCodeBase64("s") != nil {
			t.Fatal("qr still set")
		}
	})
}

// An app that only has webhooks learns from the close that the phone removed the device.
func TestRemoteLogoutForwardsClose(t *testing.T) {
	t.Parallel()
	for name, evt := range map[string]*events.LoggedOut{
		"removed on the phone": {Reason: events.ConnectFailureLoggedOut},
		"refused on connect":   {OnConnect: true, Reason: events.ConnectFailureLoggedOut},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a := newArchive(t)
			a.connect(t)
			fwd := a.eng.forward.(*recForward)
			before := len(fwd.closes())
			// A receiver sees the session closed, in the webhook body and in the API.
			fwd.on = func() {
				if status, jid := a.eng.Snapshot("s"); status != "close" || jid != nil {
					t.Errorf("session in the webhook: status %s jid %v", status, jid)
				}
				a.wantClosedRow(t, "")
			}
			// The close must not wait for the cleanup, which can take long or fail.
			atCleanup := -1
			a.sink.clear = func() error {
				atCleanup = len(fwd.closes()) - before
				return errors.New("storage down")
			}
			a.cli.emit(evt)
			a.cli.emit(evt)
			got := fwd.closes()[before:]
			if atCleanup != 1 || len(got) != 1 {
				t.Fatalf("closes at the cleanup %d, in total %v", atCleanup, got)
			}
			rt := a.eng.runtime("s")
			last := got[0].LastDisconnect
			if got[0].QR != nil || got[0].IsNewLogin || last == nil || last.StatusCode == nil || *last.StatusCode != 401 ||
				last.Reason != "logged_out" || last.Date != iso(*rt.disconnected) {
				t.Fatalf("payload %+v lastDisconnect %+v", got[0], last)
			}
		})
	}
}

// An event that was still being handled must not reach the app after the close, or it would show a number that is
// logged out as connecting. A row that could not be stored does not hold the close back.
func TestRemoteLogoutCloseComesLast(t *testing.T) {
	t.Parallel()
	a := newArchive(t)
	a.connect(t)
	a.store.fail(errors.New("database down"))
	fwd := a.eng.forward.(*recForward)
	before := len(fwd.reasons())
	rt := a.eng.runtime("s")
	rt.mu.Lock()
	rt.pending.Add(1) // as in handle, for a Disconnected
	rt.mu.Unlock()
	handled := make(chan error, 1)
	go func() {
		a.cli.emit(&events.LoggedOut{Reason: events.ConnectFailureLoggedOut})
		handled <- nil
	}()
	wantBlocked(t, "logout", handled)
	rt.forwardConnection("connecting", nil, false, nil)
	rt.pending.Done()
	_ = wantEnd(t, "logout", handled)
	if got := fwd.reasons()[before:]; !slices.Equal(got, []string{"", "logged_out"}) {
		t.Fatalf("forwarded %q", got)
	}
}

// Whoever asks for a logout, a disable, an archive or a delete knows about it. That also holds when WhatsApp reports the
// logout while it runs.
func TestRequestedLogoutForwardsNothing(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"logout", "disable", "archive", "delete"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a := newArchive(t)
			a.connect(t)
			fwd := a.eng.forward.(*recForward)
			before := len(fwd.reasons())
			started, release := a.cli.holdLogout()
			done := make(chan error, 1)
			go func() { done <- sessionEnds[name](a) }()
			<-started
			a.cli.emit(&events.LoggedOut{Reason: events.ConnectFailureLoggedOut})
			release()
			if err := wantEnd(t, name, done); err != nil {
				t.Fatal(err)
			}
			if got := fwd.reasons()[before:]; len(got) != 0 {
				t.Fatalf("forwarded %q", got)
			}
		})
	}
}

func TestOpenRowWithoutClientConnects(t *testing.T) {
	cli := newFake(true)
	eng, _ := testEngine(t, cli)
	err := eng.Load(t.Context(), Row{
		ID: "s", UserID: "u", Enabled: true, Status: "open", DisplayName: "n",
		DeviceJID: "device", Config: Config{ClientConnectionName: "ZappaZ"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !cli.didOpen() || !cli.hasHandler() {
		t.Fatal("saved open status did not open a socket")
	}
	status, ok := eng.Status("s")
	if !ok || status != "connecting" {
		t.Fatalf("status %s", status)
	}
}

// After a close that keeps its client (stream replaced, client outdated, connect failure), Connect must dial
// a new client instead of treating the old one as live.
func TestConnectAfterTerminalClose(t *testing.T) {
	t.Parallel()
	for name, evt := range map[string]any{
		"stream replaced": &events.StreamReplaced{},
		"client outdated": &events.ClientOutdated{},
		"connect failure": &events.ConnectFailure{Reason: events.ConnectFailureServiceUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			old := newFake(true)
			eng, _ := testEngine(t, old)
			opener := eng.opener.(*fakeOpener)
			if err := eng.Connect(ctx, "s"); err != nil {
				t.Fatal(err)
			}
			old.emit(&events.Connected{})
			old.emit(evt)
			if status, _ := eng.Status("s"); status != "close" {
				t.Fatalf("status after %s: %s", name, status)
			}
			fresh := newFake(true)
			opener.queue(fresh)
			if err := eng.Connect(ctx, "s"); err != nil {
				t.Fatalf("second connect: %v", err)
			}
			if status, _ := eng.Status("s"); status != "connecting" {
				t.Fatalf("Connect after %s left status %q", name, status)
			}
			if opener.count() != 2 || !fresh.didOpen() || !fresh.hasHandler() {
				t.Fatalf("opens %d fresh opened %v handler %v", opener.count(), fresh.didOpen(), fresh.hasHandler())
			}
			if old.reconnect || old.disconnects() == 0 || old.deleted() {
				t.Fatalf("old client reconnect %v disconnects %d deleted %v", old.reconnect, old.disconnects(), old.deleted())
			}
			old.emit(&events.Connected{})
			if status, _ := eng.Status("s"); status != "connecting" {
				t.Fatalf("event from the replaced client changed status to %s", status)
			}
			fresh.emit(&events.Connected{})
			if status, _ := eng.Status("s"); status != "open" {
				t.Fatalf("new client connected, status %s", status)
			}
			if n := eng.sink.(*recSink).count(); n != 0 {
				t.Fatalf("the reconnect deleted the messages %d times", n)
			}
		})
	}
}

// The terminal-close fix must not let a live or reconnecting client be replaced.
func TestConnectKeepsLiveClient(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	cli := newFake(true)
	eng, _ := testEngine(t, cli)
	opener := eng.opener.(*fakeOpener)
	if err := eng.Connect(ctx, "s"); err != nil {
		t.Fatal(err)
	}
	cli.emit(&events.Connected{})
	err := eng.Connect(ctx, "s")
	var appErr *apperr.Error
	if !errors.As(err, &appErr) || appErr.Status != 400 || appErr.Message != "Session is already connected" {
		t.Fatalf("connect while open: %v", err)
	}
	rt := eng.runtime("s")
	// Start and Load reach beginConnect without the Engine.Connect status check.
	if err := rt.beginConnect(ctx); err != nil {
		t.Fatal(err)
	}
	if status, _ := eng.Status("s"); status != "open" {
		t.Fatalf("status %s", status)
	}
	cli.emit(&events.Disconnected{})
	if status, _ := eng.Status("s"); status != "connecting" {
		t.Fatalf("after disconnect %s", status)
	}
	if err := rt.beginConnect(ctx); err != nil {
		t.Fatal(err)
	}
	if opener.count() != 1 || cli.disconnects() != 0 {
		t.Fatalf("opens %d disconnects %d", opener.count(), cli.disconnects())
	}
	cli.emit(&events.Connected{})
	if status, _ := eng.Status("s"); status != "open" {
		t.Fatalf("auto reconnect status %s", status)
	}
}

// Keeping the client after a stream replacement is what lets a logout still remove the device.
func TestLogoutAfterStreamReplacedDeletesDevice(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	cli := newFake(true)
	eng, _ := testEngine(t, cli)
	if err := eng.Connect(ctx, "s"); err != nil {
		t.Fatal(err)
	}
	cli.emit(&events.Connected{})
	cli.emit(&events.StreamReplaced{})
	if err := eng.Logout(ctx, "s"); err != nil {
		t.Fatal(err)
	}
	if !cli.deleted() {
		t.Fatal("device kept after logout")
	}
}

// Connect pressed while a logout of a replaced session is running must not dial yet. The logout would otherwise drop the
// new client without disconnecting it and delete the device under it.
func TestConnectDuringLogoutWaits(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	cli := newFake(true)
	eng, _ := testEngine(t, cli)
	opener := eng.opener.(*fakeOpener)
	if err := eng.Connect(ctx, "s"); err != nil {
		t.Fatal(err)
	}
	cli.emit(&events.Connected{})
	cli.emit(&events.StreamReplaced{})
	started, release := cli.holdLogout()
	loggedOut, connected := make(chan error, 1), make(chan error, 1)
	go func() { loggedOut <- eng.Logout(ctx, "s") }()
	<-started
	fresh := newFake(true)
	opener.queue(fresh)
	go func() { connected <- eng.Connect(ctx, "s") }()
	wantBlocked(t, "connect", connected)
	if opener.count() != 1 {
		t.Fatalf("dialed during the logout: %d clients", opener.count())
	}
	release()
	if err := wantEnd(t, "logout", loggedOut); err != nil {
		t.Fatal(err)
	}
	if err := wantEnd(t, "connect", connected); err != nil {
		t.Fatal(err)
	}
	if opener.count() != 2 || !fresh.didOpen() || fresh.disconnects() != 0 || fresh.deleted() || !cli.deleted() {
		t.Fatalf("%d clients, new one opened %v disconnects %d deleted %v, old one deleted %v",
			opener.count(), fresh.didOpen(), fresh.disconnects(), fresh.deleted(), cli.deleted())
	}
}

// A logout that starts while Connect is still dialing must wait for the dial and then log out the client it
// opened. Otherwise the logout sees no client, and the dial then brings the session back to open.
func TestLogoutDuringDialLogsOutNewClient(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	old := newFake(true)
	eng, _ := testEngine(t, old)
	opener := eng.opener.(*fakeOpener)
	if err := eng.Connect(ctx, "s"); err != nil {
		t.Fatal(err)
	}
	old.emit(&events.Connected{})
	old.emit(&events.StreamReplaced{})
	fresh := newFake(true)
	opener.queue(fresh)
	entered, release := opener.holdOpen()
	connected := make(chan error, 1)
	go func() { connected <- eng.Connect(ctx, "s") }()
	<-entered
	loggedOut := make(chan error, 1)
	go func() { loggedOut <- eng.Logout(ctx, "s") }()
	select {
	case err := <-loggedOut:
		release()
		t.Fatalf("logout returned while a dial was running: %v (connect: %v)", err, <-connected)
	case <-time.After(100 * time.Millisecond):
	}
	release()
	if err := <-connected; err != nil {
		t.Fatal(err)
	}
	if err := <-loggedOut; err != nil {
		t.Fatal(err)
	}
	if !fresh.deleted() || fresh.disconnects() == 0 {
		t.Fatalf("new client deleted %v disconnects %d", fresh.deleted(), fresh.disconnects())
	}
	fresh.emit(&events.Connected{})
	if status, _ := eng.Status("s"); status != "close" {
		t.Fatalf("status after logout %s", status)
	}
}

// Deleting a session while Connect is still dialing must not leave the new client connected after the
// runtime is gone.
func TestDeleteDuringDialDropsNewClient(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	old := newFake(true)
	eng, _ := testEngine(t, old)
	opener := eng.opener.(*fakeOpener)
	if err := eng.Connect(ctx, "s"); err != nil {
		t.Fatal(err)
	}
	old.emit(&events.Connected{})
	old.emit(&events.StreamReplaced{})
	fresh := newFake(true)
	opener.queue(fresh)
	entered, release := opener.holdOpen()
	connected := make(chan error, 1)
	go func() { connected <- eng.Connect(ctx, "s") }()
	<-entered
	unloaded := make(chan error, 1)
	go func() { unloaded <- eng.Unload(ctx, "s", UnloadDelete) }()
	select {
	case err := <-unloaded:
		release()
		t.Fatalf("delete returned while a dial was running: %v (connect: %v)", err, <-connected)
	case <-time.After(100 * time.Millisecond):
	}
	release()
	if err := <-connected; err != nil {
		t.Fatal(err)
	}
	if err := <-unloaded; err != nil {
		t.Fatal(err)
	}
	if !fresh.deleted() || fresh.disconnects() == 0 || eng.Loaded("s") {
		t.Fatalf("new client deleted %v disconnects %d loaded %v", fresh.deleted(), fresh.disconnects(), eng.Loaded("s"))
	}
}

func testEngine(t *testing.T, cli *fakeClient) (*Engine, *recForward) {
	t.Helper()
	fwd := &recForward{}
	eng := NewWith(Deps{
		Store: &memStore{rows: map[string]Row{
			"s": {ID: "s", UserID: "u", Enabled: true, Status: "close", DisplayName: "n", Config: Config{ClientConnectionName: "ZappaZ"}},
		}},
		Opener:  &fakeOpener{cli: cli},
		Sink:    &recSink{},
		Forward: fwd,
	})
	t.Cleanup(func() { eng.Stop(context.Background()) })
	return eng, fwd
}

func waitStatus(t *testing.T, eng *Engine, want string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if status, _ := eng.Status("s"); status == want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	status, _ := eng.Status("s")
	t.Fatalf("status %s want %s", status, want)
}

func waitReason(t *testing.T, fwd *recForward, want string) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if fwd.lastReason() == want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("reason %s", fwd.lastReason())
}

func waitQR(t *testing.T, eng *Engine) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if eng.QRCodeBase64("s") != nil {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("qr missing")
}

type fakeClient struct {
	fakeHistory
	mu      sync.Mutex
	handler func(any) bool
	paired  bool
	opened  bool
	drops   int
	// logoutStarted and logoutGate are set by holdLogout.
	logoutStarted chan struct{}
	logoutGate    chan struct{}
	qr            chan QRItem
	gone          bool
	reconnect     bool
	user          string
	rejectedFrom  string
	rejectedID    string
	logouts       int
	logoutErr     error
	deleteErr     error
}

func newFake(paired bool) *fakeClient {
	return &fakeClient{paired: paired, qr: make(chan QRItem, 8), reconnect: true}
}

func (f *fakeClient) emit(evt any) bool {
	f.mu.Lock()
	h := f.handler
	f.mu.Unlock()
	if h == nil {
		return false
	}
	return h(evt)
}

func (f *fakeClient) Connect() error {
	f.mu.Lock()
	f.opened = true
	f.mu.Unlock()
	return nil
}
func (f *fakeClient) didOpen() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.opened
}
func (f *fakeClient) hasHandler() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.handler != nil
}
func (f *fakeClient) Disconnect() {
	f.mu.Lock()
	f.drops++
	f.mu.Unlock()
}
func (f *fakeClient) disconnects() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.drops
}
func (f *fakeClient) Logout(context.Context) error {
	f.mu.Lock()
	started, gate, err := f.logoutStarted, f.logoutGate, f.logoutErr
	f.logouts++
	f.mu.Unlock()
	if gate != nil {
		close(started)
		<-gate
	}
	return err
}

// holdLogout makes the next Logout block until release is called. started closes once Logout is waiting.
func (f *fakeClient) holdLogout() (started <-chan struct{}, release func()) {
	s, g := make(chan struct{}), make(chan struct{})
	f.mu.Lock()
	f.logoutStarted, f.logoutGate = s, g
	f.mu.Unlock()
	return s, func() { close(g) }
}
func (f *fakeClient) Paired() bool      { return f.paired }
func (f *fakeClient) DeviceJID() string { return "" }
func (f *fakeClient) UserJID() string   { return f.user }
func (f *fakeClient) LID() string       { return "" }
func (f *fakeClient) QR(context.Context) (<-chan QRItem, error) {
	if f.paired {
		return nil, ErrAlreadyPaired
	}
	return f.qr, nil
}
func (f *fakeClient) Delete(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.deleteErr != nil {
		return f.deleteErr
	}
	f.gone = true
	return nil
}
func (f *fakeClient) deleted() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.gone
}
func (f *fakeClient) OnEvent(fn func(any) bool) {
	f.mu.Lock()
	f.handler = fn
	f.mu.Unlock()
}
func (f *fakeClient) SendPresence(context.Context, bool) error { return nil }
func (f *fakeClient) SubscribePresence(context.Context, string) error {
	return nil
}
func (f *fakeClient) SetAutoReconnect(on bool) { f.reconnect = on }
func (f *fakeClient) RejectCall(_ context.Context, from, callID string) error {
	f.mu.Lock()
	f.rejectedFrom = from
	f.rejectedID = callID
	f.mu.Unlock()
	return nil
}
func (f *fakeClient) GetProfilePictureInfo(context.Context, types.JID, *whatsmeow.GetProfilePictureParams) (*types.ProfilePictureInfo, error) {
	return nil, nil
}

type fakeOpener struct {
	mu    sync.Mutex
	cli   Client
	next  []Client // returned in order before falling back to cli
	opens int
	// entered and gate are set by holdOpen.
	entered chan struct{}
	gate    chan struct{}
}

func (o *fakeOpener) Open(context.Context, string, string, func() (string, bool), func(error) bool) (Client, string, error) {
	o.mu.Lock()
	o.opens++
	cli := o.cli
	if len(o.next) > 0 {
		cli = o.next[0]
		o.next = o.next[1:]
	}
	entered, gate := o.entered, o.gate
	o.entered, o.gate = nil, nil
	o.mu.Unlock()
	if gate != nil {
		close(entered)
		<-gate
	}
	return cli, "", nil
}

// holdOpen makes the next Open block until release is called. entered closes once Open is waiting.
func (o *fakeOpener) holdOpen() (entered <-chan struct{}, release func()) {
	e, g := make(chan struct{}), make(chan struct{})
	o.mu.Lock()
	o.entered, o.gate = e, g
	o.mu.Unlock()
	return e, func() { close(g) }
}

func (o *fakeOpener) queue(cli Client) {
	o.mu.Lock()
	o.next = append(o.next, cli)
	o.mu.Unlock()
}

func (o *fakeOpener) count() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.opens
}

type memStore struct {
	memHistory
	mu   sync.Mutex
	rows map[string]Row
}

func (s *memStore) Persist(context.Context, string, Persisted) error { return nil }
func (s *memStore) UpdatePicture(context.Context, string, *string) (bool, error) {
	return false, nil
}
func (s *memStore) DeviceJIDs(context.Context) (map[string]struct{}, error) {
	return map[string]struct{}{}, nil
}
func (s *memStore) Active(context.Context) ([]Row, error) { return nil, nil }
func (s *memStore) MarkConnecting(context.Context) error  { return nil }
func (s *memStore) Get(_ context.Context, id string) (Row, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	row, ok := s.rows[id]
	if !ok {
		return Row{}, ErrNotFound
	}
	return row, nil
}
func (s *memStore) Conversation(context.Context, string, string) (string, bool, bool, error) {
	return "", false, false, nil
}
func (s *memStore) PrivateConversation(context.Context, string, string) (string, bool, error) {
	return "", false, nil
}

type recSink struct {
	mu sync.Mutex
	n  int
	// clear replaces the result of ClearSessionMessages. It runs without the lock.
	clear func() error
	raw   func(waID, chatJID string) (*normalize.Envelope, error)
	// groupErr answers StoreGroupNames. groups keeps every name it was given.
	groupErr error
	groups   []GroupName
}

func (s *recSink) ClearSessionMessages(context.Context, string) error {
	s.mu.Lock()
	s.n++
	clear := s.clear
	s.mu.Unlock()
	if clear != nil {
		return clear()
	}
	return nil
}

func (s *recSink) StoreMessage(context.Context, string, *normalize.Envelope, appev.Source, string, string) (*StoredRef, error) {
	return nil, nil
}

func (s *recSink) UpdateMessage(context.Context, string, normalize.Key, MessageUpdate, string) error {
	return nil
}

func (s *recSink) DeleteChatMessages(context.Context, string, string) error { return nil }

func (s *recSink) StoreContacts(context.Context, string, []ContactChange) (BatchCounts, error) {
	return BatchCounts{}, nil
}

func (s *recSink) StoreChatSummaries(context.Context, string, []ChatSummary) (BatchCounts, error) {
	return BatchCounts{}, nil
}

func (s *recSink) StoreGroupNames(_ context.Context, _ string, names []GroupName) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.groups = append(s.groups, names...)
	return s.groupErr
}

func (s *recSink) groupNames() []GroupName {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.groups)
}

func (s *recSink) EnrichContactPhones(context.Context, string, func(context.Context, string) (string, error), []string) error {
	return nil
}

func (s *recSink) FindRawMessage(_ context.Context, _, waID, chatJID string) (*normalize.Envelope, error) {
	if s.raw == nil {
		return nil, nil
	}
	return s.raw(waID, chatJID)
}

func (s *recSink) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.n
}

type recForward struct {
	mu    sync.Mutex
	items []connectionUpdate
	// on runs after each event, without the lock. Set it before the events start.
	on func()
}

func (f *recForward) Forward(_ string, _ string, payload any) {
	body, ok := payload.(connectionUpdate)
	if !ok {
		return
	}
	f.mu.Lock()
	f.items = append(f.items, body)
	f.mu.Unlock()
	if f.on != nil {
		f.on()
	}
}

func (f *recForward) closes() []connectionUpdate {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []connectionUpdate
	for _, item := range f.items {
		if item.Connection == "close" {
			out = append(out, item)
		}
	}
	return out
}

func (f *recForward) reasons() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, len(f.items))
	for i, item := range f.items {
		if item.LastDisconnect != nil {
			out[i] = item.LastDisconnect.Reason
		}
	}
	return out
}

func (f *recForward) lastReason() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.items) == 0 || f.items[len(f.items)-1].LastDisconnect == nil {
		return ""
	}
	return f.items[len(f.items)-1].LastDisconnect.Reason
}
