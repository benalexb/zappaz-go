package app

import (
	"context"
	"database/sql"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/benalexb/zappaz-go/internal/db"
	"github.com/benalexb/zappaz-go/internal/wa"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.mau.fi/whatsmeow/types/events"
)

// TestServeWaitsForOldServer is a deployment that starts the new server before it stops the old one. The old one keeps
// the sessions until it has stopped. Then the new one connects them, and the list shows them as connected.
func TestServeWaitsForOldServer(t *testing.T) {
	dsn, port, cfg := serveConfig(t)
	storeSessions(t, dsn)
	phone := newPhone()
	oldServer := startServer(t, cfg, port, phone)
	phone.waitOwner(t, 0)
	cookie := serveSignIn(t, oldServer.base)

	newServer := startServer(t, cfg, freePort(t), phone) // healthy, or the platform would not stop the old one
	time.Sleep(time.Second)
	phone.waitOwner(t, 0)
	wantStatus(t, newServer.base, cookie, "open")
	// The row belongs to the old server. A change would reach only this one, which has no session yet.
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, newServer.base+"/api/v1/session/s0/logout", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Cookie", cookie)
	req.Header.Set("Origin", oldServer.base)
	if res, err := http.DefaultClient.Do(req); err == nil {
		_ = res.Body.Close()
		t.Fatalf("the logout did not wait: %d", res.StatusCode)
	}

	oldServer.stop(t)
	phone.waitOwner(t, 1)
	wantStatus(t, newServer.base, cookie, "open")
	newServer.stop(t)
	if n := phone.replacedCount(); n != 0 {
		t.Fatalf("%d connections were replaced", n)
	}
}

// TestServeStopsWhileWaiting: the deployment fails and the new server goes. The old one keeps its sessions.
func TestServeStopsWhileWaiting(t *testing.T) {
	dsn, port, cfg := serveConfig(t)
	storeSessions(t, dsn)
	phone := newPhone()
	oldServer := startServer(t, cfg, port, phone)
	phone.waitOwner(t, 0)
	startServer(t, cfg, freePort(t), phone).stop(t)

	ln, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	taken := *cfg
	taken.Port = ln.Addr().(*net.TCPAddr).Port
	if err := serve(t.Context(), &taken, phone.engine, listen); err == nil || !strings.Contains(err.Error(), "listen") {
		t.Fatalf("serve %v", err)
	}
	phone.waitOwner(t, 0)
	wantStatus(t, oldServer.base, serveSignIn(t, oldServer.base), "open")
	oldServer.stop(t)
}

// TestServeReportsLateLoadFailure: a server that cannot load the sessions stops, also when it had to wait for them.
func TestServeReportsLateLoadFailure(t *testing.T) {
	dsn, port, cfg := serveConfig(t)
	storeSessions(t, dsn)
	phone := newPhone()
	oldServer := startServer(t, cfg, port, phone)
	phone.waitOwner(t, 0)
	newServer := startServer(t, cfg, freePort(t), phone)
	conn, err := pgx.Connect(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	if _, err := conn.Exec(t.Context(), `ALTER TABLE wa_configs RENAME TO wa_configs_gone`); err != nil {
		t.Fatal(err)
	}
	oldServer.stop(t)
	select {
	case err := <-newServer.served:
		if err == nil || !strings.Contains(err.Error(), "start whatsapp") {
			t.Fatalf("serve %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the server goes on without its sessions")
	}
}

// TestServeStopsWhenAnotherServerTakesOver: the database connection breaks while another server waits, and that one is
// faster. Two servers must not run the sessions, so the first one stops, and the platform starts it again.
func TestServeStopsWhenAnotherServerTakesOver(t *testing.T) {
	dsn, port, cfg := serveConfig(t)
	storeSessions(t, dsn)
	phone := newPhone()
	server := startServer(t, cfg, port, phone)
	phone.waitOwner(t, 0)
	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	other, err := pool.Acquire(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer other.Release()
	taken := make(chan error, 1)
	go func() {
		_, err := other.Exec(t.Context(), `SELECT pg_advisory_lock(hashtextextended($1::text, 0))`, db.WhatsAppLockKey())
		taken <- err
	}()
	const locks = `FROM pg_locks WHERE locktype = 'advisory' AND objsubid = 1
		AND database = (SELECT oid FROM pg_database WHERE datname = current_database())`
	for waiting := false; !waiting; time.Sleep(10 * time.Millisecond) {
		if err := pool.QueryRow(t.Context(), `SELECT EXISTS (SELECT `+locks+` AND NOT granted)`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(t.Context(), `SELECT pg_terminate_backend(pid) `+locks+` AND granted`); err != nil {
		t.Fatal(err)
	}
	if err := <-taken; err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-server.served:
		if err == nil || !strings.Contains(err.Error(), "another server has taken the WhatsApp sessions") {
			t.Fatalf("serve %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("the server goes on")
	}
	phone.mu.Lock()
	defer phone.mu.Unlock()
	if len(phone.live) != 0 {
		t.Fatalf("%d sessions are still connected", len(phone.live))
	}
}

// TestStartEngineReloadsAfterTheWait: the old server can change the global webhooks until it has stopped.
func TestStartEngineReloadsAfterTheWait(t *testing.T) {
	dsn, _, _ := serveConfig(t)
	storeSessions(t, dsn)
	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	oldLock, lock := db.NewInstanceLock(pool), db.NewInstanceLock(pool)
	defer oldLock.Release()
	defer lock.Release()
	if ok, err := oldLock.TryAcquire(t.Context()); !ok || err != nil {
		t.Fatalf("%v %v", ok, err)
	}
	phone := newPhone()
	engine := phone.engine(nil, wa.NewStore(pool), nil)
	defer stopEngine(engine)
	reloaded := make(chan int, 1)
	loader, err := startEngine(t.Context(), t.Context(), lock, engine, func(context.Context) error {
		phone.mu.Lock()
		defer phone.mu.Unlock()
		reloaded <- len(phone.live)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer loader.stop()
	select {
	case <-reloaded:
		t.Fatal("reloaded before the old server stopped")
	case <-time.After(700 * time.Millisecond):
	}
	oldLock.Release()
	phone.waitOwner(t, 0)
	if live := <-reloaded; live != 0 {
		t.Fatalf("%d sessions were connected before the reload", live)
	}
}

type runningServer struct {
	base   string
	cancel context.CancelFunc
	served chan error
}

func startServer(t *testing.T, cfg *config.Config, port int, phone *fakePhone) *runningServer {
	t.Helper()
	own := *cfg
	own.Port = port
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	s := &runningServer{base: fmt.Sprintf("http://127.0.0.1:%d", port), cancel: cancel, served: make(chan error, 1)}
	go func() { s.served <- serve(ctx, &own, phone.engine, listen) }()
	waitHealthy(t, s.base, s.served)
	return s
}

func (s *runningServer) stop(t *testing.T) {
	t.Helper()
	s.cancel()
	select {
	case err := <-s.served:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("serve did not stop")
	}
}

func wantStatus(t *testing.T, base, cookie, want string) {
	t.Helper()
	body := ""
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if _, body = serveCall(t, http.MethodGet, base+"/api/v1/session/s0", cookie); strings.Contains(body, `"status":"`+want+`"`) {
			return
		}
	}
	t.Fatalf("not %s: %s", want, body)
}

// fakePhone is WhatsApp for several servers. As there, a new connection of a device replaces the earlier one.
type fakePhone struct {
	mu       sync.Mutex
	engines  int
	live     map[string]*phoneClient
	replaced int
}

func newPhone() *fakePhone { return &fakePhone{live: map[string]*phoneClient{}} }

func (p *fakePhone) engine(_ *sql.DB, store wa.Store, sink wa.MessageSink) *wa.Engine {
	p.mu.Lock()
	defer p.mu.Unlock()
	opener := phoneOpener{phone: p, server: p.engines}
	p.engines++
	return wa.NewWith(wa.Deps{Store: store, Opener: opener, Sink: sink})
}

func (p *fakePhone) replacedCount() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.replaced
}

// waitOwner waits until the six enabled sessions are connected to one server. The servers count from 0.
func (p *fakePhone) waitOwner(t *testing.T, server int) {
	t.Helper()
	owners := map[string]int{}
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		owned := 0
		p.mu.Lock()
		clear(owners)
		for id, cli := range p.live {
			owners[id] = cli.server
			if cli.server == server {
				owned++
			}
		}
		p.mu.Unlock()
		if owned == 6 {
			return
		}
	}
	t.Fatalf("server %d does not have the sessions: %v", server, owners)
}

type phoneOpener struct {
	phone  *fakePhone
	server int
}

func (o phoneOpener) Open(_ context.Context, id, device string, _ func() (string, bool), _ func(error) bool) (wa.Client, string, error) {
	return &phoneClient{phone: o.phone, server: o.server, id: id}, device, nil
}

// phoneClient is a paired client. The embedded interface is nil: a method that is not here must not be called.
type phoneClient struct {
	wa.Client
	phone  *fakePhone
	server int
	id     string
	event  func(any) bool
}

func (c *phoneClient) QR(context.Context) (<-chan wa.QRItem, error) { return nil, wa.ErrAlreadyPaired }
func (c *phoneClient) OnEvent(fn func(any) bool)                    { c.event = fn }
func (c *phoneClient) SetAutoReconnect(bool)                        {}
func (c *phoneClient) UserJID() string                              { return "1555@s.whatsapp.net" }
func (c *phoneClient) LID() string                                  { return "" }
func (c *phoneClient) SendPresence(context.Context, bool) error     { return nil }

func (c *phoneClient) Connect() error {
	c.phone.mu.Lock()
	old := c.phone.live[c.id]
	c.phone.live[c.id] = c
	if old != nil {
		c.phone.replaced++
	}
	c.phone.mu.Unlock()
	if old != nil {
		go old.event(&events.StreamReplaced{})
	}
	go c.event(&events.Connected{})
	return nil
}

func (c *phoneClient) Disconnect() {
	c.phone.mu.Lock()
	defer c.phone.mu.Unlock()
	if c.phone.live[c.id] == c {
		delete(c.phone.live, c.id)
	}
}
