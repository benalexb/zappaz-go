package mcpserver

import (
	"context"

	"github.com/benalexb/zappaz-go/internal/apperr"
)

func init() {
	sessionTools["list_sessions"] = listSessions
	sessionTools["create_session"] = createSession
	sessionTools["get_session"] = getSession
	sessionTools["update_session"] = updateSession
	sessionTools["delete_session"] = deleteSession
	sessionTools["connect_session"] = connectSession
	sessionTools["logout_session"] = logoutSession
	sessionTools["get_webhooks"] = listWebhooks
	sessionTools["create_webhook"] = createWebhook
	sessionTools["get_webhook_logs"] = listWebhookLogs
	sessionTools["get_webhook_log"] = getWebhookLog
	sessionTools["retry_webhook_log"] = retryWebhookLog
	sessionTools["update_webhook"] = updateWebhook
	sessionTools["delete_webhook"] = deleteWebhook
}

func callerUser(ctx context.Context) (string, string, error) {
	state := accessFrom(ctx)
	if state == nil || state.user == nil || state.user.User.ID == "" {
		return "", "", apperr.Unauthorized("Access denied")
	}
	return state.user.User.ID, state.user.User.Role, nil
}

func listSessions(ctx context.Context, b Backend, _ string, args map[string]any) (any, error) {
	userID, role, err := callerUser(ctx)
	if err != nil {
		return nil, err
	}
	return b.ListSessions(ctx, userID, role, args)
}

func createSession(ctx context.Context, b Backend, _ string, args map[string]any) (any, error) {
	userID, role, err := callerUser(ctx)
	if err != nil {
		return nil, err
	}
	data, err := nestedObject(args)
	if err != nil {
		return nil, err
	}
	return b.CreateSession(ctx, userID, role, data)
}

func getSession(ctx context.Context, b Backend, sessionID string, _ map[string]any) (any, error) {
	userID, role, err := callerUser(ctx)
	if err != nil {
		return nil, err
	}
	return b.GetSession(ctx, userID, role, sessionID)
}

func updateSession(ctx context.Context, b Backend, sessionID string, args map[string]any) (any, error) {
	userID, role, err := callerUser(ctx)
	if err != nil {
		return nil, err
	}
	data, err := nestedObject(args)
	if err != nil {
		return nil, err
	}
	return b.UpdateSession(ctx, userID, role, sessionID, data)
}

func deleteSession(ctx context.Context, b Backend, sessionID string, _ map[string]any) (any, error) {
	userID, role, err := callerUser(ctx)
	if err != nil {
		return nil, err
	}
	return b.DeleteSession(ctx, userID, role, sessionID)
}

func connectSession(ctx context.Context, b Backend, sessionID string, _ map[string]any) (any, error) {
	userID, role, err := callerUser(ctx)
	if err != nil {
		return nil, err
	}
	return b.ConnectSession(ctx, userID, role, sessionID)
}

func logoutSession(ctx context.Context, b Backend, sessionID string, _ map[string]any) (any, error) {
	userID, role, err := callerUser(ctx)
	if err != nil {
		return nil, err
	}
	return b.LogoutSession(ctx, userID, role, sessionID)
}

func listWebhooks(ctx context.Context, b Backend, sessionID string, args map[string]any) (any, error) {
	return b.ListWebhooks(ctx, sessionID, args)
}

func createWebhook(ctx context.Context, b Backend, sessionID string, args map[string]any) (any, error) {
	data, err := nestedObject(args)
	if err != nil {
		return nil, err
	}
	return b.CreateWebhook(ctx, sessionID, data)
}

func listWebhookLogs(ctx context.Context, b Backend, sessionID string, args map[string]any) (any, error) {
	webhookID, err := argString(args, "webhookId")
	if err != nil {
		return nil, err
	}
	return b.ListWebhookLogs(ctx, sessionID, webhookID, dropKeys(args, "webhookId"))
}

func getWebhookLog(ctx context.Context, b Backend, sessionID string, args map[string]any) (any, error) {
	webhookID, err := argString(args, "webhookId")
	if err != nil {
		return nil, err
	}
	logID, err := argString(args, "logId")
	if err != nil {
		return nil, err
	}
	return b.GetWebhookLog(ctx, sessionID, webhookID, logID)
}

func retryWebhookLog(ctx context.Context, b Backend, sessionID string, args map[string]any) (any, error) {
	webhookID, err := argString(args, "webhookId")
	if err != nil {
		return nil, err
	}
	logID, err := argString(args, "logId")
	if err != nil {
		return nil, err
	}
	return b.RetryWebhookLog(ctx, sessionID, webhookID, logID)
}

func updateWebhook(ctx context.Context, b Backend, sessionID string, args map[string]any) (any, error) {
	webhookID, err := argString(args, "webhookId")
	if err != nil {
		return nil, err
	}
	data, err := nestedObject(args)
	if err != nil {
		return nil, err
	}
	return b.UpdateWebhook(ctx, sessionID, webhookID, data)
}

func deleteWebhook(ctx context.Context, b Backend, sessionID string, args map[string]any) (any, error) {
	webhookID, err := argString(args, "webhookId")
	if err != nil {
		return nil, err
	}
	return b.DeleteWebhook(ctx, sessionID, webhookID)
}

func nestedObject(args map[string]any) (map[string]any, error) {
	raw, ok := args["data"]
	if !ok || raw == nil {
		return nil, apperr.BadRequest("Invalid request data")
	}
	data, ok := raw.(map[string]any)
	if !ok {
		return nil, apperr.BadRequest("Invalid request data")
	}
	return data, nil
}

func argString(args map[string]any, key string) (string, error) {
	raw, ok := args[key]
	if !ok || raw == nil {
		return "", apperr.BadRequest("Invalid request data")
	}
	value, ok := raw.(string)
	if !ok {
		return "", apperr.BadRequest("Invalid request data")
	}
	return value, nil
}

func dropKeys(args map[string]any, keys ...string) map[string]any {
	skip := make(map[string]struct{}, len(keys))
	for _, key := range keys {
		skip[key] = struct{}{}
	}
	out := make(map[string]any, len(args))
	for key, val := range args {
		if _, drop := skip[key]; drop {
			continue
		}
		out[key] = val
	}
	return out
}
