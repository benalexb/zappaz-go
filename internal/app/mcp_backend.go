package app

import (
	"context"
	"net/url"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/benalexb/zappaz-go/internal/httpapi"
	"github.com/benalexb/zappaz-go/internal/mcpserver"
	"github.com/benalexb/zappaz-go/internal/sessions"
	"github.com/benalexb/zappaz-go/internal/wa"
	"github.com/benalexb/zappaz-go/internal/waapi"
	"github.com/benalexb/zappaz-go/internal/webhooks"
)

// mcpBackend is the app surface the MCP tools call.
// Action methods live in mcp_actions.go.
type mcpBackend struct {
	sessions *sessions.Service
	hooks    *webhooks.Service
	retry    webhookRetry
	engine   *wa.Engine
	actions  httpapi.WhatsAppActions
	messages waapi.Handler
	groups   *chat.Store
	secret   string // signs the history cursors
}

// webhookRetry replays one stored delivery. *webhooks.Dispatcher implements it.
type webhookRetry interface {
	Retry(ctx context.Context, sessionID, webhookID, logID string) (webhooks.LogDTO, error)
}

// NewMCPBackend wires session, webhook and WhatsApp calls for the MCP server.
func NewMCPBackend(sessionsSvc *sessions.Service, hooks *webhooks.Service, retry webhookRetry, engine *wa.Engine, actions httpapi.WhatsAppActions, messages waapi.Handler, groups *chat.Store, secret string) mcpserver.Backend {
	return &mcpBackend{sessions: sessionsSvc, hooks: hooks, retry: retry, engine: engine, actions: actions, messages: messages, groups: groups, secret: secret}
}

// Action methods use pointer receivers, so only *mcpBackend implements the interface.
var _ mcpserver.Backend = (*mcpBackend)(nil)

// Allow reports whether userID may use the session.
// A missing row and a non-owner get the same 401. An admin may use any existing session.
func (b mcpBackend) Allow(ctx context.Context, userID, role, sessionID string) error {
	owner, found, err := b.sessions.Owner(ctx, sessionID)
	if err != nil {
		return err
	}
	if !found {
		return apperr.Unauthorized("Access denied")
	}
	if role == "ADMIN" || owner == userID {
		return nil
	}
	return apperr.Unauthorized("Access denied")
}

// Gate reports the runtime. A missing runtime is not enabled and not connected.
// A nil engine is treated as no runtime so callers are not panicked during wiring.
func (b mcpBackend) Gate(_ context.Context, sessionID string) (bool, bool, error) {
	if b.engine == nil {
		return false, false, nil
	}
	return b.engine.Enabled(sessionID), b.engine.IsConnected(sessionID), nil
}

// ListSessions returns the REST page object from sessions.List.
func (b mcpBackend) ListSessions(ctx context.Context, userID, role string, args map[string]any) (any, error) {
	values, err := queryStrings(args, "page", "pageSize", "archived")
	if err != nil {
		return nil, err
	}
	query, err := sessions.ParseList(values, values.Has)
	if err != nil {
		return nil, err
	}
	return b.sessions.List(ctx, sessions.Caller{UserID: userID, Role: role}, query)
}

// CreateSession inserts a session and returns the detail DTO.
func (b mcpBackend) CreateSession(ctx context.Context, userID, role string, data map[string]any) (any, error) {
	dto, err := b.sessions.Create(ctx, sessions.Caller{UserID: userID, Role: role}, data)
	if err != nil {
		return nil, err
	}
	return dto, nil
}

// GetSession returns one session detail DTO.
func (b mcpBackend) GetSession(ctx context.Context, _, _, sessionID string) (any, error) {
	dto, err := b.sessions.Get(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	return dto, nil
}

// UpdateSession patches a session and returns the detail DTO.
func (b mcpBackend) UpdateSession(ctx context.Context, userID, role, sessionID string, data map[string]any) (any, error) {
	dto, err := b.sessions.Update(ctx, sessions.Caller{UserID: userID, Role: role}, sessionID, data)
	if err != nil {
		return nil, err
	}
	return dto, nil
}

// DeleteSession removes the session. Success is an empty tool result.
func (b mcpBackend) DeleteSession(ctx context.Context, _, _, sessionID string) (any, error) {
	if err := b.sessions.Remove(ctx, sessionID); err != nil {
		return nil, err
	}
	return nil, nil
}

// ConnectSession starts the socket and returns the QR payload from the session service.
func (b mcpBackend) ConnectSession(ctx context.Context, _, _, sessionID string) (any, error) {
	return b.sessions.Connect(ctx, sessionID)
}

// LogoutSession unlinks the device. Success is an empty tool result.
func (b mcpBackend) LogoutSession(ctx context.Context, _, _, sessionID string) (any, error) {
	if err := b.sessions.Logout(ctx, sessionID); err != nil {
		return nil, err
	}
	return nil, nil
}

// ListWebhooks returns the REST list page. page and pageSize are strings.
func (b mcpBackend) ListWebhooks(ctx context.Context, sessionID string, args map[string]any) (any, error) {
	values, err := queryStrings(args, "page", "pageSize")
	if err != nil {
		return nil, err
	}
	page, err := b.hooks.List(ctx, sessionID, values.Get("page"), values.Get("pageSize"))
	if err != nil {
		return nil, err
	}
	return webhookPage(page), nil
}

// CreateWebhook inserts a session webhook and returns its DTO.
func (b mcpBackend) CreateWebhook(ctx context.Context, sessionID string, data map[string]any) (any, error) {
	in, err := httpapi.ParseSessionWebhookCreate(data)
	if err != nil {
		return nil, err
	}
	dto, err := b.hooks.Create(ctx, sessionID, in)
	if err != nil {
		return nil, err
	}
	return dto, nil
}

// UpdateWebhook patches a session webhook and returns its DTO.
func (b mcpBackend) UpdateWebhook(ctx context.Context, sessionID, webhookID string, data map[string]any) (any, error) {
	in, err := httpapi.ParseSessionWebhookUpdate(data)
	if err != nil {
		return nil, err
	}
	dto, err := b.hooks.Update(ctx, sessionID, webhookID, in)
	if err != nil {
		return nil, err
	}
	return dto, nil
}

// DeleteWebhook removes a session webhook. Success is an empty tool result.
func (b mcpBackend) DeleteWebhook(ctx context.Context, sessionID, webhookID string) (any, error) {
	if err := b.hooks.Delete(ctx, sessionID, webhookID); err != nil {
		return nil, err
	}
	return nil, nil
}

// ListWebhookLogs returns the REST logs page. page and pageSize are strings.
func (b mcpBackend) ListWebhookLogs(ctx context.Context, sessionID, webhookID string, args map[string]any) (any, error) {
	values, err := queryStrings(args, "event", "status", "startDate", "endDate", "page", "pageSize")
	if err != nil {
		return nil, err
	}
	query, err := httpapi.ParseWebhookLogQuery(values)
	if err != nil {
		return nil, err
	}
	page, err := b.hooks.Logs(ctx, sessionID, webhookID, query)
	if err != nil {
		return nil, err
	}
	return webhookPage(page), nil
}

// GetWebhookLog returns the bare log, as the REST log route does.
func (b mcpBackend) GetWebhookLog(ctx context.Context, sessionID, webhookID, logID string) (any, error) {
	dto, err := b.hooks.Log(ctx, sessionID, webhookID, logID)
	if err != nil {
		return nil, err
	}
	return dto, nil
}

// RetryWebhookLog returns the bare log from the retrier.
func (b mcpBackend) RetryWebhookLog(ctx context.Context, sessionID, webhookID, logID string) (any, error) {
	dto, err := b.retry.Retry(ctx, sessionID, webhookID, logID)
	if err != nil {
		return nil, err
	}
	return dto, nil
}

func queryStrings(args map[string]any, keys ...string) (url.Values, error) {
	values := url.Values{}
	for _, key := range keys {
		raw, ok := args[key]
		if !ok || raw == nil {
			continue
		}
		text, ok := raw.(string)
		if !ok {
			return nil, apperr.BadRequest("Invalid request data")
		}
		values.Set(key, text)
	}
	return values, nil
}

func webhookPage[T any](page webhooks.Page[T]) map[string]any {
	data := page.Data
	if data == nil {
		data = []T{}
	}
	return map[string]any{
		"status": "success", "data": data, "page": page.Page, "pageSize": page.PageSize, "total": page.Total,
	}
}
