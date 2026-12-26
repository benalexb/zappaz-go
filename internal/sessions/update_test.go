package sessions

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/wa"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// The request ends around the commit of an update. The runtime ends up as the row is stored, without a wait for a QR code.
func TestUpdateCutOff(t *testing.T) {
	for change, tc := range map[string]struct {
		body    map[string]any
		running bool
	}{
		"disable":  {body: map[string]any{"enabled": false}, running: true},
		"enable":   {body: map[string]any{"enabled": true}},
		"settings": {body: map[string]any{"config": map[string]any{"clientConnectionName": "Loja"}}, running: true},
	} {
		for moment, stored := range cutMoments {
			t.Run(change+" "+moment, func(t *testing.T) {
				u := newUpdateFixture(t)
				u.setEnabled(t, tc.running)
				if tc.running {
					u.load(t)
				}
				err := u.cutOff(t, moment, func(ctx context.Context) error {
					_, err := u.svc.Update(ctx, u.admin(), u.id, tc.body)
					return err
				})
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("update %v", err)
				}
				enabled, name := tc.running, "ZappaZ"
				if stored {
					u.eventually(t, "the commit did not land", func() bool {
						row := u.stored(t)
						return row.Enabled == (change != "disable") && (change != "settings" || row.Config.ClientConnectionName == "Loja")
					})
					enabled = change != "disable"
					if change == "settings" {
						name = "Loja"
					}
				}
				u.wantRuns(t, enabled, name)
				if clients := u.opener.list(); change == "disable" && stored && !clients[0].unlinked() {
					t.Fatal("the device was not unlinked")
				}
			})
		}
	}
}

// The request that creates a session ends around the commit.
func TestCreateCutOff(t *testing.T) {
	for moment, stored := range cutMoments {
		t.Run(moment, func(t *testing.T) {
			u := newUpdateFixture(t)
			err := u.cutOff(t, moment, func(ctx context.Context) error {
				_, err := u.svc.Create(ctx, u.admin(), map[string]any{"config": map[string]any{}})
				return err
			})
			ids := u.created(t)
			if !stored {
				if !errors.Is(err, context.Canceled) || len(ids) != 0 || len(u.opener.list()) != 0 {
					t.Fatalf("create %v, stored %v, %d clients", err, ids, len(u.opener.list()))
				}
				return
			}
			// Only the wait for a QR code was left.
			if err != nil || len(ids) != 1 || !u.engine.Loaded(ids[0]) || len(u.opener.list()) != 1 {
				t.Fatalf("create %v, stored %v, %d clients", err, ids, len(u.opener.list()))
			}
		})
	}
}

// created lists the sessions next to the one of the fixture.
func (u *updateFixture) created(t *testing.T) []string {
	t.Helper()
	rows, err := u.pool.Query(t.Context(), `SELECT id FROM wa_sessions WHERE id <> $1`, u.id)
	if err != nil {
		t.Fatal(err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return ids
}

// Updates of one session at the same time, some of them cut off, and connects. Whatever wins, the runtime matches it.
func TestConcurrentUpdates(t *testing.T) {
	u := newUpdateFixture(t)
	u.opener.err = errDown // the runtime stays closed
	bodies := []map[string]any{
		{"enabled": false},
		{"enabled": true},
		{"enabled": true, "config": map[string]any{"clientConnectionName": "A"}},
		{"config": map[string]any{"clientConnectionName": "B"}},
		{"enabled": false, "config": map[string]any{"clientConnectionName": "C"}},
	}
	for round := range 25 {
		var wg sync.WaitGroup
		for i, body := range slices.Concat(bodies, bodies) {
			// An enable that finds another one dialing waits for its QR code, which never comes.
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			wg.Go(func() {
				defer cancel()
				_, _ = u.svc.Update(ctx, u.admin(), u.id, body)
			})
			if i%3 == 0 {
				wg.Go(func() {
					time.Sleep(time.Duration((round*7+i)%20) * time.Millisecond) // spreads the cuts, no check depends on it
					cancel()
				})
			}
		}
		wg.Go(func() {
			ctx, cancel := context.WithTimeout(t.Context(), time.Second)
			defer cancel()
			_, _ = u.svc.Connect(ctx, u.id)
		})
		wg.Wait()
		row := u.stored(t)
		u.wantRuns(t, row.Enabled, row.Config.ClientConnectionName)
	}
}

// cutMoments says for each moment of cutOff if the update is stored.
var cutMoments = map[string]bool{
	"before the call":               false,
	"before the commit":             false,
	"during a commit that fails":    false,
	"during a commit that succeeds": true,
	"after the commit":              true,
}

// updateFixture is a session with a login whose clients connect and then wait. The service has its own pool, which
// reports its commits.
type updateFixture struct {
	*archiveFixture
	opener  *stubOpener
	commits *commitHook
	net     *flakyNet
}

func newUpdateFixture(t *testing.T) *updateFixture {
	t.Helper()
	u := &updateFixture{archiveFixture: newArchiveFixture(t), opener: &stubOpener{}, commits: &commitHook{}, net: &flakyNet{}}
	u.exec(t, `INSERT INTO wa_configs (session_id, client_connection_name) VALUES ($1, 'ZappaZ')
		ON CONFLICT (session_id) DO UPDATE SET client_connection_name = 'ZappaZ'`, u.id)
	u.useStore(t, wa.NewStore(u.pool))
	return u
}

// useStore replaces the engine and the service.
func (u *updateFixture) useStore(t *testing.T, store wa.Store) {
	t.Helper()
	cfg := u.pool.Config()
	cfg.ConnConfig.Tracer = u.commits
	cfg.ConnConfig.TLSConfig, cfg.ConnConfig.Fallbacks = nil, nil // flakyNet reads the messages
	u.net.dial = cfg.ConnConfig.DialFunc
	cfg.ConnConfig.DialFunc = u.net.Dial
	pool, err := pgxpool.NewWithConfig(t.Context(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	engine := wa.NewWith(wa.Deps{Store: store, Devices: u.devices, Opener: u.opener, Sink: u.sink})
	t.Cleanup(func() { engine.Stop(context.Background()) })
	u.engine = engine
	u.svc = New(pool, u.media, 20, engine, u.clean)
}

func (u *updateFixture) admin() Caller { return Caller{UserID: u.userID, Role: "ADMIN"} }

func (u *updateFixture) setEnabled(t *testing.T, enabled bool) {
	t.Helper()
	u.exec(t, `UPDATE wa_sessions SET enabled = $2 WHERE id = $1`, u.id, enabled)
}

func (u *updateFixture) stored(t *testing.T) wa.Row {
	t.Helper()
	row, err := wa.NewStore(u.pool).Get(t.Context(), u.id)
	if err != nil {
		t.Fatal(err)
	}
	return row
}

func (u *updateFixture) load(t *testing.T) {
	t.Helper()
	if err := u.engine.Load(t.Context(), u.stored(t)); err != nil {
		t.Fatal(err)
	}
}

// cutOff runs call and ends its request at the moment.
func (u *updateFixture) cutOff(t *testing.T, moment string, call func(context.Context) error) error {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var release func()
	switch moment {
	case "before the call":
		cancel()
	case "before the commit":
		u.commits.set(cancel, nil)
	case "after the commit":
		u.commits.set(nil, cancel)
	default:
		release = u.holdCommits(t)
		u.net.loseCancel.Store(moment == "during a commit that succeeds")
	}
	done := make(chan error, 1)
	go func() { done <- call(ctx) }()
	if strings.HasPrefix(moment, "during") {
		u.eventually(t, "the commit does not wait", func() bool { return u.lockWaits(t) == 1 })
		cancel()
		if moment == "during a commit that fails" {
			u.eventually(t, "the commit was not canceled", func() bool { return u.lockWaits(t) == 0 })
		} else {
			// Either the call looks for the outcome and waits for it too, or it has given up.
			u.eventually(t, "the call neither ended nor waits for the commit", func() bool { return len(done) == 1 || u.lockWaits(t) == 2 })
		}
		release()
	}
	select {
	case err := <-done:
		return err
	case <-time.After(20 * time.Second):
		t.Fatal("the call goes on after the request has ended")
		return nil
	}
}

// holdCommits makes each commit of a config wait until release. When the request ends, pgx asks PostgreSQL to cancel
// the commit, which then fails. When that request does not arrive, the commit goes on.
func (u *updateFixture) holdCommits(t *testing.T) (release func()) {
	t.Helper()
	u.exec(t, `CREATE FUNCTION hold_commit() RETURNS trigger LANGUAGE plpgsql AS $$
		BEGIN
			PERFORM pg_advisory_xact_lock_shared(67);
			RETURN NULL;
		END $$`)
	u.exec(t, `CREATE CONSTRAINT TRIGGER hold_commit AFTER INSERT OR UPDATE ON wa_configs
		DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION hold_commit()`)
	tx, err := u.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(t.Context(), `SELECT pg_advisory_xact_lock(67)`); err != nil {
		t.Fatal(err)
	}
	release = func() { _ = tx.Rollback(context.Background()) }
	t.Cleanup(release)
	return release
}

// flakyNet connects the service's pool to PostgreSQL.
type flakyNet struct {
	loseCancel atomic.Bool // the cancel requests fail
	dial       pgconn.DialFunc

	mu    sync.Mutex
	down  time.Duration // see restartAtCommit
	until time.Time
	conns []net.Conn
}

// restartAtCommit does to the next commit what a restart of the database can do: it is stored, but its answer and all
// connections are lost, and new ones are refused for a while.
func (n *flakyNet) restartAtCommit(down time.Duration) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.down = down
}

// restart cuts all connections now and refuses new ones for a while.
func (n *flakyNet) restart(down time.Duration) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.restartLocked(down)
}

func (n *flakyNet) restartLocked(down time.Duration) {
	n.until, n.down = time.Now().Add(down), 0
	for _, conn := range n.conns {
		_ = conn.Close()
	}
	n.conns = nil
}

func (n *flakyNet) Dial(ctx context.Context, network, addr string) (net.Conn, error) {
	n.mu.Lock()
	refused := time.Now().Before(n.until)
	n.mu.Unlock()
	if refused {
		return nil, syscall.ECONNREFUSED
	}
	conn, err := n.dial(ctx, network, addr)
	if err != nil {
		return nil, err
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.conns = append(n.conns, conn)
	return &flakyConn{Conn: conn, net: n}, nil
}

type flakyConn struct {
	net.Conn
	net  *flakyNet
	lost atomic.Bool // the next answer is
}

func (c *flakyConn) Write(b []byte) (int, error) {
	const cancelRequest = 80877102 // the code after the length of the message
	if c.net.loseCancel.Load() && len(b) >= 8 && binary.BigEndian.Uint32(b[4:8]) == cancelRequest {
		return 0, net.ErrClosed
	}
	c.net.mu.Lock()
	c.lost.Store(c.net.down != 0 && bytes.Contains(b, []byte("commit\x00")))
	c.net.mu.Unlock()
	return c.Conn.Write(b)
}

func (c *flakyConn) Read(b []byte) (int, error) {
	k, err := c.Conn.Read(b)
	if !c.lost.Load() {
		return k, err
	}
	c.net.mu.Lock()
	defer c.net.mu.Unlock()
	c.net.restartLocked(c.net.down)
	return 0, io.ErrUnexpectedEOF
}

func (u *updateFixture) eventually(t *testing.T, failure string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); !ok(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal(failure)
		}
	}
}

// wantRuns expects a runtime with the client name when enabled, and otherwise no runtime and no open client.
func (u *updateFixture) wantRuns(t *testing.T, enabled bool, name string) {
	t.Helper()
	row := u.stored(t)
	if row.Enabled != enabled || row.Config.ClientConnectionName != name {
		t.Fatalf("stored: enabled %v name %s, want %v %s", row.Enabled, row.Config.ClientConnectionName, enabled, name)
	}
	if u.engine.Loaded(u.id) != enabled || u.engine.Enabled(u.id) != enabled {
		t.Fatalf("stored as enabled %v, loaded %v, running as enabled %v", enabled, u.engine.Loaded(u.id), u.engine.Enabled(u.id))
	}
	if enabled {
		if got := u.opener.runningName(); got != name {
			t.Fatalf("the runtime has the name %s, the row has %s", got, name)
		}
		return
	}
	for i, cli := range u.opener.list() {
		if !cli.closed() {
			t.Fatalf("client %d of a disabled session is still open", i)
		}
	}
}

// commitHook runs before and after the next commit of the service's pool, and update before its next change of a session
// row. While fail is set, every statement fails.
type commitHook struct {
	mu            sync.Mutex
	before, after func()
	update        func()
	fail          bool
}

type commitKey struct{}

func (h *commitHook) set(before, after func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.before, h.after = before, after
}

func (h *commitHook) onUpdate(update func()) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.update = update
}

func (h *commitHook) setFail(fail bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.fail = fail
}

func (h *commitHook) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	h.mu.Lock()
	fail, before := h.fail, h.before
	var update func()
	if strings.Contains(data.SQL, "UpdateWASessionFields") {
		update, h.update = h.update, nil
	}
	if data.SQL == "commit" {
		h.before = nil
		ctx = context.WithValue(ctx, commitKey{}, true)
	}
	h.mu.Unlock()
	if fail {
		ended, cancel := context.WithCancel(ctx)
		cancel()
		return ended
	}
	if update != nil {
		update()
	}
	if data.SQL == "commit" && before != nil {
		before()
	}
	return ctx
}

func (h *commitHook) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryEndData) {
	if ctx.Value(commitKey{}) == nil {
		return
	}
	h.mu.Lock()
	after := h.after
	h.after = nil
	h.mu.Unlock()
	if after != nil {
		after()
	}
}

// stubOpener opens clients that connect and never pair or show a QR code. With err set, it opens none.
type stubOpener struct {
	err     error
	entered chan struct{} // with gate, Open reports here and waits for gate
	gate    chan struct{}
	mu      sync.Mutex
	clients []*stubClient
	payload func() (string, bool)
	logout  func(context.Context) // runs in the logout of a client
}

func (o *stubOpener) Open(_ context.Context, _, device string, payload func() (string, bool), _ func(error) bool) (wa.Client, string, error) {
	if o.gate != nil {
		o.entered <- struct{}{}
		<-o.gate
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	o.payload = payload
	if o.err != nil {
		return nil, "", o.err
	}
	cli := &stubClient{logout: o.logout}
	o.clients = append(o.clients, cli)
	return cli, device, nil
}

func (o *stubOpener) list() []*stubClient {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Clone(o.clients)
}

// runningName is the client name that the runtime of the last client has now.
func (o *stubOpener) runningName() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.payload == nil {
		return ""
	}
	name, _ := o.payload()
	return name
}

type stubClient struct {
	wa.Client
	logout       func(context.Context)
	mu           sync.Mutex
	open, unlink bool
}

func (c *stubClient) Connect() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.open = true
	return nil
}

func (c *stubClient) Disconnect() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.open = false
}

func (c *stubClient) Logout(ctx context.Context) error {
	if c.logout != nil {
		c.logout(ctx)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.unlink = true
	return nil
}

func (c *stubClient) QR(context.Context) (<-chan wa.QRItem, error) { return nil, wa.ErrAlreadyPaired }
func (c *stubClient) Delete(context.Context) error                 { return nil }
func (c *stubClient) OnEvent(func(any) bool)                       {}
func (c *stubClient) SetAutoReconnect(bool)                        {}

func (c *stubClient) closed() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return !c.open
}

func (c *stubClient) unlinked() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.unlink
}
