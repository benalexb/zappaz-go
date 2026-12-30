package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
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
	svc, err := ai.New(pool, strings.Repeat("s", 32), doer, func(context.Context, string, string, string) ([]byte, error) { return []byte("audio"), nil })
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
	made := call(ada, http.MethodPost, "", `{"provider":"openrouter","apiKey":"`+key+`","model":"a/b","transcriptionModel":"t"}`, 201, `"status":"success"`)
	var created struct{ Data ai.Connection }
	if err := json.Unmarshal([]byte(made), &created); err != nil {
		t.Fatal(err)
	}
	one := "/" + created.Data.ID
	view := `{"id":"` + created.Data.ID + `","provider":"openrouter","baseUrl":null,"keyHint":"6789","model":"a/b","translates":true,"transcriptionModel":"t","transcribes":true,"needsKey":false}`
	call(ada, http.MethodGet, "", "", 200, `{"data":[`+view+`],"status":"success"}`)

	call(ada, http.MethodPost, one+"/test", "", 200, `{"data":{"connectionId":"`+created.Data.ID+`"},"status":"success"}`)
	accept = false
	logs := logging.Capture(t)
	call(ada, http.MethodPost, one+"/test", "", 400, `"code":"AI_KEY_REFUSED"`)
	if got := logs.String(); !strings.Contains(got, "the AI provider answered 401") || strings.Contains(got, key) {
		t.Fatalf("log: %s", got)
	}
	call(ada, http.MethodPatch, one, `{"model":"c/d"}`, 200, `"model":"c/d"`)
	call(ada, http.MethodPatch, one, `{"transcriptionModel":null}`, 200, `"transcriptionModel":null,"transcribes":false`)
	call(ada, http.MethodPatch, one, `{"transcribes":true}`, 409, `"code":"AI_NO_TRANSCRIPTION"`)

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

func TestSignInRoutes(t *testing.T) {
	pool := testdb.New(t)
	const key = "sk-or-v1-0123456789"
	answer := http.StatusBadGateway
	srv := New(sessionTestConfig(), pool, WithAI(newAI(t, pool, aiDoer(func(*http.Request) (int, string) {
		return answer, `{"key":"` + key + `"}`
	}))))
	t.Cleanup(srv.Close)
	insertAccount(t, pool, "ada@example.com", "password1", "USER")
	ada := sessionSignIn(t, srv, "ada@example.com")
	call := func(path, body string, status int, want string) string {
		t.Helper()
		res := sessionCall(t, srv, http.MethodPost, "/api/ai/openrouter"+path, body, ada, "")
		got := res.Body.String()
		if res.Code != status || !strings.Contains(got, want) || strings.Contains(got, key) || res.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("%s: %d %s %v", path, res.Code, got, res.Header())
		}
		return got
	}
	start := func() string {
		t.Helper()
		var started struct{ Data struct{ URL string } }
		if err := json.Unmarshal([]byte(call("/start", "", 200, `"status":"success"`)), &started); err != nil {
			t.Fatal(err)
		}
		address, err := url.Parse(started.Data.URL)
		if err != nil || address.Host != "openrouter.ai" || address.Query().Get("callback_url") != sessionTestConfig().AppURL+"/account/openrouter" {
			t.Fatalf("%s %v", address, err)
		}
		return address.Query().Get("state")
	}
	logs := logging.Capture(t)
	state := start()
	call("/finish", `{"code":"the-code","state":"`+state+`","model":"a/b"}`, 502, `"code":"AI_UNAVAILABLE"`)
	if got := logs.String(); !strings.Contains(got, "answered 502") || strings.Contains(got, "the-code") || strings.Contains(got, state) || strings.Contains(got, key) {
		t.Fatalf("log: %s", got)
	}
	answer = http.StatusOK
	body := `{"code":"c","state":"` + start() + `","model":"a/b","transcriptionModel":"c/d"}`
	long := strings.Repeat("c", 2001)
	for _, wrong := range []string{`{"code":"` + long + `","state":"s","model":"m"}`, `{"code":"c","state":"` + long + `","model":"m"}`, `{}`, `{"code":"","state":"s","model":"m"}`, `{"code":"c","state":"s","model":"a b"}`, `{"code":"c","state":"s","model":"m","key":"k"}`, `{"code":"c","state":"s","model":"m","transcriptionModel":"a b"}`} {
		call("/finish", wrong, 400, `"code":"VALIDATION_ERROR"`)
	}
	call("/finish", `x`, 400, `Invalid JSON`)
	call("/finish", body, 201, `"provider":"openrouter","baseUrl":null,"keyHint":"6789","model":"a/b","translates":true,"transcriptionModel":"c/d","transcribes":true`)
	call("/finish", body, 409, `"code":"AI_SIGN_IN_EXPIRED"`)
}

func TestTranslationRoutes(t *testing.T) {
	pool := testdb.New(t)
	doer := aiDoer(func(req *http.Request) (int, string) {
		if strings.HasSuffix(req.URL.Path, "/audio/transcriptions") {
			return http.StatusOK, `{"text":"bom dia"}`
		}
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
	call(ada, http.MethodGet, conversation, "/settings", "", 200, `{"data":{"translateIncoming":false,"readingLanguage":null,"translateOutgoing":false,"writingLanguage":null,"hasOriginals":false,"hasTranscripts":false},"status":"success"}`)
	call(ada, http.MethodPatch, conversation, "/settings", `{"translateIncoming":true,"readingLanguage":"en"}`, 200, `"data":{"translateIncoming":true,"readingLanguage":"en","translateOutgoing":false,"writingLanguage":null,"hasOriginals":false,"hasTranscripts":false}`)
	call(ada, http.MethodGet, conversation, "/settings", "", 200, `"data":{"translateIncoming":true,"readingLanguage":"en","translateOutgoing":false,"writingLanguage":null,"hasOriginals":false,"hasTranscripts":false}`)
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

	call(ada, http.MethodPost, conversation, "/draft", `{"language":"es","text":"olá"}`, 200, `{"data":{"text":"hello"},"status":"success"}`)
	call(ada, http.MethodPost, conversation, "/draft", `{"language":"es","text":"👍"}`, 200, `{"data":{"text":null},"status":"success"}`)
	call(root, http.MethodPost, conversation, "/draft", `{"language":"es","text":"olá"}`, 409, `"code":"AI_NOT_CONNECTED"`)
	call(ada, http.MethodPost, conversation, "/draft", `{"language":"es"}`, 400, `"path":"text"`)
	call(ada, http.MethodPost, conversation, "/draft", `x`, 400, `Invalid JSON`)
	// The longest draft in a script with three bytes for each character fits in the limit of the body.
	call(ada, http.MethodPost, conversation, "/draft", `{"language":"es","text":"`+strings.Repeat("語", 4096)+`"}`, 200, `"text":"hello"`)
	call(ada, http.MethodPost, conversation, "/draft", `{"language":"es","text":"`+strings.Repeat("a", 4097)+`"}`, 400, `"path":"text"`)

	// The answer of the fake provider is not a language.
	call(ada, http.MethodPost, conversation, "/suggested-language", "", 200, `{"data":{"language":null},"status":"success"}`)
	call(root, http.MethodPost, conversation, "/suggested-language", "", 409, `"code":"AI_NOT_CONNECTED"`)

	sent := fixtures.Message(t, pool, session, conversation).ID
	if _, err := pool.Exec(t.Context(), "UPDATE wa_messages SET text = 'hola', from_me = true WHERE id = $1", sent); err != nil {
		t.Fatal(err)
	}
	original := `{"messageId":"` + sent + `","sent":"hola","text":"olá"}`
	call(ada, http.MethodPut, conversation, "/originals/"+sent, `{"text":"olá"}`, 200, `{"data":`+original+`,"status":"success"}`)
	call(ada, http.MethodPut, conversation, "/originals/"+message, `{"text":"olá"}`, 404, `"code":"MESSAGE_NOT_FOUND"`)
	call(ada, http.MethodPut, conversation, "/originals/x", `{"text":"olá"}`, 400, `"path":"messageId"`)
	call(ada, http.MethodPut, conversation, "/originals/"+sent, `{"text":" "}`, 400, `"path":"text"`)
	call(ada, http.MethodPut, conversation, "/originals/"+sent, `x`, 400, `Invalid JSON`)
	ids := `{"messageIds":["` + sent + `","` + message + `"]}`
	call(ada, http.MethodPost, conversation, "/originals", ids, 200, `{"data":[`+original+`],"status":"success"}`)
	call(root, http.MethodPost, conversation, "/originals", ids, 200, `{"data":[],"status":"success"}`)
	call(ada, http.MethodPost, conversation, "/originals", `{}`, 400, `"path":"messageIds"`)
	call(ada, http.MethodPost, conversation, "/originals", `x`, 400, `Invalid JSON`)
	call(ada, http.MethodGet, conversation, "/settings", "", 200, `"hasOriginals":true`)

	voice := fixtures.Message(t, pool, session, conversation).ID
	if _, err := pool.Exec(t.Context(), "UPDATE wa_messages SET type = 'audio' WHERE id = $1", voice); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), "INSERT INTO wa_message_media (id, session_id, conversation_id, message_id, kind) VALUES (gen_random_uuid(), $1, $2, $3, 'audio')", session, conversation, voice); err != nil {
		t.Fatal(err)
	}
	transcript := `{"messageId":"` + voice + `","text":"bom dia"}`
	call(ada, http.MethodPost, conversation, "/transcripts/"+voice, "", 409, `"code":"AI_NO_TRANSCRIPTION"`)
	if _, err := svc.Create(t.Context(), owner, ai.NewConnection{Provider: ai.OpenRouter, APIKey: "sk-0123456789", Model: "m", TranscriptionModel: new("t")}); err != nil {
		t.Fatal(err)
	}
	call(ada, http.MethodPost, conversation, "/transcripts/"+voice, "", 200, `{"data":`+transcript+`,"status":"success"}`)
	call(ada, http.MethodPost, conversation, "/transcripts/"+message, "", 404, `"code":"MESSAGE_NOT_FOUND"`)
	call(ada, http.MethodPost, conversation, "/transcripts/x", "", 400, `"path":"messageId"`)
	ids = `{"messageIds":["` + voice + `","` + message + `"]}`
	call(ada, http.MethodPost, conversation, "/transcripts", ids, 200, `{"data":[`+transcript+`],"status":"success"}`)
	call(root, http.MethodPost, conversation, "/transcripts", ids, 200, `{"data":[],"status":"success"}`)
	call(ada, http.MethodPost, conversation, "/transcripts", `{}`, 400, `"path":"messageIds"`)
	call(ada, http.MethodPost, conversation, "/transcripts", `x`, 400, `Invalid JSON`)
	call(ada, http.MethodGet, conversation, "/settings", "", 200, `"hasTranscripts":true`)

	// A chat that the web app does not show has no settings and no translations.
	hidden := fixtures.Conversation(t, pool, fixtures.Session(t, pool, fixtures.SessionOpts{UserID: owner}).ID).ID
	for _, chatID := range []string{hidden, "00000000-0000-7000-8000-000000000000"} {
		call(ada, http.MethodGet, chatID, "/settings", "", 404, `"code":"CONVERSATION_NOT_FOUND"`)
		call(ada, http.MethodPatch, chatID, "/settings", `{"translateIncoming":true}`, 404, `"code":"CONVERSATION_NOT_FOUND"`)
		call(ada, http.MethodPost, chatID, "/translations", body, 404, `"code":"CONVERSATION_NOT_FOUND"`)
		call(ada, http.MethodPost, chatID, "/draft", `{"language":"es","text":"olá"}`, 404, `"code":"CONVERSATION_NOT_FOUND"`)
		call(ada, http.MethodPost, chatID, "/suggested-language", "", 404, `"code":"CONVERSATION_NOT_FOUND"`)
		call(ada, http.MethodPost, chatID, "/transcripts", ids, 404, `"code":"CONVERSATION_NOT_FOUND"`)
		call(ada, http.MethodPost, chatID, "/transcripts/"+voice, "", 404, `"code":"CONVERSATION_NOT_FOUND"`)
		call(ada, http.MethodPost, chatID, "/originals", ids, 404, `"code":"CONVERSATION_NOT_FOUND"`)
		call(ada, http.MethodPut, chatID, "/originals/"+sent, `{"text":"olá"}`, 404, `"code":"CONVERSATION_NOT_FOUND"`)
	}
	call(ada, http.MethodGet, "x", "/settings", "", 400, `"path":"conversationId"`)
}
