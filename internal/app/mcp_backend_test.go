package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/benalexb/zappaz-go/internal/sessions"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
	"github.com/benalexb/zappaz-go/internal/wa"
	"github.com/benalexb/zappaz-go/internal/waapi"
	"github.com/benalexb/zappaz-go/internal/webhooks"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestMCPAllow(t *testing.T) {
	pool := testdb.New(t)
	ctx := t.Context()
	owner := fixtures.User(t, pool, fixtures.UserOpts{})
	other := fixtures.User(t, pool, fixtures.UserOpts{})
	session := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: owner.ID})
	orphan := fixtures.Session(t, pool, fixtures.SessionOpts{})
	svc := sessionsService(t, pool)
	b := NewMCPBackend(svc, nil, nil, nil, nil, waapi.Handler{})

	if err := b.Allow(ctx, owner.ID, "USER", session.ID); err != nil {
		t.Fatal(err)
	}
	if err := b.Allow(ctx, other.ID, "ADMIN", session.ID); err != nil {
		t.Fatal(err)
	}
	if err := b.Allow(ctx, other.ID, "ADMIN", orphan.ID); err != nil {
		t.Fatal(err)
	}
	mustApp(t, b.Allow(ctx, other.ID, "USER", session.ID), http.StatusUnauthorized, "Access denied")
	mustApp(t, b.Allow(ctx, owner.ID, "USER", orphan.ID), http.StatusUnauthorized, "Access denied")
	mustApp(t, b.Allow(ctx, owner.ID, "ADMIN", "missing"), http.StatusUnauthorized, "Access denied")
	mustApp(t, b.Allow(ctx, owner.ID, "USER", "missing"), http.StatusUnauthorized, "Access denied")
	mustApp(t, b.Allow(ctx, other.ID, "", session.ID), http.StatusUnauthorized, "Access denied")
}

func TestMCPSessions(t *testing.T) {
	pool := testdb.New(t)
	ctx := t.Context()
	owner := fixtures.User(t, pool, fixtures.UserOpts{})
	other := fixtures.User(t, pool, fixtures.UserOpts{})
	svc := sessionsService(t, pool)
	b := NewMCPBackend(svc, nil, nil, nil, nil, waapi.Handler{})

	_, err := b.CreateSession(ctx, owner.ID, "USER", map[string]any{
		"enabled": false, "config": map[string]any{},
	})
	mustApp(t, err, http.StatusForbidden, "Only administrators can disable sessions")

	created, err := b.CreateSession(ctx, owner.ID, "USER", map[string]any{
		"displayName": "MCP", "config": map[string]any{},
	})
	if err != nil {
		t.Fatal(err)
	}
	createdID := field(t, created, "id")
	if field(t, created, "displayName") != "MCP" {
		t.Fatalf("display %v", field(t, created, "displayName"))
	}

	got, err := b.GetSession(ctx, owner.ID, "USER", createdID)
	if err != nil {
		t.Fatal(err)
	}
	if field(t, got, "id") != createdID {
		t.Fatalf("get %v", field(t, got, "id"))
	}

	updated, err := b.UpdateSession(ctx, owner.ID, "USER", createdID, map[string]any{"displayName": "MCP2"})
	if err != nil {
		t.Fatal(err)
	}
	if field(t, updated, "displayName") != "MCP2" {
		t.Fatalf("update %v", field(t, updated, "displayName"))
	}

	fixtures.Session(t, pool, fixtures.SessionOpts{UserID: other.ID, DisplayName: "other"})
	page, err := b.ListSessions(ctx, owner.ID, "USER", map[string]any{
		"page": "1", "pageSize": "10", "archived": "false",
	})
	if err != nil {
		t.Fatal(err)
	}
	listed := object(t, page)
	if listed["status"] != "success" || listed["page"] != "1" || listed["pageSize"] != "10" || listed["total"] != float64(1) {
		t.Fatalf("list %#v", listed)
	}
	rows, ok := listed["data"].([]any)
	if !ok || len(rows) != 1 || rows[0].(map[string]any)["id"] != createdID {
		t.Fatalf("rows %#v", listed["data"])
	}

	archived, err := b.ListSessions(ctx, owner.ID, "USER", map[string]any{"archived": "true"})
	if err != nil {
		t.Fatal(err)
	}
	if object(t, archived)["total"] != float64(0) {
		t.Fatalf("archived %#v", object(t, archived))
	}
	admin, err := b.ListSessions(ctx, other.ID, "ADMIN", nil)
	if err != nil {
		t.Fatal(err)
	}
	if object(t, admin)["total"] != float64(2) {
		t.Fatalf("admin %#v", object(t, admin))
	}

	_, err = b.ListSessions(ctx, "", "USER", nil)
	mustApp(t, err, http.StatusUnauthorized, "Invalid user")
	_, err = b.ListSessions(ctx, owner.ID, "USER", map[string]any{"page": "0"})
	mustApp(t, err, http.StatusBadRequest, "Invalid request data")
	_, err = b.ListSessions(ctx, owner.ID, "USER", map[string]any{"page": 1})
	mustApp(t, err, http.StatusBadRequest, "Invalid request data")

	_, err = b.ConnectSession(ctx, owner.ID, "USER", createdID)
	mustApp(t, err, http.StatusBadRequest, "Session not found")
	_, err = b.LogoutSession(ctx, owner.ID, "USER", createdID)
	mustApp(t, err, http.StatusBadRequest, "Session not found")

	if out, err := b.DeleteSession(ctx, owner.ID, "USER", createdID); err != nil || out != nil {
		t.Fatalf("delete %v %v", out, err)
	}
	_, err = b.GetSession(ctx, owner.ID, "USER", createdID)
	mustApp(t, err, http.StatusNotFound, "Session not found")
	_, err = b.DeleteSession(ctx, owner.ID, "USER", createdID)
	mustApp(t, err, http.StatusBadRequest, "Session not found")
}

func TestMCPGate(t *testing.T) {
	engine := wa.NewWith(wa.Deps{})
	t.Cleanup(func() { engine.Stop(context.Background()) })
	b := NewMCPBackend(nil, nil, nil, engine, nil, waapi.Handler{})
	enabled, connected, err := b.Gate(context.Background(), "missing")
	if err != nil || enabled || connected {
		t.Fatalf("missing runtime enabled=%v connected=%v err=%v", enabled, connected, err)
	}
	bare := mcpBackend{}
	enabled, connected, err = bare.Gate(context.Background(), "missing")
	if err != nil || enabled || connected {
		t.Fatalf("nil engine enabled=%v connected=%v err=%v", enabled, connected, err)
	}
}

func TestMCPWebhooks(t *testing.T) {
	pool := testdb.New(t)
	ctx := t.Context()
	user := fixtures.User(t, pool, fixtures.UserOpts{})
	session := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: user.ID})
	hooks := &webhooks.Service{Pool: pool}
	secret := "hook-secret"
	stub := retryStub{dto: webhooks.LogDTO{ID: "log-1", WebhookID: "hook"}}
	b := NewMCPBackend(nil, hooks, stub, nil, nil, waapi.Handler{})

	_, err := b.CreateWebhook(ctx, session.ID, map[string]any{})
	mustApp(t, err, http.StatusBadRequest, "Invalid request data")
	_, err = b.CreateWebhook(ctx, "missing", map[string]any{
		"url": "https://example.com/hook", "events": map[string]any{},
	})
	mustApp(t, err, http.StatusNotFound, "Session not found")

	created, err := b.CreateWebhook(ctx, session.ID, map[string]any{
		"url": "https://example.com/hook", "displayName": "Hook", "secret": secret,
		"events": map[string]any{"call": true}, "enabled": false,
	})
	if err != nil {
		t.Fatal(err)
	}
	dto, ok := created.(webhooks.WebhookDTO)
	if !ok {
		t.Fatalf("create %T", created)
	}
	if dto.URL != "https://example.com/hook" || dto.SessionID != session.ID || dto.Enabled {
		t.Fatalf("dto url=%s session=%s enabled=%v", dto.URL, dto.SessionID, dto.Enabled)
	}
	if dto.DisplayName == nil || *dto.DisplayName != "Hook" || dto.Secret == nil || *dto.Secret != secret || !dto.Events["call"] {
		t.Fatal("webhook fields mismatch")
	}

	listed, err := b.ListWebhooks(ctx, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	page := object(t, listed)
	rows, ok := page["data"].([]any)
	if !ok || page["status"] != "success" || page["page"] != "1" || page["pageSize"] != "100" || page["total"] != float64(1) || len(rows) != 1 {
		t.Fatalf("list status=%v page=%v size=%v total=%v rows=%d", page["status"], page["page"], page["pageSize"], page["total"], len(rows))
	}
	row, ok := rows[0].(map[string]any)
	if !ok || row["id"] != dto.ID || row["url"] != dto.URL {
		t.Fatal("list row mismatch")
	}

	updated, err := b.UpdateWebhook(ctx, session.ID, dto.ID, map[string]any{"enabled": true})
	if err != nil {
		t.Fatal(err)
	}
	next, ok := updated.(webhooks.WebhookDTO)
	if !ok || !next.Enabled || next.Secret == nil || *next.Secret != secret {
		t.Fatal("update mismatch")
	}

	logs, err := b.ListWebhookLogs(ctx, session.ID, dto.ID, map[string]any{"page": "1", "pageSize": "10"})
	if err != nil {
		t.Fatal(err)
	}
	logPage := object(t, logs)
	logRows, ok := logPage["data"].([]any)
	if !ok || logPage["status"] != "success" || logPage["page"] != "1" || logPage["pageSize"] != "10" || logPage["total"] != float64(0) || len(logRows) != 0 {
		t.Fatalf("logs %#v", logPage)
	}
	_, err = b.ListWebhookLogs(ctx, session.ID, dto.ID, map[string]any{"page": "0"})
	mustApp(t, err, http.StatusBadRequest, "Invalid request data")
	_, err = b.GetWebhookLog(ctx, session.ID, dto.ID, "missing")
	mustApp(t, err, http.StatusNotFound, "Webhook log not found")

	replay, err := b.RetryWebhookLog(ctx, session.ID, dto.ID, "log-1")
	if err != nil {
		t.Fatal(err)
	}
	log, ok := replay.(webhooks.LogDTO)
	if !ok || log.ID != "log-1" {
		t.Fatalf("retry %T %#v", replay, replay)
	}
	failed := NewMCPBackend(nil, hooks, retryStub{err: apperr.NotFound("Webhook log not found")}, nil, nil, waapi.Handler{})
	_, err = failed.RetryWebhookLog(ctx, session.ID, dto.ID, "log-1")
	mustApp(t, err, http.StatusNotFound, "Webhook log not found")

	if out, err := b.DeleteWebhook(ctx, session.ID, dto.ID); err != nil || out != nil {
		t.Fatalf("delete %v %v", out, err)
	}
	empty, err := b.ListWebhooks(ctx, session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if object(t, empty)["total"] != float64(0) {
		t.Fatalf("after delete %#v", object(t, empty))
	}
	_, err = b.DeleteWebhook(ctx, session.ID, dto.ID)
	mustApp(t, err, http.StatusNotFound, "Webhook not found")
}

func sessionsService(t *testing.T, pool *pgxpool.Pool) *sessions.Service {
	t.Helper()
	return sessions.New(pool, config.MediaStorage{Driver: "fs", Path: t.TempDir()}, nil, nil)
}

type retryStub struct {
	dto webhooks.LogDTO
	err error
}

func (s retryStub) Retry(context.Context, string, string, string) (webhooks.LogDTO, error) {
	return s.dto, s.err
}

func mustApp(t *testing.T, err error, status int, message string) {
	t.Helper()
	var app *apperr.Error
	if !errors.As(err, &app) || app.Status != status || app.Message != message {
		t.Fatalf("got %v want %d %s", err, status, message)
	}
}

func object(t *testing.T, v any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func field(t *testing.T, v any, key string) string {
	t.Helper()
	raw, ok := object(t, v)[key].(string)
	if !ok {
		t.Fatalf("field %s in %#v", key, object(t, v))
	}
	return raw
}
