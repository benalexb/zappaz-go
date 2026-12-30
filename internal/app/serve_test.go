package app

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/benalexb/zappaz-go/internal/db"
	"github.com/benalexb/zappaz-go/internal/limits"
	"github.com/benalexb/zappaz-go/internal/logging"
	"github.com/benalexb/zappaz-go/internal/media"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/wa"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"github.com/coder/websocket"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// TestServeStartAndShutdownOrder runs serve in-process against an empty database
// and cancels it like SIGTERM does (§7.5, §9.7, §8.12, §22.3).
func TestServeStartAndShutdownOrder(t *testing.T) {
	t.Setenv("SESSION_QUOTA_PER_USER", "1")
	dsn, port, cfg := serveConfig(t)
	logs := logging.Capture(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	served := make(chan error, 1)
	go func() { served <- Serve(ctx, cfg) }()
	base := fmt.Sprintf("http://127.0.0.1:%d", port)
	waitHealthy(t, base, served)

	// Migrations ran and the administrator exists before the first request was served.
	conn, err := pgx.Connect(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	var admins, gooseRows int
	var whatsmeowTable *string
	if err := conn.QueryRow(context.Background(), `
		SELECT (SELECT count(*) FROM users WHERE role = 'ADMIN' AND email = 'admin@example.com'),
		       (SELECT count(*) FROM goose_db_version),
		       to_regclass('public.whatsmeow_device')::text`).Scan(&admins, &gooseRows, &whatsmeowTable); err != nil {
		t.Fatal(err)
	}
	_ = conn.Close(context.Background())
	if admins != 1 || gooseRows < 2 || whatsmeowTable == nil {
		t.Fatalf("admins %d goose rows %d whatsmeow %v", admins, gooseRows, whatsmeowTable)
	}

	// A realtime socket is open when the shutdown starts.
	cookie := serveSignIn(t, base)
	// The limit from the environment reaches the session service.
	if status, body := serveCreateSession(t, base, cookie); status != http.StatusOK {
		t.Fatalf("first session %d %s", status, body)
	}
	if status, body := serveCreateSession(t, base, cookie); status != http.StatusTooManyRequests || !strings.Contains(body, "Maximum 1 sessions per user") {
		t.Fatalf("second session %d %s", status, body)
	}
	header := http.Header{}
	header.Set("Cookie", cookie)
	header.Set("Origin", base)
	ws, resp, err := websocket.Dial(context.Background(), "ws"+strings.TrimPrefix(base, "http")+"/api/ws", &websocket.DialOptions{HTTPHeader: header})
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ws.CloseNow() }()
	if _, frame, err := ws.Read(context.Background()); err != nil || !strings.Contains(string(frame), `"t":"open"`) {
		t.Fatalf("open frame %s %v", frame, err)
	}
	closed := make(chan websocket.StatusCode, 1)
	go func() {
		for {
			if _, _, err := ws.Read(context.Background()); err != nil {
				closed <- websocket.CloseStatus(err)
				return
			}
		}
	}()

	cancel()
	select {
	case err := <-served:
		if err != nil {
			t.Fatalf("serve returned %v", err)
		}
	case <-time.After(60 * time.Second):
		t.Fatal("serve did not stop")
	}
	select {
	case code := <-closed:
		if code != websocket.StatusGoingAway {
			t.Fatalf("socket closed with %d, want 1001", code)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("socket still open after shutdown")
	}
	if res, err := http.Get(base + "/health"); err == nil {
		_ = res.Body.Close()
		t.Fatalf("listener still serving: %d", res.StatusCode)
	}

	want := []string{
		"Initial administrator created",
		"HTTP server listening",
		"Running scheduled tasks",
		"HTTP server stopped",
		"Realtime sockets closed",
		"Scheduled tasks stopped",
		"WhatsApp sessions disconnected",
		"Webhook deliveries drained",
	}
	var seen []string
	for _, line := range strings.Split(logs.String(), "\n") {
		var entry struct {
			Msg string `json:"msg"`
		}
		if json.Unmarshal([]byte(line), &entry) != nil {
			continue
		}
		for _, w := range want {
			if entry.Msg == w {
				seen = append(seen, w)
			}
		}
	}
	if strings.Join(seen, " > ") != strings.Join(want, " > ") {
		t.Fatalf("order\n got %s\nwant %s", strings.Join(seen, " > "), strings.Join(want, " > "))
	}
}

// TestServeMCPAsksAIProviders: the MCP tool for voice messages reaches the AI providers of the real server.
func TestServeMCPAsksAIProviders(t *testing.T) {
	dsn, port, cfg := serveConfig(t)
	server := startServer(t, cfg, port, newPhone())
	pool, err := pgxpool.New(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	session := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: fixtures.User(t, pool, fixtures.UserOpts{}).ID})
	chat := fixtures.Conversation(t, pool, session.ID)
	message := fixtures.Message(t, pool, session.ID, chat.ID)
	if _, err := pool.Exec(t.Context(), `WITH m AS (UPDATE wa_messages SET type = 'audio', message_id = 'VOICE' WHERE id = $1)
		INSERT INTO wa_message_media (id, session_id, conversation_id, message_id, kind, voice) VALUES (gen_random_uuid(), $2, $3, $1, 'audio', true)`,
		message.ID, session.ID, chat.ID); err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, server.base+"/mcp", strings.NewReader(
		`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"transcribe_voice_message","arguments":{"conversationId":"`+chat.ID+`","messageId":"VOICE"}}}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	req.Header.Set("X-Api-Key", fixtures.APIKey(t, pool, session.UserID).Plaintext)
	req.Header.Set("X-Zappaz-Preset", "session")
	req.Header.Set("X-Zappaz-Session-Id", session.ID)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if body, err := io.ReadAll(res.Body); err != nil || !strings.Contains(string(body), "No AI provider is set up for voice messages") {
		t.Fatalf("%d %s %v", res.StatusCode, body, err)
	}
	server.stop(t)
}

func waitHealthy(t *testing.T, base string, served <-chan error) {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case err := <-served:
			t.Fatalf("serve exited before it was healthy: %v", err)
		default:
		}
		res, err := http.Get(base + "/health")
		if err == nil {
			_ = res.Body.Close()
			if res.StatusCode == http.StatusOK {
				return
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("serve never became healthy")
}

func serveSignIn(t *testing.T, base string) string {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, base+"/api/auth/sign-in/email", strings.NewReader(`{"email":"admin@example.com","password":"password1"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", base)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK || len(res.Cookies()) == 0 {
		t.Fatalf("sign-in %d", res.StatusCode)
	}
	c := res.Cookies()[0]
	return c.Name + "=" + c.Value
}

// serveCreateSession creates a disabled session, so nothing dials WhatsApp.
func serveCreateSession(t *testing.T, base, cookie string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, base+"/admin/session", strings.NewReader(`{"enabled":false,"config":{}}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", base)
	req.Header.Set("Cookie", cookie)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, string(body)
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	return port
}

// emptyDatabase creates a database with no tables, so serve has to migrate it.
func emptyDatabase(t *testing.T) string {
	t.Helper()
	admin := os.Getenv("ZAPPAZ_TEST_DATABASE_URL")
	if admin == "" {
		admin = "postgres://postgres:postgres@localhost:5432/postgres?sslmode=disable"
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, admin)
	if err != nil {
		if os.Getenv("CI") == "true" {
			t.Fatal(err)
		}
		t.Skip("PostgreSQL not available")
	}
	defer func() { _ = conn.Close(ctx) }()
	var buf [6]byte
	if _, err := rand.Read(buf[:]); err != nil {
		t.Fatal(err)
	}
	name := "zappaz_serve_" + hex.EncodeToString(buf[:])
	ident := pgx.Identifier{name}.Sanitize()
	if _, err := conn.Exec(ctx, "CREATE DATABASE "+ident, pgx.QueryExecModeSimpleProtocol); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c, err := pgx.Connect(context.Background(), admin)
		if err != nil {
			t.Error(err)
			return
		}
		defer func() { _ = c.Close(context.Background()) }()
		if _, err := c.Exec(context.Background(), "DROP DATABASE "+ident+" WITH (FORCE)", pgx.QueryExecModeSimpleProtocol); err != nil {
			t.Error(err)
		}
	})
	u, err := url.Parse(admin)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	return u.String()
}

// TestServeCanceledDuringStartup: a signal that lands while serve is still
// starting must end in the normal ordered shutdown and a nil error.
func TestServeCanceledDuringStartup(t *testing.T) {
	_, _, cfg := serveConfig(t)
	logs := logging.Capture(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, cfg) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(60 * time.Second):
		t.Fatal("serve did not stop")
	}
	if !strings.Contains(logs.String(), "WhatsApp sessions disconnected") {
		t.Fatal(logs.String())
	}
}

// TestServeListensWhileSessionsConnect: with every WhatsApp connect blocked, the server answers, no session claims
// that it is connected, a waiting one can be logged out, and a signal still ends in the ordered shutdown.
func TestServeListensWhileSessionsConnect(t *testing.T) {
	dsn, port, cfg := serveConfig(t)
	logs := logging.Capture(t)
	storeSessions(t, dsn)
	conn, err := pgx.Connect(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.Background()) }()

	opener := &blockedOpener{gate: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	served := make(chan error, 1)
	go func() { served <- serve(ctx, cfg, opener.engine, listen) }()
	defer opener.release()
	base := fmt.Sprintf("http://127.0.0.1:%d", port)
	waitHealthy(t, base, served)

	cookie := serveSignIn(t, base)
	if code, body := serveCall(t, http.MethodGet, base+"/api/ai/connections", cookie); code != http.StatusOK || !strings.Contains(body, `"data":[]`) {
		t.Fatalf("AI connections: %d %s", code, body)
	}
	for n := range 6 {
		id := fmt.Sprintf("s%d", n)
		if code, body := serveCall(t, http.MethodGet, base+"/api/v1/session/"+id, cookie); code != http.StatusOK || !strings.Contains(body, `"status":"connecting"`) {
			t.Fatalf("%s: %d %s", id, code, body)
		}
		// The guard for actions that need a connection.
		if code, body := serveCall(t, http.MethodGet, base+"/api/v1/session/"+id+"/group", cookie); !strings.Contains(body, "SESSION_NOT_CONNECTED") {
			t.Fatalf("%s: %d %s", id, code, body)
		}
	}
	var untouched int
	if err := conn.QueryRow(t.Context(), `SELECT count(*) FROM wa_sessions WHERE id IN ('s6', 's7') AND status = 'open'`).Scan(&untouched); err != nil || untouched != 2 {
		t.Fatalf("%d of the disabled and archived rows kept their status, %v", untouched, err)
	}
	ids := opener.ids()
	for deadline := time.Now().Add(5 * time.Second); len(ids) < 4 && time.Now().Before(deadline); ids = opener.ids() {
		time.Sleep(time.Millisecond)
	}
	if len(ids) != 4 {
		t.Fatalf("connecting %v", ids)
	}
	for n := range 6 {
		if id := fmt.Sprintf("s%d", n); !slices.Contains(ids, id) {
			if code, body := serveCall(t, http.MethodPut, base+"/api/v1/session/"+id+"/logout", cookie); code != http.StatusOK {
				t.Fatalf("log out %s: %d %s", id, code, body)
			}
			break
		}
	}

	// The queue has to end with the signal. Released now, it would connect the last session before the shutdown
	// gets to WhatsApp.
	cancel()
	opener.release()
	select {
	case err := <-served:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("serve did not stop")
	}
	if got := opener.ids(); len(got) != 4 {
		t.Fatalf("connected during the shutdown: %v", got)
	}
	if n := opener.connected.Load(); n != 0 {
		t.Fatalf("%d clients are still connected", n)
	}
	if !strings.Contains(logs.String(), "WhatsApp sessions disconnected") {
		t.Fatal(logs.String())
	}
}

// TestServeShutdownDuringDisables: WhatsApp does not answer the logout of two disables. The admin has given up on one
// and still waits for the other. Neither may hold up the ordered shutdown.
func TestServeShutdownDuringDisables(t *testing.T) {
	dsn, port, cfg := serveConfig(t)
	logs := logging.Capture(t)
	storeSessions(t, dsn)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	opener := silentOpener{logouts: make(chan struct{}, 2)}
	served := make(chan error, 1)
	go func() { served <- serve(ctx, cfg, opener.engine, listen) }()
	base := fmt.Sprintf("http://127.0.0.1:%d", port)
	waitHealthy(t, base, served)
	cookie := serveSignIn(t, base)

	disable := func(ctx context.Context, id string) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPut, base+"/admin/session/"+id, strings.NewReader(`{"enabled":false}`))
		if err != nil {
			t.Error(err)
			return
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", base)
		req.Header.Set("Cookie", cookie)
		if res, err := http.DefaultClient.Do(req); err == nil {
			_ = res.Body.Close()
		}
	}
	reqCtx, giveUp := context.WithCancel(t.Context())
	defer giveUp()
	var requests sync.WaitGroup
	requests.Go(func() { disable(reqCtx, "s0") })
	requests.Go(func() { disable(t.Context(), "s1") })
	for range 2 {
		select {
		case <-opener.logouts:
		case <-time.After(20 * time.Second):
			t.Fatal("no logout")
		}
	}
	giveUp()
	cancel()
	select {
	case err := <-served:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(60 * time.Second):
		t.Fatal("serve did not stop")
	}
	requests.Wait()
	if !strings.Contains(logs.String(), "WhatsApp sessions disconnected") {
		t.Fatal(logs.String())
	}
}

// TestServeShutdownDuringAIRequest: a request to an AI provider can take longer than the shutdown. Here it waits for a
// slot, so that nothing leaves the machine.
func TestServeShutdownDuringAIRequest(t *testing.T) {
	_, port, cfg := serveConfig(t)
	logs := logging.Capture(t)
	for {
		ctx, done := context.WithTimeout(t.Context(), 50*time.Millisecond)
		release, ok := limits.AcquireAI(ctx)
		done()
		if !ok {
			break
		}
		defer release()
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	served := make(chan error, 1)
	go func() { served <- serve(ctx, cfg, silentOpener{}.engine, listen) }()
	base := fmt.Sprintf("http://127.0.0.1:%d", port)
	waitHealthy(t, base, served)
	cookie := serveSignIn(t, base)
	post := func(path, body string) (string, error) {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, base+path, strings.NewReader(body))
		if err != nil {
			return "", err
		}
		req.Header.Set("Origin", base)
		req.Header.Set("Cookie", cookie)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return "", err
		}
		defer func() { _ = res.Body.Close() }()
		raw, err := io.ReadAll(res.Body)
		return string(raw), err
	}
	made, err := post("/api/ai/connections", `{"provider":"openai","apiKey":"key","model":"m"}`)
	if err != nil {
		t.Fatal(err)
	}
	_, id, _ := strings.Cut(made, `"id":"`)
	id, _, _ = strings.Cut(id, `"`)
	answers := make(chan string, 1)
	go func() {
		answer, err := post("/api/ai/connections/"+id+"/test", "")
		answers <- fmt.Sprint(answer, err)
	}()
	select {
	case answer := <-answers:
		t.Fatalf("did not wait: %s", answer)
	case <-time.After(500 * time.Millisecond):
	}
	cancel()
	select {
	case err := <-served:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("serve did not stop")
	}
	if answer := <-answers; !strings.Contains(answer, `"ok":false`) {
		t.Fatal(answer)
	}
	if !strings.Contains(logs.String(), "WhatsApp sessions disconnected") {
		t.Fatal(logs.String())
	}
}

// TestServeStopsSessionsWhenListenFails: the sessions already connect when the server cannot listen. serve has to
// wait for them and disconnect them before it returns.
func TestServeStopsSessionsWhenListenFails(t *testing.T) {
	_, _, cfg := serveConfig(t)
	storeSessions(t, cfg.DatabaseURL)
	opener := &blockedOpener{gate: make(chan struct{}), disconnecting: make(chan struct{}, 8)}
	defer opener.release()
	// A taken port fails at once, and serve could stop the engine before any session connects. This one fails later.
	failing := func(int) (net.Listener, error) {
		for deadline := time.Now().Add(60 * time.Second); opener.running.Load() < 4; time.Sleep(time.Millisecond) {
			if time.Now().After(deadline) {
				t.Errorf("connecting %v", opener.ids())
				break
			}
		}
		return nil, errors.New("port taken")
	}
	served := make(chan error, 1)
	go func() { served <- serve(context.Background(), cfg, opener.engine, failing) }()
	select {
	case err := <-served:
		t.Fatalf("serve did not wait for the connects: %v", err)
	case <-opener.disconnecting:
	case <-time.After(90 * time.Second):
		t.Fatal("serve did not disconnect the sessions")
	}
	select {
	case err := <-served:
		t.Fatalf("serve did not wait for the connects: %v", err)
	case <-time.After(200 * time.Millisecond):
	}
	opener.release()
	select {
	case err := <-served:
		if err == nil || !strings.Contains(err.Error(), "listen: port taken") {
			t.Fatalf("serve %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("serve did not stop")
	}
	if running, n := opener.running.Load(), opener.connected.Load(); running != 0 || n != 0 {
		t.Fatalf("%d connects still run, %d clients are still connected", running, n)
	}
}

// slowStorage stores nothing until its gate opens.
type slowStorage struct {
	media.Storage
	entered, gate chan struct{}
}

func (s slowStorage) Put(ctx context.Context, key string, r io.Reader, size int64, mime string) error {
	close(s.entered)
	select {
	case <-s.gate:
	case <-ctx.Done():
		return ctx.Err()
	}
	return s.Storage.Put(ctx, key, r, size, mime)
}

// A file that is being stored may end when the server stops. By then the server that waits already has the sessions.
func TestServeStopsWhileStoring(t *testing.T) {
	for _, fails := range []bool{false, true} {
		t.Run(fmt.Sprintf("listen fails %t", fails), func(t *testing.T) {
			dsn, port, cfg := serveConfig(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			listening, proceed := make(chan struct{}), make(chan struct{})
			served := make(chan error, 1)
			go func() {
				served <- serve(ctx, cfg, silentOpener{}.engine, func(port int) (net.Listener, error) {
					close(listening)
					<-proceed
					if fails {
						return nil, errors.New("port taken")
					}
					return listen(port)
				})
			}()
			select {
			case <-listening:
			case err := <-served:
				t.Fatal(err)
			}
			pool, err := pgxpool.New(t.Context(), dsn)
			if err != nil {
				t.Fatal(err)
			}
			defer pool.Close()
			// Whether the server still holds the sessions. A waiting server asks in the same way.
			held := func() bool {
				var free bool
				err := pgx.BeginFunc(t.Context(), pool, func(tx pgx.Tx) error {
					return tx.QueryRow(t.Context(), `SELECT pg_try_advisory_xact_lock(hashtextextended($1::text, 0))`, db.WhatsAppLockKey()).Scan(&free)
				})
				if err != nil {
					t.Fatal(err)
				}
				return !free
			}
			wait := func(want bool) {
				t.Helper()
				for deadline := time.Now().Add(4 * time.Second); held() != want; time.Sleep(10 * time.Millisecond) { // less than storingGrace
					if time.Now().After(deadline) {
						t.Fatal("sessions held:", !want)
					}
				}
			}
			wait(true)

			session := fixtures.Session(t, pool, fixtures.SessionOpts{})
			chatRow := fixtures.Conversation(t, pool, session.ID)
			message := fixtures.Message(t, pool, session.ID, chatRow.ID)
			if _, err := pool.Exec(t.Context(), `UPDATE wa_sessions SET enabled = true, status = 'open' WHERE id = $1`, session.ID); err != nil {
				t.Fatal(err)
			}
			if _, err := pool.Exec(t.Context(), `
				INSERT INTO wa_message_media (id, session_id, conversation_id, message_id, kind)
				VALUES ('m1', $1, $2, $3, 'video')`, session.ID, chatRow.ID, message.ID); err != nil {
				t.Fatal(err)
			}
			files, err := media.New(config.MediaStorage{Path: t.TempDir()}, "local")
			if err != nil {
				t.Fatal(err)
			}
			store := slowStorage{files, make(chan struct{}), make(chan struct{})}
			path := filepath.Join(t.TempDir(), "video")
			if err := os.WriteFile(path, []byte("video"), 0o600); err != nil {
				t.Fatal(err)
			}
			svc := media.Service{Pool: pool, Store: store, MaxBytes: 1 << 20, Download: func(context.Context, string, *normalize.Envelope, int64) (media.Payload, error) {
				return media.Payload{Path: path, Size: 5, Remove: func() {}}, nil
			}}
			file, err := svc.Retrieve(t.Context(), session.ID, chatRow.ID, "m1", false)
			if err != nil {
				t.Fatal(err)
			}
			file.Release()
			<-store.entered

			close(proceed)
			if !fails {
				waitHealthy(t, fmt.Sprintf("http://127.0.0.1:%d", port), served)
				cancel()
			}
			wait(false)
			select {
			case err := <-served:
				t.Fatal("did not wait", err)
			case <-time.After(100 * time.Millisecond):
			}
			close(store.gate)
			select {
			case err := <-served:
				if fails != (err != nil) {
					t.Fatal(err)
				}
			case <-time.After(20 * time.Second):
				t.Fatal("serve did not stop")
			}
			var status string
			if err := pool.QueryRow(t.Context(), `SELECT storage_status FROM wa_message_media WHERE id = 'm1'`).Scan(&status); err != nil || status != "ready" {
				t.Fatal(status, err)
			}
		})
	}
}

// storeSessions migrates the database and stores s0 to s7, as open when the process ended. s6 is disabled and s7
// archived.
func storeSessions(t *testing.T, dsn string) {
	t.Helper()
	pool, sqlDB, err := db.Open(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	defer func() { _ = sqlDB.Close() }()
	if err := db.Migrate(t.Context(), sqlDB, logging.WhatsmeowLogger("")); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_sessions (id, display_name, status, jid, enabled, archived, created_at, updated_at)
		SELECT 's' || n, 's' || n, 'open', '1555@s.whatsapp.net', n <> 6, n = 7, now(), now()
		FROM generate_series(0, 7) n`); err != nil {
		t.Fatal(err)
	}
}

func serveCall(t *testing.T, method, url, cookie string) (int, string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Cookie", cookie)
	req.Header.Set("Origin", "http://"+req.URL.Host)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	body, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return res.StatusCode, string(body)
}

// blockedOpener opens clients whose connect blocks until release.
type blockedOpener struct {
	gate          chan struct{}
	disconnecting chan struct{} // gets a value for each Disconnect that starts. Can be nil
	once          sync.Once
	running       atomic.Int32 // connects that have not returned
	connected     atomic.Int32
	mu            sync.Mutex
	opened        []string
}

func (o *blockedOpener) release() { o.once.Do(func() { close(o.gate) }) }

func (o *blockedOpener) engine(_ *sql.DB, store wa.Store, sink wa.MessageSink) *wa.Engine {
	return wa.NewWith(wa.Deps{Store: store, Opener: o, Sink: sink})
}

func (o *blockedOpener) ids() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return slices.Clone(o.opened)
}

func (o *blockedOpener) Open(_ context.Context, id, device string, _ func() (string, bool), _ func(error) bool) (wa.Client, string, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.opened = append(o.opened, id)
	return &blockedClient{opener: o}, device, nil
}

// blockedClient is a paired client. The embedded interface is nil: a method that is not here must not be called.
type blockedClient struct {
	wa.Client
	opener *blockedOpener
	socket sync.Mutex // as in whatsmeow, Disconnect waits for a running Connect
	live   bool
}

func (c *blockedClient) QR(context.Context) (<-chan wa.QRItem, error) {
	return nil, wa.ErrAlreadyPaired
}
func (c *blockedClient) OnEvent(func(any) bool) {}

func (c *blockedClient) Connect() error {
	c.opener.running.Add(1)
	defer c.opener.running.Add(-1)
	c.socket.Lock()
	defer c.socket.Unlock()
	<-c.opener.gate
	c.live = true
	c.opener.connected.Add(1)
	return nil
}

func (c *blockedClient) Disconnect() {
	select {
	case c.opener.disconnecting <- struct{}{}:
	default:
	}
	c.socket.Lock()
	defer c.socket.Unlock()
	if c.live {
		c.live = false
		c.opener.connected.Add(-1)
	}
}

func serveConfig(t *testing.T) (string, int, *config.Config) {
	t.Helper()
	dsn := emptyDatabase(t)
	port := freePort(t)
	t.Setenv("APP_ENV", "test")
	t.Setenv("DATABASE_URL", dsn)
	t.Setenv("PORT", fmt.Sprint(port))
	t.Setenv("CLIENT_SECRET", strings.Repeat("s", 32))
	t.Setenv("APP_URL", fmt.Sprintf("http://127.0.0.1:%d", port))
	t.Setenv("ADMIN_EMAIL", "admin@example.com")
	t.Setenv("ADMIN_PASSWORD", "password1")
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	return dsn, port, cfg
}

// silentOpener opens clients that connect at once and whose logout gets no answer.
type silentOpener struct{ logouts chan struct{} }

func (o silentOpener) engine(_ *sql.DB, store wa.Store, sink wa.MessageSink) *wa.Engine {
	return wa.NewWith(wa.Deps{Store: store, Opener: o, Sink: sink})
}

func (o silentOpener) Open(_ context.Context, _, device string, _ func() (string, bool), _ func(error) bool) (wa.Client, string, error) {
	return silentClient{logouts: o.logouts}, device, nil
}

type silentClient struct {
	wa.Client
	logouts chan struct{}
}

func (silentClient) QR(context.Context) (<-chan wa.QRItem, error) { return nil, wa.ErrAlreadyPaired }
func (silentClient) OnEvent(func(any) bool)                       {}
func (silentClient) SetAutoReconnect(bool)                        {}
func (silentClient) Connect() error                               { return nil }
func (silentClient) Disconnect()                                  {}
func (silentClient) Delete(context.Context) error                 { return nil }

func (c silentClient) Logout(ctx context.Context) error {
	c.logouts <- struct{}{}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(75 * time.Second): // as whatsmeow
		return errors.New("timed out")
	}
}
