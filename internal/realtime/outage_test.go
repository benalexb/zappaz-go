package realtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
	"github.com/benalexb/zappaz-go/internal/webhooks"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// outage is one socket with two chat subscriptions and a log subscription, whose database can
// fail. db is another pool, for changes made while the hub's queries fail.
type outage struct {
	t         *testing.T
	db        *pgxpool.Pool
	queries   *queryCounter
	bus       *events.Bus
	hub       *Hub
	srv       *httptest.Server
	header    http.Header
	engine    *eventsEngine
	client    *wsClient
	socket    *conn
	advance   func(time.Duration)
	owner     string
	keyID     string
	session   string
	second    string
	webhookID string
	acks      int
}

func startOutage(t *testing.T, apiKey bool, opts ...Option) *outage {
	t.Helper()
	o := &outage{t: t, db: testdb.New(t), bus: &events.Bus{}, engine: &eventsEngine{}, acks: 100}
	var pool *pgxpool.Pool
	pool, o.queries = countingPool(t, o.db)
	// An hour, so that a resync armed too early stays armed for quiet to see.
	timings := Timings{Ping: time.Hour, Refresh: time.Hour, Resync: time.Hour}
	var cookie string
	o.hub, o.srv, cookie = startSession(t, pool, "ada@example.com", append([]Option{WithBus(o.bus), WithEngine(o.engine), WithTimings(timings)}, opts...)...)
	o.owner = userID(t, o.db, "ada@example.com")
	o.header = http.Header{"Cookie": {cookie}}
	if apiKey {
		key := fixtures.APIKey(t, o.db, o.owner)
		o.keyID, o.header = key.ID, http.Header{"X-Api-Key": {key.Plaintext}}
	}
	o.session = fixtures.Session(t, o.db, fixtures.SessionOpts{UserID: o.owner}).ID
	o.second = fixtures.Session(t, o.db, fixtures.SessionOpts{UserID: o.owner}).ID
	o.webhookID = insertWebhook(t, o.db, o.session)
	o.advance = movableClock(t)
	o.client = dialHeader(t, o.srv, o.header, true)
	readEvent(t, o.client, "open")
	subscribe(t, o.client, 1, o.session)
	subscribe(t, o.client, 2, o.second)
	if ack := o.emit("logs.subscribe", o.logScope()); !strings.Contains(ack, `"subscribed":true`) {
		t.Fatalf("logs ack %s", ack)
	}
	o.socket = o.hub.sockets()[0]
	waitIdle(t, o.socket)
	return o
}

func (o *outage) logScope() string {
	return fmt.Sprintf(`{"sessionId":%q,"webhookId":%q}`, o.session, o.webhookID)
}

// emit sends a client event and returns the frame of its ack.
func (o *outage) emit(event, data string) string {
	o.t.Helper()
	o.acks++
	emit(o.t, o.client.conn, o.acks, event, data)
	return string(readEvent(o.t, o.client, "ack"))
}

func (o *outage) publishLog() {
	o.bus.PublishWebhook(webhooks.LogDTO{ID: uuid.NewString(), WebhookID: o.webhookID, SessionID: &o.session, Payload: json.RawMessage(`{}`), Response: json.RawMessage(`null`)})
}

func (o *outage) publishTyping() {
	o.bus.PublishChat(events.ChatChange{SessionID: o.session, Typing: &events.Typing{ConversationID: uuid.NewString()}})
}

func (o *outage) publishApp() {
	o.bus.PublishApp(context.Background(), events.AppInvalidation{Resource: events.ResourceSessions, SessionID: o.session, OwnerID: o.owner})
}

// quiet fails when the socket sent an event since the last read, armed a resync, closed, or
// lost a subscription. Frames are sent in order, so the ack comes after every earlier event.
func (o *outage) quiet() {
	o.t.Helper()
	waitIdle(o.t, o.socket)
	if !o.socket.alive() {
		o.t.Fatal("socket closed")
	}
	o.acks++
	emit(o.t, o.client.conn, o.acks, "chat.session.unsubscribe", `{"sessionId":"none"}`)
	for deadline := time.Now().Add(3 * time.Second); ; {
		frame, ok := readUntil(o.t, o.client, deadline)
		if !ok {
			o.t.Fatal("no ack")
		}
		if strings.Contains(string(frame), `"t":"ack"`) {
			break
		}
		o.t.Fatalf("sent during the failure: %s", frame)
	}
	if o.resyncArmed() {
		o.t.Fatal("resync armed before a check worked")
	}
	if got := len(o.socket.sessionIDs()); got != 2 {
		o.t.Fatalf("%d chat subscriptions, want 2", got)
	}
	if o.socket.logSubscription() == nil {
		o.t.Fatal("log subscription lost")
	}
}

func (o *outage) resyncArmed() bool {
	o.socket.mu.Lock()
	defer o.socket.mu.Unlock()
	return o.socket.resyncArmed
}

// recovered refreshes with a working database and checks that the client is told to reload,
// once, and that every kind of delivery works again.
func (o *outage) recovered() {
	o.t.Helper()
	o.queries.heal()
	waitIdle(o.t, o.socket)
	o.hub.resyncAfter = time.Millisecond
	refreshNow(o.t, o.socket)
	readEvent(o.t, o.client, "app.resync")
	o.hub.resyncAfter = time.Hour
	refreshNow(o.t, o.socket)
	o.quiet()
	o.publishTyping()
	readEvent(o.t, o.client, "chat.typing")
	o.publishLog()
	readEvent(o.t, o.client, "logs.entry")
	o.publishApp()
	readEvent(o.t, o.client, "app.invalidate")
}

// TestRealtimeRefreshOutage: a refresh that cannot finish, whichever query fails, keeps the
// socket and its subscriptions, and drops the answers that were cached before.
func TestRealtimeRefreshOutage(t *testing.T) {
	for _, tc := range []struct {
		query  string
		apiKey bool
	}{
		{"GetAuthSessionByHash", false},
		{"GetUserByID", false},
		{"GetAPIKeyByHash", true},
		{"GetUserByID", true},
		{"GetWASession", true},
		{"WebhookBelongsToSession", true},
	} {
		t.Run(fmt.Sprintf("%s, api key %v", tc.query, tc.apiKey), func(t *testing.T) {
			o := startOutage(t, tc.apiKey)
			// Fill the cache: with the clock standing still, it would allow the event below.
			o.publishTyping()
			readEvent(t, o.client, "chat.typing")
			o.queries.fail(tc.query)
			refreshNow(t, o.socket)
			refreshNow(t, o.socket)
			o.quiet()
			o.queries.fail()
			o.publishTyping()
			o.quiet()
			o.recovered()
		})
	}
}

// TestRealtimeDatabaseUnreachable: PostgreSQL drops the connections and refuses new ones. The
// periodic refresh alone keeps the socket and recovers it when the database is back.
func TestRealtimeDatabaseUnreachable(t *testing.T) {
	pool := testdb.New(t)
	hub, srv, cookie := startSession(t, pool, "ada@example.com", WithTimings(Timings{Ping: time.Hour, Refresh: 20 * time.Millisecond, Resync: time.Millisecond}))
	client := dial(t, srv, cookie, true)
	readEvent(t, client, "open")
	subscribe(t, client, 1, fixtures.Session(t, pool, fixtures.SessionOpts{UserID: userID(t, pool, "ada@example.com")}).ID)
	cfg := pool.Config().ConnConfig
	database := cfg.Database
	cfg.Database = "postgres"
	admin, err := pgx.ConnectConfig(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close(context.Background()) })
	run := func(sql string, args ...any) {
		t.Helper()
		if _, err := admin.Exec(context.Background(), sql, args...); err != nil {
			t.Fatal(err)
		}
	}

	name := pgx.Identifier{database}.Sanitize()
	run("ALTER DATABASE " + name + " ALLOW_CONNECTIONS false")
	run("SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = $1", database)
	socket := hub.sockets()[0]
	for deadline := time.Now().Add(5 * time.Second); socket.failureCount() < 3; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%d refreshes failed, alive %v", socket.failureCount(), socket.alive())
		}
	}
	run("ALTER DATABASE " + name + " ALLOW_CONNECTIONS true")
	// The first event of any kind: nothing was revoked.
	if frame, ok := readUntil(t, client, time.Now().Add(5*time.Second)); !ok || !strings.Contains(string(frame), "app.resync") {
		t.Fatalf("first frame %s", frame)
	}
	if !socket.alive() || len(socket.sessionIDs()) != 1 {
		t.Fatalf("alive %v, sessions %v", socket.alive(), socket.sessionIDs())
	}
}

// TestRealtimeEventOutage: an event whose check fails is withheld, whatever its kind and
// whichever query fails, and the client reloads once a later check works.
func TestRealtimeEventOutage(t *testing.T) {
	chat := func(change events.ChatChange) func(*outage) {
		return func(o *outage) {
			change.SessionID = o.session
			o.bus.PublishChat(change)
		}
	}
	kinds := map[string]struct {
		publish func(*outage)
		queries []string
	}{
		"typing":  {chat(events.ChatChange{Typing: &events.Typing{ConversationID: uuid.NewString()}}), []string{"GetAPIKeyByHash", "GetUserByID", "GetWASession"}},
		"deleted": {chat(events.ChatChange{DeletedConversation: &events.DeletedConversation{ConversationID: uuid.NewString()}}), []string{"GetWASession"}},
		"message": {chat(events.ChatChange{MessageID: "m"}), []string{"GetAPIKeyByHash", "GetWASession"}},
		"log":     {(*outage).publishLog, []string{"GetAPIKeyByHash", "GetUserByID", "GetWASession", "WebhookBelongsToSession"}},
		"app":     {(*outage).publishApp, []string{"GetAPIKeyByHash", "GetUserByID"}},
	}
	loader := loaderFunc(func(context.Context, events.ChatChange) (ChatSnapshot, error) {
		return ChatSnapshot{Message: json.RawMessage(`{"id":"m"}`)}, nil
	})
	for kind, tc := range kinds {
		for _, query := range tc.queries {
			t.Run(kind+", "+query, func(t *testing.T) {
				o := startOutage(t, true, WithLoader(loader))
				// Past the 5 seconds of the auth cache.
				o.advance(6 * time.Second)
				o.queries.fail(query)
				tc.publish(o)
				o.quiet()
				// Still down: the refresh must not ask for a reload that would fail.
				o.queries.fail()
				refreshNow(t, o.socket)
				o.quiet()
				o.recovered()
			})
		}
	}
}

// TestRealtimeSnapshotOutage: the snapshot is loaded before the access check, so in an outage
// it is usually what fails. That event is withheld in the same way.
func TestRealtimeSnapshotOutage(t *testing.T) {
	var down atomic.Bool
	o := startOutage(t, false, WithLoader(loaderFunc(func(context.Context, events.ChatChange) (ChatSnapshot, error) {
		if down.Load() {
			return ChatSnapshot{}, errors.New("connection refused")
		}
		return ChatSnapshot{Message: json.RawMessage(`{"id":"m"}`)}, nil
	})))
	down.Store(true)
	o.bus.PublishChat(events.ChatChange{SessionID: o.session, MessageID: "m"})
	o.quiet()
	down.Store(false)
	o.recovered()
	o.bus.PublishChat(events.ChatChange{SessionID: o.session, MessageID: "m"})
	readEvent(t, o.client, "chat.message.upserted")
}

// TestRealtimeSnapshotOutlivesSocket: every subscriber shares one snapshot, so the first socket
// closing must not cancel it for the others.
func TestRealtimeSnapshotOutlivesSocket(t *testing.T) {
	loading, proceed := make(chan context.Context, 1), make(chan struct{})
	o := startOutage(t, false, WithLoader(loaderFunc(func(ctx context.Context, _ events.ChatChange) (ChatSnapshot, error) {
		loading <- ctx
		<-proceed
		return ChatSnapshot{Message: json.RawMessage(`{"id":"m"}`)}, ctx.Err()
	})))
	other := dialHeader(t, o.srv, o.header, true)
	readEvent(t, other, "open")
	subscribe(t, other, 1, o.session)
	o.bus.PublishChat(events.ChatChange{SessionID: o.session, MessageID: "m"})
	// Close the socket whose context the load uses, if any, and expect the event on the other one.
	closing, reader := o.socket, other
	if <-loading != o.socket.ctx {
		reader = o.client
		for _, item := range o.hub.sockets() {
			if item != o.socket {
				closing = item
			}
		}
	}
	closing.cancel()
	close(proceed)
	readEvent(t, reader, "chat.message.upserted")
}

// TestRealtimeActionOutage: a chat action whose check fails is refused and not performed.
func TestRealtimeActionOutage(t *testing.T) {
	for _, event := range []string{"chat.presence.subscribe", "chat.sync.acknowledge"} {
		for _, query := range []string{"GetAuthSessionByHash", "GetUserByID", "GetWASession"} {
			t.Run(event+", "+query, func(t *testing.T) {
				o := startOutage(t, false)
				id := "conversationId"
				if event == "chat.sync.acknowledge" {
					id = "errorId"
				}
				data := fmt.Sprintf(`{"sessionId":%q,%q:%q}`, o.session, id, uuid.NewString())
				o.advance(6 * time.Second)
				o.queries.fail(query)
				if ack := o.emit(event, data); !strings.Contains(ack, `"data":{"ok":false}`) {
					t.Fatalf("ack %s", ack)
				}
				o.quiet()
				if calls := o.engine.calls(); len(calls) != 0 {
					t.Fatalf("performed %v", calls)
				}
				o.recovered()
				if ack := o.emit(event, data); !strings.Contains(ack, `"data":{"ok":true}`) {
					t.Fatalf("ack after the failure %s", ack)
				}
				if calls := o.engine.calls(); len(calls) != 1 {
					t.Fatalf("calls %v", calls)
				}
			})
		}
	}
}

// TestRealtimeSubscribeOutage: a new subscription that cannot be checked is an internal error,
// not a refusal. It is not added, and it works later on the same socket.
func TestRealtimeSubscribeOutage(t *testing.T) {
	for _, tc := range []struct {
		event   string
		queries []string
	}{
		{"chat.session.subscribe", []string{"GetAuthSessionByHash", "GetUserByID", "GetWASession"}},
		{"logs.subscribe", []string{"GetAuthSessionByHash", "GetUserByID", "GetWASession", "WebhookBelongsToSession"}},
	} {
		for _, query := range tc.queries {
			t.Run(tc.event+", "+query, func(t *testing.T) {
				o := startOutage(t, false)
				session := fixtures.Session(t, o.db, fixtures.SessionOpts{UserID: o.owner}).ID
				data := fmt.Sprintf(`{"sessionId":%q}`, session)
				if tc.event == "logs.subscribe" {
					data = o.logScope()
				}
				o.queries.fail(query)
				if ack := o.emit(tc.event, data); !strings.Contains(ack, `"INTERNAL_SERVER_ERROR"`) || !strings.Contains(ack, "Subscription failed") {
					t.Fatalf("ack %s", ack)
				}
				waitIdle(t, o.socket)
				if o.socket.hasSession(session) || !o.socket.alive() {
					t.Fatalf("subscribed %v, alive %v", o.socket.hasSession(session), o.socket.alive())
				}
				if tc.event == "logs.subscribe" && o.socket.logSubscription() != nil {
					t.Fatal("log subscription added without a check")
				}
				o.queries.heal()
				if ack := o.emit(tc.event, data); !strings.Contains(ack, `"subscribed":true`) {
					t.Fatalf("ack after the failure %s", ack)
				}
				// The interface subscribes to the chat again on a resync, so it recovers by itself.
				o.hub.resyncAfter = time.Millisecond
				refreshNow(t, o.socket)
				readEvent(t, o.client, "app.resync")
			})
		}
	}
}

// TestRealtimeRevokedDuringOutage: access that ends while the checks fail is not reported
// meanwhile, and is revoked by the first check that works: a refresh or an event.
func TestRealtimeRevokedDuringOutage(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(*outage)
		chat   bool
		log    bool
		closed bool
	}{
		"session deleted": {change: func(o *outage) { exec(o.t, o.db, `DELETE FROM wa_sessions WHERE id = $1`, o.session) }, chat: true, log: true},
		"session reassigned": {change: func(o *outage) {
			other := fixtures.User(o.t, o.db, fixtures.UserOpts{Email: "other@example.com"}).ID
			exec(o.t, o.db, `UPDATE wa_sessions SET user_id = $2 WHERE id = $1`, o.session, other)
		}, chat: true, log: true},
		"webhook deleted": {change: func(o *outage) { exec(o.t, o.db, `DELETE FROM webhooks WHERE id = $1`, o.webhookID) }, log: true},
		"key disabled":    {change: func(o *outage) { exec(o.t, o.db, `UPDATE api_keys SET enabled = false WHERE id = $1`, o.keyID) }, chat: true, log: true, closed: true},
	} {
		during := func(t *testing.T) *outage {
			o := startOutage(t, true)
			o.queries.fail()
			tc.change(o)
			o.advance(6 * time.Second)
			o.publishTyping()
			o.publishLog()
			refreshNow(t, o.socket)
			o.quiet()
			o.queries.heal()
			return o
		}
		t.Run(name+", refresh", func(t *testing.T) {
			o := during(t)
			if tc.closed {
				o.socket.refresh()
				if status := closeCode(t, o.client); status != closeRevoked {
					t.Fatalf("close %d", status)
				}
				return
			}
			refreshNow(t, o.socket)
			if tc.chat {
				if frame := readEvent(t, o.client, "chat.session.revoked"); !strings.Contains(string(frame), o.session) {
					t.Fatalf("revoked %s", frame)
				}
			}
			readEvent(t, o.client, "logs.revoked")
			if o.socket.hasSession(o.session) == tc.chat || !o.socket.hasSession(o.second) || o.socket.logSubscription() != nil {
				t.Fatalf("sessions %v, log %v", o.socket.sessionIDs(), o.socket.logSubscription())
			}
		})
		t.Run(name+", event", func(t *testing.T) {
			o := during(t)
			if tc.chat {
				o.publishTyping()
				readEvent(t, o.client, "chat.session.revoked")
			}
			if tc.log {
				o.publishLog()
				readEvent(t, o.client, "logs.revoked")
			}
		})
	}
}

// TestRealtimeFailureDuringRefresh: an event withheld while a refresh runs is not covered by it,
// because the refresh read its caller before the failure. The next refresh asks for the reload.
func TestRealtimeFailureDuringRefresh(t *testing.T) {
	o := startOutage(t, false)
	held, proceed := make(chan struct{}), make(chan struct{})
	var first atomic.Bool
	o.queries.hook(func(name string) {
		if name == "GetWASession" && first.CompareAndSwap(false, true) {
			close(held)
			<-proceed
		}
	}, nil)
	o.socket.refresh()
	<-held
	o.advance(6 * time.Second)
	failed := make(chan struct{})
	o.queries.hook(nil, func(name string) {
		if name == "GetAuthSessionByHash" {
			close(failed)
		}
	})
	o.queries.fail("GetAuthSessionByHash")
	o.bus.PublishApp(context.Background(), events.AppInvalidation{Resource: events.ResourceSessions, SessionID: o.session, OwnerID: o.owner})
	<-failed
	// The refresh still holds one slot, so the delivery is over when the user has one in flight.
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(time.Millisecond) {
		o.hub.budgets.mu.Lock()
		running := o.socket.budget.inFlight
		o.hub.budgets.mu.Unlock()
		if running == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the delivery did not finish")
		}
	}
	o.queries.hook(nil, nil)
	o.queries.heal()
	close(proceed)
	o.quiet()
	o.recovered()
}

// TestRealtimeOutageLog: a failure is logged once per socket, not once per event and refresh,
// and again when a new one starts. Closing the socket during a query is not a failure.
func TestRealtimeOutageLog(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	o := startOutage(t, true)
	lines := func() int { return strings.Count(buf.String(), "level=ERROR") }
	for want := 1; want <= 2; want++ {
		o.advance(6 * time.Second)
		o.queries.fail()
		for range 5 {
			o.publishTyping()
			waitIdle(t, o.socket)
			o.publishLog()
			waitIdle(t, o.socket)
			refreshNow(t, o.socket)
		}
		o.quiet()
		if got := lines(); got != want {
			t.Fatalf("%d errors logged, want %d:\n%s", got, want, buf.String())
		}
		o.recovered()
	}

	o.advance(6 * time.Second)
	querying := make(chan struct{})
	var first atomic.Bool
	o.queries.hook(func(name string) {
		if name == "GetAPIKeyByHash" && first.CompareAndSwap(false, true) {
			close(querying)
			<-o.socket.ctx.Done()
		}
	}, nil)
	o.publishTyping()
	<-querying
	o.hub.Close()
	if got := lines(); got != 2 {
		t.Fatalf("shutdown logged as a failure:\n%s", buf.String())
	}
	select {
	case frame := <-o.client.frames:
		if slices.ContainsFunc([]string{"revoked", "app.resync"}, func(s string) bool { return strings.Contains(string(frame), s) }) {
			t.Fatalf("sent at shutdown: %s", frame)
		}
	case err := <-o.client.errs:
		if err == nil {
			t.Fatal("the socket did not close")
		}
	}
}

// TestRealtimeEventOutageAlone: the withheld event itself causes the reload, without a failed refresh.
func TestRealtimeEventOutageAlone(t *testing.T) {
	for kind, publish := range map[string]func(*outage){
		"typing": (*outage).publishTyping,
		"log":    (*outage).publishLog,
		"app":    (*outage).publishApp,
	} {
		t.Run(kind, func(t *testing.T) {
			o := startOutage(t, true)
			o.advance(6 * time.Second)
			o.queries.fail()
			publish(o)
			o.quiet()
			o.recovered()
		})
	}
}

// TestRealtimeRefreshSessionOutage: without a log subscription, only the session check of the
// refresh can report the failure.
func TestRealtimeRefreshSessionOutage(t *testing.T) {
	pool, queries := countingPool(t, testdb.New(t))
	hub, srv, cookie := startSession(t, pool, "ada@example.com", WithTimings(Timings{Ping: time.Hour, Refresh: time.Hour, Resync: time.Hour}))
	client := dial(t, srv, cookie, true)
	readEvent(t, client, "open")
	subscribe(t, client, 1, fixtures.Session(t, pool, fixtures.SessionOpts{UserID: userID(t, pool, "ada@example.com")}).ID)
	socket := hub.sockets()[0]
	queries.fail("GetWASession")
	refreshNow(t, socket)
	refreshNow(t, socket)
	socket.mu.Lock()
	defer socket.mu.Unlock()
	if socket.resyncArmed || socket.failures != 2 {
		t.Fatalf("armed %v, failures %d", socket.resyncArmed, socket.failures)
	}
}

// TestRealtimeOutageDropsCaller: the cached caller goes too, so an event right after a failed
// refresh is withheld.
func TestRealtimeOutageDropsCaller(t *testing.T) {
	o := startOutage(t, true)
	o.publishApp()
	readEvent(t, o.client, "app.invalidate")
	o.queries.fail()
	refreshNow(t, o.socket)
	o.publishApp()
	o.quiet()
}

// TestRealtimeFailuresDoNotDelayResync: a refresh that works signals the failures from before it,
// also when others happened meanwhile. Those are left for the next refresh.
func TestRealtimeFailuresDoNotDelayResync(t *testing.T) {
	o := startOutage(t, false)
	o.socket.checkFailed("test", errors.New("down"))
	seen := o.socket.failureCount()
	o.socket.checkFailed("test", errors.New("down"))
	o.socket.checksWork(seen)
	if !o.resyncArmed() || o.socket.failureCount() != 1 {
		t.Fatalf("armed %v, failures %d", o.resyncArmed(), o.socket.failureCount())
	}
}

// TestRealtimeHandshakeOutage: a login that cannot be read is not a rejected one. The web app
// deletes its drafts on UNAUTHORIZED, and tries again on RATE_LIMITED.
func TestRealtimeHandshakeOutage(t *testing.T) {
	for _, query := range []string{"GetAuthSessionByHash", "GetUserByID"} {
		t.Run(query, func(t *testing.T) {
			o := startOutage(t, false)
			o.queries.fail(query)
			refused := dialHeader(t, o.srv, o.header, false)
			if frame := readEvent(t, refused, "connect_error"); !strings.Contains(string(frame), `"RATE_LIMITED"`) {
				t.Fatalf("refused with %s", frame)
			}
			if status := closeCode(t, refused); status != closeLimited {
				t.Fatalf("close %d", status)
			}
			o.queries.heal()
			readEvent(t, dialHeader(t, o.srv, o.header, true), "open")
		})
	}
}

// TestRealtimeSnapshotTimeout: nothing else ends a load that hangs, and it holds a work slot of
// every subscriber. After the limit it counts as a failure.
func TestRealtimeSnapshotTimeout(t *testing.T) {
	before := loadTimeout
	loadTimeout = 10 * time.Millisecond
	t.Cleanup(func() { loadTimeout = before })
	o := startOutage(t, false, WithLoader(loaderFunc(func(ctx context.Context, _ events.ChatChange) (ChatSnapshot, error) {
		<-ctx.Done()
		return ChatSnapshot{}, ctx.Err()
	})))
	for range budgetInFlight {
		o.bus.PublishChat(events.ChatChange{SessionID: o.session, MessageID: "m"})
	}
	o.quiet()
	o.recovered()
}
