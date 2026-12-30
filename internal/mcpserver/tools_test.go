package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/auth"
	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/testutil/capture"
	"github.com/google/go-cmp/cmp"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// addedTools are the tools that zappaz-lite does not have (§29.7, entries 90 to 94, 98 and 99), and whether each only reads.
var addedTools = map[string]bool{
	"search_messages": true, "get_message_media": true, "create_media_download": false, "send_reaction": false,
	"list_conversations": true, "list_messages": true, "fetch_older_messages": false, "mark_conversation": false,
	"list_labels": true, "set_conversation_labels": false, "list_contacts": true, "save_contact": false,
	"create_media_upload": false, "transcribe_voice_message": false,
}

func TestEmbeddedCatalogsMatchReference(t *testing.T) {
	// zappaz-lite cannot edit the mentions of a message (§29.7, entry 79).
	const editMentions = "/inputSchema/properties/data/properties/mentions"
	added := map[string]bool{}
	for name := range addedTools {
		added[name] = true
	}
	assertCatalog(t, withoutTools(t, userToolsJSON, added), "mcp-tools-user.json", "/15"+editMentions)
	assertCatalog(t, withoutTools(t, sessionToolsJSON, added), "mcp-tools-session.json", "/8"+editMentions)
}

// withoutTools leaves out the tools that zappaz-lite does not have.
func withoutTools(t *testing.T, catalog []byte, names map[string]bool) []byte {
	t.Helper()
	var tools []json.RawMessage
	if err := json.Unmarshal(catalog, &tools); err != nil {
		t.Fatal(err)
	}
	kept := []json.RawMessage{}
	for _, tool := range tools {
		var named struct{ Name string }
		if err := json.Unmarshal(tool, &named); err != nil {
			t.Fatal(err)
		}
		if !names[named.Name] {
			kept = append(kept, tool)
		}
	}
	if len(tools)-len(kept) != len(names) {
		t.Fatalf("%d of the added tools %v are in the catalog", len(tools)-len(kept), names)
	}
	out, err := json.Marshal(kept)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// The reference has no tools to compare these with, so this checks what the comparison does for the others.
func TestAddedToolsAreTheSameInBothPresets(t *testing.T) {
	if got := capture.Portuguese(userToolsJSON) + capture.Portuguese(sessionToolsJSON); got != "" {
		t.Error(got)
	}
	find := func(catalog []catalogTool, name string) catalogTool {
		for _, tool := range catalog {
			if tool.Name == name {
				return tool
			}
		}
		t.Fatalf("no %s", name)
		return catalogTool{}
	}
	for name, readOnly := range addedTools {
		user, session := find(userCatalog, name), find(sessionCatalog, name)
		if session.Annotations.ReadOnlyHint != readOnly || readOnly && *session.Annotations.DestructiveHint || user.Description != session.Description || cmp.Diff(user.Annotations, session.Annotations) != "" {
			t.Errorf("%s: %#v %#v", name, user, session)
		}
		want, got := schemaMap(t, session.InputSchema), schemaMap(t, user.InputSchema)
		required, _ := want["required"].([]any)
		want["required"] = append(required, "sessionId")
		want["properties"].(map[string]any)["sessionId"] = map[string]any{"type": "string", "minLength": json.Number("1"), "description": "WhatsApp session ID."}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Errorf("%s: %s", name, diff)
		}
	}
}

// The comparison with the reference does not look into the members that it lists as added.
func TestEditTakesTheMentionsOfASend(t *testing.T) {
	for name, catalog := range map[string][]byte{"user": userToolsJSON, "session": sessionToolsJSON} {
		var tools []struct {
			Name        string `json:"name"`
			InputSchema struct {
				Properties struct {
					Data struct {
						Properties map[string]map[string]any `json:"properties"`
					} `json:"data"`
				} `json:"properties"`
			} `json:"inputSchema"`
		}
		if err := json.Unmarshal(catalog, &tools); err != nil {
			t.Fatal(err)
		}
		mentions := map[string]map[string]any{}
		for _, tool := range tools {
			if tool.Name == "send_text_message" || tool.Name == "edit_message" {
				field := tool.InputSchema.Properties.Data.Properties["mentions"]
				if field["description"] == nil {
					t.Fatalf("%s %s: mentions %v", name, tool.Name, field)
				}
				delete(field, "description")
				mentions[tool.Name] = field
			}
		}
		if diff := cmp.Diff(mentions["send_text_message"], mentions["edit_message"]); len(mentions) != 2 || diff != "" {
			t.Errorf("%s: %d tools %s", name, len(mentions), diff)
		}
	}
}

func TestLogDateFormat(t *testing.T) {
	start, end := logDates(time.Date(2026, 12, 4, 11, 37, 0, 0, time.UTC))
	if start != "2026-11-04T00:00:00.000+00:00" || end != "2026-12-04T23:59:59.999+00:00" {
		t.Fatalf("dates %s %s", start, end)
	}
}

func TestToolsList(t *testing.T) {
	clock.Set(t, func() time.Time {
		return time.Date(2026, 12, 4, 11, 37, 0, 0, time.UTC)
	})
	user := &accessState{user: &auth.Principal{User: auth.User{ID: "user-1", Role: "USER"}}}
	session := &accessState{session: &auth.WASession{ID: "stored-1", Enabled: true}}
	assertPresetList(t, user, userToolsJSON, 56)
	assertPresetList(t, session, sessionToolsJSON, 49)
}

func TestToolCalls(t *testing.T) {
	clock.Set(t, func() time.Time {
		return time.Date(2026, 12, 4, 11, 37, 0, 0, time.UTC)
	})
	b := newFake()
	user := &accessState{user: &auth.Principal{User: auth.User{ID: "user-1", Role: "USER"}}}
	cs := openMCP(t, b, user, nil)

	t.Run("list defaults", func(t *testing.T) {
		b.reset()
		text, isErr := callNamed(t, cs, "list_sessions", nil)
		if isErr {
			t.Fatalf("error %s", text)
		}
		call := b.last("ListSessions")
		if call.userID != "user-1" || call.role != "USER" {
			t.Fatalf("caller %#v", call)
		}
		if diff := cmp.Diff(map[string]any{"archived": "false", "page": "1", "pageSize": "100"}, call.args); diff != "" {
			t.Fatal(diff)
		}
		if b.has("Gate") || b.has("Allow") {
			t.Fatal("list_sessions is not gated")
		}
	})

	t.Run("create defaults", func(t *testing.T) {
		b.reset()
		b.result = map[string]any{"id": "sess-1"}
		text, isErr := callNamed(t, cs, "create_session", map[string]any{
			"data": map[string]any{"config": map[string]any{"legacy": true}},
		})
		if isErr {
			t.Fatalf("error %s", text)
		}
		want := map[string]any{
			"enabled": true,
			"config": map[string]any{
				"signatureEnabled":     false,
				"signatureName":        "",
				"rejectCalls":          false,
				"ignoreGroups":         false,
				"syncFullHistory":      false,
				"markOnlineOnConnect":  false,
				"clientConnectionName": "ZappaZ",
			},
		}
		if diff := cmp.Diff(want, b.last("CreateSession").data); diff != "" {
			t.Fatal(diff)
		}
	})

	t.Run("missing sessionId", func(t *testing.T) {
		b.reset()
		text, isErr := callNamed(t, cs, "get_session", map[string]any{})
		if !isErr || text != argError("get_session", "sessionId: Invalid input: expected string, received undefined") {
			t.Fatalf("text %q err %v", text, isErr)
		}
		if b.has("Allow") || b.has("GetSession") {
			t.Fatal("backend called")
		}
	})

	t.Run("trims sessionId", func(t *testing.T) {
		b.reset()
		b.result = map[string]any{"id": "sess-1"}
		text, isErr := callNamed(t, cs, "get_session", map[string]any{"sessionId": "  sess-1  "})
		if isErr {
			t.Fatalf("error %s", text)
		}
		call := b.last("GetSession")
		if call.sessionID != "sess-1" || call.userID != "user-1" || call.role != "USER" {
			t.Fatalf("call %#v", call)
		}
		if b.has("Gate") {
			t.Fatal("get_session does not require a connection")
		}
	})

	t.Run("stranger", func(t *testing.T) {
		b.reset()
		b.allowErr = errors.New("Access denied")
		text, isErr := callNamed(t, cs, "get_session", map[string]any{"sessionId": "sess-1"})
		if !isErr || text != "Access denied" {
			t.Fatalf("text %q err %v", text, isErr)
		}
		if b.has("GetSession") {
			t.Fatal("session loaded")
		}
	})

	t.Run("disconnected tool", func(t *testing.T) {
		b.reset()
		b.gateEnabled = true
		b.gateConnected = false
		text, isErr := callNamed(t, cs, "send_text_message", map[string]any{"sessionId": "sess-1"})
		if !isErr || text != "Session not connected" {
			t.Fatalf("text %q err %v", text, isErr)
		}
		if b.has("SendMessage") {
			t.Fatal("send called")
		}
	})

	t.Run("webhook while disconnected", func(t *testing.T) {
		b.reset()
		b.gateEnabled = false
		b.gateConnected = false
		b.result = map[string]any{"url": "a&b<c"}
		text, isErr := callNamed(t, cs, "get_webhooks", map[string]any{"sessionId": "sess-1"})
		if isErr {
			t.Fatalf("error %s", text)
		}
		if text != `{"url":"a&b<c"}` {
			t.Fatalf("text %s", text)
		}
		if !b.has("ListWebhooks") || b.has("Gate") {
			t.Fatalf("calls %#v", b.snapshot())
		}
		call := b.last("ListWebhooks")
		if call.sessionID != "sess-1" {
			t.Fatalf("session %q", call.sessionID)
		}
		if diff := cmp.Diff(map[string]any{"page": "1", "pageSize": "100"}, call.args); diff != "" {
			t.Fatal(diff)
		}
	})

	t.Run("webhook page", func(t *testing.T) {
		b.reset()
		text, isErr := callNamed(t, cs, "get_webhooks", map[string]any{"sessionId": "sess-1", "page": 3, "pageSize": 5})
		if isErr {
			t.Fatalf("error %s", text)
		}
		if diff := cmp.Diff(map[string]any{"page": "3", "pageSize": "5"}, b.last("ListWebhooks").args); diff != "" {
			t.Fatal(diff)
		}
	})

	t.Run("connect disabled", func(t *testing.T) {
		b.reset()
		b.gateEnabled = false
		b.gateConnected = false
		text, isErr := callNamed(t, cs, "connect_session", map[string]any{"sessionId": "sess-1"})
		if !isErr || text != "Session not enabled" {
			t.Fatalf("text %q err %v", text, isErr)
		}
		if b.has("ConnectSession") {
			t.Fatal("connect called")
		}
	})

	t.Run("connect offline", func(t *testing.T) {
		b.reset()
		b.gateEnabled = true
		b.gateConnected = false
		b.result = map[string]any{"qr": "x"}
		text, isErr := callNamed(t, cs, "connect_session", map[string]any{"sessionId": "sess-1"})
		if isErr {
			t.Fatalf("error %s", text)
		}
		if !b.has("ConnectSession") {
			t.Fatal("connect not called")
		}
	})

	t.Run("webhook logs", func(t *testing.T) {
		b.reset()
		b.gateEnabled = false
		text, isErr := callNamed(t, cs, "get_webhook_logs", map[string]any{
			"sessionId": "sess-1",
			"webhookId": "hook-1",
		})
		if isErr {
			t.Fatalf("error %s", text)
		}
		call := b.last("ListWebhookLogs")
		if call.sessionID != "sess-1" || len(call.ids) != 1 || call.ids[0] != "hook-1" {
			t.Fatalf("call %#v", call)
		}
		want := map[string]any{
			"startDate": "2026-11-04T00:00:00.000+00:00",
			"endDate":   "2026-12-04T23:59:59.999+00:00",
			"page":      "1",
			"pageSize":  "100",
		}
		if diff := cmp.Diff(want, call.args); diff != "" {
			t.Fatal(diff)
		}
		if b.has("Gate") {
			t.Fatal("logs do not require a connection")
		}
	})

	t.Run("unknown key", func(t *testing.T) {
		b.reset()
		text, isErr := callNamed(t, cs, "list_sessions", map[string]any{"extra": true})
		if !isErr || text != argError("list_sessions", `Unrecognized key: "extra"`) {
			t.Fatalf("text %q err %v", text, isErr)
		}
		if b.has("ListSessions") {
			t.Fatal("called")
		}
	})

	t.Run("page zero", func(t *testing.T) {
		b.reset()
		text, isErr := callNamed(t, cs, "get_webhooks", map[string]any{"sessionId": "sess-1", "page": 0})
		if !isErr || text != argError("get_webhooks", "page: Too small: expected number to be >0") {
			t.Fatalf("text %q err %v", text, isErr)
		}
		if b.has("ListWebhooks") {
			t.Fatal("called")
		}
	})

	t.Run("page fraction", func(t *testing.T) {
		b.reset()
		text, isErr := callNamed(t, cs, "get_webhooks", map[string]any{"sessionId": "sess-1", "page": 1.5})
		if !isErr || text != argError("get_webhooks", "page: Invalid input: expected int, received number") {
			t.Fatalf("text %q err %v", text, isErr)
		}
	})

	t.Run("nil delete", func(t *testing.T) {
		b.reset()
		text, isErr := callNamed(t, cs, "delete_session", map[string]any{"sessionId": "sess-1"})
		if isErr || text != `{"status":"success"}` {
			t.Fatalf("text %q err %v", text, isErr)
		}
		if !b.has("DeleteSession") {
			t.Fatal("not called")
		}
	})

	t.Run("unconfirmed message delete", func(t *testing.T) {
		b.reset()
		b.err = apperr.New(http.StatusBadGateway, apperr.CodeInternalServerError, "WhatsApp deletion could not be confirmed")
		text, isErr := callNamed(t, cs, "delete_message", map[string]any{"sessionId": "sess-1", "messageId": "msg-1"})
		if !isErr || text != "WhatsApp deletion could not be confirmed" {
			t.Fatalf("text %q err %v", text, isErr)
		}
		if !b.has("DeleteMessage") {
			t.Fatal("not called")
		}
	})

	t.Run("non app error", func(t *testing.T) {
		b.reset()
		b.err = errors.New("jid 5511999999999@s.whatsapp.net text hello")
		var buf bytes.Buffer
		prev := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
		t.Cleanup(func() { slog.SetDefault(prev) })
		text, isErr := callNamed(t, cs, "get_session", map[string]any{"sessionId": "sess-1"})
		if !isErr || text != "Unable to complete operation" {
			t.Fatalf("text %q err %v", text, isErr)
		}
		log := buf.String()
		if !bytes.Contains([]byte(log), []byte("MCP tool failed")) || !bytes.Contains([]byte(log), []byte("get_session")) {
			t.Fatalf("log %s", log)
		}
		if bytes.Contains([]byte(log), []byte("5511999999999")) || bytes.Contains([]byte(log), []byte("hello")) {
			t.Fatalf("log leaked %s", log)
		}
	})

	t.Run("AI provider error", func(t *testing.T) {
		b.reset()
		refused := apperr.New(http.StatusBadGateway, "AI_KEY_REJECTED", "The AI provider refused the key")
		refused.Cause = errors.New("status 401")
		b.err = refused
		var buf bytes.Buffer
		prev := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
		defer slog.SetDefault(prev)
		text, isErr := callNamed(t, cs, "get_session", map[string]any{"sessionId": "sess-1"})
		if !isErr || text != "The AI provider refused the key" || !strings.Contains(buf.String(), `cause="status 401"`) {
			t.Fatalf("text %q log %s", text, &buf)
		}
	})

	t.Run("panic", func(t *testing.T) {
		b.reset()
		result := callTool(t.Context(), b, presetUser, "list_sessions", mustTool(t, "list_sessions").InputSchema,
			func(context.Context, Backend, string, map[string]any) (any, error) { panic("boom") }, &mcp.CallToolRequest{})
		if text := result.Content[0].(*mcp.TextContent).Text; !result.IsError || text != "Unable to complete operation" {
			t.Fatal(text)
		}
	})

	t.Run("gate error", func(t *testing.T) {
		b.reset()
		b.gateErr = errors.New("db down")
		var buf bytes.Buffer
		prev := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
		defer slog.SetDefault(prev)
		text, isErr := callNamed(t, cs, "connect_session", map[string]any{"sessionId": "sess-1"})
		if !isErr || text != "Unable to complete operation" {
			t.Fatalf("text %q err %v", text, isErr)
		}
		log := buf.String()
		if !bytes.Contains([]byte(log), []byte("MCP tool failed")) || !bytes.Contains([]byte(log), []byte("connect_session")) {
			t.Fatalf("log %s", log)
		}
		if bytes.Contains([]byte(log), []byte("db down")) {
			t.Fatalf("log leaked %s", log)
		}
		if b.has("ConnectSession") {
			t.Fatal("connect called")
		}
	})

	t.Run("send reaches action tool", func(t *testing.T) {
		b.reset()
		b.result = map[string]any{"id": "m1"}
		text, isErr := callNamed(t, cs, "send_text_message", map[string]any{
			"sessionId": "sess-1",
			"data":      map[string]any{"number": "5511", "message": "oi"},
		})
		if isErr {
			t.Fatalf("error %s", text)
		}
		call := b.last("SendMessage")
		if call.kind != "text" || call.sessionID != "sess-1" {
			t.Fatalf("call %#v", call)
		}
		msg, _ := call.data["message"].(string)
		preview, _ := call.data["linkPreview"].(bool)
		if msg != "oi" || !preview {
			t.Fatalf("data %#v", call.data)
		}
	})

	for _, history := range []struct{ tool, method, id string }{
		{"list_group_messages", "ListGroupMessages", "groupId"},
		{"list_messages", "ListMessages", "conversationId"},
	} {
		t.Run(history.tool+" offline", func(t *testing.T) {
			cases := []struct {
				name string
				args map[string]any
				want map[string]any
			}{
				{"defaults", nil, map[string]any{"limit": 50, "before": "", "after": ""}},
				{"before", map[string]any{"limit": 100, "before": "c1"}, map[string]any{"limit": 100, "before": "c1", "after": ""}},
				{"after", map[string]any{"limit": 1, "after": "c2"}, map[string]any{"limit": 1, "before": "", "after": "c2"}},
				{"empty before", map[string]any{"before": "", "after": "c2"}, map[string]any{"limit": 50, "before": "", "after": "c2"}},
			}
			for _, tc := range cases {
				b.reset()
				b.gateEnabled = false
				b.gateConnected = false
				b.result = map[string]any{"status": "success"}
				args := map[string]any{"sessionId": "sess-1", history.id: "1@g.us"}
				maps.Copy(args, tc.args)
				text, isErr := callNamed(t, cs, history.tool, args)
				if isErr || text != `{"status":"success"}` {
					t.Fatalf("%s: text %q err %v", tc.name, text, isErr)
				}
				call := b.last(history.method)
				if call.sessionID != "sess-1" || len(call.ids) != 1 || call.ids[0] != "1@g.us" {
					t.Fatalf("%s: call %#v", tc.name, call)
				}
				if diff := cmp.Diff(tc.want, call.args); diff != "" {
					t.Fatalf("%s: %s", tc.name, diff)
				}
				if !b.has("Allow") || b.has("Gate") {
					t.Fatalf("%s: calls %#v", tc.name, b.snapshot())
				}
			}
		})

		t.Run(history.tool+" rejects", func(t *testing.T) {
			long := strings.Repeat("a", 4097)
			cases := []struct {
				args map[string]any
				want string
			}{
				{map[string]any{history.id: "1@g.us", "before": "a", "after": "b"}, "before and after are mutually exclusive"},
				{map[string]any{history.id: "1@g.us", "limit": 101}, argError(history.tool, "limit: Too big: expected number to be <=100")},
				{map[string]any{history.id: "1@g.us", "limit": 0}, argError(history.tool, "limit: Too small: expected number to be >=1")},
				{map[string]any{history.id: "1@g.us", "limit": "5"}, argError(history.tool, "limit: Invalid input: expected number, received string")},
				{map[string]any{history.id: "1@g.us", "before": long}, argError(history.tool, "before: Too big: expected string to have <=4096 characters")},
				{map[string]any{history.id: "1@g.us", "after": long}, argError(history.tool, "after: Too big: expected string to have <=4096 characters")},
				{map[string]any{history.id: ""}, argError(history.tool, history.id+": Too small: expected string to have >=1 characters")},
				{map[string]any{}, argError(history.tool, history.id+": Invalid input: expected string, received undefined")},
			}
			for _, tc := range cases {
				b.reset()
				tc.args["sessionId"] = "sess-1"
				text, isErr := callNamed(t, cs, history.tool, tc.args)
				if !isErr || text != tc.want {
					t.Errorf("%v: text %q err %v", tc.args["limit"], text, isErr)
				}
				if b.has(history.method) {
					t.Errorf("%s: backend called", tc.want)
				}
			}
			b.reset()
			b.allowErr = errors.New("Access denied")
			text, isErr := callNamed(t, cs, history.tool, map[string]any{"sessionId": "sess-1", history.id: "1@g.us"})
			if !isErr || text != "Access denied" || b.has(history.method) {
				t.Fatalf("stranger: text %q err %v", text, isErr)
			}
		})
	}

	t.Run("conversations offline", func(t *testing.T) {
		for _, tc := range []struct {
			args map[string]any
			want map[string]any
		}{
			{map[string]any{}, map[string]any{"query": "", "labelId": "", "limit": 50, "cursor": ""}},
			{map[string]any{"query": "Ana", "labelId": "l1", "limit": 5, "cursor": "c1"}, map[string]any{"query": "Ana", "labelId": "l1", "limit": 5, "cursor": "c1"}},
		} {
			b.reset()
			b.gateEnabled, b.gateConnected = false, false
			tc.args["sessionId"] = "sess-1"
			if text, isErr := callNamed(t, cs, "list_conversations", tc.args); isErr {
				t.Fatal(text)
			}
			call := b.last("ListConversations")
			if diff := cmp.Diff(tc.want, call.args); diff != "" || call.sessionID != "sess-1" || !b.has("Allow") || b.has("Gate") {
				t.Fatalf("%s %#v", diff, b.snapshot())
			}
		}
	})

	t.Run("conversations rejects", func(t *testing.T) {
		for _, tc := range []struct {
			args map[string]any
			want string
		}{
			{map[string]any{"query": strings.Repeat("a", 201)}, "query: Too big: expected string to have <=200 characters"},
			{map[string]any{"query": 5}, "query: Invalid input: expected string, received number"},
			{map[string]any{"limit": 101}, "limit: Too big: expected number to be <=100"},
			{map[string]any{"cursor": strings.Repeat("a", 4097)}, "cursor: Too big: expected string to have <=4096 characters"},
			{map[string]any{"q": "Ana"}, `Unrecognized key: "q"`},
		} {
			b.reset()
			tc.args["sessionId"] = "sess-1"
			text, isErr := callNamed(t, cs, "list_conversations", tc.args)
			if !isErr || text != argError("list_conversations", tc.want) || b.has("ListConversations") {
				t.Errorf("%q want %q", text, tc.want)
			}
		}
		b.reset()
		b.allowErr = errors.New("Access denied")
		text, isErr := callNamed(t, cs, "list_conversations", map[string]any{"sessionId": "sess-1"})
		if !isErr || text != "Access denied" || b.has("ListConversations") {
			t.Fatalf("stranger: text %q err %v", text, isErr)
		}
	})

	t.Run("nil arguments", func(t *testing.T) {
		b.reset()
		ctx := withAccess(t.Context(), user)
		res := callTool(ctx, b, presetUser, "list_sessions", nil, sessionTools["list_sessions"], &mcp.CallToolRequest{})
		if res.IsError {
			t.Fatalf("error %#v", res)
		}
		if diff := cmp.Diff(map[string]any{"archived": "false", "page": "1", "pageSize": "100"}, b.last("ListSessions").args); diff != "" {
			t.Fatal(diff)
		}
	})

	t.Run("nil user", func(t *testing.T) {
		b.reset()
		ctx := withAccess(t.Context(), &accessState{user: &auth.Principal{}})
		res := callTool(ctx, b, presetUser, "get_session", nil, sessionTools["get_session"], &mcp.CallToolRequest{
			Params: &mcp.CallToolParamsRaw{Arguments: json.RawMessage(`{"sessionId":"sess-1"}`)},
		})
		text, isErr := resultText(t, res), res.IsError
		if !isErr || text != "Access denied" {
			t.Fatalf("text %q err %v", text, isErr)
		}
		if b.has("Allow") {
			t.Fatal("allow called")
		}
	})

	t.Run("missing handler", func(t *testing.T) {
		b.reset()
		var buf bytes.Buffer
		prev := slog.Default()
		slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
		defer slog.SetDefault(prev)
		ctx := withAccess(t.Context(), user)
		res := callTool(ctx, b, presetUser, "not_a_tool", json.RawMessage(`{"type":"object","properties":{"sessionId":{"type":"string"}},"additionalProperties":false}`), nil, &mcp.CallToolRequest{
			Params: &mcp.CallToolParamsRaw{Arguments: json.RawMessage(`{"sessionId":"sess-1"}`)},
		})
		text, isErr := resultText(t, res), res.IsError
		if !isErr || text != "Unable to complete operation" {
			t.Fatalf("text %q err %v", text, isErr)
		}
		if buf.Len() != 0 {
			t.Fatalf("log %s", buf.String())
		}
	})

	stored := &accessState{session: &auth.WASession{ID: "stored-1", Enabled: true}}
	t.Run("update session", func(t *testing.T) {
		b.reset()
		b.result = map[string]any{"id": "sess-1", "displayName": "Loja"}
		text, isErr := callNamed(t, cs, "update_session", map[string]any{
			"sessionId": "sess-1",
			"data":      map[string]any{"displayName": "Loja", "config": map[string]any{"rejectCalls": true}},
		})
		if isErr || text != `{"displayName":"Loja","id":"sess-1"}` {
			t.Fatalf("text %q err %v", text, isErr)
		}
		call := b.last("UpdateSession")
		if call.sessionID != "sess-1" || call.userID != "user-1" || call.role != "USER" {
			t.Fatalf("call %#v", call)
		}
		// The tool hands over only the nested data object, and update keeps
		// absent config keys absent (no create defaults).
		want := map[string]any{"displayName": "Loja", "config": map[string]any{"rejectCalls": true}}
		if diff := cmp.Diff(want, call.data); diff != "" {
			t.Fatal(diff)
		}
		if !b.has("Allow") || b.has("Gate") {
			t.Fatalf("calls %#v", b.snapshot())
		}
	})

	t.Run("update session validates data", func(t *testing.T) {
		b.reset()
		text, isErr := callNamed(t, cs, "update_session", map[string]any{
			"sessionId": "sess-1", "data": map[string]any{"displayName": strings.Repeat("a", 101)},
		})
		if !isErr || text != argError("update_session", "data.displayName: Too big: expected string to have <=100 characters") {
			t.Fatalf("text %q err %v", text, isErr)
		}
		if b.has("UpdateSession") {
			t.Fatal("update called")
		}
	})

	t.Run("logout session", func(t *testing.T) {
		b.reset()
		b.gateEnabled = true
		b.gateConnected = true
		b.result = map[string]any{"status": "success"}
		text, isErr := callNamed(t, cs, "logout_session", map[string]any{"sessionId": "sess-1"})
		if isErr || text != `{"status":"success"}` {
			t.Fatalf("text %q err %v", text, isErr)
		}
		call := b.last("LogoutSession")
		if call.sessionID != "sess-1" || call.userID != "user-1" || call.role != "USER" {
			t.Fatalf("call %#v", call)
		}
		if !b.has("Allow") || !b.has("Gate") {
			t.Fatalf("calls %#v", b.snapshot())
		}
	})

	t.Run("logout disabled", func(t *testing.T) {
		b.reset()
		b.gateEnabled = false
		text, isErr := callNamed(t, cs, "logout_session", map[string]any{"sessionId": "sess-1"})
		if !isErr || text != "Session not enabled" {
			t.Fatalf("text %q err %v", text, isErr)
		}
		if b.has("LogoutSession") {
			t.Fatal("logout called")
		}
	})

	t.Run("logout stranger", func(t *testing.T) {
		b.reset()
		b.gateEnabled = true
		b.allowErr = errors.New("Access denied")
		text, isErr := callNamed(t, cs, "logout_session", map[string]any{"sessionId": "sess-1"})
		if !isErr || text != "Access denied" {
			t.Fatalf("text %q err %v", text, isErr)
		}
		if b.has("LogoutSession") || b.has("Gate") {
			t.Fatalf("calls %#v", b.snapshot())
		}
	})

	sessionClient := openMCP(t, b, stored, nil)
	t.Run("session preset id", func(t *testing.T) {
		b.reset()
		b.gateEnabled = false
		b.result = map[string]any{"n": 1}
		text, isErr := callNamed(t, sessionClient, "get_webhooks", nil)
		if isErr {
			t.Fatalf("error %s", text)
		}
		call := b.last("ListWebhooks")
		if call.sessionID != "stored-1" {
			t.Fatalf("session %q", call.sessionID)
		}
		if b.has("Allow") || b.has("Gate") {
			t.Fatal("session preset webhook still gated")
		}
	})
}

// assertCatalog allows only the prose to differ from the capture: names, schemas and annotations are the contract.
func assertCatalog(t *testing.T, catalog []byte, name string, added ...string) {
	t.Helper()
	captured, err := os.ReadFile(filepath.Join("..", "..", "docs", "reference", name))
	if err != nil {
		t.Fatal(err)
	}
	found, err := capture.Compare(captured, catalog, added...)
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	for _, d := range found {
		_, wasString := d.Captured.(string)
		now, _ := d.Document.(string)
		if !wasString || now == "" || !capture.IsText(d.Pointer) {
			t.Errorf("%s %s: captured %v, embedded %v", name, d.Pointer, d.Captured, d.Document)
		}
	}
	if got := capture.Portuguese(catalog); got != "" {
		t.Errorf("%s has Portuguese text: %s", name, got)
	}
}

func assertPresetList(t *testing.T, state *accessState, catalog []byte, count int) {
	t.Helper()
	preset := state.preset()
	log := &bodyLog{}
	cs := openMCP(t, newFake(), state, log)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	listed, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatalf("list %s: %v", preset, err)
	}
	if len(listed.Tools) != count {
		t.Fatalf("%s client tools %d", preset, len(listed.Tools))
	}
	for _, tool := range listed.Tools {
		schema := schemaMap(t, tool.InputSchema)
		if schema["$schema"] == nil || schema["type"] != "object" || schema["properties"] == nil {
			t.Fatalf("%s dropped schema keys %#v", tool.Name, schema)
		}
	}
	got := toolsFromLog(t, log)
	if len(got) != count {
		t.Fatalf("%s wire tools %d", preset, len(got))
	}
	ref := catalogTools(t, catalog)
	if len(ref) != count {
		t.Fatalf("%s embedded tools %d", preset, len(ref))
	}
	byName := make(map[string]wireTool, len(ref))
	for _, tool := range ref {
		if _, ok := byName[tool.Name]; ok {
			t.Fatalf("duplicate %s", tool.Name)
		}
		byName[tool.Name] = tool
	}
	seen := make(map[string]bool, len(got))
	for _, tool := range got {
		want, ok := byName[tool.Name]
		if !ok {
			t.Fatalf("unexpected %s", tool.Name)
		}
		seen[tool.Name] = true
		if tool.Description != want.Description {
			t.Fatalf("%s description", tool.Name)
		}
		wantSchema := want.InputSchema
		if tool.Name == "get_webhook_logs" {
			wantSchema = withLogDates(wantSchema)
		}
		compact, err := compactJSON(wantSchema)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(tool.InputSchema, compact) {
			t.Fatalf("%s schema\n got %s\nwant %s", tool.Name, tool.InputSchema, compact)
		}
		sameAnnotations(t, tool.Name, tool.Annotations, want.Annotations)
	}
	if len(seen) != len(ref) {
		t.Fatalf("%s missing tools", preset)
	}
}

type wireTool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
	Annotations json.RawMessage `json:"annotations"`
}

func catalogTools(t *testing.T, raw []byte) []wireTool {
	t.Helper()
	var tools []wireTool
	if err := json.Unmarshal(raw, &tools); err != nil {
		t.Fatal(err)
	}
	return tools
}

func toolsFromLog(t *testing.T, log *bodyLog) []wireTool {
	t.Helper()
	var found []wireTool
	var sawStream bool
	for _, rec := range log.snapshot() {
		for _, msg := range payloads(rec.body) {
			var env struct {
				Result struct {
					Tools []wireTool `json:"tools"`
				} `json:"result"`
			}
			if err := json.Unmarshal(msg, &env); err != nil || len(env.Result.Tools) == 0 {
				continue
			}
			if len(env.Result.Tools) > len(found) {
				found = env.Result.Tools
				sawStream = bytes.Contains([]byte(rec.contentType), []byte("text/event-stream"))
			}
		}
	}
	if len(found) == 0 {
		t.Fatal("tools/list missing")
	}
	if !sawStream {
		t.Fatal("tools/list was not text/event-stream")
	}
	return found
}

func payloads(body []byte) [][]byte {
	if bytes.Contains(body, []byte("data:")) {
		return sseData(body)
	}
	body = bytes.TrimSpace(body)
	if len(body) == 0 {
		return nil
	}
	return [][]byte{body}
}

func sseData(body []byte) [][]byte {
	var out [][]byte
	var data [][]byte
	flush := func() {
		if len(data) == 0 {
			return
		}
		out = append(out, bytes.Join(data, []byte("\n")))
		data = nil
	}
	for _, line := range bytes.Split(body, []byte("\n")) {
		line = bytes.TrimRight(line, "\r")
		if len(line) == 0 {
			flush()
			continue
		}
		if !bytes.HasPrefix(line, []byte("data:")) {
			continue
		}
		value := bytes.TrimPrefix(line, []byte("data:"))
		value = bytes.TrimPrefix(value, []byte(" "))
		data = append(data, append([]byte(nil), value...))
	}
	flush()
	return out
}

func sameAnnotations(t *testing.T, name string, gotRaw, wantRaw json.RawMessage) {
	t.Helper()
	got := jsonObject(t, gotRaw)
	want := jsonObject(t, wantRaw)
	for key, wantVal := range want {
		if diff := cmp.Diff(wantVal, got[key]); diff != "" {
			t.Fatalf("%s annotation %s: %s", name, key, diff)
		}
	}
	for key, gotVal := range got {
		if _, ok := want[key]; ok {
			continue
		}
		if key == "idempotentHint" && gotVal == false {
			continue
		}
		t.Fatalf("%s extra annotation %s=%v", name, key, gotVal)
	}
}

func jsonObject(t *testing.T, raw json.RawMessage) map[string]any {
	t.Helper()
	if len(bytes.TrimSpace(raw)) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return map[string]any{}
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var out map[string]any
	if err := dec.Decode(&out); err != nil {
		t.Fatal(err)
	}
	if out == nil {
		return map[string]any{}
	}
	return out
}

func schemaMap(t *testing.T, raw any) map[string]any {
	t.Helper()
	switch v := raw.(type) {
	case map[string]any:
		return v
	case json.RawMessage:
		return jsonObject(t, v)
	default:
		encoded, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return jsonObject(t, encoded)
	}
}

type recordedCall struct {
	method    string
	userID    string
	role      string
	sessionID string
	kind      string
	args      map[string]any
	data      map[string]any
	ids       []string
}

type fakeBackend struct {
	mu            sync.Mutex
	calls         []recordedCall
	allowErr      error
	gateErr       error
	err           error
	result        any
	gateEnabled   bool
	gateConnected bool
}

func newFake() *fakeBackend {
	return &fakeBackend{gateEnabled: true, gateConnected: true}
}

func (f *fakeBackend) reset() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = nil
	f.allowErr = nil
	f.gateErr = nil
	f.err = nil
	f.result = nil
	f.gateEnabled = true
	f.gateConnected = true
}

func (f *fakeBackend) note(call recordedCall) {
	call.args = cloneArgs(call.args)
	call.data = cloneArgs(call.data)
	if call.ids != nil {
		call.ids = append([]string(nil), call.ids...)
	}
	f.mu.Lock()
	f.calls = append(f.calls, call)
	f.mu.Unlock()
}

func (f *fakeBackend) outcome() (any, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.result, f.err
}

func (f *fakeBackend) has(method string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, call := range f.calls {
		if call.method == method {
			return true
		}
	}
	return false
}

func (f *fakeBackend) last(method string) recordedCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	var found recordedCall
	for _, call := range f.calls {
		if call.method == method {
			found = call
		}
	}
	return found
}

func (f *fakeBackend) snapshot() []recordedCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]recordedCall(nil), f.calls...)
}

func (f *fakeBackend) Allow(_ context.Context, userID, role, sessionID string) error {
	f.note(recordedCall{method: "Allow", userID: userID, role: role, sessionID: sessionID})
	return f.allowErr
}

func (f *fakeBackend) Gate(_ context.Context, sessionID string) (bool, bool, error) {
	f.note(recordedCall{method: "Gate", sessionID: sessionID})
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.gateEnabled, f.gateConnected, f.gateErr
}

func (f *fakeBackend) ListSessions(_ context.Context, userID, role string, args map[string]any) (any, error) {
	f.note(recordedCall{method: "ListSessions", userID: userID, role: role, args: args})
	return f.outcome()
}

func (f *fakeBackend) CreateSession(_ context.Context, userID, role string, data map[string]any) (any, error) {
	f.note(recordedCall{method: "CreateSession", userID: userID, role: role, data: data})
	return f.outcome()
}

func (f *fakeBackend) GetSession(_ context.Context, userID, role, sessionID string) (any, error) {
	f.note(recordedCall{method: "GetSession", userID: userID, role: role, sessionID: sessionID})
	return f.outcome()
}

func (f *fakeBackend) UpdateSession(_ context.Context, userID, role, sessionID string, data map[string]any) (any, error) {
	f.note(recordedCall{method: "UpdateSession", userID: userID, role: role, sessionID: sessionID, data: data})
	return f.outcome()
}

func (f *fakeBackend) DeleteSession(_ context.Context, userID, role, sessionID string) (any, error) {
	f.note(recordedCall{method: "DeleteSession", userID: userID, role: role, sessionID: sessionID})
	return f.outcome()
}

func (f *fakeBackend) ConnectSession(_ context.Context, userID, role, sessionID string) (any, error) {
	f.note(recordedCall{method: "ConnectSession", userID: userID, role: role, sessionID: sessionID})
	return f.outcome()
}

func (f *fakeBackend) LogoutSession(_ context.Context, userID, role, sessionID string) (any, error) {
	f.note(recordedCall{method: "LogoutSession", userID: userID, role: role, sessionID: sessionID})
	return f.outcome()
}

func (f *fakeBackend) ListWebhooks(_ context.Context, sessionID string, args map[string]any) (any, error) {
	f.note(recordedCall{method: "ListWebhooks", sessionID: sessionID, args: args})
	return f.outcome()
}

func (f *fakeBackend) CreateWebhook(_ context.Context, sessionID string, data map[string]any) (any, error) {
	f.note(recordedCall{method: "CreateWebhook", sessionID: sessionID, data: data})
	return f.outcome()
}

func (f *fakeBackend) ListWebhookLogs(_ context.Context, sessionID, webhookID string, args map[string]any) (any, error) {
	f.note(recordedCall{method: "ListWebhookLogs", sessionID: sessionID, ids: []string{webhookID}, args: args})
	return f.outcome()
}

func (f *fakeBackend) GetWebhookLog(_ context.Context, sessionID, webhookID, logID string) (any, error) {
	f.note(recordedCall{method: "GetWebhookLog", sessionID: sessionID, ids: []string{webhookID, logID}})
	return f.outcome()
}

func (f *fakeBackend) RetryWebhookLog(_ context.Context, sessionID, webhookID, logID string) (any, error) {
	f.note(recordedCall{method: "RetryWebhookLog", sessionID: sessionID, ids: []string{webhookID, logID}})
	return f.outcome()
}

func (f *fakeBackend) UpdateWebhook(_ context.Context, sessionID, webhookID string, data map[string]any) (any, error) {
	f.note(recordedCall{method: "UpdateWebhook", sessionID: sessionID, ids: []string{webhookID}, data: data})
	return f.outcome()
}

func (f *fakeBackend) DeleteWebhook(_ context.Context, sessionID, webhookID string) (any, error) {
	f.note(recordedCall{method: "DeleteWebhook", sessionID: sessionID, ids: []string{webhookID}})
	return f.outcome()
}

func (f *fakeBackend) SendMessage(_ context.Context, sessionID, kind string, data map[string]any) (any, error) {
	f.note(recordedCall{method: "SendMessage", sessionID: sessionID, kind: kind, data: data})
	return f.outcome()
}

func (f *fakeBackend) CreateMediaUpload(_ context.Context, sessionID, kind string, size int64) (any, error) {
	f.note(recordedCall{method: "CreateMediaUpload", sessionID: sessionID, kind: kind, args: map[string]any{"size": size}})
	return f.outcome()
}

func (f *fakeBackend) DeleteMessage(_ context.Context, sessionID, messageID string) (any, error) {
	f.note(recordedCall{method: "DeleteMessage", sessionID: sessionID, ids: []string{messageID}})
	return f.outcome()
}

func (f *fakeBackend) EditMessage(_ context.Context, sessionID, messageID string, data map[string]any) (any, error) {
	f.note(recordedCall{method: "EditMessage", sessionID: sessionID, ids: []string{messageID}, data: data})
	return f.outcome()
}

func (f *fakeBackend) SearchMessages(_ context.Context, sessionID string, args map[string]any) (any, error) {
	f.note(recordedCall{method: "SearchMessages", sessionID: sessionID, args: args})
	return f.outcome()
}

func (f *fakeBackend) CreateMediaDownload(_ context.Context, sessionID, conversationID, messageID string) (any, error) {
	f.note(recordedCall{method: "CreateMediaDownload", sessionID: sessionID, ids: []string{conversationID, messageID}})
	return f.outcome()
}

func (f *fakeBackend) TranscribeVoiceMessage(_ context.Context, userID, sessionID, conversationID, messageID string) (any, error) {
	f.note(recordedCall{method: "TranscribeVoiceMessage", sessionID: sessionID, ids: []string{userID, conversationID, messageID}})
	return f.outcome()
}

func (f *fakeBackend) GetMessageMedia(_ context.Context, sessionID, conversationID, messageID string) (any, error) {
	f.note(recordedCall{method: "GetMessageMedia", sessionID: sessionID, ids: []string{conversationID, messageID}})
	return f.outcome()
}

func (f *fakeBackend) SendReaction(_ context.Context, sessionID, conversationID, messageID, emoji string) (any, error) {
	f.note(recordedCall{method: "SendReaction", sessionID: sessionID, ids: []string{conversationID, messageID, emoji}})
	return f.outcome()
}

func (f *fakeBackend) FetchOlderMessages(_ context.Context, sessionID, conversationID string) (any, error) {
	f.note(recordedCall{method: "FetchOlderMessages", sessionID: sessionID, ids: []string{conversationID}})
	return f.outcome()
}

func (f *fakeBackend) MarkConversation(_ context.Context, sessionID, conversationID string, read bool) (any, error) {
	f.note(recordedCall{method: "MarkConversation", sessionID: sessionID, ids: []string{conversationID}, args: map[string]any{"read": read}})
	return f.outcome()
}

func (f *fakeBackend) ListLabels(_ context.Context, sessionID string) (any, error) {
	f.note(recordedCall{method: "ListLabels", sessionID: sessionID})
	return f.outcome()
}

func (f *fakeBackend) SetConversationLabels(_ context.Context, sessionID, conversationID string, labelIDs []string) (any, error) {
	f.note(recordedCall{method: "SetConversationLabels", sessionID: sessionID, ids: append([]string{conversationID}, labelIDs...)})
	return f.outcome()
}

func (f *fakeBackend) ListContacts(_ context.Context, sessionID, query string, limit int, cursor string) (any, error) {
	f.note(recordedCall{method: "ListContacts", sessionID: sessionID, args: map[string]any{"query": query, "limit": limit, "cursor": cursor}})
	return f.outcome()
}

func (f *fakeBackend) SaveContact(_ context.Context, sessionID string, data map[string]any) (any, error) {
	f.note(recordedCall{method: "SaveContact", sessionID: sessionID, data: data})
	return f.outcome()
}

func (f *fakeBackend) ListConversations(_ context.Context, sessionID, query, labelID string, limit int, cursor string) (any, error) {
	f.note(recordedCall{method: "ListConversations", sessionID: sessionID, args: map[string]any{
		"query": query, "labelId": labelID, "limit": limit, "cursor": cursor,
	}})
	return f.outcome()
}

func (f *fakeBackend) ListMessages(_ context.Context, sessionID, conversationID string, limit int, before, after string) (any, error) {
	f.note(recordedCall{method: "ListMessages", sessionID: sessionID, ids: []string{conversationID}, args: map[string]any{
		"limit": limit, "before": before, "after": after,
	}})
	return f.outcome()
}

func (f *fakeBackend) ListGroups(_ context.Context, sessionID string) (any, error) {
	f.note(recordedCall{method: "ListGroups", sessionID: sessionID})
	return f.outcome()
}

func (f *fakeBackend) GroupParticipants(_ context.Context, sessionID, groupID string) (any, error) {
	f.note(recordedCall{method: "GroupParticipants", sessionID: sessionID, ids: []string{groupID}})
	return f.outcome()
}

func (f *fakeBackend) ListGroupMessages(_ context.Context, sessionID, groupID string, limit int, before, after string) (any, error) {
	f.note(recordedCall{method: "ListGroupMessages", sessionID: sessionID, ids: []string{groupID}, args: map[string]any{
		"limit": limit, "before": before, "after": after,
	}})
	return f.outcome()
}

func (f *fakeBackend) CreateGroup(_ context.Context, sessionID string, data map[string]any) (any, error) {
	f.note(recordedCall{method: "CreateGroup", sessionID: sessionID, data: data})
	return f.outcome()
}

func (f *fakeBackend) UpdateGroup(_ context.Context, sessionID, groupID string, data map[string]any) (any, error) {
	f.note(recordedCall{method: "UpdateGroup", sessionID: sessionID, ids: []string{groupID}, data: data})
	return f.outcome()
}

func (f *fakeBackend) ChangeParticipants(_ context.Context, sessionID, groupID, action string, participants []string) (any, error) {
	f.note(recordedCall{method: "ChangeParticipants", sessionID: sessionID, kind: action, ids: append([]string{groupID}, participants...)})
	return f.outcome()
}

func (f *fakeBackend) SendGroupInvite(_ context.Context, sessionID, groupID string, data map[string]any) (any, error) {
	f.note(recordedCall{method: "SendGroupInvite", sessionID: sessionID, ids: []string{groupID}, data: data})
	return f.outcome()
}

func (f *fakeBackend) UpdateGroupPicture(_ context.Context, sessionID string, data map[string]any) (any, error) {
	f.note(recordedCall{method: "UpdateGroupPicture", sessionID: sessionID, data: data})
	return f.outcome()
}

func (f *fakeBackend) GetDisplayPicture(_ context.Context, sessionID, identifier string) (any, error) {
	f.note(recordedCall{method: "GetDisplayPicture", sessionID: sessionID, ids: []string{identifier}})
	return f.outcome()
}

func (f *fakeBackend) UpdateDisplayPicture(_ context.Context, sessionID string, data map[string]any) (any, error) {
	f.note(recordedCall{method: "UpdateDisplayPicture", sessionID: sessionID, data: data})
	return f.outcome()
}

func (f *fakeBackend) UpdateProfileStatus(_ context.Context, sessionID, status string) (any, error) {
	f.note(recordedCall{method: "UpdateProfileStatus", sessionID: sessionID, kind: status})
	return f.outcome()
}

func (f *fakeBackend) UpdateProfileName(_ context.Context, sessionID, name string) (any, error) {
	f.note(recordedCall{method: "UpdateProfileName", sessionID: sessionID, kind: name})
	return f.outcome()
}

func (f *fakeBackend) IsOnWhatsApp(_ context.Context, sessionID, jid string) (any, error) {
	f.note(recordedCall{method: "IsOnWhatsApp", sessionID: sessionID, ids: []string{jid}})
	return f.outcome()
}

func (f *fakeBackend) GetAbout(_ context.Context, sessionID, jid string) (any, error) {
	f.note(recordedCall{method: "GetAbout", sessionID: sessionID, ids: []string{jid}})
	return f.outcome()
}

func (f *fakeBackend) BlockContact(_ context.Context, sessionID, jid string) (any, error) {
	f.note(recordedCall{method: "BlockContact", sessionID: sessionID, ids: []string{jid}})
	return f.outcome()
}

func (f *fakeBackend) UnblockContact(_ context.Context, sessionID, jid string) (any, error) {
	f.note(recordedCall{method: "UnblockContact", sessionID: sessionID, ids: []string{jid}})
	return f.outcome()
}

func cloneArgs(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	out := make(map[string]any, len(in))
	for key, val := range in {
		out[key] = val
	}
	return out
}

var _ Backend = (*fakeBackend)(nil)

type bodyLog struct {
	mu   sync.Mutex
	recs []loggedBody
}

type loggedBody struct {
	contentType string
	body        []byte
}

// wrap records each part of an answer before the client gets it. The handler can still run after the client has read
// the whole answer, so a record made at its end could come too late for the test.
func (l *bodyLog) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		l.mu.Lock()
		at := len(l.recs)
		l.recs = append(l.recs, loggedBody{})
		l.mu.Unlock()
		next.ServeHTTP(&teeWriter{ResponseWriter: w, log: l, at: at}, r)
	})
}

func (l *bodyLog) snapshot() []loggedBody {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]loggedBody, len(l.recs))
	for i, rec := range l.recs {
		out[i] = loggedBody{contentType: rec.contentType, body: bytes.Clone(rec.body)}
	}
	return out
}

type teeWriter struct {
	http.ResponseWriter
	log *bodyLog
	at  int
}

func (w *teeWriter) Write(p []byte) (int, error) {
	w.log.mu.Lock()
	rec := &w.log.recs[w.at]
	rec.contentType = w.Header().Get("Content-Type")
	rec.body = append(rec.body, p...)
	w.log.mu.Unlock()
	return w.ResponseWriter.Write(p)
}

func (w *teeWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *teeWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func openMCP(t *testing.T, backend Backend, state *accessState, log *bodyLog) *mcp.ClientSession {
	t.Helper()
	handler := Handler(1<<20, backend)
	var httpHandler http.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r = r.WithContext(withAccess(r.Context(), state))
		handler.ServeHTTP(w, r)
	})
	if log != nil {
		httpHandler = log.wrap(httpHandler)
	}
	srv := httptest.NewServer(httpHandler)
	t.Cleanup(srv.Close)
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	t.Cleanup(cancel)
	client := mcp.NewClient(&mcp.Implementation{Name: "zappaz-test", Version: "test"}, nil)
	httpClient := srv.Client()
	httpClient.Timeout = 20 * time.Second
	session, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint:             srv.URL,
		HTTPClient:           httpClient,
		MaxRetries:           -1,
		DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		t.Fatalf("connect: %v", err)
	}
	t.Cleanup(func() {
		if err := session.Close(); err != nil {
			t.Errorf("close session: %v", err)
		}
	})
	return session
}

func callNamed(t *testing.T, session *mcp.ClientSession, name string, args map[string]any) (string, bool) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	// A nil map stored in any is JSON null. Leave the field unset so the client sends {}.
	params := &mcp.CallToolParams{Name: name}
	if args != nil {
		params.Arguments = args
	}
	res, err := session.CallTool(ctx, params)
	if err != nil {
		t.Fatalf("call %s: %v", name, err)
	}
	return resultText(t, res), res.IsError
}

func resultText(t *testing.T, res *mcp.CallToolResult) string {
	t.Helper()
	if res == nil || len(res.Content) != 1 {
		t.Fatalf("content %#v", res)
	}
	text, ok := res.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("content %T", res.Content[0])
	}
	return text.Text
}

func mustTool(t *testing.T, name string) catalogTool {
	t.Helper()
	for _, tool := range userCatalog {
		if tool.Name == name {
			return tool
		}
	}
	t.Fatal(name)
	return catalogTool{}
}
