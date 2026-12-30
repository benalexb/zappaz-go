package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/ai"
	"github.com/benalexb/zappaz-go/internal/auth"
	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/benalexb/zappaz-go/internal/httpapi"
	"github.com/benalexb/zappaz-go/internal/media"
	"github.com/benalexb/zappaz-go/internal/outbound"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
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

// mcpFiles is a chat whose files are not stored, so that every call gets them from WhatsApp.
type mcpFiles struct {
	tools *chatTools
	dir   string
	chat  string
}

func newMCPFiles(t *testing.T, c *chatTools) mcpFiles {
	t.Helper()
	f := mcpFiles{tools: c, dir: t.TempDir(), chat: c.addChat(t, c.session, "5511988887777@s.whatsapp.net", "Ana", "5511988887777")}
	c.backend.files = &media.Service{Pool: c.pool, MaxBytes: 1 << 20, Download: func(_ context.Context, _ string, env *normalize.Envelope, _ int64) (media.Payload, error) {
		path := filepath.Join(f.dir, env.Key().ID)
		info, err := os.Stat(path)
		if err != nil {
			return media.Payload{}, errors.New("410 from WhatsApp")
		}
		return media.Payload{Path: path, Size: info.Size(), Remove: func() {}}, nil
	}}
	c.exec(t, `UPDATE wa_sessions SET enabled = true, status = 'open' WHERE id = $1`, c.session)
	return f
}

// add stores a message with a file. WhatsApp no longer has a file without a body.
func (f mcpFiles) add(t *testing.T, messageID, kind, mime, name string, body []byte) {
	t.Helper()
	c := f.tools
	c.addMessage(t, c.session, f.chat, messageID, "")
	c.exec(t, `UPDATE wa_messages SET type = $2, raw_content = $3 WHERE message_id = $1`, messageID, kind, rawEnvelope(t, messageID))
	c.exec(t, `INSERT INTO wa_message_media (id, session_id, conversation_id, message_id, kind, mime_type, file_name, size)
		SELECT $1, session_id, conversation_id, id, $3, $4, $5, 1500 FROM wa_messages WHERE message_id = $2`, uuid.NewString(), messageID, kind, mime, name)
	if body != nil {
		if err := os.WriteFile(filepath.Join(f.dir, messageID), body, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func (f mcpFiles) ask(messageID string) map[string]any {
	return map[string]any{"conversationId": f.chat, "messageId": messageID}
}

func TestMCPGetMessageMedia(t *testing.T) {
	c := newChatTools(t)
	f := newMCPFiles(t, c)
	var photo bytes.Buffer
	if err := png.Encode(&photo, image.NewRGBA(image.Rect(0, 0, 30, 20))); err != nil {
		t.Fatal(err)
	}
	ana, ask := f.chat, f.ask
	add := func(messageID, kind, mime, name string, body []byte) {
		t.Helper()
		f.add(t, messageID, kind, mime, name, body)
	}
	add("photo", "image", "image/jpeg", "", photo.Bytes())
	add("sticker", "sticker", "image/webp", "", []byte("RIFF, but not an image"))
	add("table", "document", "text/csv", "prices.csv", []byte("item;price\nbolt;1"))
	add("long", "document", "text/plain", "long.txt", []byte(strings.Repeat("a", 70_000)))
	add("empty", "document", "text/plain", "empty.txt", []byte{})
	add("feed", "document", "text/plain", "feed.txt", []byte("a\fb"))
	add("clip", "video", "video/mp4", "", nil)
	add("gone", "image", "image/jpeg", "", nil)
	c.addMessage(t, c.session, ana, "text", "oi")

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
		"clip":    `{"messageId":"clip","type":"video","description":"Video, 1.5 kB","shown":false,"note":"This kind of file cannot be opened here. create_media_download gives a link to it."}`,
		"sticker": `{"messageId":"sticker","type":"sticker","description":"Sticker, 1.5 kB","shown":false,"note":"The content of the file cannot be shown here. It may be damaged, animated, too large, protected with a password, in an unusual text encoding, or of another type than its name says. create_media_download gives a link to it."}`,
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

func TestMCPGetPDF(t *testing.T) {
	for _, bin := range []string{"pdftotext", "pdfinfo"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skip(bin + " is not installed")
		}
	}
	c := newChatTools(t)
	f := newMCPFiles(t, c)
	pdf := func(content string) []byte {
		return fmt.Appendf(nil, "%%PDF-1.4\n1 0 obj\n<</Type/Catalog/Pages 2 0 R>>\nendobj\n2 0 obj\n<</Type/Pages/Kids[3 0 R]/Count 1>>\nendobj\n"+
			"3 0 obj\n<</Type/Page/Parent 2 0 R/MediaBox[0 0 612 792]/Resources<</Font<</F1<</Type/Font/Subtype/Type1/BaseFont/Helvetica>>>>>>/Contents 4 0 R>>\nendobj\n"+
			"4 0 obj\n<</Length %d>>stream\n%s\nendstream\nendobj\ntrailer<</Root 1 0 R>>\n%%%%EOF", len(content), content)
	}
	f.add(t, "invoice", "document", "application/pdf", "invoice.pdf", pdf("BT /F1 12 Tf 72 700 Td (Total: 10) Tj ET"))
	f.add(t, "report", "document", "application/pdf", "report.pdf", []byte("not a PDF"))
	f.add(t, "scan", "document", "application/pdf", "scan.pdf", pdf("0 0 100 100 re f"))
	for id, want := range map[string]string{
		"invoice": `{"messageId":"invoice","type":"document","description":"Document, \"invoice.pdf\", \"application/pdf\", 1.5 kB","pages":1,"shown":true,"content":"Total: 10"}`,
		"report":  `{"messageId":"report","type":"document","description":"Document, \"report.pdf\", \"application/pdf\", 1.5 kB","shown":false,"note":"The content of the file cannot be shown here. It may be damaged, animated, too large, protected with a password, in an unusual text encoding, or of another type than its name says. create_media_download gives a link to it."}`,
		"scan":    `{"messageId":"scan","type":"document","description":"Document, \"scan.pdf\", \"application/pdf\", 1.5 kB","pages":1,"shown":false,"note":"The PDF has no text. It may be a scan. create_media_download gives a link to it."}`,
	} {
		if text, isErr := c.call(t, "get_message_media", f.ask(id)); isErr || text != want {
			t.Errorf("%s: %s", id, text)
		}
	}
	t.Setenv("PATH", t.TempDir())
	want := `{"messageId":"invoice","type":"document","description":"Document, \"invoice.pdf\", \"application/pdf\", 1.5 kB","shown":false,"note":"This server cannot read PDF files, because poppler-utils is not installed. create_media_download gives a link to the file."}`
	if text, isErr := c.call(t, "get_message_media", f.ask("invoice")); isErr || text != want {
		t.Error(text)
	}
}

// From the tool to the file, as an agent does it.
func TestMCPCreateMediaDownload(t *testing.T) {
	c := newChatTools(t)
	f := newMCPFiles(t, c)
	srv := httpapi.New(&config.Config{AppURL: "https://zappaz.test"}, c.pool, httpapi.WithMedia(c.backend.files))
	t.Cleanup(srv.Close)
	c.backend.appURL = "https://zappaz.test"
	f.add(t, "clip", "video", "video/mp4", "", []byte("the video"))
	f.add(t, "report", "document", "application/pdf", "../\x1breport.pdf", []byte("the report"))
	c.addMessage(t, c.session, f.chat, "text", "oi")

	for id, want := range map[string]struct{ body, name, mime, fileName string }{
		"clip":   {"the video", "video", "video/mp4", ""},
		"report": {"the report", "../ report.pdf", "application/pdf", "../ report.pdf"},
	} {
		res, err := c.client.CallTool(t.Context(), &mcp.CallToolParams{Name: "create_media_download", Arguments: f.ask(id)})
		if err != nil || res.IsError || len(res.Content) != 2 {
			t.Fatalf("%s: %v %+v", id, err, res)
		}
		var got mcpDownload
		if err := json.Unmarshal([]byte(res.Content[0].(*mcp.TextContent).Text), &got); err != nil {
			t.Fatal(err)
		}
		left := time.Until(got.ExpiresAt)
		if got.MessageID != id || got.FileName != want.fileName || got.MimeType != want.mime || got.Downloads != 3 || left < 4*time.Minute || left > 5*time.Minute {
			t.Errorf("%s: %+v", id, got)
		}
		link, ok := res.Content[1].(*mcp.ResourceLink)
		if !ok || link.URI != got.URL || link.Name != want.name || link.MIMEType != want.mime {
			t.Errorf("%s: %+v", id, res.Content[1])
		}
		path, ok := strings.CutPrefix(got.URL, "https://zappaz.test")
		if !ok {
			t.Fatal(got.URL)
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK || rec.Body.String() != want.body {
			t.Errorf("%s: %d %s", id, rec.Code, rec.Body)
		}
	}
	c.refused(t, "create_media_download", f.ask("text"), "The message has no file")
	c.refused(t, "create_media_download", f.ask("absent"), "Message not found")
	c.exec(t, `UPDATE wa_messages SET deleted_at = now() WHERE message_id = 'clip'`)
	c.refused(t, "create_media_download", f.ask("clip"), "The message was deleted")
	c.exec(t, `UPDATE wa_sessions SET status = 'close' WHERE id = $1`, c.session)
	c.refused(t, "create_media_download", f.ask("report"), "Session is disconnected")
}

// speechProvider hears one text in every recording, and keeps the keys that it was asked with.
type speechProvider struct {
	text    string
	keys    []string
	started chan struct{} // gets a value for each request, which then waits for open. Can be nil
	open    chan struct{}
}

func (p *speechProvider) Do(_ context.Context, req *http.Request, _ int64) (*outbound.Response, error) {
	if p.started != nil {
		p.started <- struct{}{}
		<-p.open
		return nil, errors.New("connection refused")
	}
	p.keys = append(p.keys, strings.TrimPrefix(req.Header.Get("Authorization"), "Bearer "))
	body, err := json.Marshal(map[string]string{"text": p.text})
	return &outbound.Response{Status: http.StatusOK, Body: body}, err
}

// From the credential to the provider. Everybody pays with their own key, also in a session of somebody else.
func TestMCPTranscribeVoiceMessage(t *testing.T) {
	c := newChatTools(t)
	f := newMCPFiles(t, c)
	provider := &speechProvider{text: "bom dia"}
	svc, err := ai.New(c.pool, strings.Repeat("s", 32), provider, func(ctx context.Context, session, chat, media string) ([]byte, error) {
		file, err := c.backend.files.Retrieve(ctx, session, chat, media, true)
		if err != nil {
			return nil, err
		}
		file.Release()
		return []byte("an MP3 file"), nil
	})
	if err != nil {
		t.Fatal(err)
	}
	c.backend.ai = svc
	const appURL = "http://localhost:3001"
	srv := httpapi.New(&config.Config{AppURL: appURL, AllowedOrigins: []string{appURL}, MediaRequestBodyBytes: 1 << 20}, c.pool, httpapi.WithMCP(c.backend))
	t.Cleanup(srv.Close)

	for _, id := range []string{"hello", "silence", "first", "second", "third", "gone", "deleted"} {
		body := []byte("a recording")
		if id == "gone" {
			body = nil
		}
		f.add(t, id, "audio", "audio/ogg; codecs=opus", "", body)
	}
	c.exec(t, `UPDATE wa_message_media SET voice = true, duration = 12 WHERE kind = 'audio'`)
	c.exec(t, `UPDATE wa_messages SET deleted_at = now() WHERE message_id = 'deleted'`)
	f.add(t, "clip", "video", "video/mp4", "", []byte("a video"))
	c.addMessage(t, c.session, f.chat, "text", "oi")

	var owner string
	if err := c.pool.QueryRow(t.Context(), `SELECT user_id FROM wa_sessions WHERE id = $1`, c.session).Scan(&owner); err != nil {
		t.Fatal(err)
	}
	admin := fixtures.User(t, c.pool, fixtures.UserOpts{Role: "ADMIN"}).ID
	connect := func(user, key string) {
		t.Helper()
		model := "listener"
		if _, err := svc.Create(t.Context(), user, ai.NewConnection{Provider: ai.OpenAI, APIKey: key, Model: "writer", TranscriptionModel: &model}); err != nil {
			t.Fatal(err)
		}
	}
	send := func(headers map[string]string, args map[string]any) *httptest.ResponseRecorder {
		t.Helper()
		body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": "tools/call", "params": map[string]any{"name": "transcribe_voice_message", "arguments": args}})
		if err != nil {
			t.Fatal(err)
		}
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, appURL+"/mcp", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json, text/event-stream")
		for name, value := range headers {
			req.Header.Set(name, value)
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}
	ask := func(headers map[string]string, args map[string]any) (string, bool) {
		t.Helper()
		rec := send(headers, args)
		raw := rec.Body.Bytes()
		if _, data, ok := bytes.Cut(raw, []byte("data: ")); ok {
			raw = data
		}
		var answer struct {
			Result struct {
				IsError bool
				Content []struct{ Text string }
			}
		}
		if err := json.Unmarshal(raw, &answer); err != nil || len(answer.Result.Content) != 1 {
			t.Fatalf("%d %s: %v", rec.Code, rec.Body, err)
		}
		return answer.Result.Content[0].Text, answer.Result.IsError
	}
	key := map[string]string{"X-Api-Key": fixtures.APIKey(t, c.pool, owner).Plaintext, "X-Zappaz-Preset": "session", "X-Zappaz-Session-Id": c.session}
	adminKey := map[string]string{"X-Api-Key": fixtures.APIKey(t, c.pool, admin).Plaintext, "X-Zappaz-Preset": "session", "X-Zappaz-Session-Id": c.session}
	app := map[string]string{"Authorization": "Bearer " + fixtures.OAuthToken(t, c.pool, owner, c.session, appURL+"/mcp")}
	restricted := fixtures.APIKey(t, c.pool, owner)
	c.exec(t, `UPDATE api_keys SET scope = 'session', scope_session_id = $2 WHERE id = $1`, restricted.ID, c.session)
	refused := func(headers map[string]string, id, want string) {
		t.Helper()
		if text, isErr := ask(headers, f.ask(id)); !isErr || text != want {
			t.Errorf("%s: %v %q, want %q", id, isErr, text, want)
		}
	}
	said := func(headers map[string]string, args map[string]any, want string) {
		t.Helper()
		if text, isErr := ask(headers, args); isErr || text != want {
			t.Errorf("%v: %v %q, want %q", args, isErr, text, want)
		}
	}
	paid := func(want ...string) {
		t.Helper()
		if !slices.Equal(provider.keys, want) {
			t.Errorf("asked with %q, want %q", provider.keys, want)
		}
		provider.keys = nil
	}

	const hello = `{"messageId":"hello","description":"Voice message, 12 s, 1.5 kB","text":"bom dia"}`
	refused(key, "hello", "No AI provider is set up for voice messages")
	connect(owner, "key of the owner")
	refused(adminKey, "hello", "No AI provider is set up for voice messages")
	paid()
	said(key, f.ask("hello"), hello)
	paid("key of the owner")
	// The text is stored for the owner, for whom every credential of theirs asks.
	said(key, f.ask("hello"), hello)
	said(app, f.ask("hello"), hello)
	said(map[string]string{"X-Api-Key": restricted.Plaintext}, f.ask("hello"), hello)
	paid()
	refused(adminKey, "hello", "No AI provider is set up for voice messages")
	connect(admin, "key of the admin")
	said(adminKey, f.ask("hello"), hello)
	paid("key of the admin")
	stranger := map[string]string{"X-Api-Key": fixtures.APIKey(t, c.pool, fixtures.User(t, c.pool, fixtures.UserOpts{}).ID).Plaintext, "X-Zappaz-Preset": "session", "X-Zappaz-Session-Id": c.session}
	if rec := send(stranger, f.ask("hello")); rec.Code != http.StatusUnauthorized {
		t.Errorf("stranger: %d %s", rec.Code, rec.Body)
	}
	userPreset := map[string]string{"X-Api-Key": key["X-Api-Key"], "X-Zappaz-Preset": "user"}
	said(userPreset, map[string]any{"conversationId": f.chat, "messageId": "hello", "sessionId": c.session}, hello)
	paid()

	provider.text = ""
	said(key, f.ask("silence"), `{"messageId":"silence","description":"Voice message, 12 s, 1.5 kB","text":"","note":"Nobody speaks in the recording."}`)
	provider.keys = nil

	// What would wait goes to nobody after the app is disconnected.
	provider.started, provider.open = make(chan struct{}), make(chan struct{})
	failed := make(chan string)
	for _, id := range []string{"first", "second"} {
		go func() {
			var answer struct {
				Result struct{ Content []struct{ Text string } }
			}
			_, data, _ := bytes.Cut(send(key, f.ask(id)).Body.Bytes(), []byte("data: "))
			if err := json.Unmarshal(data, &answer); err != nil || len(answer.Result.Content) != 1 {
				failed <- fmt.Sprint(err)
				return
			}
			failed <- answer.Result.Content[0].Text
		}()
		<-provider.started
	}
	refused(app, "third", "2 voice messages of this user are already being transcribed; ask again when one is done")
	close(provider.open)
	for range 2 {
		if text := <-failed; text == "" || strings.Contains(text, "refused") {
			t.Error(text)
		}
	}
	provider.started = nil

	refused(key, "text", "The message has no file")
	refused(key, "clip", "Only voice messages and audio messages can be transcribed, not audio that was sent as a document")
	refused(key, "absent", "Message not found")
	refused(key, "deleted", "The message was deleted")
	refused(key, "gone", "Media is no longer available")
	c.exec(t, `UPDATE wa_sessions SET status = 'close' WHERE id = $1`, c.session)
	c.exec(t, `DELETE FROM ai_transcripts WHERE message_id = (SELECT id FROM wa_messages WHERE message_id = 'silence')`)
	refused(key, "silence", "Session is disconnected")
	said(key, f.ask("hello"), hello)
	paid()

	if text, isErr := c.call(t, "get_message_media", f.ask("hello")); isErr || !strings.Contains(text, "create_media_download gives a link to it. transcribe_voice_message gives the text of what is said.") {
		t.Error(text)
	}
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
	files := newMCPFiles(t, c)
	files.add(t, "photo", "image", "image/jpeg", "", nil)
	ana := files.chat
	c.addMessage(t, c.session, ana, "hello", "oi")
	c.client = mcpClient(t, connectedBackend{c.backend}, mcpGate{user: auth.User{ID: "admin", Role: "ADMIN"}, session: auth.WASession{ID: c.session, Enabled: true}}, map[string]string{
		"X-Zappaz-Preset": "user",
	})
	for tool, args := range map[string]map[string]any{
		"create_media_download":   {"conversationId": ana, "messageId": "photo"},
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
