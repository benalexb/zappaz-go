package httpapi

import (
	"context"
	"encoding/json"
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

func TestAPIMessageRoutes(t *testing.T) {
	pool := testdb.New(t)
	cfg := sessionTestConfig()
	ctx, cancel := context.WithCancel(context.Background())
	accounts := auth.New(pool, cfg, WriteError, ctx)
	lim := newLimiter(ctx)
	r := chi.NewRouter()
	r.Handle("/api/auth/*", accounts)
	MountAPIMessages(r, accounts, lim, chat.New(pool), cfg.ClientSecret)
	srv := &Server{handler: stripSlash(r), stop: cancel}
	t.Cleanup(srv.Close)

	insertAccount(t, pool, "api-msg@example.com", "password1", "USER")
	cookie := sessionSignIn(t, srv, "api-msg@example.com")
	session := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: accountID(t, pool, "api-msg@example.com")})
	base := "/api/v1/session/" + session.ID

	missing := sessionCall(t, srv, http.MethodGet, "/api/v1/session/missing/messages", "", nil, "")
	if missing.Code != http.StatusUnauthorized || !strings.Contains(missing.Body.String(), "Unknown session") {
		t.Fatalf("missing session %d %s", missing.Code, missing.Body)
	}
	badPhone := sessionCall(t, srv, http.MethodGet, base+"/messages?phoneNumber=abc", "", cookie, "")
	requireRouteIssue(t, badPhone, "phoneNumber", "invalid_format", `Invalid string: must match pattern /^\d{1,15}$/`)
	badLID := sessionCall(t, srv, http.MethodGet, base+"/messages?lid=nope", "", cookie, "")
	requireRouteIssue(t, badLID, "lid", "invalid_format", `Invalid string: must match pattern /^\d+@lid$/`)
	badJID := sessionCall(t, srv, http.MethodGet, base+"/messages?jid=abc@g.us", "", cookie, "")
	requireRouteIssue(t, badJID, "jid", "invalid_format", `Invalid string: must match pattern /^\d+@(s\.whatsapp\.net|lid)$/`)
	badConv := sessionCall(t, srv, http.MethodGet, base+"/messages?conversationId=nope", "", cookie, "")
	requireRouteIssue(t, badConv, "conversationId", "invalid_format", "Invalid UUID")
	both := sessionCall(t, srv, http.MethodGet, base+"/messages?before=a&after=b", "", cookie, "")
	requireRouteIssue(t, both, "", "custom", "before and after are mutually exclusive")
	noFilter := sessionCall(t, srv, http.MethodGet, base+"/messages/wa-1", "", cookie, "")
	requireRouteIssue(t, noFilter, "", "custom", "At least one conversation filter is required")
	tooBig := sessionCall(t, srv, http.MethodGet, base+"/messages/"+strings.Repeat("a", 129)+"?phoneNumber=abc", "", cookie, "")
	requireRouteIssue(t, tooBig, "messageId", "too_big", "Too big: expected string to have <=128 characters")
	if strings.Contains(tooBig.Body.String(), "phoneNumber") {
		t.Fatalf("params should fail before the query: %s", tooBig.Body)
	}
	notFound := sessionCall(t, srv, http.MethodGet, base+"/messages/missing?phoneNumber=5511900000001", "", cookie, "")
	if notFound.Code != http.StatusNotFound || !strings.Contains(notFound.Body.String(), "Message not found") {
		t.Fatalf("404 %d %s", notFound.Code, notFound.Body)
	}
	empty := sessionCall(t, srv, http.MethodGet, base+"/messages?phoneNumber=1", "", cookie, "")
	if empty.Code != http.StatusOK || !strings.Contains(empty.Body.String(), `"data":[]`) || !strings.Contains(empty.Body.String(), `"hasMore":false`) || !strings.Contains(empty.Body.String(), `"nextCursor":null`) || !strings.Contains(empty.Body.String(), `"first":null`) || !strings.Contains(empty.Body.String(), `"last":null`) {
		t.Fatalf("empty %d %s", empty.Code, empty.Body)
	}

	at := time.Date(2026, 3, 1, 0, 0, 1, 0, time.UTC)
	conv := "01900000-0000-7000-8000-0000000000c1"
	row := "01900000-0000-7000-8000-0000000000e1"
	contact := "01900000-0000-7000-8000-0000000000a1"
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_contacts (id, session_id, jid, phone_number, lid, created_at, updated_at)
		VALUES ($1, $2, '1000000000001@lid', '5511900000001', '1000000000001@lid', $3, $3)`, contact, session.ID, at); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_conversations (id, session_id, contact_id, jid, created_at, updated_at)
		VALUES ($1, $2, $3, '1000000000001@lid', $4, $4)`, conv, session.ID, contact, at); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_messages (id, session_id, conversation_id, message_id, text, order_at, raw_content)
		VALUES ($1, $2, $3, 'wa-1', 'oi', $4, '{}'::jsonb)`, row, session.ID, conv, at); err != nil {
		t.Fatal(err)
	}
	ok := sessionCall(t, srv, http.MethodGet, base+"/messages?phoneNumber=5511900000001", "", cookie, "")
	if ok.Code != http.StatusOK || !strings.Contains(ok.Body.String(), `"status":"success"`) || !strings.Contains(ok.Body.String(), `"text":"oi"`) || !strings.Contains(ok.Body.String(), `"messageId":"wa-1"`) || !strings.Contains(ok.Body.String(), `"hasMore":false`) {
		t.Fatalf("list %d %s", ok.Code, ok.Body)
	}
	byID := sessionCall(t, srv, http.MethodGet, base+"/messages/wa-1?phoneNumber=5511900000001", "", cookie, "")
	if byID.Code != http.StatusOK || !strings.Contains(byID.Body.String(), `"messageId":"wa-1"`) || !strings.Contains(byID.Body.String(), `"text":"oi"`) {
		t.Fatalf("one %d %s", byID.Code, byID.Body)
	}
	rowLookup := sessionCall(t, srv, http.MethodGet, base+"/messages/"+row+"?phoneNumber=5511900000001", "", cookie, "")
	if rowLookup.Code != http.StatusNotFound || !strings.Contains(rowLookup.Body.String(), "Message not found") {
		t.Fatalf("row id %d %s", rowLookup.Code, rowLookup.Body)
	}
}

func requireRouteIssue(t *testing.T, res *httptest.ResponseRecorder, path, code, message string) {
	t.Helper()
	if res.Code != http.StatusBadRequest {
		t.Fatalf("%d %s", res.Code, res.Body)
	}
	var body struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
			Issues  []struct {
				Path    string `json:"path"`
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"issues"`
		} `json:"error"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Error.Code != "VALIDATION_ERROR" || body.Error.Message != "Invalid request data" || len(body.Error.Issues) != 1 {
		t.Fatalf("%s", res.Body)
	}
	issue := body.Error.Issues[0]
	if issue.Path != path || issue.Code != code || issue.Message != message {
		t.Fatalf("%#v", issue)
	}
}
