package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/benalexb/zappaz-go/internal/ai"
	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/benalexb/zappaz-go/internal/logging"
	"github.com/benalexb/zappaz-go/internal/outbound"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
	"github.com/jackc/pgx/v5/pgxpool"
)

type aiDoer func(*http.Request) (int, string)

func (f aiDoer) Do(_ context.Context, req *http.Request, _ int64) (*outbound.Response, error) {
	status, body := f(req)
	return &outbound.Response{Status: status, Body: []byte(body)}, nil
}

func newAI(t *testing.T, pool *pgxpool.Pool, doer ai.Doer) *ai.Service {
	t.Helper()
	svc, err := ai.New(pool, strings.Repeat("s", 32), doer)
	if err != nil {
		t.Fatal(err)
	}
	return svc
}

func TestAIConnectionRoutes(t *testing.T) {
	pool := testdb.New(t)
	const key = "sk-or-v1-0123456789"
	accept := true
	doer := aiDoer(func(req *http.Request) (int, string) {
		if !accept || req.Header.Get("Authorization") != "Bearer "+key {
			return http.StatusUnauthorized, `{"error":{"message":"` + key + `","code":401}}`
		}
		return http.StatusOK, `{"choices":[{"finish_reason":"stop","message":{"content":"OK"}}]}`
	})
	srv := New(sessionTestConfig(), pool, WithAI(newAI(t, pool, doer)))
	t.Cleanup(srv.Close)
	insertAccount(t, pool, "ada@example.com", "password1", "USER")
	insertAccount(t, pool, "root@example.com", "password1", "ADMIN")
	ada, root := sessionSignIn(t, srv, "ada@example.com"), sessionSignIn(t, srv, "root@example.com")

	call := func(cookie *http.Cookie, method, path, body string, status int, want string) string {
		t.Helper()
		res := sessionCall(t, srv, method, "/api/ai/connections"+path, body, cookie, "")
		got := strings.TrimSpace(res.Body.String())
		if res.Code != status || !strings.Contains(got, want) {
			t.Fatalf("%s %s: %d %s", method, path, res.Code, got)
		}
		if strings.Contains(got, key) {
			t.Fatalf("%s %s shows the key: %s", method, path, got)
		}
		if res.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("%s %s: %v", method, path, res.Header())
		}
		return got
	}
	call(ada, http.MethodGet, "", "", 200, `{"data":[],"status":"success"}`)
	made := call(ada, http.MethodPost, "", `{"provider":"openrouter","apiKey":"`+key+`","model":"a/b"}`, 201, `"status":"success"`)
	var created struct{ Data ai.Connection }
	if err := json.Unmarshal([]byte(made), &created); err != nil {
		t.Fatal(err)
	}
	one := "/" + created.Data.ID
	view := `{"id":"` + created.Data.ID + `","provider":"openrouter","baseUrl":null,"keyHint":"6789","model":"a/b","translates":true,"needsKey":false}`
	call(ada, http.MethodGet, "", "", 200, `{"data":[`+view+`],"status":"success"}`)

	call(ada, http.MethodPost, one+"/test", "", 200, `{"data":{"connectionId":"`+created.Data.ID+`"},"status":"success"}`)
	accept = false
	logs := logging.Capture(t)
	call(ada, http.MethodPost, one+"/test", "", 400, `"code":"AI_KEY_REFUSED"`)
	if got := logs.String(); !strings.Contains(got, "the AI provider answered 401") || strings.Contains(got, key) {
		t.Fatalf("log: %s", got)
	}
	call(ada, http.MethodPatch, one, `{"model":"c/d"}`, 200, `"model":"c/d"`)

	call(ada, http.MethodPost, "", `{"provider":"openrouter"}`, 400, `"code":"VALIDATION_ERROR"`)
	call(ada, http.MethodPost, "", `[]`, 400, `Invalid JSON`)
	call(ada, http.MethodPatch, one, `{}`, 400, `"code":"VALIDATION_ERROR"`)
	call(ada, http.MethodPatch, one, `x`, 400, `Invalid JSON`)
	call(ada, http.MethodPost, "", `{"apiKey":"`+strings.Repeat("k", 16*1024)+`"}`, 413, `"code":"PAYLOAD_TOO_LARGE"`)
	for method, path := range map[string]string{http.MethodPatch: "/x", http.MethodDelete: "/x", http.MethodPost: "/x/test"} {
		call(ada, method, path, `{"model":"m"}`, 400, `"path":"connectionId"`)
	}

	// An administrator does not see or change the connection of somebody else.
	call(root, http.MethodGet, "", "", 200, `"data":[]`)
	call(root, http.MethodPatch, one, `{"model":"m"}`, 404, `"code":"AI_CONNECTION_NOT_FOUND"`)
	call(root, http.MethodPost, one+"/test", "", 404, `"code":"AI_CONNECTION_NOT_FOUND"`)
	call(root, http.MethodDelete, one, "", 404, `"code":"AI_CONNECTION_NOT_FOUND"`)

	call(ada, http.MethodDelete, one, "", 200, `"connectionId":"`+created.Data.ID+`"`)
	call(ada, http.MethodGet, "", "", 200, `"data":[]`)
}

func TestTranslationRoutes(t *testing.T) {
	pool := testdb.New(t)
	doer := aiDoer(func(*http.Request) (int, string) {
		return http.StatusOK, `{"choices":[{"finish_reason":"stop","message":{"content":"[{\"id\":1,\"text\":\"hello\"}]"}}]}`
	})
	svc := newAI(t, pool, doer)
	srv := New(sessionTestConfig(), pool, WithAI(svc), WithChat(chat.New(pool)))
	t.Cleanup(srv.Close)
	insertAccount(t, pool, "ada@example.com", "password1", "USER")
	insertAccount(t, pool, "root@example.com", "password1", "ADMIN")
	ada, root := sessionSignIn(t, srv, "ada@example.com"), sessionSignIn(t, srv, "root@example.com")
	owner := accountID(t, pool, "ada@example.com")
	session := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: owner}).ID
	conversation := fixtures.Conversation(t, pool, session).ID
	message := fixtures.Message(t, pool, session, conversation).ID
	if _, err := pool.Exec(t.Context(), "UPDATE wa_messages SET text = 'olá' WHERE id = $1", message); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Create(t.Context(), owner, ai.NewConnection{Provider: ai.OpenAI, APIKey: "sk-0123456789", Model: "m"}); err != nil {
		t.Fatal(err)
	}
	call := func(cookie *http.Cookie, method, chatID, path, body string, status int, want string) {
		t.Helper()
		res := sessionCall(t, srv, method, "/api/ai/session/"+session+"/conversations/"+chatID+path, body, cookie, "")
		if got := strings.TrimSpace(res.Body.String()); res.Code != status || !strings.Contains(got, want) {
			t.Fatalf("%s %s: %d %s", method, path, res.Code, got)
		}
	}
	call(ada, http.MethodGet, conversation, "/settings", "", 200, `{"data":{"translateIncoming":false,"readingLanguage":null},"status":"success"}`)
	call(ada, http.MethodPatch, conversation, "/settings", `{"translateIncoming":true,"readingLanguage":"en"}`, 200, `"data":{"translateIncoming":true,"readingLanguage":"en"}`)
	call(ada, http.MethodGet, conversation, "/settings", "", 200, `"data":{"translateIncoming":true,"readingLanguage":"en"}`)
	call(root, http.MethodGet, conversation, "/settings", "", 200, `"translateIncoming":false`)
	call(ada, http.MethodPatch, conversation, "/settings", `{}`, 400, `"code":"VALIDATION_ERROR"`)
	call(ada, http.MethodPatch, conversation, "/settings", `x`, 400, `Invalid JSON`)

	body := `{"language":"en","messageIds":["` + message + `"]}`
	call(ada, http.MethodPost, conversation, "/translations", body, 200,
		`{"data":{"translations":[{"messageId":"`+message+`","source":"olá","text":"hello"}],"failures":[]},"status":"success"}`)
	call(root, http.MethodPost, conversation, "/translations", body, 200,
		`{"data":{"translations":[],"failures":[{"messageId":"`+message+`","code":"AI_NOT_CONNECTED"}]},"status":"success"}`)
	call(ada, http.MethodPost, conversation, "/translations", `{"language":"en"}`, 400, `"code":"VALIDATION_ERROR"`)
	call(ada, http.MethodPost, conversation, "/translations", `x`, 400, `Invalid JSON`)

	// A chat that the web app does not show has no settings and no translations.
	hidden := fixtures.Conversation(t, pool, fixtures.Session(t, pool, fixtures.SessionOpts{UserID: owner}).ID).ID
	for _, chatID := range []string{hidden, "00000000-0000-7000-8000-000000000000"} {
		call(ada, http.MethodGet, chatID, "/settings", "", 404, `"code":"CONVERSATION_NOT_FOUND"`)
		call(ada, http.MethodPatch, chatID, "/settings", `{"translateIncoming":true}`, 404, `"code":"CONVERSATION_NOT_FOUND"`)
		call(ada, http.MethodPost, chatID, "/translations", body, 404, `"code":"CONVERSATION_NOT_FOUND"`)
	}
	call(ada, http.MethodGet, "x", "/settings", "", 400, `"path":"conversationId"`)
}
