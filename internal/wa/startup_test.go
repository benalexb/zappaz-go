package wa

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"go.mau.fi/whatsmeow/types/events"
)

// With every connect blocked, Start still returns, every enabled session is known, and four connects run.
func TestStartConnectsInBackground(t *testing.T) {
	t.Parallel()
	b := newBoot(t, 10)
	off := b.store.rows["s0"]
	off.ID, off.Enabled = "off", false
	b.store.rows["off"] = off
	b.start(t)
	if got := b.loads(); len(got) != 10 || slices.Contains(got, "off") || b.eng.Loaded("off") {
		t.Fatalf("webhooks loaded for %v, disabled session loaded %v", got, b.eng.Loaded("off"))
	}
	for i := range 10 {
		id := fmt.Sprintf("s%d", i)
		// The row said open. Nothing is connected now.
		if status, ok := b.eng.Status(id); !ok || !b.eng.Enabled(id) || status != "connecting" || b.eng.IsConnected(id) {
			t.Fatalf("%s: loaded %v enabled %v status %q", id, ok, b.eng.Enabled(id), status)
		}
		if row, _ := b.store.Get(t.Context(), id); row.Status != "connecting" {
			t.Fatalf("%s is stored as %q", id, row.Status)
		}
	}
	if row, _ := b.store.Get(t.Context(), "off"); row.Status != "open" {
		t.Fatalf("the disabled row changed to %q", row.Status)
	}
	b.waitBlocked(t, 4)
	time.Sleep(50 * time.Millisecond) // time for a fifth to start, if nothing stops it
	b.waitBlocked(t, 4)
	b.release()
	eventually(t, "every session connects", func() bool { return len(b.live()) == 10 })
	if most, opens := b.counts(); most != 4 || opens != 10 {
		t.Fatalf("at most %d at a time, %d clients", most, opens)
	}
}

func TestStartReportsStoreErrors(t *testing.T) {
	t.Parallel()
	down := errors.New("database down")
	for _, tc := range []struct{ active, mark error }{{active: down}, {mark: down}} {
		b := newBoot(t, 1)
		b.store.activeErr, b.store.markErr = tc.active, tc.mark
		if err := b.eng.Start(t.Context(), t.Context()); !errors.Is(err, down) {
			t.Fatalf("start %v", err)
		}
		if b.eng.Loaded("s0") {
			t.Fatal("a session was loaded")
		}
	}
}

// Orphans go before Start returns. A session that pairs after that must not look like one.
func TestStartDeletesOrphansFirst(t *testing.T) {
	t.Parallel()
	b := newBoot(t, 1)
	b.devices.stored = []string{"device-s0", "orphan"}
	b.start(t)
	if got := b.devices.list(); !slices.Equal(got, []string{"orphan"}) {
		t.Fatalf("deleted %v", got)
	}
}

// A connect does not wait for the turn, and the turn does not connect again, even after the attempt has ended.
func TestConnectWaitingSession(t *testing.T) {
	t.Parallel()
	b := newBoot(t, 6)
	b.start(t)
	b.waitBlocked(t, 4)
	id := b.waiting(t)
	b.free(id)
	if err := b.eng.Connect(t.Context(), id); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(b.live(), id) {
		t.Fatal("the connect did nothing")
	}
	b.client(id).emit(&events.Connected{})
	var app *apperr.Error
	if err := b.eng.Connect(t.Context(), id); !errors.As(err, &app) || app.Code != apperr.CodeSessionAlreadyConnected {
		t.Fatalf("second connect %v", err)
	}
	b.client(id).emit(&events.StreamReplaced{})
	b.release()
	b.turnsOver(t)
	if got := b.opened(id); got != 1 {
		t.Fatalf("%d clients", got)
	}
	if status, _ := b.eng.Status(id); status != "close" {
		t.Fatalf("status %s", status)
	}
}

// Each action ends the wait. Its session is cleaned up and does not connect when its turn comes.
func TestEndWaitingSession(t *testing.T) {
	t.Parallel()
	for name, tc := range endActions() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := newBoot(t, 6)
			b.start(t)
			b.waitBlocked(t, 4)
			id := b.waiting(t)
			if err := tc.run(t.Context(), b, id); err != nil {
				t.Fatal(err)
			}
			b.release()
			b.turnsOver(t)
			if b.opened(id) != 0 || len(b.live()) != 5 {
				t.Fatalf("%d clients, connected %v", b.opened(id), b.live())
			}
			if got := b.devices.list(); !slices.Equal(got, []string{"device-" + id}) {
				t.Fatalf("deleted devices %v", got)
			}
			if b.eng.Loaded(id) != tc.stays {
				t.Fatalf("loaded %v", b.eng.Loaded(id))
			}
			if tc.stays {
				if status, _ := b.eng.Status(id); status != "close" {
					t.Fatalf("status %s", status)
				}
				if err := b.eng.Connect(t.Context(), id); err != nil || b.opened(id) != 1 {
					t.Fatalf("connect again: %v, %d clients", err, b.opened(id))
				}
			}
		})
	}
}

// During its turn, each action waits for the connect and then unlinks the client that it opened.
func TestEndSessionDuringItsTurn(t *testing.T) {
	t.Parallel()
	for name, tc := range endActions() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := newBoot(t, 1)
			b.start(t)
			b.waitBlocked(t, 1)
			done := make(chan error, 1)
			go func() { done <- tc.run(context.Background(), b, "s0") }()
			select {
			case err := <-done:
				t.Fatalf("it did not wait for the connect: %v", err)
			case <-time.After(50 * time.Millisecond):
			}
			b.release()
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			cli := b.client("s0")
			if cli.logoutCount() != 1 || !cli.deleted() || len(b.live()) != 0 || b.eng.Loaded("s0") != tc.stays {
				t.Fatalf("logouts %d deleted %v connected %v loaded %v", cli.logoutCount(), cli.deleted(), b.live(), b.eng.Loaded("s0"))
			}
		})
	}
}

// When the request ends while the client is being opened, a logout, disable or delete goes on without it. When the
// client is already connecting, whatsmeow makes them wait. Nothing may stay connected in either case.
func TestRequestEndsDuringTurn(t *testing.T) {
	t.Parallel()
	for name, tc := range endActions() {
		if name == "archive" {
			continue // it keeps the session as it was
		}
		for _, opening := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s opening %v", name, opening), func(t *testing.T) {
				t.Parallel()
				b := newBoot(t, 1)
				if opening {
					b.holdOpen()
				}
				b.start(t)
				b.waitBlocked(t, 1)
				ctx, cancel := context.WithCancel(t.Context())
				cancel()
				done := make(chan struct{})
				go func() {
					_ = tc.run(ctx, b, "s0") // it reports the canceled request
					close(done)
				}()
				if opening {
					<-done
				} else {
					select {
					case <-done:
						t.Fatal("it did not wait for the socket")
					case <-time.After(50 * time.Millisecond):
					}
				}
				b.release()
				<-done
				b.turnsOver(t)
				if got := b.live(); len(got) != 0 {
					t.Fatalf("connected %v", got)
				}
				if !opening && (b.client("s0").logoutCount() != 1 || !b.client("s0").deleted()) {
					t.Fatal("the client that connected was not logged out")
				}
				b.wantClosedRow(t, "s0")
				if status, ok := b.eng.Status("s0"); ok != tc.stays || (ok && status != "close") {
					t.Fatalf("loaded %v status %q", ok, status)
				}
			})
		}
	}
}

// The dial stores connecting while the request that ends the session is canceled. However slow that write is, it must
// not land after the row was closed.
func TestSlowWriteDuringTurn(t *testing.T) {
	t.Parallel()
	for name, tc := range endActions() {
		if name == "archive" {
			continue // it waits for the dial
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := newBoot(t, 1)
			b.release()
			writing, write := make(chan struct{}), make(chan struct{})
			b.store.slow = func() {
				close(writing)
				<-write
			}
			b.start(t)
			<-writing
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			done := make(chan struct{})
			go func() {
				_ = tc.run(ctx, b, "s0") // it reports the canceled request
				close(done)
			}()
			select {
			case <-done:
			case <-time.After(50 * time.Millisecond):
			}
			close(write)
			<-done
			b.turnsOver(t)
			b.wantClosedRow(t, "s0")
			if got := b.live(); len(got) != 0 {
				t.Fatalf("connected %v", got)
			}
		})
	}
}

// A dial that fails after its session was logged out, or after Stop, has nothing to report.
func TestAbandonedDialFails(t *testing.T) {
	t.Parallel()
	for name, end := range map[string]func(context.Context, *boot){
		"logout": func(ctx context.Context, b *boot) { _ = b.eng.Logout(ctx, "s0") },
		"stop":   func(ctx context.Context, b *boot) { b.eng.Stop(ctx) },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := newBoot(t, 1)
			b.holdOpen()
			b.openErr = errors.New("database down")
			b.start(t)
			b.waitBlocked(t, 1)
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			end(ctx, b)
			before, _ := b.store.Get(t.Context(), "s0")
			b.release()
			b.turnsOver(t)
			if got := b.fwd.reasons(); len(got) != 0 {
				t.Fatalf("reported %v", got)
			}
			if after, _ := b.store.Get(t.Context(), "s0"); after != before {
				t.Fatalf("the row changed from %+v to %+v", before, after)
			}
		})
	}
}

// A connect can read the disabled row before the disable reaches the engine. The disable still has to find an
// enabled session, or it would leave this one in the queue.
func TestConnectOnDisabledRowLeavesRuntime(t *testing.T) {
	t.Parallel()
	b := newBoot(t, 6)
	b.start(t)
	b.waitBlocked(t, 4)
	id := b.waiting(t)
	b.disableRow(id)
	var app *apperr.Error
	if err := b.eng.Connect(t.Context(), id); !errors.As(err, &app) || app.Code != apperr.CodeSessionNotEnabled {
		t.Fatalf("connect %v", err)
	}
	if !b.eng.Enabled(id) || b.opened(id) != 0 {
		t.Fatalf("enabled %v, %d clients", b.eng.Enabled(id), b.opened(id))
	}
}

// A session created while others wait connects at once.
func TestLoadDuringStartup(t *testing.T) {
	t.Parallel()
	b := newBoot(t, 6)
	b.start(t)
	b.waitBlocked(t, 4)
	b.free("new")
	if err := b.eng.Load(t.Context(), b.store.put(Row{ID: "new", Enabled: true, Status: "close"})); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(b.live(), []string{"new"}) {
		t.Fatalf("connected %v", b.live())
	}
}

// Stop waits for the running connects, starts no other, and leaves nothing connected or logged out.
func TestStopDuringStartup(t *testing.T) {
	t.Parallel()
	for _, opening := range []bool{true, false} {
		t.Run(fmt.Sprintf("opening %v", opening), func(t *testing.T) {
			t.Parallel()
			b := newBoot(t, 10)
			if opening {
				b.holdOpen()
			}
			b.start(t)
			b.waitBlocked(t, 4)
			stopped := make(chan struct{})
			go func() {
				b.eng.Stop(context.Background())
				close(stopped)
			}()
			select {
			case <-stopped:
				t.Fatal("Stop did not wait for the running connects")
			case <-time.After(50 * time.Millisecond):
			}
			b.release()
			<-stopped
			b.wantStopped(t)
		})
	}
}

// Stop also waits for a connect that a user started.
func TestStopDuringConnect(t *testing.T) {
	t.Parallel()
	b := newBoot(t, 1)
	b.closeRow("s0")
	connected := make(chan error, 1)
	go func() { connected <- b.eng.Connect(context.Background(), "s0") }()
	b.waitBlocked(t, 1)
	stopped := make(chan struct{})
	go func() {
		b.eng.Stop(context.Background())
		close(stopped)
	}()
	select {
	case <-stopped:
		t.Fatal("Stop did not wait for the connect")
	case <-time.After(50 * time.Millisecond):
	}
	b.release()
	<-stopped
	if err := <-connected; err != nil || len(b.live()) != 0 {
		t.Fatalf("connect %v, connected %v", err, b.live())
	}
}

// A logout can also finish while a new connect still closes the old client. The session must not stay connecting.
func TestRequestEndsWhileOldClientCloses(t *testing.T) {
	t.Parallel()
	b := newBoot(t, 1)
	b.closeRow("s0")
	b.release()
	if err := b.eng.Connect(t.Context(), "s0"); err != nil {
		t.Fatal(err)
	}
	old := b.client("s0")
	old.emit(&events.StreamReplaced{})
	old.closing = func() {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		_ = b.eng.Logout(ctx, "s0") // it reports the canceled request
	}
	if err := b.eng.Connect(t.Context(), "s0"); err != nil {
		t.Fatal(err)
	}
	if status, _ := b.eng.Status("s0"); status != "close" || b.opened("s0") != 1 {
		t.Fatalf("status %s, %d clients", status, b.opened("s0"))
	}
}

// When a connect takes longer than Stop may wait, its client is still closed when the connect ends.
func TestStopDeadlineDuringStartup(t *testing.T) {
	t.Parallel()
	b := newBoot(t, 10)
	b.start(t)
	b.waitBlocked(t, 4)
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	begin := time.Now()
	b.eng.Stop(ctx)
	if took := time.Since(begin); took > 5*time.Second {
		t.Fatalf("Stop took %s", took)
	}
	b.release()
	b.turnsOver(t)
	b.wantStopped(t)
	if err := b.eng.Load(t.Context(), b.store.put(Row{ID: "late", Enabled: true})); err != nil || b.opened("late") != 0 {
		t.Fatalf("load after Stop: %v, %d clients", err, b.opened("late"))
	}
}

// The queue ends with the server, before the shutdown gets to Stop.
func TestQueueEndsWithServing(t *testing.T) {
	t.Parallel()
	b := newBoot(t, 10)
	serving, cancel := context.WithCancel(t.Context())
	if err := b.eng.Start(t.Context(), serving); err != nil {
		t.Fatal(err)
	}
	b.waitBlocked(t, 4)
	cancel()
	b.release()
	b.turnsOver(t)
	if _, opens := b.counts(); opens != 4 {
		t.Fatalf("%d clients", opens)
	}
}

type endAction struct {
	run   func(ctx context.Context, b *boot, id string) error
	stays bool // the runtime stays in the engine
}

func endActions() map[string]endAction {
	return map[string]endAction{
		"logout": {stays: true, run: func(ctx context.Context, b *boot, id string) error { return b.eng.Logout(ctx, id) }},
		"disable": {run: func(ctx context.Context, b *boot, id string) error {
			b.disableRow(id)
			return b.eng.Unload(ctx, id, UnloadDisable)
		}},
		"archive": {run: func(ctx context.Context, b *boot, id string) error {
			return b.eng.Archive(ctx, id, func(context.Context) error {
				b.disableRow(id)
				return nil
			})
		}},
		"delete": {run: func(ctx context.Context, b *boot, id string) error { return b.eng.Unload(ctx, id, UnloadDelete) }},
	}
}

// boot is an engine whose stored sessions s0, s1, … were open before a restart. Their connects block until
// release or free.
type boot struct {
	eng     *Engine
	store   *bootStore
	devices *bootDevices
	fwd     *recForward
	openErr error
	refuse  func(id string) error // the answer to a connect, nil for none

	mu       sync.Mutex
	inOpen   bool // block in Open instead of in Connect
	all      chan struct{}
	one      map[string]chan struct{}
	clients  map[string][]*bootClient
	blocked  int
	most     int
	loadedAt []string
}

func newBoot(t *testing.T, sessions int) *boot {
	t.Helper()
	b := &boot{
		store:   &bootStore{rowStore: rowStore{memStore: memStore{rows: map[string]Row{}}}},
		devices: &bootDevices{}, fwd: &recForward{}, all: make(chan struct{}), one: map[string]chan struct{}{}, clients: map[string][]*bootClient{},
	}
	for i := range sessions {
		id := fmt.Sprintf("s%d", i)
		b.store.rows[id] = Row{ID: id, UserID: "u", Enabled: true, Status: "open", JID: "1555@s.whatsapp.net", DeviceJID: "device-" + id}
	}
	b.eng = NewWith(Deps{Store: b.store, Devices: b.devices, Opener: b, Sink: &recSink{}, Forward: b.fwd})
	b.eng.WatchSessions(func(_ context.Context, id string) {
		b.mu.Lock()
		b.loadedAt = append(b.loadedAt, id)
		b.mu.Unlock()
	}, func(string) {})
	t.Cleanup(func() {
		b.release()
		b.eng.Stop(context.Background())
	})
	return b
}

func (b *boot) start(t *testing.T) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- b.eng.Start(t.Context(), t.Context()) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Start waits for the connects")
	}
}

func (b *boot) Open(_ context.Context, id, device string, _ func() (string, bool), _ func(error) bool) (Client, string, error) {
	cli := &bootClient{fakeClient: newFake(true), boot: b, id: id}
	b.mu.Lock()
	b.clients[id] = append(b.clients[id], cli)
	block := b.inOpen
	b.mu.Unlock()
	if block {
		b.block(id)
	}
	if b.openErr != nil {
		return nil, "", b.openErr
	}
	return cli, device, nil
}

func (b *boot) block(id string) {
	b.mu.Lock()
	one := b.gateLocked(id)
	b.blocked++
	b.most = max(b.most, b.blocked)
	b.mu.Unlock()
	select {
	case <-b.all:
	case <-one:
	}
	b.mu.Lock()
	b.blocked--
	b.mu.Unlock()
}

func (b *boot) gateLocked(id string) chan struct{} {
	if b.one[id] == nil {
		b.one[id] = make(chan struct{})
	}
	return b.one[id]
}

func (b *boot) holdOpen() { b.inOpen = true }

// free lets the connects of one session through.
func (b *boot) free(id string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	close(b.gateLocked(id))
}

// release lets every connect through.
func (b *boot) release() {
	b.mu.Lock()
	defer b.mu.Unlock()
	select {
	case <-b.all:
	default:
		close(b.all)
	}
}

func (b *boot) waitBlocked(t *testing.T, want int) {
	t.Helper()
	eventually(t, fmt.Sprintf("%d connects run", want), func() bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		return b.blocked == want
	})
}

// turnsOver waits until the startup queue is empty.
func (b *boot) turnsOver(t *testing.T) {
	t.Helper()
	done := make(chan struct{})
	go func() {
		b.eng.startup.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the startup queue did not end")
	}
}

// waiting is a session whose turn has not come.
func (b *boot) waiting(t *testing.T) string {
	t.Helper()
	rows, _ := b.store.Active(t.Context())
	for _, row := range rows {
		if b.opened(row.ID) == 0 {
			return row.ID
		}
	}
	t.Fatal("no session waits")
	return ""
}

func (b *boot) disableRow(id string) { b.editRow(id, func(row *Row) { row.Enabled = false }) }
func (b *boot) closeRow(id string)   { b.editRow(id, func(row *Row) { row.Status = "close" }) }

func (b *boot) editRow(id string, edit func(*Row)) {
	b.store.mu.Lock()
	defer b.store.mu.Unlock()
	row := b.store.rows[id]
	edit(&row)
	b.store.rows[id] = row
}

func (b *boot) client(id string) *bootClient {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.clients[id][0]
}

func (b *boot) opened(id string) int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.clients[id])
}

func (b *boot) counts() (most, opens int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, list := range b.clients {
		opens += len(list)
	}
	return b.most, opens
}

func (b *boot) loads() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.loadedAt)
}

// live lists the sessions with an open socket.
func (b *boot) live() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	var ids []string
	for id, list := range b.clients {
		for _, cli := range list {
			if cli.connected {
				ids = append(ids, id)
			}
		}
	}
	return ids
}

func (b *boot) wantClosedRow(t *testing.T, id string) {
	t.Helper()
	if row, _ := b.store.Get(t.Context(), id); row.Status != "close" || row.DeviceJID != "" {
		t.Fatalf("stored status %q device %q", row.Status, row.DeviceJID)
	}
}

func (b *boot) wantStopped(t *testing.T) {
	t.Helper()
	if got := b.live(); len(got) != 0 {
		t.Fatalf("still connected: %v", got)
	}
	if _, opens := b.counts(); opens != 4 {
		t.Fatalf("%d clients", opens)
	}
	if got := b.devices.list(); len(got) != 0 {
		t.Fatalf("deleted devices %v", got)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for id, list := range b.clients {
		if list[0].logoutCount() != 0 || list[0].deleted() {
			t.Fatalf("%s was logged out", id)
		}
	}
}

// bootClient connects only after its gate opens. As in whatsmeow, Logout and Disconnect wait for a running Connect,
// whatever their context says.
type bootClient struct {
	*fakeClient
	socket    sync.Mutex
	boot      *boot
	id        string
	connected bool // guarded by boot.mu
	closing   func()
}

func (c *bootClient) Connect() error {
	c.socket.Lock()
	defer c.socket.Unlock()
	if !c.boot.inOpen {
		c.boot.block(c.id)
	}
	if c.boot.refuse != nil {
		if err := c.boot.refuse(c.id); err != nil {
			return err
		}
	}
	c.set(true)
	return nil
}

func (c *bootClient) Logout(ctx context.Context) error {
	c.socket.Lock()
	defer c.socket.Unlock()
	return c.fakeClient.Logout(ctx)
}

func (c *bootClient) Disconnect() {
	c.socket.Lock()
	c.set(false)
	c.socket.Unlock()
	if c.closing != nil {
		c.closing()
	}
}

func (c *bootClient) set(connected bool) {
	c.boot.mu.Lock()
	c.connected = connected
	c.boot.mu.Unlock()
}

func (f *fakeClient) logoutCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.logouts
}

type bootStore struct {
	rowStore
	activeErr error
	markErr   error
	slow      func() // runs before the first Persist stores anything
	writes    atomic.Int32
}

func (s *bootStore) put(row Row) Row {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rows[row.ID] = row
	return row
}

func (s *bootStore) Persist(ctx context.Context, id string, state Persisted) error {
	if s.slow != nil && s.writes.Add(1) == 1 {
		s.slow()
	}
	return s.rowStore.Persist(ctx, id, state)
}

func (s *bootStore) Active(context.Context) ([]Row, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows := make([]Row, 0, len(s.rows))
	for _, row := range s.rows {
		rows = append(rows, row)
	}
	return rows, s.activeErr
}

func (s *bootStore) MarkConnecting(context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, row := range s.rows {
		if row.Enabled {
			row.Status = "connecting"
			s.rows[id] = row
		}
	}
	return s.markErr
}

func (s *bootStore) DeviceJIDs(context.Context) (map[string]struct{}, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	known := map[string]struct{}{}
	for _, row := range s.rows {
		known[row.DeviceJID] = struct{}{}
	}
	return known, nil
}

type bootDevices struct {
	recDevices
	stored []string
}

func (d *bootDevices) IDs(context.Context) ([]string, error) { return d.stored, nil }

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("not true in time: %s", what)
}
