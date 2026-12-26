package webhooks_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/buildinfo"
	"github.com/benalexb/zappaz-go/internal/limits"
	"github.com/benalexb/zappaz-go/internal/outbound"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
	"github.com/benalexb/zappaz-go/internal/webhooks"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	absentFor       = 300 * time.Millisecond
	queueCap        = 1000
	acceptHeader    = "application/json, text/plain, */*"
	stampLayout     = "2006-01-02T15:04:05.000Z"
	msgRetryMissing = "Webhook log not found or has no payload to retry"
)

func cloneOptional(v *string) *string {
	if v == nil {
		return nil
	}
	cp := *v
	return &cp
}

type numbered struct {
	N int `json:"n"`
}

type messageIDPayload struct {
	Message struct {
		MessageID any `json:"messageId"`
	} `json:"message"`
}

type dataKeyPayload struct {
	Data struct {
		Key struct {
			ID string `json:"id"`
		} `json:"key"`
	} `json:"data"`
}

type bothIDs struct {
	Message struct {
		MessageID string `json:"messageId"`
	} `json:"message"`
	Data struct {
		Key struct {
			ID string `json:"id"`
		} `json:"key"`
	} `json:"data"`
}

type connPayload struct {
	Connection string  `json:"connection"`
	QR         *string `json:"qr,omitempty"`
}

type runtimeFake struct {
	mu        sync.Mutex
	loaded    bool
	enabled   bool
	status    string
	jid       *string
	wait      func(context.Context, string) (string, bool)
	waits     atomic.Int32
	snaps     atomic.Int32
	holdExtra chan struct{}
}

func openRuntime() *runtimeFake {
	return &runtimeFake{loaded: true, enabled: true, status: "open"}
}

func (f *runtimeFake) Loaded(string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.loaded
}

func (f *runtimeFake) Enabled(string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.enabled
}

func (f *runtimeFake) Snapshot(string) (string, *string) {
	if n := f.snaps.Add(1); n > 1 && f.holdExtra != nil {
		<-f.holdExtra
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.status, cloneOptional(f.jid)
}

func (f *runtimeFake) WaitJID(ctx context.Context, sessionID string) (string, bool) {
	f.waits.Add(1)
	f.mu.Lock()
	fn := f.wait
	f.mu.Unlock()
	if fn == nil {
		return "", false
	}
	return fn(ctx, sessionID)
}

func (f *runtimeFake) set(status string, jid *string) {
	f.mu.Lock()
	f.status = status
	f.jid = cloneOptional(jid)
	f.mu.Unlock()
}

func (f *runtimeFake) setLoaded(loaded bool) {
	f.mu.Lock()
	f.loaded = loaded
	f.mu.Unlock()
}

func (f *runtimeFake) setEnabled(enabled bool) {
	f.mu.Lock()
	f.enabled = enabled
	f.mu.Unlock()
}

type captured struct {
	body   []byte
	header http.Header
}

type inbox struct {
	mu   sync.Mutex
	hits []captured
}

func (in *inbox) add(hit captured) {
	in.mu.Lock()
	in.hits = append(in.hits, hit)
	in.mu.Unlock()
}

func (in *inbox) len() int {
	in.mu.Lock()
	defer in.mu.Unlock()
	return len(in.hits)
}

func (in *inbox) wait(t *testing.T, n int) []captured {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		in.mu.Lock()
		got := len(in.hits)
		if got >= n {
			out := append([]captured(nil), in.hits...)
			in.mu.Unlock()
			return out
		}
		in.mu.Unlock()
		if time.Now().After(deadline) {
			t.Fatalf("got %d requests, want %d", got, n)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (in *inbox) absent(t *testing.T) {
	t.Helper()
	time.Sleep(absentFor)
	if n := in.len(); n != 0 {
		t.Fatalf("got %d requests", n)
	}
}

func (in *inbox) handler(status int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		hit, err := readHit(r)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		in.add(hit)
		w.WriteHeader(status)
	}
}

type syncBuf struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuf) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuf) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func captureLog(t *testing.T) *syncBuf {
	t.Helper()
	buf := &syncBuf{}
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return buf
}

type posted struct {
	inner *outbound.Client
}

func (p posted) Do(ctx context.Context, req *http.Request, maxBody int64) (*webhooks.PostResult, error) {
	resp, err := p.inner.Do(ctx, req, maxBody)
	if resp == nil {
		return nil, err
	}
	return &webhooks.PostResult{Status: resp.Status, Header: resp.Header, Body: resp.Body, Truncated: resp.Truncated}, err
}

func hookClient(private bool, timeout time.Duration) posted {
	// MaxRequestBytes skips config.Load. Zero would require DATABASE_URL.
	return posted{inner: outbound.New(outbound.Options{
		AllowPrivate: private, Acquire: limits.AcquireWebhook, Timeout: timeout, MaxRequestBytes: 8 << 20,
	})}
}

func newDisp(t *testing.T, pool *pgxpool.Pool, rt webhooks.Runtime, client webhooks.Poster, pub webhooks.Publish) *webhooks.Dispatcher {
	t.Helper()
	if client == nil {
		client = hookClient(true, 0)
	}
	d := webhooks.NewDispatcher(pool, rt, client, pub)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		d.Shutdown(ctx)
	})
	return d
}

func seed(t *testing.T) (*pgxpool.Pool, string, string) {
	t.Helper()
	pool := testdb.New(t)
	user := fixtures.User(t, pool, fixtures.UserOpts{})
	session := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: user.ID})
	return pool, user.ID, session.ID
}

func newID(t *testing.T) string {
	t.Helper()
	id, err := uuid.NewV7()
	if err != nil {
		t.Fatal(err)
	}
	return id.String()
}

func flags(t *testing.T, on ...string) string {
	t.Helper()
	set := map[string]bool{}
	for _, name := range on {
		set[name] = true
	}
	raw, err := json.Marshal(set)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func heads(t *testing.T, h map[string]string) string {
	t.Helper()
	if h == nil {
		return "{}"
	}
	raw, err := json.Marshal(h)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func insertWebhook(t *testing.T, pool *pgxpool.Pool, sessionID, endpoint, name string, enabled bool, events, headers string) string {
	t.Helper()
	id := newID(t)
	var display *string
	if name != "" {
		display = &name
	}
	_, err := pool.Exec(t.Context(), `
		INSERT INTO webhooks (id, wa_session_id, url, display_name, enabled, events, headers)
		VALUES ($1, $2, $3, $4, $5, $6::jsonb, $7::jsonb)
	`, id, sessionID, endpoint, display, enabled, events, headers)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func insertGlobal(t *testing.T, pool *pgxpool.Pool, endpoint string, enabled bool, events, headers string) string {
	t.Helper()
	id := newID(t)
	_, err := pool.Exec(t.Context(), `
		INSERT INTO global_webhooks (id, url, enabled, events, headers)
		VALUES ($1, $2, $3, $4::jsonb, $5::jsonb)
	`, id, endpoint, enabled, events, headers)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func mustReload(t *testing.T, d *webhooks.Dispatcher, sessionID string) {
	t.Helper()
	if err := d.Reload(t.Context(), sessionID); err != nil {
		t.Fatal(err)
	}
}

func mustReloadGlobal(t *testing.T, d *webhooks.Dispatcher) {
	t.Helper()
	if err := d.ReloadGlobal(t.Context()); err != nil {
		t.Fatal(err)
	}
}

func serve(t *testing.T, h http.Handler) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return srv
}

func readHit(r *http.Request) (captured, error) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		return captured{}, err
	}
	return captured{body: body, header: r.Header.Clone()}, nil
}

type dbLog struct {
	ID        string
	Parent    *string
	SessionID *string
	Event     *string
	URL       *string
	Display   *string
	Response  json.RawMessage
	Payload   json.RawMessage
	MessageID *string
}

func listLogs(t *testing.T, pool *pgxpool.Pool, webhookID string) []dbLog {
	t.Helper()
	rows, err := pool.Query(t.Context(), `
		SELECT id, parent_log_id, session_id, event, url, webhook_display_name,
		       response, payload, message_id
		FROM webhook_logs
		WHERE webhook_id = $1
		ORDER BY created_at ASC, id ASC
	`, webhookID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var out []dbLog
	for rows.Next() {
		var row dbLog
		if err := rows.Scan(&row.ID, &row.Parent, &row.SessionID, &row.Event, &row.URL, &row.Display, &row.Response, &row.Payload, &row.MessageID); err != nil {
			t.Fatal(err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return out
}

func waitLogs(t *testing.T, pool *pgxpool.Pool, webhookID string, n int) []dbLog {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		rows := listLogs(t, pool, webhookID)
		if len(rows) >= n {
			return rows
		}
		if time.Now().After(deadline) {
			t.Fatalf("webhook %s has %d logs, want %d", webhookID, len(rows), n)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func assertNotFound(t *testing.T, err error, message string) {
	t.Helper()
	var appErr *apperr.Error
	if !errors.As(err, &appErr) {
		t.Fatalf("got %v", err)
	}
	if appErr.Status != http.StatusNotFound || appErr.Message != message {
		t.Fatalf("status %d message %q", appErr.Status, appErr.Message)
	}
}

func assertMessage(t *testing.T, got *string, want string) {
	t.Helper()
	if want == "" {
		if got != nil {
			t.Fatalf("message id %q", *got)
		}
		return
	}
	if got == nil || *got != want {
		t.Fatalf("message id %#v, want %q", got, want)
	}
}

func parsedResponse(t *testing.T, raw json.RawMessage) (status *int, headers map[string]any, headersNull bool) {
	t.Helper()
	var doc struct {
		Status  *int            `json:"status"`
		Data    json.RawMessage `json:"data"`
		Headers json.RawMessage `json:"headers"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if string(doc.Data) != "null" {
		t.Fatalf("data %s", doc.Data)
	}
	if bytes.Equal(doc.Headers, []byte("null")) {
		return doc.Status, nil, true
	}
	if err := json.Unmarshal(doc.Headers, &headers); err != nil {
		t.Fatalf("headers %s: %v", doc.Headers, err)
	}
	return doc.Status, headers, false
}

func statusIs(t *testing.T, got *int, want int) {
	t.Helper()
	if got == nil || *got != want {
		t.Fatalf("status %#v, want %d", got, want)
	}
}

func strPtr(s string) *string { return &s }

func messageString(id string) messageIDPayload {
	var payload messageIDPayload
	payload.Message.MessageID = id
	return payload
}

func messageNumber() messageIDPayload {
	var payload messageIDPayload
	payload.Message.MessageID = 12
	return payload
}

func TestDispatchOrder(t *testing.T) {
	pool, _, sessionID := seed(t)
	rt := openRuntime()
	var mu sync.Mutex
	var order []int
	srv := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Payload numbered `json:"payload"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode: %v", err)
			return
		}
		if body.Payload.N == 1 {
			time.Sleep(100 * time.Millisecond)
		}
		mu.Lock()
		order = append(order, body.Payload.N)
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	d := newDisp(t, pool, rt, nil, webhooks.Publish{})
	insertWebhook(t, pool, sessionID, srv.URL, "hook", true, flags(t, "messages.update"), "{}")
	mustReload(t, d, sessionID)
	d.Forward(sessionID, "messages.update", numbered{N: 1})
	d.Forward(sessionID, "messages.update", numbered{N: 2})
	deadline := time.Now().Add(5 * time.Second)
	for {
		mu.Lock()
		got := append([]int(nil), order...)
		mu.Unlock()
		if len(got) >= 2 {
			if got[0] != 1 || got[1] != 2 {
				t.Fatalf("order %v", got)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("order %v", got)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestDispatchSlowDoesNotBlockOther(t *testing.T) {
	pool, _, sessionID := seed(t)
	rt := openRuntime()
	release := make(chan struct{})
	var slowDone atomic.Bool
	slowEntered := make(chan struct{})
	var once sync.Once
	slow := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		once.Do(func() { close(slowEntered) })
		select {
		case <-release:
		case <-r.Context().Done():
		}
		slowDone.Store(true)
		w.WriteHeader(http.StatusOK)
	}))
	var fast inbox
	fastSrv := serve(t, fast.handler(http.StatusOK))
	d := newDisp(t, pool, rt, nil, webhooks.Publish{})
	// Close release before Shutdown and httptest.Close. Otherwise the handler outlives the client and Close waits forever.
	t.Cleanup(func() { close(release) })
	insertWebhook(t, pool, sessionID, slow.URL, "slow", true, flags(t, "messages.update"), "{}")
	insertWebhook(t, pool, sessionID, fastSrv.URL, "fast", true, flags(t, "messages.update"), "{}")
	mustReload(t, d, sessionID)
	d.Forward(sessionID, "messages.update", numbered{N: 1})
	select {
	case <-slowEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("slow handler did not start")
	}
	fast.wait(t, 1)
	if slowDone.Load() {
		t.Fatal("slow destination finished before the fast one")
	}
}

func TestDispatchOverflow(t *testing.T) {
	buf := captureLog(t)
	pool, _, sessionID := seed(t)
	rt := openRuntime()
	entered := make(chan struct{})
	stop := make(chan struct{})
	var once sync.Once
	var hits atomic.Int32
	srv := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		once.Do(func() { close(entered) })
		select {
		case <-r.Context().Done():
		case <-stop:
		}
	}))
	d := newDisp(t, pool, rt, nil, webhooks.Publish{})
	t.Cleanup(func() { close(stop) })
	hookID := insertWebhook(t, pool, sessionID, srv.URL, "hook", true, flags(t, "messages.update"), "{}")
	mustReload(t, d, sessionID)
	d.Forward(sessionID, "messages.update", numbered{N: 1})
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("handler did not start")
	}
	for i := 0; i < queueCap; i++ {
		d.Forward(sessionID, "messages.update", numbered{N: i + 2})
	}
	if strings.Contains(buf.String(), "Webhook delivery queue full") {
		t.Fatal("dropped before the queue was full")
	}
	d.Forward(sessionID, "messages.update", numbered{N: -1})
	d.Forward(sessionID, "messages.update", numbered{N: -2})
	text := buf.String()
	if strings.Count(text, "Webhook delivery queue full; events dropped") != 1 {
		t.Fatalf("warnings:\n%s", text)
	}
	if !strings.Contains(text, "webhookId="+hookID) || !strings.Contains(text, "sessionId="+sessionID) || !strings.Contains(text, "event=messages.update") || !strings.Contains(text, "count=1") {
		t.Fatalf("warning fields:\n%s", text)
	}
	if hits.Load() != 1 {
		t.Fatalf("hits %d", hits.Load())
	}
	if len(listLogs(t, pool, hookID)) != 0 {
		t.Fatal("overflow wrote a log row")
	}
}

func TestDispatchDisabledSession(t *testing.T) {
	buf := captureLog(t)
	pool, _, sessionID := seed(t)
	rt := openRuntime()
	rt.setEnabled(false)
	var session inbox
	var global inbox
	sessionSrv := serve(t, session.handler(http.StatusOK))
	globalSrv := serve(t, global.handler(http.StatusOK))
	d := newDisp(t, pool, rt, nil, webhooks.Publish{})
	insertWebhook(t, pool, sessionID, sessionSrv.URL, "hook", true, flags(t, "messages.update"), "{}")
	insertGlobal(t, pool, globalSrv.URL, true, flags(t, "messages.update"), "{}")
	mustReload(t, d, sessionID)
	mustReloadGlobal(t, d)
	d.Forward(sessionID, "messages.update", numbered{N: 1})
	session.absent(t)
	global.absent(t)
	want := "Prevented forwarding event: messages.update, session must be enabled."
	if !strings.Contains(buf.String(), want) || !strings.Contains(buf.String(), "sessionId="+sessionID) {
		t.Fatalf("log:\n%s", buf.String())
	}
}

func TestDispatchUnknownEvent(t *testing.T) {
	buf := captureLog(t)
	pool, _, sessionID := seed(t)
	rt := openRuntime()
	var box inbox
	srv := serve(t, box.handler(http.StatusOK))
	rt.set("open", strPtr("jid-1"))
	d := newDisp(t, pool, rt, nil, webhooks.Publish{})
	insertWebhook(t, pool, sessionID, srv.URL+"/session", "hook", true, flags(t, "not-a-real-event", "messages.update"), "{}")
	insertGlobal(t, pool, srv.URL+"/global", true, flags(t, "not-a-real-event", "messages.update"), "{}")
	mustReload(t, d, sessionID)
	mustReloadGlobal(t, d)
	d.Forward(sessionID, "not-a-real-event", numbered{N: 1})
	box.absent(t)
	if strings.Contains(buf.String(), "Prevented forwarding") || strings.Contains(buf.String(), "Forwarded event") {
		t.Fatalf("log:\n%s", buf.String())
	}
	d.Forward(sessionID, "messages.update", numbered{N: 2})
	if got := box.wait(t, 2); len(got) != 2 {
		t.Fatalf("hits %d", len(got))
	}
}

func TestDispatchSnapshot(t *testing.T) {
	pool, _, sessionID := seed(t)
	rt := openRuntime()
	rt.holdExtra = make(chan struct{})
	rt.set("open", strPtr("jid-old"))
	var box inbox
	srv := serve(t, box.handler(http.StatusOK))
	d := newDisp(t, pool, rt, nil, webhooks.Publish{})
	insertWebhook(t, pool, sessionID, srv.URL, "hook", true, flags(t, "messages.update"), "{}")
	mustReload(t, d, sessionID)
	d.Forward(sessionID, "messages.update", numbered{N: 1})
	rt.set("close", strPtr("jid-new"))
	close(rt.holdExtra)
	hit := box.wait(t, 1)[0]
	want := `{"event":"messages.update","payload":{"n":1},"session":{"id":"` + sessionID + `","status":"open","jid":"jid-old"}}`
	if string(hit.body) != want {
		t.Fatalf("body %s", hit.body)
	}
}

func TestDispatchReload(t *testing.T) {
	pool, _, sessionID := seed(t)
	rt := openRuntime()
	var first inbox
	var second inbox
	a := serve(t, first.handler(http.StatusOK))
	b := serve(t, second.handler(http.StatusOK))
	d := newDisp(t, pool, rt, nil, webhooks.Publish{})
	hookID := insertWebhook(t, pool, sessionID, a.URL, "hook", true, flags(t, "messages.update"), "{}")
	mustReload(t, d, sessionID)
	d.Forward(sessionID, "messages.update", numbered{N: 1})
	first.wait(t, 1)
	if _, err := pool.Exec(t.Context(), `UPDATE webhooks SET url = $2 WHERE id = $1`, hookID, b.URL); err != nil {
		t.Fatal(err)
	}
	mustReload(t, d, sessionID)
	d.Forward(sessionID, "messages.update", numbered{N: 2})
	second.wait(t, 1)
	time.Sleep(absentFor)
	if first.len() != 1 {
		t.Fatalf("first server hits %d", first.len())
	}
}

func TestDispatchUnload(t *testing.T) {
	pool, _, sessionID := seed(t)
	rt := openRuntime()
	release := make(chan struct{})
	var closeRelease sync.Once
	stopRelease := func() { closeRelease.Do(func() { close(release) }) }
	var hits atomic.Int32
	entered := make(chan struct{})
	var once sync.Once
	sessionSrv := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		once.Do(func() { close(entered) })
		select {
		case <-release:
		case <-r.Context().Done():
		}
		w.WriteHeader(http.StatusOK)
	}))
	var global inbox
	globalSrv := serve(t, global.handler(http.StatusOK))
	rt.set("open", strPtr("jid-1"))
	d := newDisp(t, pool, rt, nil, webhooks.Publish{})
	t.Cleanup(stopRelease)
	insertWebhook(t, pool, sessionID, sessionSrv.URL, "hook", true, flags(t, "messages.update"), "{}")
	insertGlobal(t, pool, globalSrv.URL, true, flags(t, "messages.update"), "{}")
	mustReload(t, d, sessionID)
	mustReloadGlobal(t, d)
	d.Forward(sessionID, "messages.update", numbered{N: 1})
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("handler did not start")
	}
	global.wait(t, 1)
	d.Forward(sessionID, "messages.update", numbered{N: 2})
	d.Unload(sessionID)
	stopRelease()
	d.Forward(sessionID, "messages.update", numbered{N: 3})
	global.wait(t, 3)
	time.Sleep(absentFor)
	if hits.Load() != 1 {
		t.Fatalf("session hits %d", hits.Load())
	}
}

func TestDispatchLogRows(t *testing.T) {
	buf := captureLog(t)
	pool, _, sessionID := seed(t)
	rt := openRuntime()
	rt.set("open", nil)
	const secret = "super-secret-value"
	var landed atomic.Int32
	mux := http.NewServeMux()
	var okHit inbox
	mux.HandleFunc("/ok", func(w http.ResponseWriter, r *http.Request) {
		hit, err := readHit(r)
		if err != nil {
			t.Errorf("read: %v", err)
			return
		}
		okHit.add(hit)
		w.Header().Add("Set-Cookie", "a=1")
		w.Header().Add("Set-Cookie", "b=2")
		w.Header().Add("X-Trace", "one")
		w.Header().Add("X-Trace", "two")
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("/err", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusInternalServerError)
	})
	mux.HandleFunc("/redir", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/landed", http.StatusFound)
	})
	mux.HandleFunc("/landed", func(w http.ResponseWriter, r *http.Request) {
		landed.Add(1)
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/big", func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(bytes.Repeat([]byte("x"), 1<<20))
	})
	var nilHit inbox
	mux.HandleFunc("/nil", func(w http.ResponseWriter, r *http.Request) {
		hit, err := readHit(r)
		if err != nil {
			t.Errorf("read: %v", err)
			return
		}
		nilHit.add(hit)
		w.WriteHeader(http.StatusOK)
	})
	srv := serve(t, mux)
	d := newDisp(t, pool, rt, nil, webhooks.Publish{})
	header := heads(t, map[string]string{"X-Test": "yes", webhooks.SecretHeader: secret})
	okID := insertWebhook(t, pool, sessionID, srv.URL+"/ok", "Entregas", true, flags(t, "messages.update"), header)
	errID := insertWebhook(t, pool, sessionID, srv.URL+"/err", "err", true, flags(t, "messages.send"), "{}")
	redirID := insertWebhook(t, pool, sessionID, srv.URL+"/redir", "redir", true, flags(t, "messages.delete"), "{}")
	bigID := insertWebhook(t, pool, sessionID, srv.URL+"/big", "big", true, flags(t, "messages.reaction"), "{}")
	nilID := insertWebhook(t, pool, sessionID, srv.URL+"/nil", "nil", true, flags(t, "presence.update"), "{}")
	mustReload(t, d, sessionID)

	d.Forward(sessionID, "messages.update", messageString("m-200"))
	ok := waitLogs(t, pool, okID, 1)[0]
	assertMessage(t, ok.MessageID, "m-200")
	if ok.Parent != nil {
		t.Fatalf("parent %s", *ok.Parent)
	}
	status, headers, headersNull := parsedResponse(t, ok.Response)
	statusIs(t, status, 200)
	if headersNull {
		t.Fatal("expected response headers")
	}
	cookies, okCookies := headers["set-cookie"].([]any)
	if !okCookies || len(cookies) != 2 || cookies[0] != "a=1" || cookies[1] != "b=2" {
		t.Fatalf("set-cookie %#v", headers["set-cookie"])
	}
	if headers["x-trace"] != "one, two" {
		t.Fatalf("x-trace %#v", headers["x-trace"])
	}
	hit := okHit.wait(t, 1)[0]
	if hit.header.Get("Content-Type") != "application/json" || hit.header.Get("Accept") != acceptHeader {
		t.Fatalf("headers %#v", hit.header)
	}
	if hit.header.Get("User-Agent") != "zappaz/"+buildinfo.Version {
		t.Fatalf("user agent %s", hit.header.Get("User-Agent"))
	}
	if hit.header.Get("X-Test") != "yes" || hit.header.Get(webhooks.SecretHeader) != secret {
		t.Fatalf("stored headers %#v", hit.header)
	}
	if strings.Contains(buf.String(), secret) {
		t.Fatal("secret leaked into the log")
	}
	if ok.Display == nil || *ok.Display != "Entregas" || ok.Event == nil || *ok.Event != "messages.update" {
		t.Fatalf("row %+v", ok)
	}

	var dataKey dataKeyPayload
	dataKey.Data.Key.ID = "m-500"
	d.Forward(sessionID, "messages.send", dataKey)
	row500 := waitLogs(t, pool, errID, 1)[0]
	assertMessage(t, row500.MessageID, "m-500")
	if row500.Parent != nil {
		t.Fatal("parent set")
	}
	status, _, _ = parsedResponse(t, row500.Response)
	statusIs(t, status, 500)

	d.Forward(sessionID, "messages.delete", messageNumber())
	row302 := waitLogs(t, pool, redirID, 1)[0]
	assertMessage(t, row302.MessageID, "")
	if row302.Parent != nil {
		t.Fatal("parent set")
	}
	status, _, headersNull = parsedResponse(t, row302.Response)
	statusIs(t, status, 302)
	if headersNull {
		t.Fatal("redirect had no headers")
	}
	if landed.Load() != 0 {
		t.Fatalf("followed redirect %d", landed.Load())
	}

	var both bothIDs
	both.Message.MessageID = "from-message"
	both.Data.Key.ID = "from-data"
	d.Forward(sessionID, "messages.reaction", both)
	rowBig := waitLogs(t, pool, bigID, 1)[0]
	assertMessage(t, rowBig.MessageID, "from-message")
	if rowBig.Parent != nil {
		t.Fatal("parent set")
	}
	status, _, headersNull = parsedResponse(t, rowBig.Response)
	statusIs(t, status, 200)
	if headersNull {
		t.Fatal("oversized response dropped the status")
	}

	d.Forward(sessionID, "presence.update", nil)
	nilBody := nilHit.wait(t, 1)[0].body
	wantNil := `{"event":"presence.update","payload":null,"session":{"id":"` + sessionID + `","status":"open","jid":null}}`
	if string(nilBody) != wantNil {
		t.Fatalf("nil body %s", nilBody)
	}
	rowNil := waitLogs(t, pool, nilID, 1)[0]
	assertMessage(t, rowNil.MessageID, "")
	if rowNil.Parent != nil {
		t.Fatal("parent set")
	}
	var sqlNull bool
	var payloadText *string
	if err := pool.QueryRow(t.Context(), `SELECT payload IS NULL, payload::text FROM webhook_logs WHERE id = $1`, rowNil.ID).Scan(&sqlNull, &payloadText); err != nil {
		t.Fatal(err)
	}
	if sqlNull || payloadText == nil || *payloadText != "null" {
		t.Fatalf("sql null %v text %v", sqlNull, payloadText)
	}
}

func TestDispatchTimeout(t *testing.T) {
	pool, _, sessionID := seed(t)
	rt := openRuntime()
	entered := make(chan struct{})
	srv := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(entered)
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	d := newDisp(t, pool, rt, hookClient(true, 400*time.Millisecond), webhooks.Publish{})
	hookID := insertWebhook(t, pool, sessionID, srv.URL, "slow", true, flags(t, "messages.update"), "{}")
	mustReload(t, d, sessionID)
	d.Forward(sessionID, "messages.update", messageString("m-time"))
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("handler did not start")
	}
	row := waitLogs(t, pool, hookID, 1)[0]
	assertMessage(t, row.MessageID, "m-time")
	if row.Parent != nil {
		t.Fatal("parent set")
	}
	status, _, headersNull := parsedResponse(t, row.Response)
	if status != nil || !headersNull {
		t.Fatalf("status %#v headers null %v body %s", status, headersNull, row.Response)
	}
}

func TestDispatchPrivateURL(t *testing.T) {
	buf := captureLog(t)
	pool, _, sessionID := seed(t)
	rt := openRuntime()
	var hits atomic.Int32
	srv := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	d := newDisp(t, pool, rt, hookClient(false, 0), webhooks.Publish{})
	hookID := insertWebhook(t, pool, sessionID, srv.URL, "hook", true, flags(t, "messages.update"), "{}")
	mustReload(t, d, sessionID)
	d.Forward(sessionID, "messages.update", numbered{N: 1})
	deadline := time.Now().Add(3 * time.Second)
	for !strings.Contains(buf.String(), "Outbound destination is not permitted") {
		if time.Now().After(deadline) {
			t.Fatalf("log:\n%s", buf.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
	if hits.Load() != 0 {
		t.Fatalf("hits %d", hits.Load())
	}
	if len(listLogs(t, pool, hookID)) != 0 {
		t.Fatal("policy refusal wrote a row")
	}
}

func TestDispatchPublish(t *testing.T) {
	pool, ownerID, sessionID := seed(t)
	rt := openRuntime()
	var box inbox
	srv := serve(t, box.handler(http.StatusOK))
	logs := make(chan webhooks.LogDTO, 1)
	type appCall struct {
		resource, sessionID, webhookID, ownerID string
	}
	apps := make(chan appCall, 1)
	pub := webhooks.Publish{
		Log: func(dto webhooks.LogDTO) { logs <- dto },
		App: func(_ context.Context, resource, sessionID, webhookID, ownerID string) {
			apps <- appCall{resource, sessionID, webhookID, ownerID}
		},
	}
	d := newDisp(t, pool, rt, nil, pub)
	hookID := insertWebhook(t, pool, sessionID, srv.URL, "Entregas", true, flags(t, "messages.update"), "{}")
	mustReload(t, d, sessionID)
	d.Forward(sessionID, "messages.update", messageString("m-pub"))
	var dto webhooks.LogDTO
	select {
	case dto = <-logs:
	case <-time.After(5 * time.Second):
		t.Fatal("Publish.Log was not called")
	}
	select {
	case app := <-apps:
		if app.resource != "logs" || app.sessionID != sessionID || app.webhookID != hookID || app.ownerID != ownerID {
			t.Fatalf("app %+v", app)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Publish.App was not called")
	}
	if dto.WebhookID != hookID || dto.ParentLogID != nil || dto.WaSessionEventID != nil {
		t.Fatalf("dto %+v", dto)
	}
	assertMessage(t, dto.MessageID, "m-pub")
	status, _, _ := parsedResponse(t, dto.Response)
	statusIs(t, status, 200)
	if _, err := time.Parse(stampLayout, dto.CreatedAt); err != nil {
		t.Fatal(err)
	}
	box.wait(t, 1)
}

func TestGlobalNot200(t *testing.T) {
	buf := captureLog(t)
	pool, _, sessionID := seed(t)
	rt := openRuntime()
	rt.set("open", strPtr("jid-1"))
	var box inbox
	srv := serve(t, box.handler(http.StatusCreated))
	d := newDisp(t, pool, rt, nil, webhooks.Publish{})
	hookID := insertGlobal(t, pool, srv.URL, true, flags(t, "messages.update"), "{}")
	mustReloadGlobal(t, d)
	d.Forward(sessionID, "messages.update", numbered{N: 1})
	body := box.wait(t, 1)[0].body
	want := `{"event":"messages.update","session":{"id":"` + sessionID + `","jid":"jid-1","status":"open"},"payload":{"n":1}}`
	if string(body) != want {
		t.Fatalf("body %s", body)
	}
	deadline := time.Now().Add(3 * time.Second)
	for !strings.Contains(buf.String(), "Error forwarding event: messages.update, global webhook: "+hookID) {
		if time.Now().After(deadline) {
			t.Fatalf("log:\n%s", buf.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !strings.Contains(buf.String(), "status: 201") || strings.Contains(buf.String(), "Forwarded event:") {
		t.Fatalf("log:\n%s", buf.String())
	}
}

func TestGlobalConnecting(t *testing.T) {
	pool, _, sessionID := seed(t)
	rt := openRuntime()
	rt.set("open", nil)
	rt.wait = func(context.Context, string) (string, bool) { return "", false }
	var session inbox
	var global inbox
	sessionSrv := serve(t, session.handler(http.StatusOK))
	globalSrv := serve(t, global.handler(http.StatusOK))
	d := newDisp(t, pool, rt, nil, webhooks.Publish{})
	insertWebhook(t, pool, sessionID, sessionSrv.URL, "hook", true, flags(t, "connection.update"), "{}")
	insertGlobal(t, pool, globalSrv.URL, true, flags(t, "connection.update"), "{}")
	mustReload(t, d, sessionID)
	mustReloadGlobal(t, d)
	d.Forward(sessionID, "connection.update", connPayload{Connection: "connecting"})
	d.Forward(sessionID, "connection.update", struct {
		QR string `json:"qr"`
	}{QR: "abc"})
	hits := session.wait(t, 2)
	wantConnecting := `{"event":"connection.update","payload":{"connection":"connecting"},"session":{"id":"` + sessionID + `","status":"open","jid":null}}`
	wantMissing := `{"event":"connection.update","payload":{"qr":"abc"},"session":{"id":"` + sessionID + `","status":"open","jid":null}}`
	if string(hits[0].body) != wantConnecting || string(hits[1].body) != wantMissing {
		t.Fatalf("bodies %s | %s", hits[0].body, hits[1].body)
	}
	time.Sleep(absentFor)
	if global.len() != 0 {
		t.Fatalf("global hits %d", global.len())
	}
	if rt.waits.Load() != 0 {
		t.Fatalf("WaitJID calls %d", rt.waits.Load())
	}
}

func TestGlobalConnectionOpen(t *testing.T) {
	pool, _, sessionID := seed(t)
	rt := openRuntime()
	rt.set("close", strPtr("runtime-jid"))
	var box inbox
	srv := serve(t, box.handler(http.StatusOK))
	d := newDisp(t, pool, rt, nil, webhooks.Publish{})
	insertGlobal(t, pool, srv.URL, true, flags(t, "connection.update"), "{}")
	mustReloadGlobal(t, d)
	qr := "skip-me"
	d.Forward(sessionID, "connection.update", connPayload{Connection: "open", QR: &qr})
	body := box.wait(t, 1)[0].body
	want := `{"event":"connection.update","session":{"id":"` + sessionID + `","jid":"runtime-jid","status":"open"}}`
	if string(body) != want {
		t.Fatalf("body %s", body)
	}
	if rt.waits.Load() != 0 {
		t.Fatalf("WaitJID calls %d", rt.waits.Load())
	}
}

func TestGlobalWaitJID(t *testing.T) {
	pool, _, sessionID := seed(t)
	rt := openRuntime()
	rt.set("open", nil)
	rt.wait = func(ctx context.Context, id string) (string, bool) {
		deadline, ok := ctx.Deadline()
		if !ok || time.Until(deadline) < 4*time.Second || time.Until(deadline) > 6*time.Second {
			return "", false
		}
		select {
		case <-ctx.Done():
			return "", false
		case <-time.After(300 * time.Millisecond):
			return "wait-jid", true
		}
	}
	var box inbox
	srv := serve(t, box.handler(http.StatusOK))
	d := newDisp(t, pool, rt, nil, webhooks.Publish{})
	insertGlobal(t, pool, srv.URL, true, flags(t, "presence.update"), "{}")
	mustReloadGlobal(t, d)
	started := time.Now()
	d.Forward(sessionID, "presence.update", numbered{N: 1})
	if time.Since(started) > 150*time.Millisecond {
		t.Fatal("Forward waited for the JID")
	}
	body := box.wait(t, 1)[0].body
	want := `{"event":"presence.update","session":{"id":"` + sessionID + `","jid":"wait-jid","status":"open"},"payload":{"n":1}}`
	if string(body) != want {
		t.Fatalf("body %s", body)
	}
	if rt.waits.Load() != 1 {
		t.Fatalf("WaitJID calls %d", rt.waits.Load())
	}
}

func TestGlobalWaitJIDSkip(t *testing.T) {
	buf := captureLog(t)
	pool, _, sessionID := seed(t)
	rt := openRuntime()
	rt.set("open", nil)
	rt.wait = func(context.Context, string) (string, bool) { return "", false }
	var box inbox
	srv := serve(t, box.handler(http.StatusOK))
	d := newDisp(t, pool, rt, nil, webhooks.Publish{})
	hookID := insertGlobal(t, pool, srv.URL, true, flags(t, "presence.update"), "{}")
	mustReloadGlobal(t, d)
	d.Forward(sessionID, "presence.update", numbered{N: 1})
	deadline := time.Now().Add(3 * time.Second)
	want := "Error forwarding event: presence.update, global webhook: " + hookID
	for !strings.Contains(buf.String(), want) || !strings.Contains(buf.String(), "session jid not ready") {
		if time.Now().After(deadline) {
			t.Fatalf("log:\n%s", buf.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
	box.absent(t)
}

func TestRetryParent(t *testing.T) {
	pool, _, sessionID := seed(t)
	rt := openRuntime()
	rt.set("open", strPtr("jid-old"))
	var box inbox
	srv := serve(t, box.handler(http.StatusOK))
	d := newDisp(t, pool, rt, nil, webhooks.Publish{})
	hookID := insertWebhook(t, pool, sessionID, srv.URL, "hook", true, flags(t, "messages.update"), "{}")
	mustReload(t, d, sessionID)
	d.Forward(sessionID, "messages.update", numbered{N: 7})
	first := waitLogs(t, pool, hookID, 1)[0]
	if first.Parent != nil {
		t.Fatal("original parent set")
	}
	if _, err := pool.Exec(t.Context(), `UPDATE webhooks SET url = $2 WHERE id = $1`, hookID, "http://127.0.0.1:9/wrong"); err != nil {
		t.Fatal(err)
	}
	rt.set("close", strPtr("jid-new"))
	dto, err := d.Retry(t.Context(), sessionID, hookID, first.ID)
	if err != nil {
		t.Fatal(err)
	}
	hits := box.wait(t, 2)
	want := `{"event":"messages.update","payload":{"n":7},"session":{"id":"` + sessionID + `","status":"close","jid":"jid-new"}}`
	if string(hits[1].body) != want {
		t.Fatalf("retry body %s", hits[1].body)
	}
	rows := waitLogs(t, pool, hookID, 2)
	if rows[1].Parent == nil || *rows[1].Parent != first.ID {
		t.Fatalf("parent %#v", rows[1].Parent)
	}
	if dto.ID != rows[1].ID || dto.ParentLogID == nil || *dto.ParentLogID != first.ID {
		t.Fatalf("dto %+v", dto)
	}
	if rows[1].URL == nil || *rows[1].URL != srv.URL {
		t.Fatalf("url %#v", rows[1].URL)
	}
}

func TestRetryNullPayload(t *testing.T) {
	pool, _, sessionID := seed(t)
	rt := openRuntime()
	var hits atomic.Int32
	srv := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	d := newDisp(t, pool, rt, nil, webhooks.Publish{})
	hookID := insertWebhook(t, pool, sessionID, srv.URL, "hook", true, flags(t, "messages.update"), "{}")
	mustReload(t, d, sessionID)
	logID := insertLogRow(t, pool, hookID, sessionID, "messages.update", nil)
	_, err := d.Retry(t.Context(), sessionID, hookID, logID)
	assertNotFound(t, err, msgRetryMissing)
	time.Sleep(absentFor)
	if hits.Load() != 0 {
		t.Fatalf("hits %d", hits.Load())
	}
}

func TestRetryUnknownEvent(t *testing.T) {
	buf := captureLog(t)
	pool, _, sessionID := seed(t)
	rt := openRuntime()
	var hits atomic.Int32
	srv := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	d := newDisp(t, pool, rt, nil, webhooks.Publish{})
	hookID := insertWebhook(t, pool, sessionID, srv.URL, "hook", true, flags(t, "messages.update"), "{}")
	mustReload(t, d, sessionID)
	payload := `{"a":1}`
	logID := insertLogRow(t, pool, hookID, sessionID, "nope", &payload)
	_, err := d.Retry(t.Context(), sessionID, hookID, logID)
	assertNotFound(t, err, msgRetryMissing)
	if !strings.Contains(buf.String(), "WebhookLog has unknown event: nope") {
		t.Fatalf("log:\n%s", buf.String())
	}
	time.Sleep(absentFor)
	if hits.Load() != 0 {
		t.Fatalf("hits %d", hits.Load())
	}
}

func TestRetryDisabledWebhook(t *testing.T) {
	pool, _, sessionID := seed(t)
	rt := openRuntime()
	var box inbox
	srv := serve(t, box.handler(http.StatusOK))
	d := newDisp(t, pool, rt, nil, webhooks.Publish{})
	hookID := insertWebhook(t, pool, sessionID, srv.URL, "hook", true, flags(t, "messages.update"), "{}")
	mustReload(t, d, sessionID)
	d.Forward(sessionID, "messages.update", numbered{N: 1})
	first := waitLogs(t, pool, hookID, 1)[0]
	box.wait(t, 1)
	if _, err := pool.Exec(t.Context(), `UPDATE webhooks SET enabled = false WHERE id = $1`, hookID); err != nil {
		t.Fatal(err)
	}
	mustReload(t, d, sessionID)
	d.Forward(sessionID, "messages.update", numbered{N: 2})
	time.Sleep(absentFor)
	if box.len() != 1 {
		t.Fatalf("disabled webhook delivered, hits %d", box.len())
	}
	if _, err := d.Retry(t.Context(), sessionID, hookID, first.ID); err != nil {
		t.Fatal(err)
	}
	box.wait(t, 2)
	rows := waitLogs(t, pool, hookID, 2)
	if rows[1].Parent == nil || *rows[1].Parent != first.ID {
		t.Fatalf("parent %#v", rows[1].Parent)
	}
}

func TestRetryNotLoaded(t *testing.T) {
	pool, _, sessionID := seed(t)
	rt := openRuntime()
	rt.setLoaded(false)
	var hits atomic.Int32
	srv := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	d := newDisp(t, pool, rt, nil, webhooks.Publish{})
	hookID := insertWebhook(t, pool, sessionID, srv.URL, "hook", true, flags(t, "messages.update"), "{}")
	payload := `{"n":1}`
	logID := insertLogRow(t, pool, hookID, sessionID, "messages.update", &payload)
	_, err := d.Retry(t.Context(), sessionID, hookID, logID)
	assertNotFound(t, err, "Session not enabled")
	time.Sleep(absentFor)
	if hits.Load() != 0 {
		t.Fatalf("hits %d", hits.Load())
	}
}

func TestDispatchShutdownDrains(t *testing.T) {
	pool, _, sessionID := seed(t)
	rt := openRuntime()
	release := make(chan struct{})
	var once sync.Once
	entered := make(chan struct{})
	var hits atomic.Int32
	srv := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		once.Do(func() { close(entered) })
		select {
		case <-release:
		case <-r.Context().Done():
		}
		w.WriteHeader(http.StatusOK)
	}))
	d := webhooks.NewDispatcher(pool, rt, hookClient(true, 0), webhooks.Publish{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(func() {
		unblock()
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		d.Shutdown(ctx)
	})
	insertWebhook(t, pool, sessionID, srv.URL, "hook", true, flags(t, "messages.update"), "{}")
	mustReload(t, d, sessionID)
	d.Forward(sessionID, "messages.update", numbered{N: 1})
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("handler did not start")
	}
	d.Forward(sessionID, "messages.update", numbered{N: 2})
	d.Forward(sessionID, "messages.update", numbered{N: 3})
	finished := make(chan struct{})
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		d.Shutdown(ctx)
		close(finished)
	}()
	select {
	case <-finished:
		t.Fatal("shutdown returned before the queued events could drain")
	case <-time.After(200 * time.Millisecond):
	}
	unblock()
	select {
	case <-finished:
	case <-time.After(3 * time.Second):
		t.Fatal("shutdown did not finish")
	}
	if hits.Load() != 3 {
		t.Fatalf("hits %d", hits.Load())
	}
}

func TestDispatchShutdownDeadlineDropsQueue(t *testing.T) {
	pool, _, sessionID := seed(t)
	rt := openRuntime()
	release := make(chan struct{})
	var once sync.Once
	entered := make(chan struct{})
	var hits atomic.Int32
	srv := serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		once.Do(func() { close(entered) })
		select {
		case <-release:
		case <-r.Context().Done():
		}
		w.WriteHeader(http.StatusOK)
	}))
	d := webhooks.NewDispatcher(pool, rt, hookClient(true, 0), webhooks.Publish{})
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(release) }) }
	t.Cleanup(func() {
		unblock()
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		d.Shutdown(ctx)
	})
	insertWebhook(t, pool, sessionID, srv.URL, "hook", true, flags(t, "messages.update"), "{}")
	mustReload(t, d, sessionID)
	d.Forward(sessionID, "messages.update", numbered{N: 1})
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("handler did not start")
	}
	d.Forward(sessionID, "messages.update", numbered{N: 2})
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	d.Shutdown(ctx)
	time.Sleep(absentFor)
	if hits.Load() != 1 {
		t.Fatalf("hits %d", hits.Load())
	}
}

func TestRetryPolicy(t *testing.T) {
	pool, _, sessionID := seed(t)
	rt := openRuntime()
	d := newDisp(t, pool, rt, hookClient(false, 0), webhooks.Publish{})
	hookID := insertWebhook(t, pool, sessionID, "http://127.0.0.1:9/hook", "hook", true, flags(t, "messages.update"), "{}")
	payload := `{"n":1}`
	logID := insertLogRow(t, pool, hookID, sessionID, "messages.update", &payload)
	_, err := d.Retry(t.Context(), sessionID, hookID, logID)
	assertNotFound(t, err, msgRetryMissing)
	if len(listLogs(t, pool, hookID)) != 1 {
		t.Fatal("policy refusal inserted a retry row")
	}
}

func insertLogRow(t *testing.T, pool *pgxpool.Pool, webhookID, sessionID, event string, payload *string) string {
	t.Helper()
	id := newID(t)
	_, err := pool.Exec(t.Context(), `
		INSERT INTO webhook_logs (id, webhook_id, session_id, event, response, payload)
		VALUES ($1, $2, $3, $4, '{"status":200,"data":null,"headers":null}'::jsonb, $5::jsonb)
	`, id, webhookID, sessionID, event, payload)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

// A message can have a NUL character. The webhook gets it as WhatsApp sent it, and the log, which PostgreSQL would
// refuse, has U+FFFD instead. Without the log, a failed delivery could not be sent again.
func TestDispatchLogsNUL(t *testing.T) {
	pool, _, sessionID := seed(t)
	var box inbox
	srv := serve(t, box.handler(http.StatusInternalServerError))
	d := newDisp(t, pool, openRuntime(), nil, webhooks.Publish{})
	hookID := insertWebhook(t, pool, sessionID, srv.URL, "hook", true, flags(t, "messages.update"), "{}")
	mustReload(t, d, sessionID)
	d.Forward(sessionID, "messages.update", map[string]string{"text": "a\x00\\u0000"})
	if body := string(box.wait(t, 1)[0].body); !strings.Contains(body, `"payload":{"text":"a\u0000\\u0000"}`) {
		t.Errorf("sent %s", body)
	}
	row := waitLogs(t, pool, hookID, 1)[0]
	if got := string(row.Payload); got != `{"text": "a`+"\uFFFD"+`\\u0000"}` {
		t.Errorf("logged %s", got)
	}
	if _, err := d.Retry(t.Context(), sessionID, hookID, row.ID); err != nil {
		t.Error(err)
	}
}
