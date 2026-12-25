package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/benalexb/zappaz-go/internal/logging"
	"github.com/coder/websocket"
	"github.com/jackc/pgx/v5"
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
		"Webhook deliveries drained",
		"WhatsApp sessions disconnected",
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
