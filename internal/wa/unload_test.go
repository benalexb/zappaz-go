package wa

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/logging"
	"go.mau.fi/whatsmeow/types/events"
)

var unloadModes = map[string]UnloadMode{"disable": UnloadDisable, "delete": UnloadDelete}

func (a *archiveCase) unload(ctx context.Context, mode UnloadMode) error {
	if err := a.mark(context.WithoutCancel(ctx)); err != nil { // sessions disables the row first
		return err
	}
	return a.eng.Unload(ctx, "s", mode)
}

// A connect that has read the enabled row twice can still be overtaken by a complete disable or delete. Its runtime is
// out of the map by then, so nothing would close a client that it opens.
func TestConnectReadsRowBeforeUnload(t *testing.T) {
	t.Parallel()
	for name, mode := range unloadModes {
		for _, loaded := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s loaded %v", name, loaded), func(t *testing.T) {
				t.Parallel()
				a := newArchive(t)
				if loaded {
					row, _ := a.store.Get(t.Context(), "s")
					a.eng.add(row)
				}
				reads := 0
				a.store.onGet = func() { // after the read, before Connect gets the row
					if reads++; reads != 2 {
						return
					}
					if err := a.unload(context.Background(), mode); err != nil {
						t.Error(err)
					}
				}
				if err := a.eng.Connect(t.Context(), "s"); err != nil {
					t.Fatal(err)
				}
				if a.opener.count() != 0 || a.eng.Loaded("s") {
					t.Fatalf("opens %d loaded %v", a.opener.count(), a.eng.Loaded("s"))
				}
				a.wantClosedRow(t, "")
			})
		}
	}
}

// The same connect can also come while the runtime is being dropped, or at any time after that.
func TestUnloadedRuntimeDoesNotDial(t *testing.T) {
	t.Parallel()
	for name, mode := range unloadModes {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a := newArchive(t)
			a.connect(t)
			rt := a.eng.runtime("s")
			a.eng.WatchSessions(nil, func(string) { _ = rt.beginConnect(context.Background()) })
			if err := a.unload(t.Context(), mode); err != nil {
				t.Fatal(err)
			}
			if err := rt.beginConnect(t.Context()); err != nil {
				t.Fatal(err)
			}
			if a.opener.count() != 1 {
				t.Fatalf("an unloaded runtime dialed: opens %d", a.opener.count())
			}
		})
	}
}

// Connects that race a disable or a delete must not leave a client behind.
func TestConnectRacingUnload(t *testing.T) {
	t.Parallel()
	for name, mode := range unloadModes {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for range 200 {
				b := newBoot(t, 1)
				b.closeRow("s0")
				b.release()
				row, _ := b.store.Get(t.Context(), "s0")
				b.eng.add(row)
				var wg sync.WaitGroup
				for range 3 {
					wg.Go(func() { _ = b.eng.Connect(context.Background(), "s0") })
				}
				b.disableRow("s0")
				if err := b.eng.Unload(t.Context(), "s0", mode); err != nil {
					t.Fatal(err)
				}
				wg.Wait()
				if got := b.live(); len(got) != 0 || b.eng.Loaded("s0") {
					t.Fatalf("connected %v loaded %v", got, b.eng.Loaded("s0"))
				}
			}
		})
	}
}

// A disable whose request ends during another logout still waits for it. The runtime must not leave the engine half
// logged out, or stay in it.
func TestDisableDuringLogout(t *testing.T) {
	t.Parallel()
	a := newArchive(t)
	a.connect(t)
	started, release := a.cli.holdLogout()
	loggedOut, disabled := make(chan error, 1), make(chan error, 1)
	go func() { loggedOut <- a.eng.Logout(context.Background(), "s") }()
	<-started
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	go func() { disabled <- a.unload(ctx, UnloadDisable) }()
	select {
	case err := <-disabled:
		t.Errorf("the disable did not wait: %v", err)
		disabled <- err
	case <-time.After(50 * time.Millisecond):
	}
	release()
	if err := errors.Join(<-loggedOut, <-disabled); err != nil {
		t.Fatal(err)
	}
	if a.eng.Loaded("s") || !a.cli.deleted() {
		t.Fatalf("loaded %v deleted %v", a.eng.Loaded("s"), a.cli.deleted())
	}
	a.wantClosedRow(t, "")
}

// A connect that adds the runtime loads the session's webhooks before it dials, even when its request has ended.
func TestConnectLoadsWebhooks(t *testing.T) {
	t.Parallel()
	a := newArchive(t)
	var loads []string
	a.eng.WatchSessions(func(ctx context.Context, id string) {
		if ctx.Err() != nil || a.opener.count() != 0 {
			t.Errorf("context %v, %d clients", ctx.Err(), a.opener.count())
		}
		loads = append(loads, id)
	}, func(string) {})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := a.eng.Connect(ctx, "s"); err != nil {
		t.Fatal(err)
	}
	a.cli.emit(&events.Connected{})
	a.cli.emit(&events.StreamReplaced{})
	if err := a.eng.Connect(t.Context(), "s"); err != nil || a.opener.count() != 2 {
		t.Fatalf("connect again %v, %d clients", err, a.opener.count())
	}
	if !slices.Equal(loads, []string{"s"}) {
		t.Fatalf("loaded %v", loads)
	}
}

// webhookWatch follows the webhooks of session "s" as the dispatcher does.
type webhookWatch struct {
	mu     sync.Mutex
	loaded bool
	loads  int
}

func (a *archiveCase) watchWebhooks(onLoad func()) *webhookWatch {
	w := &webhookWatch{}
	a.eng.WatchSessions(func(context.Context, string) {
		if onLoad != nil {
			onLoad()
		}
		w.set(true)
	}, func(string) { w.set(false) })
	return w
}

func (w *webhookWatch) set(loaded bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.loaded = loaded
	if loaded {
		w.loads++
	}
}

func (w *webhookWatch) want(t *testing.T, loaded bool, loads int) {
	t.Helper()
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.loaded != loaded || w.loads != loads {
		t.Fatalf("webhooks loaded %v after %d loads, want %v after %d", w.loaded, w.loads, loaded, loads)
	}
}

// Whichever call added the runtime, the one that dials has loaded the webhooks.
func TestDialLoadsWebhooks(t *testing.T) {
	t.Parallel()
	t.Run("the connect that added the runtime is canceled", func(t *testing.T) {
		t.Parallel()
		a := newArchive(t)
		w := a.watchWebhooks(nil)
		reads := 0
		a.store.onGet = func() { // another connect runs during its second read
			if reads++; reads != 2 {
				return
			}
			if err := a.eng.Connect(context.Background(), "s"); err != nil {
				t.Error(err)
			}
			a.store.getErr = context.Canceled
		}
		if err := a.eng.Connect(t.Context(), "s"); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		if a.opener.count() != 1 || !a.eng.Loaded("s") {
			t.Fatalf("%d clients, loaded %v", a.opener.count(), a.eng.Loaded("s"))
		}
		w.want(t, true, 1)
	})
	t.Run("the other connect has failed by then", func(t *testing.T) {
		t.Parallel()
		a := newArchive(t)
		w := a.watchWebhooks(nil)
		a.opener.queue(refusedClient{newFake(true)})
		reads := 0
		a.store.onGet = func() {
			if reads++; reads != 2 {
				return
			}
			if err := a.eng.Connect(context.Background(), "s"); err == nil {
				t.Error("the other connect did not fail")
			}
			a.store.getErr = context.Canceled
		}
		if err := a.eng.Connect(t.Context(), "s"); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		w.want(t, a.eng.Loaded("s"), 1)
	})
	t.Run("a failed archive added the runtime", func(t *testing.T) {
		t.Parallel()
		a := newArchive(t)
		w := a.watchWebhooks(nil)
		a.sink.clear = func() error { return errors.New("storage down") }
		if err := a.archive(t.Context()); err == nil {
			t.Fatal("the archive did not fail")
		}
		w.want(t, false, 0)
		a.connect(t)
		w.want(t, true, 1)
	})
	t.Run("the session was unloaded in between", func(t *testing.T) {
		t.Parallel()
		a := newArchive(t)
		w := a.watchWebhooks(nil)
		a.connect(t)
		if err := a.unload(t.Context(), UnloadDisable); err != nil {
			t.Fatal(err)
		}
		w.want(t, false, 1)
		row, _ := a.store.Get(t.Context(), "s")
		row.Enabled = true
		a.store.rows["s"] = row
		a.connect(t)
		w.want(t, true, 2)
	})
}

// A disable or a delete whose request has ended does not wait for the dial. It still waits for the webhooks that the
// dial is loading, or they would stay loaded for a session that is gone.
func TestUnloadWhileWebhooksLoad(t *testing.T) {
	t.Parallel()
	for name, mode := range unloadModes {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a := newArchive(t)
			loading, gate := make(chan struct{}), make(chan struct{})
			w := a.watchWebhooks(func() {
				close(loading)
				<-gate
			})
			connected, unloaded := make(chan error, 1), make(chan struct{})
			go func() { connected <- a.eng.Connect(context.Background(), "s") }()
			<-loading
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			go func() {
				_ = a.unload(ctx, mode) // it reports the canceled request
				close(unloaded)
			}()
			select {
			case <-unloaded:
				t.Error("it did not wait for the webhooks")
			case <-time.After(50 * time.Millisecond):
			}
			close(gate)
			<-unloaded
			if err := <-connected; err != nil {
				t.Fatal(err)
			}
			w.want(t, false, 1)
			if a.eng.Loaded("s") || a.opener.count() != 0 {
				t.Fatalf("loaded %v, %d clients", a.eng.Loaded("s"), a.opener.count())
			}
		})
	}
}

// An enable stores the row and then loads it. A disable or a delete can finish in between, when there is no runtime
// to remove yet.
func TestLoadAfterUnload(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]apperr.Code{"disable": apperr.CodeSessionNotEnabled, "delete": apperr.CodeSessionNotFound} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a := newArchive(t)
			w := a.watchWebhooks(nil)
			row, _ := a.store.Get(t.Context(), "s")
			if err := a.unload(t.Context(), unloadModes[name]); err != nil {
				t.Fatal(err)
			}
			if name == "delete" {
				delete(a.store.rows, "s")
			}
			var app *apperr.Error
			if err := a.eng.Load(t.Context(), row); !errors.As(err, &app) || app.Code != want {
				t.Fatalf("load %v", err)
			}
			if a.eng.Loaded("s") || a.opener.count() != 0 {
				t.Fatalf("loaded %v, %d clients", a.eng.Loaded("s"), a.opener.count())
			}
			w.want(t, false, 0)
		})
	}
}

// Two disables at once clean up once. The second one finds that the runtime is gone.
func TestConcurrentDisables(t *testing.T) {
	t.Parallel()
	a := newArchive(t)
	a.connect(t)
	started, release := a.cli.holdLogout()
	done := make(chan error, 2)
	go func() { done <- a.unload(context.Background(), UnloadDisable) }()
	<-started
	go func() { done <- a.unload(context.Background(), UnloadDisable) }()
	time.Sleep(50 * time.Millisecond) // let the second one find the running logout
	release()
	if err := errors.Join(<-done, <-done); err != nil {
		t.Fatal(err)
	}
	if a.sink.count() != 1 || a.eng.Loaded("s") {
		t.Fatalf("cleared %d times, loaded %v", a.sink.count(), a.eng.Loaded("s"))
	}
}

// The HTTP server recovers from a panic. The next call must not wait for the cleanup that panicked, and one that was
// already waiting must not take it for a success.
func TestPanicEndsLogout(t *testing.T) {
	t.Parallel()
	for name, run := range map[string]func(*archiveCase) error{
		"logout":  func(a *archiveCase) error { return a.eng.Logout(context.Background(), "s") },
		"disable": func(a *archiveCase) error { return a.unload(context.Background(), UnloadDisable) },
		"archive": func(a *archiveCase) error { return a.archive(context.Background()) },
		"delete":  func(a *archiveCase) error { return a.unload(context.Background(), UnloadDelete) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a := newArchive(t)
			clearing, gate := make(chan struct{}), make(chan struct{})
			a.opener.queue(&closeClient{a.cli, func() {
				close(clearing)
				<-gate
				panic("boom")
			}})
			a.connect(t)
			panicked := make(chan any, 1)
			go func() {
				defer func() { panicked <- recover() }()
				_ = run(a)
			}()
			<-clearing
			waiting := make(chan error, 1)
			go func() { waiting <- a.eng.Logout(context.Background(), "s") }()
			time.Sleep(50 * time.Millisecond) // let it find the running cleanup
			close(gate)
			if got := <-panicked; got != "boom" {
				t.Fatalf("recovered %v", got)
			}
			select {
			case err := <-waiting:
				if !errors.Is(err, errUnfinished) {
					t.Fatalf("the waiting logout got %v", err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("the logout still waits")
			}
			if err := a.unload(t.Context(), UnloadDisable); err != nil || a.eng.Loaded("s") {
				t.Fatalf("disable %v loaded %v", err, a.eng.Loaded("s"))
			}
		})
	}
}

// qrClient runs onQR between the moment the dial adopts it and its Connect.
type qrClient struct {
	*fakeClient
	onQR func()
}

func (c *qrClient) QR(ctx context.Context) (<-chan QRItem, error) {
	c.onQR()
	return c.fakeClient.QR(ctx)
}

// A dial whose session ended after the client was opened does not connect it.
func TestAbandonedClientDoesNotConnect(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]func(context.Context, *archiveCase){
		"logout":  func(ctx context.Context, a *archiveCase) { _ = a.eng.Logout(ctx, "s") },
		"disable": func(ctx context.Context, a *archiveCase) { _ = a.unload(ctx, UnloadDisable) },
		"delete":  func(ctx context.Context, a *archiveCase) { _ = a.unload(ctx, UnloadDelete) },
		"stop":    func(ctx context.Context, a *archiveCase) { a.eng.Stop(ctx) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a := newArchive(t)
			ctx, cancel := context.WithCancel(t.Context())
			cancel() // otherwise it waits for the dial
			a.opener.queue(&qrClient{a.cli, func() { end(ctx, a) }})
			if err := a.eng.Connect(t.Context(), "s"); err != nil {
				t.Fatal(err)
			}
			if a.cli.didOpen() {
				t.Fatal("the client connected")
			}
		})
	}
}

// reconnectOpener keeps the hooks that whatsmeow asks before it reconnects, and the last context.
type reconnectOpener struct {
	*fakeOpener
	hooks []func(error) bool
	ctx   context.Context
}

func (o *reconnectOpener) Open(ctx context.Context, id, device string, payload func() (string, bool), reconnect func(error) bool) (Client, string, error) {
	o.hooks = append(o.hooks, reconnect)
	o.ctx = ctx
	return o.fakeOpener.Open(ctx, id, device, payload, reconnect)
}

// closeClient runs onClose when it is disconnected.
type closeClient struct {
	*fakeClient
	onClose func()
}

func (c *closeClient) Disconnect() {
	c.fakeClient.Disconnect()
	c.onClose()
}

// whatsmeow can be opening a connection in the background. It must be told to stop first, and the disconnect then waits
// for it. The device goes last, because that connection reads it.
func TestCloseOrder(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]func(context.Context, *archiveCase) error{
		"logout": func(ctx context.Context, a *archiveCase) error { return a.eng.Logout(ctx, "s") },
		"delete": func(ctx context.Context, a *archiveCase) error { return a.unload(ctx, UnloadDelete) },
		"stop": func(ctx context.Context, a *archiveCase) error {
			a.eng.Stop(ctx)
			return nil
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a := newArchive(t)
			opener := &reconnectOpener{fakeOpener: a.opener}
			a.eng = NewWith(Deps{Store: a.store, Devices: a.devices, Opener: opener, Sink: a.sink, Forward: &recForward{}})
			closed := 0
			a.opener.queue(&closeClient{a.cli, func() {
				closed++
				if opener.ctx.Err() == nil || a.cli.deleted() {
					t.Errorf("disconnected with context error %v, device deleted %v", opener.ctx.Err(), a.cli.deleted())
				}
			}})
			a.connect(t)
			if err := end(t.Context(), a); err != nil || closed != 1 {
				t.Fatalf("%v, disconnected %d times", err, closed)
			}
		})
	}
}

// Ending the context closes the socket, and whatsmeow can report that as a lost connection. It is not one.
func TestStopIsNoDisconnect(t *testing.T) {
	t.Parallel()
	a := newArchive(t)
	fwd := &recForward{}
	a.eng.SetForwarder(fwd)
	a.opener.queue(&closeClient{a.cli, func() { a.cli.emit(&events.Disconnected{}) }})
	a.connect(t)
	a.eng.Stop(t.Context())
	if row, _ := a.store.Get(t.Context(), "s"); row.Status != "open" || slices.Contains(fwd.reasons(), "connection_closed") {
		t.Fatalf("stored as %q, reported %v", row.Status, fwd.reasons())
	}
}

// Only the client that the session uses may reconnect, whatever happened to the session since.
func TestOnlyCurrentClientReconnects(t *testing.T) {
	t.Parallel()
	a := newArchive(t)
	opener := &reconnectOpener{fakeOpener: a.opener}
	a.eng = NewWith(Deps{Store: a.store, Devices: a.devices, Opener: opener, Sink: a.sink, Forward: &recForward{}})
	want := func(step string, want ...bool) {
		t.Helper()
		for i, hook := range opener.hooks {
			if got := hook(nil); got != want[i] {
				t.Fatalf("%s: client %d may reconnect: %v", step, i, got)
			}
		}
	}
	a.connect(t)
	want("connected", true)
	if err := a.eng.Logout(t.Context(), "s"); err != nil {
		t.Fatal(err)
	}
	want("logged out", false)
	a.connect(t)
	want("connected again", false, true)
	a.eng.Stop(t.Context())
	want("stopped", false, false)
}

// A login that could not be deleted stays named in the row, and a repeated delete finds it without a runtime.
func TestDeleteRetriesLogin(t *testing.T) {
	t.Parallel()
	a := newArchive(t)
	a.connect(t)
	a.cli.deleteErr = errors.New("database down")
	if err := a.unload(t.Context(), UnloadDelete); err != nil || a.eng.Loaded("s") {
		t.Fatalf("delete %v loaded %v", err, a.eng.Loaded("s"))
	}
	a.wantClosedRow(t, "device")
	if err := a.unload(t.Context(), UnloadDelete); err != nil {
		t.Fatal(err)
	}
	if got := a.devices.list(); !slices.Equal(got, []string{"device"}) || a.eng.Loaded("s") {
		t.Fatalf("deleted %v loaded %v", got, a.eng.Loaded("s"))
	}
	if err := a.eng.Unload(t.Context(), "gone", UnloadDelete); err != nil {
		t.Fatal(err)
	}
	down := errors.New("still down")
	a.store.getErr = down
	if err := a.unload(t.Context(), UnloadDelete); !errors.Is(err, down) {
		t.Fatalf("delete with an unreadable row: %v", err)
	}
}

// Not parallel: it reads the process log.
func TestLoginDeletedWithoutUnlinkIsLogged(t *testing.T) {
	const text = "without unlinking the device"
	actions := map[string]func(*archiveCase) error{
		"logout":  func(a *archiveCase) error { return a.eng.Logout(t.Context(), "s") },
		"disable": func(a *archiveCase) error { return a.unload(t.Context(), UnloadDisable) },
		"archive": func(a *archiveCase) error { return a.archive(t.Context()) },
		"delete":  func(a *archiveCase) error { return a.unload(t.Context(), UnloadDelete) },
	}
	for name, run := range actions {
		for state, want := range map[string]int{"no client": 1, "connected": 0, "no login": 0} {
			t.Run(name+" "+state, func(t *testing.T) {
				logs := logging.Capture(t)
				a := newArchive(t)
				if state == "connected" {
					a.connect(t)
				} else {
					row, _ := a.store.Get(t.Context(), "s")
					if state == "no login" {
						row.DeviceJID = ""
					}
					a.eng.add(row)
				}
				if err := run(a); err != nil {
					t.Fatal(err)
				}
				if got := strings.Count(logs.String(), text); got != want {
					t.Fatalf("%d warnings, want %d:\n%s", got, want, logs.String())
				}
			})
		}
	}
	t.Run("delete with a closed client", func(t *testing.T) {
		logs := logging.Capture(t)
		a := newArchive(t)
		a.connect(t)
		a.cli.emit(&events.StreamReplaced{})
		if err := a.unload(t.Context(), UnloadDelete); err != nil {
			t.Fatal(err)
		}
		if got := strings.Count(logs.String(), text); got != 1 || a.cli.logouts != 0 {
			t.Fatalf("%d warnings, %d logouts", got, a.cli.logouts)
		}
	})
}

// The race detector checks these: an event that arrives while a logout or Stop waits for the running ones, an event of
// the old client while a connect replaces it, and a QR reader left by a connect that failed.
func TestEventsRaceLifecycle(t *testing.T) {
	t.Parallel()
	emitting := func(a *archiveCase, run func()) {
		stop := make(chan struct{})
		var wg sync.WaitGroup
		for range 2 {
			wg.Go(func() {
				for {
					select {
					case <-stop:
						return
					default:
						a.cli.emit(&events.KeepAliveRestored{})
					}
				}
			})
		}
		run()
		close(stop)
		wg.Wait()
	}
	for range 50 {
		a := newArchive(t)
		a.connect(t)
		emitting(a, func() { _ = a.eng.Logout(t.Context(), "s") })

		a = newArchive(t)
		a.connect(t)
		emitting(a, func() { a.eng.Stop(t.Context()) })
		if a.cli.emit(&events.KeepAliveRestored{}) {
			t.Fatal("an event after Stop was reported as processed")
		}

		a = newArchive(t)
		a.connect(t)
		a.cli.emit(&events.StreamReplaced{})
		a.opener.queue(newFake(true))
		emitting(a, func() { _ = a.eng.Connect(t.Context(), "s") })

		a = newArchive(t)
		for range 2 {
			a.opener.queue(refusedClient{newFake(false)})
			if err := a.eng.Connect(t.Context(), "s"); err == nil {
				t.Fatal("the connect did not fail")
			}
		}
	}
}

type refusedClient struct{ *fakeClient }

func (refusedClient) Connect() error { return errors.New("refused") }
