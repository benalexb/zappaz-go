package realtime

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/auth"
	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
	"github.com/coder/websocket"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestRealtimeSessionFlow(t *testing.T) {
	pool := testdb.New(t)
	hub, srv, cookie := startSession(t, pool, "ada@example.com")
	owned := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: userID(t, pool, "ada@example.com")})
	other := fixtures.User(t, pool, fixtures.UserOpts{Email: "other@example.com"})
	foreign := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: other.ID})
	client := dial(t, srv, cookie, true)
	open := readEvent(t, client, "open")
	var opened struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(open, &opened); err != nil || len(opened.ID) != 20 {
		t.Fatalf("open %s", open)
	}
	emit(t, client.conn, 1, "chat.session.subscribe", fmt.Sprintf(`{"sessionId":%q}`, owned.ID))
	ack := readEvent(t, client, "ack")
	if !strings.Contains(string(ack), `"subscribed":true`) {
		t.Fatalf("ack %s", ack)
	}
	state := readEvent(t, client, "chat.session.state")
	if !strings.Contains(string(state), `"syncStatus":"idle"`) || !strings.Contains(string(state), `"enabled":true`) {
		t.Fatalf("state %s", state)
	}
	emit(t, client.conn, 2, "chat.session.subscribe", fmt.Sprintf(`{"sessionId":%q,"extra":1}`, owned.ID))
	bad := readEvent(t, client, "ack")
	if !strings.Contains(string(bad), "VALIDATION_ERROR") {
		t.Fatalf("validation %s", bad)
	}
	emit(t, client.conn, 3, "chat.session.subscribe", fmt.Sprintf(`{"sessionId":%q}`, foreign.ID))
	denied := readEvent(t, client, "ack")
	if !strings.Contains(string(denied), "FORBIDDEN") {
		t.Fatalf("foreign %s", denied)
	}
	emit(t, client.conn, 4, "chat.session.unsubscribe", fmt.Sprintf(`{"sessionId":%q}`, owned.ID))
	off := readEvent(t, client, "ack")
	if !strings.Contains(string(off), `"subscribed":false`) {
		t.Fatalf("unsubscribe %s", off)
	}
	_ = hub
}

func TestRealtimeRejections(t *testing.T) {
	pool := testdb.New(t)
	hub, srv, cookie := startSession(t, pool, "ada@example.com")
	unauth := dial(t, srv, "", false)
	frame := readEvent(t, unauth, "connect_error")
	if !strings.Contains(string(frame), `"UNAUTHORIZED"`) || !strings.Contains(string(frame), "Access denied") {
		t.Fatalf("denied %s", frame)
	}
	if status := closeCode(t, unauth); status != closeUnauthorized {
		t.Fatalf("close %d", status)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/ws?token=1", nil)
	rec := httptest.NewRecorder()
	hub.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("query %d", rec.Code)
	}
	req = httptest.NewRequest(http.MethodGet, "/api/ws", nil)
	req.Header.Set("Origin", "https://evil.example")
	rec = httptest.NewRecorder()
	hub.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("origin %d", rec.Code)
	}
	req = httptest.NewRequest(http.MethodGet, "/api/ws?foo=1", nil)
	rec = httptest.NewRecorder()
	hub.ServeHTTP(rec, req)
	if rec.Code == http.StatusForbidden {
		t.Fatal("benign query rejected")
	}
	_ = cookie
}

func TestRealtimeConnectionLimit(t *testing.T) {
	pool := testdb.New(t)
	_, srv, cookie := startSession(t, pool, "ada@example.com")
	var held []*wsClient
	for i := 0; i < budgetConns; i++ {
		client := dial(t, srv, cookie, true)
		readEvent(t, client, "open")
		held = append(held, client)
	}
	extra := dial(t, srv, cookie, false)
	frame := readEvent(t, extra, "connect_error")
	if !strings.Contains(string(frame), `"RATE_LIMITED"`) || !strings.Contains(string(frame), "Too many realtime requests") {
		t.Fatalf("limit %s", frame)
	}
	if status := closeCode(t, extra); status != closeLimited {
		t.Fatalf("close %d", status)
	}
	for _, client := range held {
		_ = client.conn.Close(websocket.StatusNormalClosure, "")
	}
}

func TestRealtimeSubscriptionLimit(t *testing.T) {
	pool := testdb.New(t)
	_, srv, cookie := startSession(t, pool, "ada@example.com")
	owner := userID(t, pool, "ada@example.com")
	client := dial(t, srv, cookie, true)
	readEvent(t, client, "open")
	var ms atomic.Int64
	ms.Store(time.Now().UnixMilli())
	clock.Set(t, func() time.Time { return time.UnixMilli(ms.Load()).UTC() })
	for i := 0; i < maxSubscriptions; i++ {
		if i > 0 && i%29 == 0 {
			ms.Add(11_000)
		}
		session := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: owner})
		emit(t, client.conn, i+1, "chat.session.subscribe", fmt.Sprintf(`{"sessionId":%q}`, session.ID))
		ack := readEvent(t, client, "ack")
		if !strings.Contains(string(ack), `"subscribed":true`) {
			t.Fatalf("sub %d %s", i, ack)
		}
		readEvent(t, client, "chat.session.state")
	}
	extra := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: owner})
	emit(t, client.conn, maxSubscriptions+1, "chat.session.subscribe", fmt.Sprintf(`{"sessionId":%q}`, extra.ID))
	ack := readEvent(t, client, "ack")
	if !strings.Contains(string(ack), "Subscription limit reached") {
		t.Fatalf("cap %s", ack)
	}
}

func TestRealtimePingTimeout(t *testing.T) {
	pool := testdb.New(t)
	_, srv, cookie := startSession(t, pool, "ada@example.com", WithTimings(Timings{Ping: 40 * time.Millisecond, Pong: 30 * time.Millisecond, Refresh: time.Hour}))
	client := dial(t, srv, cookie, false)
	readEvent(t, client, "open")
	if status := closeCode(t, client); status != closeHeartbeat {
		t.Fatalf("close %d", status)
	}
}

func TestRealtimeRevokedCredentials(t *testing.T) {
	pool := testdb.New(t)
	_, srv, cookie := startSession(t, pool, "ada@example.com", WithTimings(Timings{Ping: time.Hour, Pong: time.Hour, Refresh: 40 * time.Millisecond}))
	client := dial(t, srv, cookie, true)
	readEvent(t, client, "open")
	if _, err := pool.Exec(context.Background(), "DELETE FROM auth_sessions WHERE user_id = $1", userID(t, pool, "ada@example.com")); err != nil {
		t.Fatal(err)
	}
	if status := closeCode(t, client); status != closeRevoked {
		t.Fatalf("close %d", status)
	}
}

func TestRealtimeResync(t *testing.T) {
	pool := testdb.New(t)
	gate := make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(gate) }) }
	hub, srv, cookie := startSession(t, pool, "ada@example.com", WithOutbound(1), WithTimings(Timings{Ping: time.Hour, Pong: time.Hour, Refresh: time.Hour, Resync: 20 * time.Millisecond}))
	hub.beforeWrite = func() { <-gate }
	t.Cleanup(release)
	client := dial(t, srv, cookie, true)
	go func() {
		time.Sleep(50 * time.Millisecond)
		for i := 0; i < 4; i++ {
			events.PublishApp(context.Background(), events.AppInvalidation{Resource: events.ResourceSessions, SessionID: "s", OwnerID: userID(t, pool, "ada@example.com")})
		}
		time.Sleep(40 * time.Millisecond)
		release()
	}()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		frame, ok := readUntil(t, client, deadline)
		if !ok {
			break
		}
		if strings.Contains(string(frame), "app.resync") {
			return
		}
	}
	t.Fatal("missing resync")
}

func TestRealtimeChatOrder(t *testing.T) {
	pool := testdb.New(t)
	var loads atomic.Int32
	loader := loaderFunc(func(context.Context, events.ChatChange) (ChatSnapshot, error) {
		loads.Add(1)
		return ChatSnapshot{
			Contact:      json.RawMessage(`{"id":"c"}`),
			Message:      json.RawMessage(`{"id":"m"}`),
			Media:        json.RawMessage(`{"id":"med"}`),
			Conversation: json.RawMessage(`{"id":"cv"}`),
		}, nil
	})
	bus := &events.Bus{}
	_, srv, cookie := startSession(t, pool, "ada@example.com", WithBus(bus), WithLoader(loader), WithTimings(Timings{Ping: time.Hour, Refresh: time.Hour}))
	session := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: userID(t, pool, "ada@example.com")})
	first := dial(t, srv, cookie, true)
	second := dial(t, srv, cookie, true)
	readEvent(t, first, "open")
	readEvent(t, second, "open")
	for i, client := range []*wsClient{first, second} {
		emit(t, client.conn, 1, "chat.session.subscribe", fmt.Sprintf(`{"sessionId":%q}`, session.ID))
		readEvent(t, client, "ack")
		readEvent(t, client, "chat.session.state")
		_ = i
	}
	bus.PublishChat(events.ChatChange{
		SessionID:      session.ID,
		ConversationID: "cv",
		ContactID:      "c",
		MessageID:      "m",
		MediaID:        "med",
		State:          &events.SessionState{Connected: true, Enabled: true, SyncStatus: "syncing"},
	})
	want := []string{"chat.session.state", "chat.contact.upserted", "chat.message.upserted", "chat.media.updated", "chat.conversation.upserted"}
	for _, client := range []*wsClient{first, second} {
		for _, name := range want {
			frame := readEvent(t, client, name)
			if name == "chat.message.upserted" && !strings.Contains(string(frame), `"source":"update"`) {
				t.Fatalf("source %s", frame)
			}
		}
	}
	time.Sleep(50 * time.Millisecond)
	if loads.Load() != 1 {
		t.Fatalf("loads %d", loads.Load())
	}
}

// TestRealtimeChatLoadPanic: a load that panics counts as a failed one, and the next change is sent.
func TestRealtimeChatLoadPanic(t *testing.T) {
	var broken atomic.Bool
	o := startOutage(t, false, WithLoader(loaderFunc(func(context.Context, events.ChatChange) (ChatSnapshot, error) {
		if broken.Load() {
			panic("loader blew up")
		}
		return ChatSnapshot{Message: json.RawMessage(`{"id":"m"}`)}, nil
	})))
	broken.Store(true)
	o.bus.PublishChat(events.ChatChange{SessionID: o.session, MessageID: "m"})
	o.quiet()
	broken.Store(false)
	o.recovered()
	o.bus.PublishChat(events.ChatChange{SessionID: o.session, MessageID: "m"})
	readEvent(t, o.client, "chat.message.upserted")
}

// TestRealtimeChatManyTabs sends a burst to as many tabs as one user can open. No tab may
// lose an event or be told to reload, and the events keep their order.
func TestRealtimeChatManyTabs(t *testing.T) {
	pool := testdb.New(t)
	loader := loaderFunc(func(_ context.Context, change events.ChatChange) (ChatSnapshot, error) {
		time.Sleep(2 * time.Millisecond)
		return ChatSnapshot{Message: json.RawMessage(fmt.Sprintf(`{"id":%q}`, change.MessageID))}, nil
	})
	bus := &events.Bus{}
	_, srv, cookie := startSession(t, pool, "ada@example.com", WithBus(bus), WithLoader(loader), WithTimings(Timings{Ping: time.Hour, Refresh: time.Hour, Resync: time.Millisecond}))
	session := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: userID(t, pool, "ada@example.com")})
	clients := make([]*wsClient, budgetConns)
	for i := range clients {
		clients[i] = subscribed(t, srv, cookie, session.ID)
	}
	const burst = 30
	for i := range burst {
		bus.PublishChat(events.ChatChange{SessionID: session.ID, ConversationID: "cv", MessageID: fmt.Sprintf("m%d", i)})
	}
	for tab, client := range clients {
		for i := range burst {
			frame, ok := readUntil(t, client, time.Now().Add(3*time.Second))
			if !ok || !strings.Contains(string(frame), fmt.Sprintf(`"id":"m%d"`, i)) {
				t.Fatalf("tab %d event %d: %s", tab, i, frame)
			}
		}
	}
}

// TestRealtimeChatSlowLoad hangs the database under a load. The user can still open tabs and
// subscribe, the load ends at its deadline, and the next change is delivered.
func TestRealtimeChatSlowLoad(t *testing.T) {
	setDuration(t, &queryTimeout, 500*time.Millisecond)
	pool := testdb.New(t)
	loading := make(chan struct{}, 1)
	loader := loaderFunc(func(ctx context.Context, change events.ChatChange) (ChatSnapshot, error) {
		if change.MessageID == "slow" {
			loading <- struct{}{}
			<-ctx.Done()
			return ChatSnapshot{}, ctx.Err()
		}
		return ChatSnapshot{Message: json.RawMessage(`{"id":"next"}`)}, nil
	})
	bus := &events.Bus{}
	_, srv, cookie := startSession(t, pool, "ada@example.com", WithBus(bus), WithLoader(loader), WithTimings(Timings{Ping: time.Hour, Refresh: time.Hour, Resync: time.Millisecond}))
	session := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: userID(t, pool, "ada@example.com")})
	first := subscribed(t, srv, cookie, session.ID)
	bus.PublishChat(events.ChatChange{SessionID: session.ID, MessageID: "slow"})
	<-loading
	bus.PublishChat(events.ChatChange{SessionID: session.ID, MessageID: "next"})
	tabs := []*wsClient{first}
	for range budgetConns - 1 {
		tabs = append(tabs, subscribed(t, srv, cookie, session.ID))
	}
	for _, client := range tabs {
		readEvent(t, client, "chat.message.upserted")
	}
}

// TestRealtimeChatQueueFull replaces the waiting changes with a reload and the newest change. The
// client subscribes again on a reload, so an older state sent after it would stay on the screen.
func TestRealtimeChatQueueFull(t *testing.T) {
	setDuration(t, &queryTimeout, time.Minute)
	setDuration(t, &chatWaitMax, time.Minute)
	client, loads := blockedChat(t, chatQueueMax+1, nil)
	assertReload(t, client, chatQueueMax+1)
	if loads != 2 {
		t.Fatalf("%d loads, want the running one and the newest", loads)
	}
}

// TestRealtimeChatQueueLate does the same when the changes waited for too long.
func TestRealtimeChatQueueLate(t *testing.T) {
	setDuration(t, &queryTimeout, time.Minute)
	setDuration(t, &chatWaitMax, 20*time.Millisecond)
	client, loads := blockedChat(t, 20, func() { time.Sleep(40 * time.Millisecond) })
	assertReload(t, client, 20)
	if loads != 2 {
		t.Fatalf("%d loads, want the running one and the newest", loads)
	}
}

// assertReload expects a reload signal and one state, in any order.
func assertReload(t *testing.T, client *wsClient, state int) {
	t.Helper()
	var got []string
	for range 2 {
		frame, _ := readUntil(t, client, time.Now().Add(3*time.Second))
		got = append(got, string(frame))
	}
	slices.SortFunc(got, func(a, b string) int { return len(a) - len(b) })
	if !strings.Contains(got[0], "app.resync") || !strings.Contains(got[1], fmt.Sprintf(`"syncStatus":"%d"`, state)) {
		t.Fatalf("got %q, want a reload and state %d", got, state)
	}
}

// blockedChat holds the load of a change while it publishes numbered states, runs wait, and
// returns when the hub has nothing left to send, with the number of loads.
func blockedChat(t *testing.T, states int, wait func()) (*wsClient, int32) {
	t.Helper()
	pool := testdb.New(t)
	loading, release := make(chan struct{}), make(chan struct{})
	var loads atomic.Int32
	loader := loaderFunc(func(context.Context, events.ChatChange) (ChatSnapshot, error) {
		if loads.Add(1) == 1 {
			close(loading)
			<-release
		}
		return ChatSnapshot{}, nil
	})
	bus := &events.Bus{}
	hub, srv, cookie := startSession(t, pool, "ada@example.com", WithBus(bus), WithLoader(loader), WithTimings(Timings{Ping: time.Hour, Refresh: time.Hour, Resync: time.Millisecond}))
	session := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: userID(t, pool, "ada@example.com")})
	client := subscribed(t, srv, cookie, session.ID)
	bus.PublishChat(events.ChatChange{SessionID: session.ID, MessageID: "m"})
	<-loading
	for i := range states {
		bus.PublishChat(events.ChatChange{SessionID: session.ID, State: &events.SessionState{SyncStatus: fmt.Sprint(i + 1)}})
	}
	if wait != nil {
		wait()
	}
	close(release)
	waitIdle(t, hub.sockets()[0])
	return client, loads.Load()
}

// TestRealtimeChatBusySessions: sessions with long queues do not keep another one waiting.
func TestRealtimeChatBusySessions(t *testing.T) {
	pool := testdb.New(t)
	var loads atomic.Int32
	loader := loaderFunc(func(_ context.Context, change events.ChatChange) (ChatSnapshot, error) {
		if change.MessageID == "live" {
			return ChatSnapshot{Message: json.RawMessage(`{"id":"live"}`)}, nil
		}
		loads.Add(1)
		time.Sleep(5 * time.Millisecond)
		return ChatSnapshot{}, nil
	})
	bus := &events.Bus{}
	_, srv, cookie := startSession(t, pool, "ada@example.com", WithBus(bus), WithLoader(loader), WithTimings(Timings{Ping: time.Hour, Refresh: time.Hour, Resync: time.Millisecond}))
	owner := userID(t, pool, "ada@example.com")
	live := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: owner}).ID
	client := subscribed(t, srv, cookie, live)
	const queued = 200
	for i := range chatLoads + 1 {
		busy := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: owner}).ID
		subscribe(t, client, i+2, busy)
		for range queued {
			bus.PublishChat(events.ChatChange{SessionID: busy, MessageID: "import"})
		}
	}
	bus.PublishChat(events.ChatChange{SessionID: live, MessageID: "live"})
	readEvent(t, client, "chat.message.upserted")
	if n := loads.Load(); n > chatLoads*queued/2 {
		t.Fatalf("the live message waited for %d loads of the other sessions", n)
	}
}

// TestRealtimeChatHungCheck: an access check that hangs holds back neither the other tabs nor
// the worker of the session for long.
func TestRealtimeChatHungCheck(t *testing.T) {
	setDuration(t, &queryTimeout, 500*time.Millisecond)
	o := startOutage(t, true)
	tab := subscribed(t, o.srv, signIn(t, o.srv, "ada@example.com", "password1"), o.session)
	o.advance(6 * time.Second)
	tx, err := o.db.Begin(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = tx.Rollback(context.Background()) })
	if _, err := tx.Exec(context.Background(), "LOCK TABLE api_keys IN ACCESS EXCLUSIVE MODE"); err != nil {
		t.Fatal(err)
	}
	o.publishTyping()
	readEvent(t, tab, "chat.typing")
	if n := o.socket.failureCount(); n != 0 {
		t.Fatal("the other tab waited for the check that hangs")
	}
	o.quiet()
	if n := o.socket.failureCount(); n != 1 {
		t.Fatalf("%d failures, want 1", n)
	}
}

func setDuration(t *testing.T, target *time.Duration, value time.Duration) {
	t.Helper()
	before := *target
	*target = value
	t.Cleanup(func() { *target = before })
}

func subscribed(t *testing.T, srv *httptest.Server, cookie, sessionID string) *wsClient {
	t.Helper()
	client := dial(t, srv, cookie, true)
	readEvent(t, client, "open")
	emit(t, client.conn, 1, "chat.session.subscribe", fmt.Sprintf(`{"sessionId":%q}`, sessionID))
	readEvent(t, client, "ack")
	readEvent(t, client, "chat.session.state")
	return client
}

type loaderFunc func(context.Context, events.ChatChange) (ChatSnapshot, error)

func (f loaderFunc) Load(ctx context.Context, change events.ChatChange) (ChatSnapshot, error) {
	return f(ctx, change)
}

type wsClient struct {
	conn   *websocket.Conn
	frames chan []byte
	errs   chan error
}

func startSession(t *testing.T, pool *pgxpool.Pool, email string, opts ...Option) (*Hub, *httptest.Server, string) {
	t.Helper()
	return startSessionUser(t, pool, email, opts...)
}

func startSessionUser(t *testing.T, pool *pgxpool.Pool, email string, opts ...Option) (*Hub, *httptest.Server, string) {
	t.Helper()
	cfg := &config.Config{
		ClientSecret:          strings.Repeat("s", 32),
		AppURL:                "http://127.0.0.1",
		AllowedOrigins:        []string{"http://127.0.0.1"},
		MediaRequestBodyBytes: 8 << 20,
	}
	user := fixtures.User(t, pool, fixtures.UserOpts{Email: email, Role: "USER"})
	hash, err := auth.Hash(context.Background(), "password1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(context.Background(), "UPDATE users SET password_hash = $2 WHERE id = $1", user.ID, hash); err != nil {
		t.Fatal(err)
	}
	sessions := auth.New(pool, cfg, nil, context.Background())
	hub := New(cfg, sessions, pool, opts...)
	mux := http.NewServeMux()
	mux.Handle("/api/auth/", sessions)
	mux.Handle("/api/ws", hub)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	t.Cleanup(hub.Close)
	return hub, srv, signIn(t, srv, email, "password1")
}

func signIn(t *testing.T, srv *httptest.Server, email, password string) string {
	t.Helper()
	body := fmt.Sprintf(`{"email":%q,"password":%q}`, email, password)
	req, err := http.NewRequest(http.MethodPost, srv.URL+"/api/auth/sign-in/email", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "http://127.0.0.1")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := res.Body.Close(); err != nil {
			t.Errorf("close sign-in body: %v", err)
		}
	}()
	payload, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	if res.StatusCode != http.StatusOK {
		t.Fatalf("sign-in %d %s", res.StatusCode, payload)
	}
	if len(res.Cookies()) == 0 {
		t.Fatal("missing cookie")
	}
	probe, err := http.NewRequest(http.MethodGet, srv.URL+"/api/auth/get-session", nil)
	if err != nil {
		t.Fatal(err)
	}
	probe.AddCookie(res.Cookies()[0])
	return probe.Header.Get("Cookie")
}

func dial(t *testing.T, srv *httptest.Server, cookie string, pong bool) *wsClient {
	t.Helper()
	header := http.Header{}
	if cookie != "" {
		header.Set("Cookie", cookie)
	}
	return dialHeader(t, srv, header, pong)
}

func dialHeader(t *testing.T, srv *httptest.Server, header http.Header, pong bool) *wsClient {
	t.Helper()
	// On success Dial sets Body to nil and keeps the hijacked body as the socket.
	conn, resp, err := websocket.Dial(context.Background(), "ws"+strings.TrimPrefix(srv.URL, "http")+"/api/ws", &websocket.DialOptions{HTTPHeader: header})
	if resp != nil && resp.Body != nil {
		defer func() { _ = resp.Body.Close() }()
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.CloseNow() })
	client := &wsClient{conn: conn, frames: make(chan []byte, 32), errs: make(chan error, 1)}
	go func() {
		for {
			_, data, err := conn.Read(context.Background())
			if err != nil {
				client.errs <- err
				return
			}
			if pong && strings.Contains(string(data), `"t":"ping"`) {
				_ = conn.Write(context.Background(), websocket.MessageText, []byte(`{"t":"pong"}`))
				continue
			}
			client.frames <- data
		}
	}()
	return client
}

func emit(t *testing.T, conn *websocket.Conn, ack int, event, data string) {
	t.Helper()
	frame := fmt.Sprintf(`{"t":"emit","event":%q,"data":%s,"ack":%d}`, event, data, ack)
	if err := conn.Write(context.Background(), websocket.MessageText, []byte(frame)); err != nil {
		t.Fatal(err)
	}
}

func readEvent(t *testing.T, client *wsClient, name string) []byte {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		frame, ok := readUntil(t, client, deadline)
		if !ok {
			t.Fatalf("timed out waiting for %s", name)
		}
		var head struct {
			T     string `json:"t"`
			Event string `json:"event"`
		}
		if err := json.Unmarshal(frame, &head); err != nil {
			t.Fatal(err)
		}
		if head.T == name || head.Event == name {
			return frame
		}
	}
	t.Fatalf("missing %s", name)
	return nil
}

func readUntil(t *testing.T, client *wsClient, deadline time.Time) ([]byte, bool) {
	t.Helper()
	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	select {
	case frame := <-client.frames:
		return frame, true
	case err := <-client.errs:
		// With both there, select takes either one. The frames came before the close.
		select {
		case frame := <-client.frames:
			client.errs <- err
			return frame, true
		default:
			t.Fatalf("socket closed: %v", err)
		}
	case <-timer.C:
	}
	return nil, false
}

func closeCode(t *testing.T, client *wsClient) websocket.StatusCode {
	t.Helper()
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-client.frames:
		case err := <-client.errs:
			status := websocket.CloseStatus(err)
			if status == -1 {
				t.Fatalf("not a close: %v", err)
			}
			return status
		case <-timer.C:
			t.Fatal("close timed out")
		}
	}
}

func userID(t *testing.T, pool *pgxpool.Pool, email string) string {
	t.Helper()
	var id string
	if err := pool.QueryRow(context.Background(), "SELECT id FROM users WHERE email = $1", email).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}
