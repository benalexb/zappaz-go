package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/auth"
	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/benalexb/zappaz-go/internal/db/dbq"
	"github.com/benalexb/zappaz-go/internal/sessions"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
	"github.com/benalexb/zappaz-go/internal/wa"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestSessionRoutes(t *testing.T) {
	pool := testdb.New(t)
	store := config.MediaStorage{Driver: "fs", Path: t.TempDir()}
	engine := newRouteEngine()
	svc := sessions.New(pool, store, 20, engine, sessions.NewCleaner(pool, store))
	cfg := sessionTestConfig()
	srv := New(cfg, pool, WithSessions(svc))
	t.Cleanup(srv.Close)
	insertAccount(t, pool, "admin@example.com", "password1", "ADMIN")
	insertAccount(t, pool, "ada@example.com", "password1", "USER")
	admin := sessionSignIn(t, srv, "admin@example.com")
	user := sessionSignIn(t, srv, "ada@example.com")

	listed := sessionCall(t, srv, http.MethodGet, "/api/v1/session", "", user, "")
	if listed.Code != http.StatusOK || !strings.Contains(listed.Body.String(), `"data":[]`) || !strings.Contains(listed.Body.String(), `"page":"1"`) {
		t.Fatalf("list %d %s", listed.Code, listed.Body)
	}
	const pageRule, sizeRule = `Invalid string: must match pattern /^[1-9]\d{0,4}$/`, `Invalid string: must match pattern /^[1-9]\d{0,2}$/`
	for _, tc := range []struct {
		query  string
		issues []apperr.Issue
	}{ // zappaz-lite answers the same issues
		{"page=0&pageSize=", []apperr.Issue{{Path: "page", Code: "invalid_format", Message: pageRule}, {Path: "pageSize", Code: "invalid_format", Message: sizeRule}}},
		{"page=10001&pageSize=101", []apperr.Issue{{Path: "page", Code: "custom", Message: "Invalid input"}, {Path: "pageSize", Code: "custom", Message: "Invalid input"}}},
		{"page=abc", []apperr.Issue{{Path: "page", Code: "invalid_format", Message: pageRule}, {Path: "page", Code: "custom", Message: "Invalid input"}}},
		{"pageSize=1000&archived=x", []apperr.Issue{
			{Path: "archived", Code: "invalid_value", Message: `Invalid option: expected one of "true"|"false"`},
			{Path: "pageSize", Code: "invalid_format", Message: sizeRule}, {Path: "pageSize", Code: "custom", Message: "Invalid input"},
		}},
	} {
		sameActionIssues(t, sessionCall(t, srv, http.MethodGet, "/api/v1/session?"+tc.query, "", user, "").Body.String(), tc.issues)
	}
	disabled := sessionCall(t, srv, http.MethodPost, "/api/v1/session", `{"enabled":false,"config":{}}`, user, "")
	if disabled.Code != http.StatusForbidden || !strings.Contains(disabled.Body.String(), "Only administrators can disable sessions") {
		t.Fatalf("disable %d %s", disabled.Code, disabled.Body)
	}
	blank := sessionCall(t, srv, http.MethodPost, "/api/v1/session", `{"config":{"signatureEnabled":true,"signatureName":"  "}}`, user, "")
	if blank.Code != http.StatusBadRequest || !strings.Contains(blank.Body.String(), `"code":"SIGNATURE_NAME_REQUIRED","message":"Enter a name to turn on the signature"`) {
		t.Fatalf("signature %d %s", blank.Code, blank.Body)
	}
	badJSON := sessionCall(t, srv, http.MethodPost, "/api/v1/session", `{`, user, "")
	if badJSON.Code != http.StatusBadRequest || !strings.Contains(badJSON.Body.String(), `"code":"BAD_REQUEST"`) {
		t.Fatalf("json %d %s", badJSON.Code, badJSON.Body)
	}
	created := sessionCall(t, srv, http.MethodPost, "/api/v1/session", `{"config":{}}`, user, "")
	if created.Code != http.StatusOK || strings.Contains(created.Body.String(), "device") {
		t.Fatalf("create %d %s", created.Code, created.Body)
	}
	var session struct {
		ID     string  `json:"id"`
		Status *string `json:"status"`
		QR     *string `json:"qrCodeBase64"`
	}
	if err := json.Unmarshal(created.Body.Bytes(), &session); err != nil || session.ID == "" || session.Status == nil || *session.Status != "connecting" || session.QR == nil {
		t.Fatalf("create body %s %v", created.Body, err)
	}
	missingAdmin := sessionCall(t, srv, http.MethodGet, "/admin/session/missing", "", admin, "")
	if missingAdmin.Code != http.StatusNotFound || !strings.Contains(missingAdmin.Body.String(), "Session not found") {
		t.Fatalf("admin get %d %s", missingAdmin.Code, missingAdmin.Body)
	}
	missingAPI := sessionCall(t, srv, http.MethodGet, "/api/v1/session/missing", "", user, "")
	if missingAPI.Code != http.StatusUnauthorized || !strings.Contains(missingAPI.Body.String(), "Unknown session") {
		t.Fatalf("api get %d %s", missingAPI.Code, missingAPI.Body)
	}
	enable := sessionCall(t, srv, http.MethodPut, "/api/v1/session/"+session.ID, `{"enabled":true}`, user, "")
	if enable.Code != http.StatusForbidden || !strings.Contains(enable.Body.String(), "Only administrators can enable or disable sessions") {
		t.Fatalf("update %d %s", enable.Code, enable.Body)
	}
	emptyHistory := sessionCall(t, srv, http.MethodGet, "/admin/session/"+session.ID+"/send-message-history", "", admin, "")
	if emptyHistory.Code != http.StatusOK || !strings.Contains(emptyHistory.Body.String(), `"total":0`) {
		t.Fatalf("history %d %s", emptyHistory.Code, emptyHistory.Body)
	}
	_, err := pool.Exec(context.Background(), `
		INSERT INTO wa_send_message_history (id, session_id, recipient_jid, type, created_at, updated_at)
		VALUES ($1, $2, $3, 'text', $4, $4)`,
		uuid.NewString(), session.ID, "5511999999999@s.whatsapp.net", time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	week := sessionCall(t, srv, http.MethodGet, "/api/v1/session/"+session.ID+"/send-message-history?startDate=2025-12-01T00:00:00Z&endDate=2026-01-02T00:00:00Z&granularity=week", "", user, "")
	if week.Code != http.StatusOK || !strings.Contains(week.Body.String(), `"1-2025"`) {
		t.Fatalf("week %d %s", week.Code, week.Body)
	}
	badDate := sessionCall(t, srv, http.MethodGet, "/api/v1/session/"+session.ID+"/send-message-history?startDate=yesterday&endDate=2026-01-02T00:00:00Z", "", user, "")
	if badDate.Code != http.StatusBadRequest || !strings.Contains(badDate.Body.String(), "Start and end date must be valid ISO 8601 dates") {
		t.Fatalf("date %d %s", badDate.Code, badDate.Body)
	}
	equal := sessionCall(t, srv, http.MethodGet, "/api/v1/session/"+session.ID+"/send-message-history?startDate=2026-01-01T00:00:00Z&endDate=2026-01-01T00:00:00Z", "", user, "")
	if equal.Code != http.StatusBadRequest || !strings.Contains(equal.Body.String(), "Start date must be before end date") {
		t.Fatalf("range %d %s", equal.Code, equal.Body)
	}
	missingHistory := sessionCall(t, srv, http.MethodGet, "/admin/session/missing/send-message-history", "", admin, "")
	if missingHistory.Code != http.StatusOK || !strings.Contains(missingHistory.Body.String(), `"total":0`) {
		t.Fatalf("missing history %d %s", missingHistory.Code, missingHistory.Body)
	}
	key := sessionCall(t, srv, http.MethodPost, "/api/auth/api-key/create", `{"name":"one","metadata":{"scope":"session","sessionId":"`+session.ID+`"}}`, user, "")
	if key.Code != http.StatusOK {
		t.Fatalf("key %d %s", key.Code, key.Body)
	}
	var createdKey struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal(key.Body.Bytes(), &createdKey); err != nil || createdKey.Key == "" {
		t.Fatal(key.Body)
	}
	scoped := sessionCall(t, srv, http.MethodPost, "/api/v1/session", `{"config":{}}`, nil, createdKey.Key)
	if scoped.Code != http.StatusForbidden || !strings.Contains(scoped.Body.String(), "API key is restricted to one session") {
		t.Fatalf("scoped %d %s", scoped.Code, scoped.Body)
	}
	connected := sessionCall(t, srv, http.MethodPost, "/api/v1/session/"+session.ID+"/connect", "", user, "")
	if connected.Code != http.StatusOK || !strings.Contains(connected.Body.String(), `"qrCodeBase64"`) {
		t.Fatalf("connect %d %s", connected.Code, connected.Body)
	}
	logged := sessionCall(t, srv, http.MethodPut, "/api/v1/session/"+session.ID+"/logout", "", user, "")
	if logged.Code != http.StatusOK || !strings.Contains(logged.Body.String(), "Session logged out: "+session.ID) {
		t.Fatalf("logout %d %s", logged.Code, logged.Body)
	}
	archived := sessionCall(t, srv, http.MethodPut, "/admin/session/"+session.ID+"/archive", "", admin, "")
	if archived.Code != http.StatusOK || !strings.Contains(archived.Body.String(), "Session archived: "+session.ID) {
		t.Fatalf("archive %d %s", archived.Code, archived.Body)
	}
	unarchived := sessionCall(t, srv, http.MethodPut, "/admin/session/"+session.ID+"/un-archive", "", admin, "")
	if unarchived.Code != http.StatusOK || !strings.Contains(unarchived.Body.String(), "Session un-archived: "+session.ID) {
		t.Fatalf("unarchive %d %s", unarchived.Code, unarchived.Body)
	}
	removed := sessionCall(t, srv, http.MethodDelete, "/admin/session/"+session.ID+"/remove", "", admin, "")
	if removed.Code != http.StatusOK || !strings.Contains(removed.Body.String(), "Session removed: "+session.ID) {
		t.Fatalf("remove %d %s", removed.Code, removed.Body)
	}
	gone := sessionCall(t, srv, http.MethodGet, "/admin/session/"+session.ID, "", admin, "")
	if gone.Code != http.StatusNotFound {
		t.Fatalf("gone %d %s", gone.Code, gone.Body)
	}

	adminID := accountID(t, pool, "admin@example.com")
	for i := 0; i < 20; i++ {
		if _, err := svc.Create(context.Background(), sessions.Caller{UserID: adminID, Role: "ADMIN"}, map[string]any{"config": map[string]any{}}); err != nil {
			t.Fatal(err)
		}
	}
	over := sessionCall(t, srv, http.MethodPost, "/admin/session", `{"config":{}}`, admin, "")
	if over.Code != http.StatusTooManyRequests || !strings.Contains(over.Body.String(), "Maximum 20 sessions per user") {
		t.Fatalf("quota %d %s", over.Code, over.Body)
	}
}

func sessionTestConfig() *config.Config {
	return &config.Config{
		ClientSecret: strings.Repeat("s", 32), AppURL: "http://localhost:3001",
		AllowedOrigins: []string{"http://localhost:3001"}, MediaRequestBodyBytes: 8 << 20,
	}
}

func insertAccount(t *testing.T, pool *pgxpool.Pool, email, password, role string) {
	t.Helper()
	hashed, err := auth.Hash(context.Background(), password)
	if err != nil {
		t.Fatal(err)
	}
	err = dbq.New(pool).InsertUser(context.Background(), dbq.InsertUserParams{
		ID: uuid.NewString(), Email: email, FirstName: "Ada", LastName: "Lovelace",
		PasswordHash: hashed, Role: role, Now: clock.Now(),
	})
	if err != nil {
		t.Fatal(err)
	}
}

func accountID(t *testing.T, pool *pgxpool.Pool, email string) string {
	t.Helper()
	var id string
	if err := pool.QueryRow(context.Background(), `SELECT id FROM users WHERE email = $1`, email).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func sessionSignIn(t *testing.T, srv *Server, email string) *http.Cookie {
	t.Helper()
	res := sessionCall(t, srv, http.MethodPost, "/api/auth/sign-in/email", `{"email":"`+email+`","password":"password1"}`, nil, "")
	if res.Code != http.StatusOK {
		t.Fatalf("sign-in %s %d %s", email, res.Code, res.Body)
	}
	cookies := res.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatal("no cookie")
	}
	return cookies[0]
}

func sessionCall(t *testing.T, srv *Server, method, path, body string, cookie *http.Cookie, apiKey string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if method != http.MethodGet {
		req.Header.Set("Origin", "http://localhost:3001")
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if apiKey != "" {
		req.Header.Set("X-Api-Key", apiKey)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	checkResponseSchema(t, method, path, rec)
	return rec
}

type routeEngine struct {
	mu     sync.Mutex
	status map[string]string
	qr     map[string]*string
}

func newRouteEngine() *routeEngine {
	return &routeEngine{status: map[string]string{}, qr: map[string]*string{}}
}

func (e *routeEngine) Load(_ context.Context, row wa.Row) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.status[row.ID] = "connecting"
	s := "qr"
	e.qr[row.ID] = &s
	return nil
}

func (e *routeEngine) WaitForQR(_ context.Context, id string, _ time.Duration) *string {
	return e.QRCodeBase64(id)
}

func (e *routeEngine) Connect(_ context.Context, id string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.status[id] == "open" {
		return apperr.BadRequest("Session is already connected")
	}
	e.status[id] = "connecting"
	s := "qr"
	e.qr[id] = &s
	return nil
}

func (e *routeEngine) Logout(_ context.Context, id string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if _, ok := e.status[id]; !ok {
		return apperr.BadRequest("Session not found")
	}
	delete(e.status, id)
	return nil
}

func (e *routeEngine) Unload(_ context.Context, id string, _ wa.UnloadMode) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	delete(e.status, id)
	return nil
}

func (e *routeEngine) Archive(ctx context.Context, id string, mark func(context.Context) error) error {
	if err := mark(ctx); err != nil {
		return err
	}
	return e.Unload(ctx, id, wa.UnloadDisable)
}

func (e *routeEngine) Enabled(id string) bool {
	_, ok := e.Status(id)
	return ok
}

func (e *routeEngine) Reconfigure(string, wa.Config, string) {}

func (e *routeEngine) Info(string) (wa.RuntimeInfo, bool) { return wa.RuntimeInfo{}, false }

func (e *routeEngine) QRCodeBase64(id string) *string {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.status[id] != "connecting" || e.qr[id] == nil {
		return nil
	}
	s := *e.qr[id]
	return &s
}

func (e *routeEngine) Status(id string) (string, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	status, ok := e.status[id]
	return status, ok
}

func (e *routeEngine) SyncState(string) wa.SyncState { return wa.SyncState{Status: "idle"} }

func (e *routeEngine) AcknowledgeHistorySyncError(string, string) {}

func (e *routeEngine) SubscribeConversationPresence(context.Context, string, string) (bool, error) {
	return false, nil
}

func (e *routeEngine) IsConnected(id string) bool {
	status, ok := e.Status(id)
	return ok && status == "open"
}
