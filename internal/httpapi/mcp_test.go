package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/benalexb/zappaz-go/internal/mcpserver"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
)

func TestMCPRouteMounted(t *testing.T) {
	pool := testdb.New(t)
	srv := New(sessionTestConfig(), pool, WithMCP(mcpStub{}))
	t.Cleanup(srv.Close)
	req := httptest.NewRequest(http.MethodPost, "http://localhost:3001/mcp", strings.NewReader("{}"))
	req.Header.Set("Origin", "http://localhost:3001")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code == http.StatusNotFound {
		t.Fatalf("mcp route is not mounted: %d %s", rec.Code, rec.Body)
	}
	want := `Bearer resource_metadata="http://localhost:3001/.well-known/oauth-protected-resource/mcp"`
	if rec.Code != http.StatusUnauthorized || rec.Header().Get("WWW-Authenticate") != want {
		t.Fatalf("anon %d %v %s", rec.Code, rec.Header(), rec.Body)
	}
}

// Claude on the web sends x-api-key and no x-zappaz header, so the key has to be enough.
func TestMCPSessionKeyAlone(t *testing.T) {
	pool := testdb.New(t)
	srv := New(sessionTestConfig(), pool, WithMCP(mcpStub{}))
	t.Cleanup(srv.Close)
	list := func(key, origin string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "http://localhost:3001/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/list"}`))
		req.Header.Set("X-Api-Key", key)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}
	exec := func(sql string, args ...any) {
		t.Helper()
		if _, err := pool.Exec(t.Context(), sql, args...); err != nil {
			t.Fatal(err)
		}
	}
	refused := func(key string, status int, message string) {
		t.Helper()
		if rec := list(key, ""); rec.Code != status || !strings.Contains(rec.Body.String(), `"`+message+`"`) {
			t.Fatalf("status %d body %s, want %d %q", rec.Code, rec.Body, status, message)
		}
	}
	owner := fixtures.User(t, pool, fixtures.UserOpts{})
	session := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: owner.ID})
	key := fixtures.APIKey(t, pool, owner.ID)
	refused("", http.StatusUnauthorized, "Invalid API key")
	refused(key.Plaintext, http.StatusBadRequest, "Send x-zappaz-preset, or use an API key restricted to one session")

	exec("UPDATE api_keys SET scope = 'session', scope_session_id = $2, request_count = 0, last_request = NULL WHERE id = $1", key.ID, session.ID)
	for _, origin := range []string{"", "https://claude.ai", "https://chatgpt.com"} {
		rec := list(key.Plaintext, origin)
		body := rec.Body.String()
		if rec.Code != http.StatusOK || !strings.Contains(body, `"name":"send_text_message"`) || strings.Contains(body, `"name":"list_sessions"`) {
			t.Fatalf("origin %q: %d %s", origin, rec.Code, body)
		}
		if got := rec.Header().Get("Access-Control-Allow-Origin"); got != "" {
			t.Fatalf("CORS allows %q", got)
		}
	}
	var count int
	if err := pool.QueryRow(t.Context(), "SELECT request_count FROM api_keys WHERE id = $1", key.ID).Scan(&count); err != nil || count != 3 {
		t.Fatalf("3 requests counted %d times: %v", count, err)
	}

	stranger := fixtures.User(t, pool, fixtures.UserOpts{})
	exec("UPDATE wa_sessions SET user_id = $2 WHERE id = $1", session.ID, stranger.ID)
	refused(key.Plaintext, http.StatusUnauthorized, "Access denied")
	exec("UPDATE wa_sessions SET user_id = $2 WHERE id = $1", session.ID, owner.ID)
	exec("UPDATE users SET banned = true WHERE id = $1", owner.ID)
	refused(key.Plaintext, http.StatusUnauthorized, "Access denied")
	exec("UPDATE users SET banned = false WHERE id = $1", owner.ID)
	exec("UPDATE api_keys SET expires_at = '2020-01-01' WHERE id = $1", key.ID)
	refused(key.Plaintext, http.StatusUnauthorized, "Invalid or expired API key")
	exec("UPDATE api_keys SET expires_at = NULL WHERE id = $1", key.ID)
	exec("DELETE FROM wa_sessions WHERE id = $1", session.ID)
	refused(key.Plaintext, http.StatusUnauthorized, "Access denied")
}

// mcpStub lists the tools. No test here calls one.
type mcpStub struct{}

func (mcpStub) Allow(context.Context, string, string, string) error { return nil }
func (mcpStub) Gate(context.Context, string) (bool, bool, error)    { return false, false, nil }
func (mcpStub) ListSessions(context.Context, string, string, map[string]any) (any, error) {
	return nil, nil
}
func (mcpStub) CreateSession(context.Context, string, string, map[string]any) (any, error) {
	return nil, nil
}
func (mcpStub) GetSession(context.Context, string, string, string) (any, error) { return nil, nil }
func (mcpStub) UpdateSession(context.Context, string, string, string, map[string]any) (any, error) {
	return nil, nil
}
func (mcpStub) DeleteSession(context.Context, string, string, string) (any, error) {
	return nil, nil
}
func (mcpStub) ConnectSession(context.Context, string, string, string) (any, error) {
	return nil, nil
}
func (mcpStub) LogoutSession(context.Context, string, string, string) (any, error) {
	return nil, nil
}
func (mcpStub) ListWebhooks(context.Context, string, map[string]any) (any, error) {
	return nil, nil
}
func (mcpStub) CreateWebhook(context.Context, string, map[string]any) (any, error) {
	return nil, nil
}
func (mcpStub) ListWebhookLogs(context.Context, string, string, map[string]any) (any, error) {
	return nil, nil
}
func (mcpStub) GetWebhookLog(context.Context, string, string, string) (any, error) {
	return nil, nil
}
func (mcpStub) RetryWebhookLog(context.Context, string, string, string) (any, error) {
	return nil, nil
}
func (mcpStub) UpdateWebhook(context.Context, string, string, map[string]any) (any, error) {
	return nil, nil
}
func (mcpStub) DeleteWebhook(context.Context, string, string) (any, error) { return nil, nil }
func (mcpStub) SendMessage(context.Context, string, string, map[string]any) (any, error) {
	return nil, nil
}
func (mcpStub) CreateMediaUpload(context.Context, string, string, int64) (any, error) {
	return nil, nil
}
func (mcpStub) DeleteMessage(context.Context, string, string) (any, error) { return nil, nil }
func (mcpStub) EditMessage(context.Context, string, string, map[string]any) (any, error) {
	return nil, nil
}
func (mcpStub) ListConversations(context.Context, string, string, string, int, string) (any, error) {
	return nil, nil
}
func (mcpStub) SearchMessages(context.Context, string, map[string]any) (any, error) { return nil, nil }
func (mcpStub) GetMessageMedia(context.Context, string, string, string) (any, error) {
	return nil, nil
}
func (mcpStub) TranscribeVoiceMessage(context.Context, string, string, string, string) (any, error) {
	return nil, nil
}

func (mcpStub) CreateMediaDownload(context.Context, string, string, string) (any, error) {
	return nil, nil
}
func (mcpStub) SendReaction(context.Context, string, string, string, string) (any, error) {
	return nil, nil
}
func (mcpStub) FetchOlderMessages(context.Context, string, string) (any, error) { return nil, nil }
func (mcpStub) MarkConversation(context.Context, string, string, bool) (any, error) {
	return nil, nil
}
func (mcpStub) ListLabels(context.Context, string) (any, error) { return nil, nil }
func (mcpStub) SetConversationLabels(context.Context, string, string, []string) (any, error) {
	return nil, nil
}
func (mcpStub) ListContacts(context.Context, string, string, int, string) (any, error) {
	return nil, nil
}
func (mcpStub) SaveContact(context.Context, string, map[string]any) (any, error) { return nil, nil }
func (mcpStub) ListMessages(context.Context, string, string, int, string, string) (any, error) {
	return nil, nil
}
func (mcpStub) ListGroups(context.Context, string) (any, error) { return nil, nil }
func (mcpStub) GroupParticipants(context.Context, string, string) (any, error) {
	return nil, nil
}
func (mcpStub) ListGroupMessages(context.Context, string, string, int, string, string) (any, error) {
	return nil, nil
}
func (mcpStub) CreateGroup(context.Context, string, map[string]any) (any, error) {
	return nil, nil
}
func (mcpStub) UpdateGroup(context.Context, string, string, map[string]any) (any, error) {
	return nil, nil
}
func (mcpStub) ChangeParticipants(context.Context, string, string, string, []string) (any, error) {
	return nil, nil
}
func (mcpStub) SendGroupInvite(context.Context, string, string, map[string]any) (any, error) {
	return nil, nil
}
func (mcpStub) UpdateGroupPicture(context.Context, string, map[string]any) (any, error) {
	return nil, nil
}
func (mcpStub) GetDisplayPicture(context.Context, string, string) (any, error) { return nil, nil }
func (mcpStub) UpdateDisplayPicture(context.Context, string, map[string]any) (any, error) {
	return nil, nil
}
func (mcpStub) UpdateProfileStatus(context.Context, string, string) (any, error) { return nil, nil }
func (mcpStub) UpdateProfileName(context.Context, string, string) (any, error)   { return nil, nil }
func (mcpStub) IsOnWhatsApp(context.Context, string, string) (any, error)        { return nil, nil }
func (mcpStub) GetAbout(context.Context, string, string) (any, error)            { return nil, nil }
func (mcpStub) BlockContact(context.Context, string, string) (any, error)        { return nil, nil }
func (mcpStub) UnblockContact(context.Context, string, string) (any, error)      { return nil, nil }

var _ mcpserver.Backend = mcpStub{}
