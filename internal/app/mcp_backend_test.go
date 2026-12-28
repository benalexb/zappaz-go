package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/auth"
	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/benalexb/zappaz-go/internal/mcpserver"
	"github.com/benalexb/zappaz-go/internal/sessions"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
	"github.com/benalexb/zappaz-go/internal/wa"
	"github.com/benalexb/zappaz-go/internal/waapi"
	"github.com/benalexb/zappaz-go/internal/webhooks"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMCPAllow(t *testing.T) {
	pool := testdb.New(t)
	ctx := t.Context()
	owner := fixtures.User(t, pool, fixtures.UserOpts{})
	other := fixtures.User(t, pool, fixtures.UserOpts{})
	session := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: owner.ID})
	orphan := fixtures.Session(t, pool, fixtures.SessionOpts{})
	svc := sessionsService(t, pool)
	b := NewMCPBackend(svc, nil, nil, nil, nil, waapi.Handler{}, nil, "")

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
	b := NewMCPBackend(svc, nil, nil, nil, nil, waapi.Handler{}, nil, "")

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
	b := NewMCPBackend(nil, nil, nil, engine, nil, waapi.Handler{}, nil, "")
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
	b := NewMCPBackend(nil, hooks, stub, nil, nil, waapi.Handler{}, nil, "")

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

	listed, err := b.ListWebhooks(ctx, session.ID, nil)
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
	failed := NewMCPBackend(nil, hooks, retryStub{err: apperr.NotFound("Webhook log not found")}, nil, nil, waapi.Handler{}, nil, "")
	_, err = failed.RetryWebhookLog(ctx, session.ID, dto.ID, "log-1")
	mustApp(t, err, http.StatusNotFound, "Webhook log not found")

	if out, err := b.DeleteWebhook(ctx, session.ID, dto.ID); err != nil || out != nil {
		t.Fatalf("delete %v %v", out, err)
	}
	_, err = b.ListWebhooks(ctx, session.ID, map[string]any{"page": 1})
	mustApp(t, err, http.StatusBadRequest, "Invalid request data")
	empty, err := b.ListWebhooks(ctx, session.ID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if object(t, empty)["total"] != float64(0) {
		t.Fatalf("after delete %#v", object(t, empty))
	}
	_, err = b.DeleteWebhook(ctx, session.ID, dto.ID)
	mustApp(t, err, http.StatusNotFound, "Webhook not found")
}

// TestMCPWebhookPages calls the tool through the MCP server, so the arguments pass every layer down to the query.
func TestMCPWebhookPages(t *testing.T) {
	pool := testdb.New(t)
	ctx := t.Context()
	user := fixtures.User(t, pool, fixtures.UserOpts{})
	session := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: user.ID})
	hooks := &webhooks.Service{Pool: pool}
	// Newest first, so the order of the pages cannot come from the order of the inserts.
	now := time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC)
	clock.Set(t, func() time.Time { return now })
	urls := make([]string, 5)
	for i := len(urls) - 1; i >= 0; i-- {
		now = now.Add(-time.Second)
		urls[i] = fmt.Sprintf("https://example.com/%d", i)
		if _, err := hooks.Create(ctx, session.ID, webhooks.CreateInput{URL: urls[i]}); err != nil {
			t.Fatal(err)
		}
	}
	backend := NewMCPBackend(sessionsService(t, pool), hooks, nil, nil, nil, waapi.Handler{}, nil, "")
	gate := mcpGate{user: auth.User{ID: user.ID, Role: "USER"}, session: auth.WASession{ID: session.ID, Enabled: true}}

	presets := map[string]struct {
		headers map[string]string
		args    map[string]any
	}{
		"user":    {headers: map[string]string{"X-Zappaz-Preset": "user"}, args: map[string]any{"sessionId": session.ID}},
		"session": {headers: map[string]string{"X-Zappaz-Preset": "session", "X-Zappaz-Session-Id": session.ID, "X-Api-Key": "key"}},
	}
	cases := []struct {
		name           string
		args           map[string]any
		page, pageSize string
		want           []string
	}{
		{"defaults", nil, "1", "100", urls},
		{"first page", map[string]any{"pageSize": 2}, "1", "2", urls[:2]},
		{"middle page", map[string]any{"page": 2, "pageSize": 2}, "2", "2", urls[2:4]},
		{"short last page", map[string]any{"page": 3, "pageSize": 2}, "3", "2", urls[4:]},
		{"whole number with a fraction part", map[string]any{"page": json.RawMessage("2.0"), "pageSize": json.RawMessage("2e0")}, "2", "2", urls[2:4]},
		{"past the end", map[string]any{"page": 2}, "2", "100", []string{}},
		{"largest page in the schema", map[string]any{"page": 9007199254740991}, "9007199254740991", "100", []string{}},
	}
	for preset, p := range presets {
		client := mcpClient(t, backend, gate, p.headers)
		for _, tc := range cases {
			t.Run(preset+"/"+tc.name, func(t *testing.T) {
				args := map[string]any{}
				maps.Copy(args, p.args)
				maps.Copy(args, tc.args)
				res, err := client.CallTool(t.Context(), &mcp.CallToolParams{Name: "get_webhooks", Arguments: args})
				if err != nil {
					t.Fatal(err)
				}
				text, ok := res.Content[0].(*mcp.TextContent)
				if !ok || res.IsError {
					t.Fatalf("error %v content %#v", res.IsError, res.Content[0])
				}
				var got struct {
					Status, Page, PageSize string
					Total                  int
					Data                   []struct{ URL string }
				}
				if err := json.Unmarshal([]byte(text.Text), &got); err != nil {
					t.Fatal(err)
				}
				if got.Status != "success" || got.Page != tc.page || got.PageSize != tc.pageSize || got.Total != len(urls) {
					t.Fatalf("status=%s page=%s pageSize=%s total=%d", got.Status, got.Page, got.PageSize, got.Total)
				}
				listed := []string{}
				for _, row := range got.Data {
					listed = append(listed, row.URL)
				}
				if !slices.Equal(listed, tc.want) {
					t.Fatalf("got %v want %v", listed, tc.want)
				}
			})
		}
	}
}

// The engine has no runtime, so the session is neither enabled nor connected.
func TestMCPGroupMessages(t *testing.T) {
	pool := testdb.New(t)
	user := fixtures.User(t, pool, fixtures.UserOpts{})
	session := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: user.ID})
	const group, otherGroup = "120363000000000001@g.us", "120363000000000002@g.us"
	const groupID, secret = "01900000-0000-7000-8000-000000000010", "test-secret"
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_conversations (id, session_id, jid, is_group, created_at, updated_at)
		VALUES ($1, $2, $3, true, now(), now()), ('01900000-0000-7000-8000-000000000011', $2, $4, true, now(), now())`,
		groupID, session.ID, group, otherGroup); err != nil {
		t.Fatal(err)
	}
	var want []string
	for range 3 {
		want = append(want, fixtures.Message(t, pool, session.ID, groupID).ID)
	}
	store := chat.New(pool)
	backend := NewMCPBackend(sessionsService(t, pool), nil, nil, nil, nil, waapi.Handler{}, store, secret)
	client := mcpClient(t, backend, mcpGate{session: auth.WASession{ID: session.ID}}, map[string]string{
		"X-Zappaz-Preset": "session", "X-Zappaz-Session-Id": session.ID, "X-Api-Key": "key",
	})
	call := func(args map[string]any) (string, bool) {
		t.Helper()
		res, err := client.CallTool(t.Context(), &mcp.CallToolParams{Name: "list_group_messages", Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		text, ok := res.Content[0].(*mcp.TextContent)
		if !ok {
			t.Fatalf("content %#v", res.Content[0])
		}
		return text.Text, res.IsError
	}
	page := func(args map[string]any) (chat.MessagePage, []string) {
		t.Helper()
		text, isErr := call(args)
		if isErr {
			t.Fatalf("%v: %s", args, text)
		}
		var body chat.MessagePage
		if err := json.Unmarshal([]byte(text), &body); err != nil {
			t.Fatal(err)
		}
		if body.Status != "success" {
			t.Fatalf("%v: %s", args, text)
		}
		ids := []string{}
		for _, message := range body.Data {
			ids = append(ids, message.ID)
		}
		return body, ids
	}

	latest, ids := page(map[string]any{"groupId": group, "limit": 2})
	if !slices.Equal(ids, want[1:]) || !latest.Page.HasMore || latest.Page.NextCursor == nil {
		t.Fatalf("latest %v %+v", ids, latest.Page)
	}
	if _, ids = page(map[string]any{"groupId": group, "limit": json.RawMessage("0.2e1")}); !slices.Equal(ids, want[1:]) {
		t.Fatalf("limit 0.2e1: %v", ids)
	}
	older, ids := page(map[string]any{"groupId": group, "before": *latest.Page.NextCursor})
	if !slices.Equal(ids, want[:1]) || older.Page.HasMore || older.Boundaries.Last == nil {
		t.Fatalf("older %v %+v", ids, older.Page)
	}
	if _, ids = page(map[string]any{"groupId": group, "after": *older.Boundaries.Last}); !slices.Equal(ids, want[1:]) {
		t.Fatalf("newer %v", ids)
	}

	// REST and MCP share the envelope and the cursor scope.
	list, err := store.ListGroupMessages(t.Context(), session.ID, group, secret, chat.MessageQuery{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	rest, err := json.Marshal(list.Envelope())
	if err != nil {
		t.Fatal(err)
	}
	if text, isErr := call(map[string]any{"groupId": group}); isErr || text != string(rest) {
		t.Fatalf("got %s want %s", text, rest)
	}

	for _, tc := range []struct {
		args map[string]any
		want string
	}{
		{map[string]any{"groupId": "120363999999999999@g.us"}, "Group not found"},
		{map[string]any{"groupId": "5511999999999@s.whatsapp.net"}, "Group not found"},
		{map[string]any{"groupId": otherGroup, "before": *latest.Page.NextCursor}, "Invalid pagination cursor"},
		{map[string]any{"groupId": group, "before": "a", "after": "b"}, "before and after are mutually exclusive"},
	} {
		if text, isErr := call(tc.args); !isErr || text != tc.want {
			t.Errorf("%v: %q %v", tc.args, text, isErr)
		}
	}
	if text, isErr := func() (string, bool) {
		res, err := client.CallTool(t.Context(), &mcp.CallToolParams{Name: "list_groups"})
		if err != nil {
			t.Fatal(err)
		}
		return res.Content[0].(*mcp.TextContent).Text, res.IsError
	}(); !isErr || text != "Session not enabled" {
		t.Errorf("list_groups: %q %v", text, isErr)
	}
}

// connectedBackend reports every session as connected, so that the send tools run without an engine.
type connectedBackend struct{ mcpserver.Backend }

func (connectedBackend) Gate(context.Context, string) (bool, bool, error) { return true, true, nil }

// The tool schema does not hold every rule. The ones that the REST validators check have to reach the client with a path too.
func TestMCPArgumentErrors(t *testing.T) {
	pool := testdb.New(t)
	user := fixtures.User(t, pool, fixtures.UserOpts{})
	session := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: user.ID})
	sender := &mcpSender{result: &wa.SendResult{Env: mcpSendEnv("3EB0TEXT")}}
	messages := waapi.Handler{
		Sender: sender, Limits: mcpMediaLimits(),
		Signatures: func(context.Context, string) (chat.SignatureConfig, error) { return chat.SignatureConfig{}, nil },
	}
	backend := connectedBackend{NewMCPBackend(sessionsService(t, pool), &webhooks.Service{Pool: pool}, nil, nil, nil, messages, nil, "")}
	gate := mcpGate{user: auth.User{ID: user.ID, Role: "USER"}, session: auth.WASession{ID: session.ID, Enabled: true}}
	userClient := mcpClient(t, backend, gate, map[string]string{"X-Zappaz-Preset": "user"})
	sessionClient := mcpClient(t, backend, gate, map[string]string{
		"X-Zappaz-Preset": "session", "X-Zappaz-Session-Id": session.ID, "X-Api-Key": "key",
	})
	call := func(t *testing.T, client *mcp.ClientSession, tool, args string) (string, bool) {
		t.Helper()
		if client == userClient && tool != "list_sessions" {
			args = strings.TrimSuffix(args, "}") + `,"sessionId":"` + session.ID + `"}`
		}
		res, err := client.CallTool(t.Context(), &mcp.CallToolParams{Name: tool, Arguments: json.RawMessage(args)})
		if err != nil {
			t.Fatal(err)
		}
		text, ok := res.Content[0].(*mcp.TextContent)
		if !ok {
			t.Fatalf("content %#v", res.Content[0])
		}
		return text.Text, res.IsError
	}

	var manyHeaders strings.Builder
	for i := range 20 {
		fmt.Fprintf(&manyHeaders, `,"X-%d":"\n"`, i+1)
	}
	const headerLimit = "data.headers: At most 20 headers; transport and webhook secret headers cannot be overridden"
	cases := []struct{ name, tool, args, want string }{
		{"private address and secret", "create_webhook", `{"data":{"url":"http://10.0.0.1/s3cr3t","events":{},"secret":"s3cr3t s3cr3t"}}`, "data.url: Outbound destination is not permitted, data.secret: Use visible ASCII characters, without spaces"},
		{"header values", "create_webhook", `{"data":{"url":"https://example.com","events":{},"headers":{"X-B":"s3cr3t\n","X-A":"\rs3cr3t","X-C":"ok"}}}`, "data.headers.X-A: invalid webhook header value, data.headers.X-B: invalid webhook header value"},
		{"reserved header", "update_webhook", `{"webhookId":"w","data":{"headers":{"Host":"s3cr3t"}}}`, headerLimit},
		{"too many headers", "create_webhook", `{"data":{"url":"https://example.com","events":{},"headers":{"X-0":"\n"` + manyHeaders.String() + `}}}`, headerLimit},
		{"picture", "update_display_picture", `{"data":{"identifier":"me","source":"http://10.0.0.1/s3cr3t"}}`, "data.source: Expected base64 media or a permitted HTTP/HTTPS URL"},
		{"media", "send_image_message", `{"data":{"number":"5511999999999","source":"http://10.0.0.1/s3cr3t"}}`, "data.source: Expected base64 media or a permitted HTTP/HTTPS URL"},
		{"signature", "send_text_message", `{"data":{"number":"5511999999999","message":"s3cr3t","signatureName":" "}}`, "data.signatureName: Too small: expected string to have >=1 characters"},
		{"edit", "edit_message", `{"messageId":"m","data":{"text":" "}}`, "data.text: Enter the message text"},
	}
	for preset, client := range map[string]*mcp.ClientSession{"user": userClient, "session": sessionClient} {
		for _, tc := range cases {
			t.Run(preset+"/"+tc.name, func(t *testing.T) {
				text, isErr := call(t, client, tc.tool, tc.args)
				if want := "Input validation error: Invalid arguments for tool " + tc.tool + ": " + tc.want; !isErr || text != want {
					t.Fatalf("isError %v\n got %s\nwant %s", isErr, text, want)
				}
				if sender.called {
					t.Fatal("sent")
				}
			})
		}
	}
	for preset, client := range map[string]*mcp.ClientSession{"user": userClient, "session": sessionClient} {
		t.Run(preset+"/delay", func(t *testing.T) {
			sender.called = false
			text, isErr := call(t, client, "send_location_message", `{"data":{"number":"5511999999999","delay":5e1,"location":{"degreesLatitude":-1e1,"degreesLongitude":2.50}}}`)
			if isErr || !sender.called || sender.req.DelayMS != 50 {
				t.Fatalf("%s: sent %v delay %d", text, sender.called, sender.req.DelayMS)
			}
			location := sender.req.Content.GetLocationMessage()
			if location.GetDegreesLatitude() != -10 || location.GetDegreesLongitude() != 2.5 {
				t.Fatalf("location %v", location)
			}
		})
	}
	text, isErr := call(t, userClient, "list_sessions", `{"page":"10001","pageSize":"101"}`)
	if want := "Input validation error: Invalid arguments for tool list_sessions: page: Invalid input, pageSize: Invalid input"; !isErr || text != want {
		t.Fatalf("%v %s", isErr, text)
	}
}

// mcpGate lets every request in as the given user or session.
type mcpGate struct {
	user    auth.User
	session auth.WASession
}

func (g mcpGate) RequestUser(*http.Request) (*auth.Principal, error) {
	return &auth.Principal{User: g.user}, nil
}

func (g mcpGate) LoadSession(context.Context, string) (auth.WASession, bool, error) {
	return g.session, true, nil
}

func (g mcpGate) AuthorizeSession(*http.Request, auth.WASession) (bool, error) { return true, nil }

func (g mcpGate) SessionAllowed(*auth.Principal, auth.WASession) bool { return true }

func mcpClient(t *testing.T, backend mcpserver.Backend, gate mcpserver.Gate, headers map[string]string) *mcp.ClientSession {
	t.Helper()
	handler := mcpserver.RequireMcpAccess(&config.Config{}, gate)(mcpserver.Handler(1<<20, backend))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for key, value := range headers {
			r.Header.Set(key, value)
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	client := mcp.NewClient(&mcp.Implementation{Name: "zappaz-test", Version: "test"}, nil)
	session, err := client.Connect(t.Context(), &mcp.StreamableClientTransport{
		Endpoint: srv.URL, HTTPClient: srv.Client(), MaxRetries: -1, DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := session.Close(); err != nil {
			t.Error(err)
		}
	})
	return session
}

func sessionsService(t *testing.T, pool *pgxpool.Pool) *sessions.Service {
	t.Helper()
	return sessions.New(pool, config.MediaStorage{Driver: "fs", Path: t.TempDir()}, 20, nil, nil)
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
