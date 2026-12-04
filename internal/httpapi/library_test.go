package httpapi

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/auth"
	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
	"github.com/go-chi/chi/v5"
)

func TestLibraryRoute(t *testing.T) {
	pool := testdb.New(t)
	cfg := sessionTestConfig()
	accounts := auth.New(pool, cfg, WriteError, t.Context())
	r := chi.NewRouter()
	r.Handle("/api/auth/*", accounts)
	MountLibrary(r, accounts, newLimiter(t.Context()), chat.New(pool), cfg.ClientSecret)

	insertAccount(t, pool, "library@example.com", "password1", "USER")
	signIn := libraryCall(t, r, http.MethodPost, "/api/auth/sign-in/email", `{"email":"library@example.com","password":"password1"}`, nil)
	if signIn.Code != http.StatusOK {
		t.Fatalf("sign-in %d %s", signIn.Code, signIn.Body)
	}
	cookies := signIn.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatal("no cookie")
	}
	cookie := cookies[0]
	session := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: accountID(t, pool, "library@example.com")})

	missing := libraryCall(t, r, http.MethodGet, "/api/v1/session/missing/library", "", cookie)
	if missing.Code != http.StatusUnauthorized || !strings.Contains(missing.Body.String(), "Unknown session") {
		t.Fatalf("missing %d %s", missing.Code, missing.Body)
	}
	denied := libraryCall(t, r, http.MethodGet, "/api/v1/session/"+session.ID+"/library", "", nil)
	if denied.Code != http.StatusUnauthorized || !strings.Contains(denied.Body.String(), "Access denied") {
		t.Fatalf("denied %d %s", denied.Code, denied.Body)
	}
	empty := libraryCall(t, r, http.MethodGet, "/api/v1/session/"+session.ID+"/library", "", cookie)
	if empty.Code != http.StatusOK || !strings.Contains(empty.Body.String(), `"status":"success"`) || !strings.Contains(empty.Body.String(), `"data":[]`) || !strings.Contains(empty.Body.String(), `"count":0`) || !strings.Contains(empty.Body.String(), `"hasMore":false`) || !strings.Contains(empty.Body.String(), `"nextCursor":null`) {
		t.Fatalf("empty %d %s", empty.Code, empty.Body)
	}

	both := libraryCall(t, r, http.MethodGet, "/api/v1/session/"+session.ID+"/library?conversationId=nope&kind=nope&limit=0", "", cookie)
	uuidAt := strings.Index(both.Body.String(), "Invalid UUID")
	kindAt := strings.Index(both.Body.String(), "Invalid option")
	if both.Code != http.StatusBadRequest || uuidAt < 0 || kindAt < 0 || uuidAt > kindAt {
		t.Fatalf("both %d %s", both.Code, both.Body)
	}
	badKind := libraryCall(t, r, http.MethodGet, "/api/v1/session/"+session.ID+"/library?conversationId=00000000-0000-4000-8000-000000000099&kind=", "", cookie)
	if badKind.Code != http.StatusBadRequest || !strings.Contains(badKind.Body.String(), "invalid_value") || !strings.Contains(badKind.Body.String(), "expected one of") || strings.Contains(badKind.Body.String(), "Conversation not found") {
		t.Fatalf("kind %d %s", badKind.Code, badKind.Body)
	}
	missingChat := libraryCall(t, r, http.MethodGet, "/api/v1/session/"+session.ID+"/library?conversationId=00000000-0000-4000-8000-000000000099", "", cookie)
	if missingChat.Code != http.StatusNotFound || !strings.Contains(missingChat.Body.String(), "Conversation not found") {
		t.Fatalf("404 %d %s", missingChat.Code, missingChat.Body)
	}

	conv := "00000000-0000-4000-8000-0000000000a1"
	contact := "00000000-0000-4000-8000-0000000000b1"
	msg := "00000000-0000-4000-8000-0000000000c1"
	at := time.Date(2025, 1, 5, 0, 0, 0, 0, time.UTC)
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_contacts (id, session_id, jid, local_name, avatar_url)
		VALUES ($1, $2, '5511000000a1@s.whatsapp.net', 'Ana', 'https://cdn/ana.jpg')`, contact, session.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_conversations (id, session_id, jid, contact_id, created_at, updated_at)
		VALUES ($1, $2, '5511000000a1@s.whatsapp.net', $3, now(), now())`, conv, session.ID, contact); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_messages (id, session_id, conversation_id, message_id, type, order_at, raw_content)
		VALUES ($1, $2, $3, 'wa-lib', 'image', $4, '{}'::jsonb)`, msg, session.ID, conv, at); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_message_media (id, session_id, conversation_id, message_id, kind)
		VALUES ('00000000-0000-4000-8000-0000000000d1', $1, $2, $3, 'image')`, session.ID, conv, msg); err != nil {
		t.Fatal(err)
	}
	got := libraryCall(t, r, http.MethodGet, "/api/v1/session/"+session.ID+"/library", "", cookie)
	if got.Code != http.StatusOK || !strings.Contains(got.Body.String(), `"count":1`) || !strings.Contains(got.Body.String(), `"displayName":"Ana"`) || !strings.Contains(got.Body.String(), `"avatarUrl":"https://cdn/ana.jpg"`) || !strings.Contains(got.Body.String(), msg) {
		t.Fatalf("row %d %s", got.Code, got.Body)
	}
}

func libraryCall(t *testing.T, h http.Handler, method, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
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
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	checkResponseSchema(t, method, path, rec)
	return rec
}
