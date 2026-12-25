package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/benalexb/zappaz-go/internal/mcpserver"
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
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Invalid MCP preset") {
		t.Fatalf("anon %d %s", rec.Code, rec.Body)
	}
}

// mcpStub exists so the route can be mounted. The preset guard rejects this test before any method runs.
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
func (mcpStub) DeleteMessage(context.Context, string, string) (any, error) { return nil, nil }
func (mcpStub) EditMessage(context.Context, string, string, map[string]any) (any, error) {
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
