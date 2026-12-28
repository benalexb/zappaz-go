package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/benalexb/zappaz-go/internal/auth"
	"github.com/benalexb/zappaz-go/internal/media"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMCPSearchMessages(t *testing.T) {
	c := newChatTools(t)
	ana := c.addChat(t, c.session, "5511988887777@s.whatsapp.net", "Ana Souza", "5511988887777")
	family := c.addChat(t, c.session, "1203630001@g.us", "Family", "")
	c.addMessage(t, c.session, ana, "address", "O endereço da oficina é Rua A, 10")
	c.addMessage(t, c.session, ana, "thanks", "Obrigado")
	c.addMessage(t, c.session, family, "in-group", "qual o endereco?")
	search := func(args map[string]any) ([]string, mcpPage[mcpFound]) {
		t.Helper()
		page, _ := readPage[mcpFound](t, c, "search_messages", args)
		ids := []string{}
		for _, item := range page.Data {
			ids = append(ids, item.Message.MessageID)
		}
		return ids, page
	}
	ids, page := search(map[string]any{"query": "ENDERECO"})
	if !slices.Equal(ids, []string{"in-group", "address"}) || page.Page.HasMore {
		t.Fatal(ids, page.Page)
	}
	want := mcpFound{ConversationID: ana, Chat: "Ana Souza", JID: "5511988887777@s.whatsapp.net", Position: page.Data[1].Position, Message: page.Data[1].Message}
	if got := page.Data[1]; !equalJSON(t, got, want) || got.Message.Text != "O endereço da oficina é Rua A, 10" || got.Message.SenderName != "Ana" {
		t.Fatalf("%+v", got)
	}
	// The way from a result to the messages around it.
	if around, _ := c.messages(t, map[string]any{"conversationId": ana, "after": page.Data[1].Position}); !slices.Equal(around, []string{"thanks"}) {
		t.Fatal(around)
	}
	if got, _ := search(map[string]any{"query": "endereco", "conversationId": ana, "fromMe": false, "since": "2026-12-28T07:01:00-03:00", "until": "2026-12-28T10:02:00Z"}); !slices.Equal(got, []string{"address"}) {
		t.Fatal(got)
	}
	first, page := search(map[string]any{"query": "endereco", "limit": 1})
	if !page.Page.HasMore || page.Page.NextCursor == nil {
		t.Fatal(first, page.Page)
	}
	if rest, _ := search(map[string]any{"query": "endereco", "limit": 1, "cursor": *page.Page.NextCursor}); !slices.Equal(rest, []string{"address"}) {
		t.Fatal(rest)
	}
	if got, _ := search(map[string]any{"query": "a\x00b"}); len(got) != 0 {
		t.Fatal(got)
	}
	c.refused(t, "search_messages", map[string]any{"query": "a", "since": "2026-12-28"}, "since needs a date, a time and a time zone, such as 2026-12-28T00:00:00-03:00")
	c.refused(t, "search_messages", map[string]any{"query": "a", "since": "x", "until": "y"}, "since needs a date, a time and a time zone, such as 2026-12-28T00:00:00-03:00")
	c.refused(t, "search_messages", map[string]any{"query": "a", "conversationId": "x"}, "Input validation error: Invalid arguments for tool search_messages: conversationId: Invalid UUID")
	c.refused(t, "search_messages", map[string]any{"query": " "}, "The text to search is empty")

	// A page with long texts ends early, and its cursor goes on after it.
	for _, id := range []string{"long1", "long2", "long3"} {
		c.addMessage(t, c.session, ana, id, "receita "+strings.Repeat("x", 60_000))
	}
	ids, page = search(map[string]any{"query": "receita"})
	if !slices.Equal(ids, []string{"long3"}) || !page.Page.HasMore {
		t.Fatal(ids, page.Page)
	}
	if ids, _ = search(map[string]any{"query": "receita", "cursor": *page.Page.NextCursor}); !slices.Equal(ids, []string{"long2"}) {
		t.Fatal(ids)
	}
}

func TestMCPGetMessageMedia(t *testing.T) {
	c := newChatTools(t)
	dir := t.TempDir()
	c.backend.files = &media.Service{Pool: c.pool, MaxBytes: 1 << 20, Download: func(_ context.Context, _ string, env *normalize.Envelope, _ int64) (media.Payload, error) {
		path := filepath.Join(dir, env.Key().ID)
		info, err := os.Stat(path)
		if err != nil {
			return media.Payload{}, errors.New("410 from WhatsApp")
		}
		return media.Payload{Path: path, Size: info.Size(), Remove: func() {}}, nil
	}}
	c.exec(t, `UPDATE wa_sessions SET enabled = true, status = 'open' WHERE id = $1`, c.session)
	ana := c.addChat(t, c.session, "5511988887777@s.whatsapp.net", "Ana", "5511988887777")
	var photo bytes.Buffer
	if err := png.Encode(&photo, image.NewRGBA(image.Rect(0, 0, 30, 20))); err != nil {
		t.Fatal(err)
	}
	add := func(messageID, kind, mime, name string, body []byte) {
		t.Helper()
		c.addMessage(t, c.session, ana, messageID, "")
		c.exec(t, `UPDATE wa_messages SET type = $2, raw_content = $3 WHERE message_id = $1`, messageID, kind, rawEnvelope(t, messageID))
		c.exec(t, `INSERT INTO wa_message_media (id, session_id, conversation_id, message_id, kind, mime_type, file_name, size)
			SELECT $1, session_id, conversation_id, id, $3, $4, $5, 1500 FROM wa_messages WHERE message_id = $2`, uuid.NewString(), messageID, kind, mime, name)
		if body != nil {
			if err := os.WriteFile(filepath.Join(dir, messageID), body, 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	add("photo", "image", "image/jpeg", "", photo.Bytes())
	add("sticker", "sticker", "image/webp", "", []byte("RIFF, but not an image"))
	add("table", "document", "text/csv", "prices.csv", []byte("item;price\nbolt;1"))
	add("long", "document", "text/plain", "long.txt", []byte(strings.Repeat("a", 70_000)))
	add("empty", "document", "text/plain", "empty.txt", []byte{})
	add("feed", "document", "text/plain", "feed.txt", []byte("a\fb"))
	add("report", "document", "application/pdf", "report.pdf", nil)
	add("gone", "image", "image/jpeg", "", nil)
	c.addMessage(t, c.session, ana, "text", "oi")
	ask := func(id string) map[string]any { return map[string]any{"conversationId": ana, "messageId": id} }

	res, err := c.client.CallTool(t.Context(), &mcp.CallToolParams{Name: "get_message_media", Arguments: ask("photo")})
	if err != nil || res.IsError || len(res.Content) != 2 {
		t.Fatalf("%v %+v", err, res)
	}
	shown, ok := res.Content[1].(*mcp.ImageContent)
	if !ok || shown.MIMEType != "image/jpeg" {
		t.Fatalf("%+v", res.Content[1])
	}
	if cfg, err := jpeg.DecodeConfig(bytes.NewReader(shown.Data)); err != nil || cfg.Width != 30 || cfg.Height != 20 {
		t.Fatal(err, cfg)
	}
	if text := res.Content[0].(*mcp.TextContent).Text; text != `{"messageId":"photo","type":"image","description":"Image, 1.5 kB","shown":true}` {
		t.Fatal(text)
	}
	for id, want := range map[string]string{
		"table":   `{"messageId":"table","type":"document","description":"Document, \"prices.csv\", \"text/csv\", 1.5 kB","shown":true,"content":"item;price\nbolt;1"}`,
		"empty":   `{"messageId":"empty","type":"document","description":"Document, \"empty.txt\", \"text/plain\", 1.5 kB","shown":true,"note":"The file is empty."}`,
		"feed":    `{"messageId":"feed","type":"document","description":"Document, \"feed.txt\", \"text/plain\", 1.5 kB","shown":true,"content":"a b"}`,
		"report":  `{"messageId":"report","type":"document","description":"Document, \"report.pdf\", \"application/pdf\", 1.5 kB","shown":false,"note":"This kind of file cannot be opened here. The user can open it in Zappaz or on the phone."}`,
		"sticker": `{"messageId":"sticker","type":"sticker","description":"Sticker, 1.5 kB","shown":false,"note":"The content of the file cannot be shown here. It may be damaged, animated, too large, in an unusual text encoding, or of another type than its name says."}`,
		"long":    `{"messageId":"long","type":"document","description":"Document, \"long.txt\", \"text/plain\", 1.5 kB","shown":true,"note":"The file is longer. This is its start.","content":"` + strings.Repeat("a", 65_536) + `…"}`,
	} {
		if text, isErr := c.call(t, "get_message_media", ask(id)); isErr || text != want {
			t.Errorf("%s: %.300s", id, text)
		}
	}
	c.refused(t, "get_message_media", ask("gone"), "Media is no longer available")
	c.refused(t, "get_message_media", ask("text"), "The message has no file")
	c.refused(t, "get_message_media", ask("absent"), "Message not found")
	c.refused(t, "get_message_media", ask("a\x00"), "Message not found")
	c.exec(t, `UPDATE wa_messages SET deleted_at = now() WHERE message_id = 'photo'`)
	c.refused(t, "get_message_media", ask("photo"), "The message was deleted")
	c.exec(t, `UPDATE wa_sessions SET status = 'close' WHERE id = $1`, c.session)
	c.refused(t, "get_message_media", ask("table"), "Session is disconnected")
}

func TestMCPSendReaction(t *testing.T) {
	c := newChatTools(t)
	c.exec(t, `UPDATE wa_sessions SET enabled = true, status = 'open', jid = '5511000000000@s.whatsapp.net' WHERE id = $1`, c.session)
	ana := c.addChat(t, c.session, "5511988887777@s.whatsapp.net", "Ana", "5511988887777")
	c.addMessage(t, c.session, ana, "hello", "oi")
	ask := func(id, emoji string) map[string]any {
		return map[string]any{"conversationId": ana, "messageId": id, "emoji": emoji}
	}
	text, isErr := c.call(t, "send_reaction", ask("hello", "👍"))
	if isErr || !strings.Contains(text, `"messageId":"hello"`) || !strings.Contains(text, `"reactions":[{"emoji":"👍","fromMe":true,"senderJid":"5511000000000@s.whatsapp.net"}]`) {
		t.Fatal(text)
	}
	if text, isErr = c.call(t, "send_reaction", ask("hello", "")); isErr || strings.Contains(text, "reactions") {
		t.Fatal(text)
	}
	c.refused(t, "send_reaction", ask("hello", "yes"), "Input validation error: Invalid arguments for tool send_reaction: emoji: Send exactly one emoji, or an empty text to remove the reaction")
	c.refused(t, "send_reaction", ask("absent", "👍"), "Message not found")
	if !slices.Equal(c.sender.reactions, []string{"hello 👍", "hello "}) {
		t.Fatal(c.sender.reactions)
	}
	c.sender.reactErr = errors.New("offline")
	c.refused(t, "send_reaction", ask("hello", "👍"), "WhatsApp reaction could not be confirmed")
}

func equalJSON(t *testing.T, a, b any) bool {
	t.Helper()
	x, errX := json.Marshal(a)
	y, errY := json.Marshal(b)
	if errX != nil || errY != nil {
		t.Fatal(errX, errY)
	}
	return bytes.Equal(x, y)
}

func rawEnvelope(t *testing.T, id string) []byte {
	t.Helper()
	raw, err := normalize.EncodeRaw(mcpSendEnv(id))
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// The same tools, with the session in the arguments.
func TestMCPChatToolsInUserPreset(t *testing.T) {
	c := newChatTools(t)
	c.exec(t, `UPDATE wa_sessions SET enabled = true, status = 'open', jid = '5511000000000@s.whatsapp.net' WHERE id = $1`, c.session)
	ana := c.addChat(t, c.session, "5511988887777@s.whatsapp.net", "Ana", "5511988887777")
	c.addMessage(t, c.session, ana, "hello", "oi")
	c.client = mcpClient(t, connectedBackend{c.backend}, mcpGate{user: auth.User{ID: "admin", Role: "ADMIN"}, session: auth.WASession{ID: c.session, Enabled: true}}, map[string]string{
		"X-Zappaz-Preset": "user",
	})
	for tool, args := range map[string]map[string]any{
		"search_messages":         {"query": "oi"},
		"send_reaction":           {"conversationId": ana, "messageId": "hello", "emoji": "👍"},
		"mark_conversation":       {"conversationId": ana, "read": true},
		"list_labels":             {},
		"set_conversation_labels": {"conversationId": ana, "labelIds": []string{}},
		"list_contacts":           {},
		"save_contact":            {"phoneNumber": "5511977776666", "name": "Beto"},
	} {
		c.refused(t, tool, args, "Input validation error: Invalid arguments for tool "+tool+": sessionId: Invalid input: expected string, received undefined")
		args["sessionId"] = c.session
		if text, isErr := c.call(t, tool, args); isErr {
			t.Errorf("%s: %s", tool, text)
		}
	}
}
