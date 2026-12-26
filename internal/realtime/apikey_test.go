package realtime

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
	"github.com/benalexb/zappaz-go/internal/webhooks"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TestRealtimeAPIKeyRechecksAreFree: only the handshake counts against the key's rate limit.
// Subscriptions, refreshes and deliveries on the open socket leave the key row alone, and one
// refresh reads the key and its owner once, whatever the number of subscriptions.
func TestRealtimeAPIKeyRechecksAreFree(t *testing.T) {
	const sessions, refreshes = 4, 150
	pool, queries := countingPool(t, testdb.New(t))
	bus := &events.Bus{}
	hub, srv, _ := startSession(t, pool, "ada@example.com", WithBus(bus), WithTimings(Timings{Ping: time.Hour, Refresh: time.Hour}))
	owner := userID(t, pool, "ada@example.com")
	key := fixtures.APIKey(t, pool, owner)
	advance := movableClock(t)

	client := dialKey(t, srv, key.Plaintext)
	readEvent(t, client, "open")
	want := readUsage(t, pool, key.ID)
	if want.count != 1 || want.last == nil {
		t.Fatalf("handshake usage %+v", want)
	}

	// The clock moves so that a recheck that wrote last_request would show.
	advance(time.Second)
	var last string
	for i := range sessions {
		last = fixtures.Session(t, pool, fixtures.SessionOpts{UserID: owner}).ID
		subscribe(t, client, i+1, last)
	}
	webhookID := insertWebhook(t, pool, last)
	emit(t, client.conn, 9, "logs.subscribe", fmt.Sprintf(`{"sessionId":%q,"webhookId":%q}`, last, webhookID))
	if ack := readEvent(t, client, "ack"); !strings.Contains(string(ack), `"subscribed":true`) {
		t.Fatalf("logs ack %s", ack)
	}

	socket := hub.sockets()[0]
	queries.reset()
	for i := range refreshes {
		refreshNow(t, socket)
		if !socket.alive() {
			t.Fatalf("socket closed at refresh %d, usage %+v", i+1, readUsage(t, pool, key.ID))
		}
	}
	if got := len(socket.sessionIDs()); got != sessions {
		t.Fatalf("%d subscriptions left, want %d", got, sessions)
	}
	if socket.logSubscription() == nil {
		t.Fatal("log subscription lost")
	}
	for name, n := range map[string]int{
		"GetAPIKeyByHash": refreshes,
		"GetUserByID":     refreshes,
		// Each subscribed session, plus the session of the log subscription.
		"GetWASession": refreshes * (sessions + 1),
		"TouchAPIKey":  0,
	} {
		if got := queries.of(name); got != n {
			t.Errorf("%s ran %d times in %d refreshes, want %d", name, got, refreshes, n)
		}
	}

	// Deliveries after the 5-second cache expired check the key again.
	for i := range 5 {
		advance(6 * time.Second)
		bus.PublishChat(events.ChatChange{SessionID: last, Typing: &events.Typing{ConversationID: uuid.NewString()}})
		readEvent(t, client, "chat.typing")
		advance(6 * time.Second)
		bus.PublishApp(context.Background(), events.AppInvalidation{Resource: events.ResourceSessions, SessionID: last, OwnerID: owner})
		readEvent(t, client, "app.invalidate")
		bus.PublishWebhook(webhooks.LogDTO{ID: fmt.Sprint(i), WebhookID: webhookID, SessionID: &last, Payload: json.RawMessage(`{}`), Response: json.RawMessage(`null`)})
		readEvent(t, client, "logs.entry")
	}
	if got := readUsage(t, pool, key.ID); got.count != want.count || !got.last.Equal(*want.last) || !got.updated.Equal(want.updated) {
		t.Fatalf("usage %+v, want %+v as after the handshake", got, want)
	}

	// The handshake of another socket still counts.
	second := dialKey(t, srv, key.Plaintext)
	readEvent(t, second, "open")
	if got := readUsage(t, pool, key.ID); got.last.Equal(*want.last) {
		t.Fatalf("second handshake did not count: %+v", got)
	}
}

// TestRealtimeAPIKeyOverLimit: HTTP calls that exhaust the key do not touch the open socket,
// but a new handshake is refused.
func TestRealtimeAPIKeyOverLimit(t *testing.T) {
	pool := testdb.New(t)
	hub, srv, _ := startSession(t, pool, "ada@example.com", WithTimings(Timings{Ping: time.Hour, Refresh: time.Hour}))
	owner := userID(t, pool, "ada@example.com")
	key := fixtures.APIKey(t, pool, owner)
	movableClock(t)
	client := dialKey(t, srv, key.Plaintext)
	readEvent(t, client, "open")
	subscribe(t, client, 1, fixtures.Session(t, pool, fixtures.SessionOpts{UserID: owner}).ID)

	exec(t, pool, `UPDATE api_keys SET request_count = rate_limit_max, last_request = $2 WHERE id = $1`, key.ID, clock.Now())
	socket := hub.sockets()[0]
	refreshNow(t, socket)
	if !socket.alive() || len(socket.sessionIDs()) != 1 {
		t.Fatalf("alive %v, %d subscriptions", socket.alive(), len(socket.sessionIDs()))
	}
	subscribe(t, client, 2, fixtures.Session(t, pool, fixtures.SessionOpts{UserID: owner}).ID)

	refused := dialKey(t, srv, key.Plaintext)
	if frame := readEvent(t, refused, "connect_error"); !strings.Contains(string(frame), `"RATE_LIMITED"`) {
		t.Fatalf("refused %s", frame)
	}
	if status := closeCode(t, refused); status != closeLimited {
		t.Fatalf("close %d", status)
	}
}

// TestRealtimeAPIKeyRevocation: every way to end a key closes its open socket at the next
// refresh, also while the key is over its rate limit.
func TestRealtimeAPIKeyRevocation(t *testing.T) {
	pool := testdb.New(t)
	_, srv, _ := startSession(t, pool, "ada@example.com", WithTimings(Timings{Ping: time.Hour, Refresh: 40 * time.Millisecond}))
	for name, sql := range map[string]string{
		"disabled":      `UPDATE api_keys SET enabled = false WHERE id = $1`,
		"deleted":       `DELETE FROM api_keys WHERE id = $1`,
		"expired":       `UPDATE api_keys SET expires_at = now() - interval '1 second' WHERE id = $1`,
		"owner blocked": `UPDATE users SET banned = true WHERE id = (SELECT user_id FROM api_keys WHERE id = $1)`,
		"owner removed": `DELETE FROM users WHERE id = (SELECT user_id FROM api_keys WHERE id = $1)`,
	} {
		for _, over := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, over limit %v", name, over), func(t *testing.T) {
				owner := fixtures.User(t, pool, fixtures.UserOpts{Email: uuid.NewString() + "@example.com"})
				key := fixtures.APIKey(t, pool, owner.ID)
				client := dialKey(t, srv, key.Plaintext)
				readEvent(t, client, "open")
				if over {
					exec(t, pool, `UPDATE api_keys SET request_count = rate_limit_max, last_request = now() WHERE id = $1`, key.ID)
				}
				exec(t, pool, sql, key.ID)
				if status := closeCode(t, client); status != closeRevoked {
					t.Fatalf("close %d", status)
				}
			})
		}
	}
}

// TestRealtimeAPIKeyScopeChange: a refresh that finds a narrower scope revokes the sessions
// outside it and keeps the socket.
func TestRealtimeAPIKeyScopeChange(t *testing.T) {
	pool := testdb.New(t)
	hub, srv, _ := startSession(t, pool, "ada@example.com", WithTimings(Timings{Ping: time.Hour, Refresh: time.Hour}))
	owner := userID(t, pool, "ada@example.com")
	key := fixtures.APIKey(t, pool, owner)
	kept := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: owner}).ID
	lost := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: owner}).ID
	client := dialKey(t, srv, key.Plaintext)
	readEvent(t, client, "open")
	subscribe(t, client, 1, kept)
	subscribe(t, client, 2, lost)
	webhookID := insertWebhook(t, pool, lost)
	emit(t, client.conn, 3, "logs.subscribe", fmt.Sprintf(`{"sessionId":%q,"webhookId":%q}`, lost, webhookID))
	readEvent(t, client, "ack")

	exec(t, pool, `UPDATE api_keys SET scope = 'session', scope_session_id = $2 WHERE id = $1`, key.ID, kept)
	socket := hub.sockets()[0]
	refreshNow(t, socket)
	if frame := readEvent(t, client, "chat.session.revoked"); !strings.Contains(string(frame), lost) {
		t.Fatalf("revoked %s", frame)
	}
	readEvent(t, client, "logs.revoked")
	if ids := socket.sessionIDs(); !socket.alive() || len(ids) != 1 || ids[0] != kept {
		t.Fatalf("alive %v, sessions %v", socket.alive(), ids)
	}
	emit(t, client.conn, 4, "chat.session.subscribe", fmt.Sprintf(`{"sessionId":%q}`, lost))
	if ack := readEvent(t, client, "ack"); !strings.Contains(string(ack), "FORBIDDEN") {
		t.Fatalf("subscribe outside the scope %s", ack)
	}
}

// TestRealtimeAccessCacheAge: an event may rely on a check for 5 seconds in total. A session
// check that used a 4-second-old caller must not extend that caller for 5 more seconds.
func TestRealtimeAccessCacheAge(t *testing.T) {
	pool := testdb.New(t)
	bus := &events.Bus{}
	_, srv, _ := startSession(t, pool, "ada@example.com", WithBus(bus), WithTimings(Timings{Ping: time.Hour, Refresh: time.Hour}))
	owner := userID(t, pool, "ada@example.com")
	key := fixtures.APIKey(t, pool, owner)
	session := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: owner}).ID
	advance := movableClock(t)
	client := dialKey(t, srv, key.Plaintext)
	readEvent(t, client, "open")
	subscribe(t, client, 1, session)
	exec(t, pool, `UPDATE api_keys SET enabled = false WHERE id = $1`, key.ID)

	typing := events.ChatChange{SessionID: session, Typing: &events.Typing{ConversationID: uuid.NewString()}}
	advance(4 * time.Second)
	bus.PublishChat(typing)
	readEvent(t, client, "chat.typing")
	advance(2 * time.Second)
	bus.PublishChat(typing)
	readEvent(t, client, "chat.session.revoked")
}

// TestRealtimeRefreshIgnoresLateLookup: a delivery reads the caller, the owner loses the ADMIN
// role, a refresh reads the new role, and only then the delivery stores what it read. The refresh
// must judge the subscriptions with the caller it resolved, not with the one in the cache.
func TestRealtimeRefreshIgnoresLateLookup(t *testing.T) {
	pool, queries := countingPool(t, testdb.New(t))
	bus := &events.Bus{}
	hub, srv, _ := startSession(t, pool, "ada@example.com", WithBus(bus), WithTimings(Timings{Ping: time.Hour, Refresh: time.Hour}))
	admin := userID(t, pool, "ada@example.com")
	exec(t, pool, `UPDATE users SET role = 'ADMIN' WHERE id = $1`, admin)
	// The database refuses to demote the last administrator.
	fixtures.User(t, pool, fixtures.UserOpts{Role: "ADMIN"})
	other := fixtures.User(t, pool, fixtures.UserOpts{}).ID
	foreign := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: other}).ID
	webhookID := insertWebhook(t, pool, foreign)
	key := fixtures.APIKey(t, pool, admin)
	advance := movableClock(t)
	client := dialKey(t, srv, key.Plaintext)
	readEvent(t, client, "open")
	// Two, so that one is still to be checked when the late lookup is stored.
	subscribe(t, client, 1, foreign)
	subscribe(t, client, 2, fixtures.Session(t, pool, fixtures.SessionOpts{UserID: other}).ID)
	emit(t, client.conn, 3, "logs.subscribe", fmt.Sprintf(`{"sessionId":%q,"webhookId":%q}`, foreign, webhookID))
	readEvent(t, client, "ack")
	socket := hub.sockets()[0]
	cachedRole := func() string {
		socket.mu.Lock()
		defer socket.mu.Unlock()
		return socket.principalCached.User.Role
	}

	readOld, storeOld := make(chan struct{}), make(chan struct{})
	var lookups atomic.Int32
	var late sync.Once
	queries.hook(func(name string) {
		// The refresh, which is the second lookup, has stored its caller and starts on the session.
		if name != "GetWASession" || lookups.Load() != 2 {
			return
		}
		late.Do(func() {
			close(storeOld)
			for deadline := time.Now().Add(3 * time.Second); cachedRole() != "ADMIN"; time.Sleep(time.Millisecond) {
				if time.Now().After(deadline) {
					t.Error("the delivery did not store its lookup")
					return
				}
			}
		})
	}, func(name string) {
		if name == "GetUserByID" && lookups.Add(1) == 1 {
			close(readOld)
			<-storeOld
		}
	})
	advance(6 * time.Second)
	bus.PublishChat(events.ChatChange{SessionID: foreign, Typing: &events.Typing{ConversationID: uuid.NewString()}})
	<-readOld
	exec(t, pool, `UPDATE users SET role = 'USER' WHERE id = $1`, admin)
	refreshNow(t, socket)
	if ids := socket.sessionIDs(); !socket.alive() || len(ids) != 0 {
		t.Errorf("alive %v, sessions %v", socket.alive(), ids)
	}
	if socket.logSubscription() != nil {
		t.Error("log subscription kept")
	}
	if t.Failed() {
		return
	}
	readEvent(t, client, "chat.session.revoked")
	readEvent(t, client, "chat.session.revoked")
	readEvent(t, client, "logs.revoked")
}

// TestRealtimeHandshakeCallerAge: the caller of the handshake is as old as the start of the read,
// so a slow handshake does not extend the 5 seconds that an event may rely on it.
func TestRealtimeHandshakeCallerAge(t *testing.T) {
	pool, queries := countingPool(t, testdb.New(t))
	hub, srv, _ := startSession(t, pool, "ada@example.com", WithTimings(Timings{Ping: time.Hour, Refresh: time.Hour}))
	key := fixtures.APIKey(t, pool, userID(t, pool, "ada@example.com"))
	advance := movableClock(t)
	start := clock.Now()
	queries.hook(nil, func(name string) {
		if name == "GetUserByID" {
			advance(4 * time.Second)
		}
	})
	readEvent(t, dialKey(t, srv, key.Plaintext), "open")
	socket := hub.sockets()[0]
	socket.mu.Lock()
	defer socket.mu.Unlock()
	if !socket.principalAt.Equal(start) {
		t.Fatalf("caller dated %s after the read started", socket.principalAt.Sub(start))
	}
}

// TestRealtimeFreshChecks: a log entry and a new subscription always read the key again. The
// clock stands still, so a check that used the cached caller would still pass.
func TestRealtimeFreshChecks(t *testing.T) {
	pool := testdb.New(t)
	bus := &events.Bus{}
	_, srv, _ := startSession(t, pool, "ada@example.com", WithBus(bus), WithTimings(Timings{Ping: time.Hour, Refresh: time.Hour}))
	owner := userID(t, pool, "ada@example.com")
	key := fixtures.APIKey(t, pool, owner)
	session := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: owner}).ID
	webhookID := insertWebhook(t, pool, session)
	logs := fmt.Sprintf(`{"sessionId":%q,"webhookId":%q}`, session, webhookID)
	movableClock(t)
	client := dialKey(t, srv, key.Plaintext)
	readEvent(t, client, "open")
	emit(t, client.conn, 1, "logs.subscribe", logs)
	if ack := readEvent(t, client, "ack"); !strings.Contains(string(ack), `"subscribed":true`) {
		t.Fatalf("logs ack %s", ack)
	}
	exec(t, pool, `UPDATE api_keys SET enabled = false WHERE id = $1`, key.ID)

	bus.PublishWebhook(webhooks.LogDTO{ID: "1", WebhookID: webhookID, SessionID: &session, Payload: json.RawMessage(`{}`), Response: json.RawMessage(`null`)})
	readEvent(t, client, "logs.revoked")
	emit(t, client.conn, 2, "logs.subscribe", logs)
	if ack := readEvent(t, client, "ack"); !strings.Contains(string(ack), "FORBIDDEN") {
		t.Fatalf("logs.subscribe with a disabled key %s", ack)
	}
	emit(t, client.conn, 3, "chat.session.subscribe", fmt.Sprintf(`{"sessionId":%q}`, session))
	if ack := readEvent(t, client, "ack"); !strings.Contains(string(ack), "FORBIDDEN") {
		t.Fatalf("chat.session.subscribe with a disabled key %s", ack)
	}
}

type keyUsage struct {
	count   int
	last    *time.Time
	updated time.Time
}

func readUsage(t *testing.T, pool *pgxpool.Pool, keyID string) keyUsage {
	t.Helper()
	var got keyUsage
	if err := pool.QueryRow(context.Background(), `SELECT request_count, last_request, updated_at FROM api_keys WHERE id = $1`, keyID).
		Scan(&got.count, &got.last, &got.updated); err != nil {
		t.Fatal(err)
	}
	return got
}

func dialKey(t *testing.T, srv *httptest.Server, key string) *wsClient {
	t.Helper()
	return dialHeader(t, srv, http.Header{"X-Api-Key": {key}}, true)
}

func subscribe(t *testing.T, client *wsClient, ack int, sessionID string) {
	t.Helper()
	emit(t, client.conn, ack, "chat.session.subscribe", fmt.Sprintf(`{"sessionId":%q}`, sessionID))
	if frame := readEvent(t, client, "ack"); !strings.Contains(string(frame), `"subscribed":true`) {
		t.Fatalf("subscribe %s", frame)
	}
	readEvent(t, client, "chat.session.state")
}

func insertWebhook(t *testing.T, pool *pgxpool.Pool, sessionID string) string {
	t.Helper()
	id := uuid.NewString()
	exec(t, pool, `
		INSERT INTO webhooks (id, wa_session_id, url, enabled, events, headers)
		VALUES ($1, $2, 'https://example.com/hook', true, '{}', '{}')`, id, sessionID)
	return id
}

func exec(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) {
	t.Helper()
	tag, err := pool.Exec(context.Background(), sql, args...)
	if err != nil {
		t.Fatal(err)
	}
	if tag.RowsAffected() != 1 {
		t.Fatalf("%d rows changed by %s", tag.RowsAffected(), sql)
	}
}

// movableClock freezes the clock at the current time and returns a function that moves it.
func movableClock(t *testing.T) func(time.Duration) {
	t.Helper()
	var ms atomic.Int64
	ms.Store(time.Now().UnixMilli())
	clock.Set(t, func() time.Time { return time.UnixMilli(ms.Load()).UTC() })
	return func(d time.Duration) { ms.Add(d.Milliseconds()) }
}

// refreshNow runs one authorization refresh and waits for it, including its work slot.
func refreshNow(t *testing.T, c *conn) {
	t.Helper()
	c.refresh()
	waitIdle(t, c)
}

// waitIdle waits until no refresh, delivery or client operation of the socket's user is running.
func waitIdle(t *testing.T, c *conn) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		c.mu.Lock()
		running := c.refreshing
		c.mu.Unlock()
		c.hub.budgets.mu.Lock()
		busy := c.budget.inFlight > 0
		c.hub.budgets.mu.Unlock()
		c.hub.mu.Lock()
		sending := len(c.hub.chats) > 0
		c.hub.mu.Unlock()
		if !running && !busy && !sending {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("socket still busy")
}

// queryCounter counts statements by their sqlc name. The hooks run in the goroutine of the
// query, so a test can hold it there. A statement that failing reports returns an error.
type queryCounter struct {
	mu            sync.Mutex
	runs          map[string]int
	before, after func(name string)
	failing       func(name string) bool
}

type queryNameKey struct{}

func countingPool(t *testing.T, base *pgxpool.Pool) (*pgxpool.Pool, *queryCounter) {
	t.Helper()
	counter := &queryCounter{}
	counter.reset()
	cfg := base.Config()
	cfg.ConnConfig.Tracer = counter
	pool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool, counter
}

func (q *queryCounter) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	rest, ok := strings.CutPrefix(data.SQL, "-- name: ")
	if !ok {
		return ctx
	}
	name, _, _ := strings.Cut(rest, " ")
	q.mu.Lock()
	q.runs[name]++
	before := q.before
	q.mu.Unlock()
	if before != nil {
		before(name)
	}
	q.mu.Lock()
	failing := q.failing
	q.mu.Unlock()
	if failing != nil && failing(name) {
		// pgx runs the statement with this context, so it returns an error that is not "no rows".
		broken, cancel := context.WithCancel(ctx)
		cancel()
		ctx = broken
	}
	return context.WithValue(ctx, queryNameKey{}, name)
}

func (q *queryCounter) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, _ pgx.TraceQueryEndData) {
	name, ok := ctx.Value(queryNameKey{}).(string)
	q.mu.Lock()
	after := q.after
	q.mu.Unlock()
	if ok && after != nil {
		after(name)
	}
}

func (q *queryCounter) hook(before, after func(name string)) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.before, q.after = before, after
}

// fail makes the named statements fail until heal. No names means all of them.
func (q *queryCounter) fail(names ...string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.failing = func(name string) bool { return len(names) == 0 || slices.Contains(names, name) }
}

func (q *queryCounter) heal() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.failing = nil
}

func (q *queryCounter) reset() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.runs = map[string]int{}
}

func (q *queryCounter) of(name string) int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.runs[name]
}
