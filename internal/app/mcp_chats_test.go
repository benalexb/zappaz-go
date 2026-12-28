package app

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/auth"
	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/benalexb/zappaz-go/internal/jsutil"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
	"github.com/benalexb/zappaz-go/internal/wa"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"github.com/benalexb/zappaz-go/internal/waapi"
	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// chatTools calls the chat tools of one session on a real database, as an agent does.
type chatTools struct {
	pool    *pgxpool.Pool
	client  *mcp.ClientSession
	session string
	sender  *mcpSender
	backend *mcpBackend
	minute  int
}

func newChatTools(t *testing.T) *chatTools {
	t.Helper()
	pool := testdb.New(t)
	user := fixtures.User(t, pool, fixtures.UserOpts{})
	session := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: user.ID})
	c := &chatTools{pool: pool, session: session.ID, sender: &mcpSender{result: &wa.SendResult{Env: mcpSendEnv("SENT")}}}
	messages := waapi.Handler{
		Sender: c.sender, Limits: mcpMediaLimits(),
		Signatures: func(context.Context, string) (chat.SignatureConfig, error) { return chat.SignatureConfig{}, nil },
	}
	c.backend = &mcpBackend{sessions: sessionsService(t, pool), messages: messages, chats: chat.New(pool), secret: "test-secret"}
	c.client = mcpClient(t, connectedBackend{c.backend}, mcpGate{session: auth.WASession{ID: session.ID, Enabled: true}}, map[string]string{
		"X-Zappaz-Preset": "session", "X-Zappaz-Session-Id": session.ID, "X-Api-Key": "key",
	})
	return c
}

func (c *chatTools) exec(t *testing.T, sql string, args ...any) {
	t.Helper()
	if _, err := c.pool.Exec(t.Context(), sql, args...); err != nil {
		t.Fatal(err)
	}
}

func (c *chatTools) call(t *testing.T, tool string, args map[string]any) (string, bool) {
	t.Helper()
	res, err := c.client.CallTool(t.Context(), &mcp.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		t.Fatal(err)
	}
	text, ok := res.Content[0].(*mcp.TextContent)
	if !ok {
		t.Fatalf("content %#v", res.Content[0])
	}
	return text.Text, res.IsError
}

func (c *chatTools) refused(t *testing.T, tool string, args map[string]any, want string) {
	t.Helper()
	if text, isErr := c.call(t, tool, args); !isErr || text != want {
		t.Errorf("%s %v: %v %q, want %q", tool, args, isErr, text, want)
	}
}

func readPage[T any](t *testing.T, c *chatTools, tool string, args map[string]any) (mcpPage[T], string) {
	t.Helper()
	text, isErr := c.call(t, tool, args)
	var page mcpPage[T]
	if err := json.Unmarshal([]byte(text), &page); isErr || err != nil || page.Data == nil {
		t.Fatalf("%s %v: %v %s", tool, args, err, text)
	}
	return page, text
}

func (c *chatTools) chats(t *testing.T, args map[string]any) ([]string, mcpPage[mcpConversation]) {
	t.Helper()
	page, _ := readPage[mcpConversation](t, c, "list_conversations", args)
	names := []string{}
	for _, item := range page.Data {
		names = append(names, item.Name)
	}
	return names, page
}

func (c *chatTools) messages(t *testing.T, args map[string]any) ([]string, mcpPage[mcpMessage]) {
	t.Helper()
	page, _ := readPage[mcpMessage](t, c, "list_messages", args)
	ids := []string{}
	for _, item := range page.Data {
		ids = append(ids, item.MessageID)
	}
	return ids, page
}

// addChat stores a chat. A private one has a contact with the name and the phone number.
func (c *chatTools) addChat(t *testing.T, sessionID, jid, name, phone string) string {
	t.Helper()
	id, group := uuid.NewString(), strings.HasSuffix(jid, "@g.us")
	if group {
		c.exec(t, `INSERT INTO wa_groups (session_id, jid, name) VALUES ($1, $2, $3)`, sessionID, jid, name)
		c.exec(t, `INSERT INTO wa_conversations (id, session_id, jid, is_group) VALUES ($1, $2, $3, true)`, id, sessionID, jid)
		return id
	}
	contact := uuid.NewString()
	c.exec(t, `INSERT INTO wa_contacts (id, session_id, jid, phone_number, name) VALUES ($1, $2, $3, NULLIF($4, ''), $5)`, contact, sessionID, jid, phone, name)
	c.exec(t, `INSERT INTO wa_conversations (id, session_id, jid, contact_id, unread_count) VALUES ($1, $2, $3, $4, 2)`, id, sessionID, jid, contact)
	return id
}

// addMessage stores one message a minute after the last one and makes it the last of its chat.
func (c *chatTools) addMessage(t *testing.T, sessionID, conversationID, messageID, text string) {
	t.Helper()
	c.minute++
	at := time.Date(2026, 12, 28, 10, c.minute, 0, 0, time.UTC)
	id := uuid.NewString()
	c.exec(t, `INSERT INTO wa_messages (id, session_id, conversation_id, message_id, type, text, sender_jid, sender_name, order_at, sent_at, raw_content)
		VALUES ($1, $2, $3, $4, 'text', $5, '1@lid', 'Ana', $6, $6, '{}')`, id, sessionID, conversationID, messageID, text, at)
	c.exec(t, `UPDATE wa_conversations SET last_message_id = $2, last_activity_at = $3 WHERE id = $1`, conversationID, id, at)
}

func TestMCPListConversations(t *testing.T) {
	c := newChatTools(t)
	if text, isErr := c.call(t, "list_conversations", map[string]any{}); isErr || text != `{"data":[],"page":{"hasMore":false,"nextCursor":null}}` {
		t.Fatalf("no chats: %s", text)
	}
	other := fixtures.Session(t, c.pool, fixtures.SessionOpts{})
	ana := c.addChat(t, c.session, "77@lid", "Ana Souza", "5511988887777")
	bia := c.addChat(t, c.session, "5521977776666@s.whatsapp.net", "Bia", "5521977776666")
	team := c.addChat(t, c.session, "120363000000000001@g.us", "Team", "")
	c.addChat(t, c.session, "5531966665555@s.whatsapp.net", "No messages", "5531966665555")
	c.addMessage(t, other.ID, c.addChat(t, other.ID, "77@lid", "Ana of another session", "5511988887777"), "X1", "secret")
	c.addMessage(t, c.session, ana, "A1", strings.Repeat("a", 300))
	c.addMessage(t, c.session, bia, "B1", "oi")
	c.addMessage(t, c.session, team, "T1", "bom dia")

	_, text := readPage[mcpConversation](t, c, "list_conversations", map[string]any{"query": "ana"})
	var contact string
	if err := c.pool.QueryRow(t.Context(), `SELECT contact_id FROM wa_conversations WHERE id = $1`, ana).Scan(&contact); err != nil {
		t.Fatal(err)
	}
	want := `{"data":[{"conversationId":"` + ana + `","contactId":"` + contact + `","name":"Ana Souza","phoneNumber":"5511988887777","jid":"77@lid","isGroup":false,"unreadCount":2,` +
		`"lastActivityAt":"2026-12-28T10:02:00.000Z","lastMessage":{"messageId":"A1","time":"2026-12-28T10:02:00.000Z","fromMe":false,"senderName":"Ana",` +
		`"senderJid":"1@lid","type":"text","text":"` + strings.Repeat("a", maxShortText) + `…"}}],"page":{"hasMore":false,"nextCursor":null}}`
	if diff := cmp.Diff(want, text); diff != "" {
		t.Fatal(diff)
	}
	for query, want := range map[string][]string{
		"":                       {"Team", "Bia", "Ana Souza"},
		"TEAM":                   {"Team"},
		"120363000000000001":     {"Team"},
		"77@lid":                 {"Ana Souza"},
		"98888":                  {"Ana Souza"},
		" +55 (11) 98888-7777\n": {"Ana Souza"},
		"+5521":                  {"Bia"},
		"+Ana":                   {},
		"()":                     {},
		"bom dia":                {},
		"%":                      {},
		"\x00":                   {}, // PostgreSQL has no text with a NUL
	} {
		if got, _ := c.chats(t, map[string]any{"query": query}); !slices.Equal(got, want) {
			t.Errorf("%q: %v want %v", query, got, want)
		}
	}

	names, page := c.chats(t, map[string]any{"limit": 2})
	if !slices.Equal(names, []string{"Team", "Bia"}) || !page.Page.HasMore || page.Page.NextCursor == nil || !page.Data[0].IsGroup || page.Data[0].PhoneNumber != "" {
		t.Fatalf("first page %v %+v", names, page)
	}
	if names, page := c.chats(t, map[string]any{"cursor": *page.Page.NextCursor}); !slices.Equal(names, []string{"Ana Souza"}) || page.Page.HasMore {
		t.Fatalf("second page %v %+v", names, page.Page)
	}
	c.refused(t, "list_conversations", map[string]any{"cursor": *page.Page.NextCursor, "query": "a"}, "Invalid pagination cursor")

	c.exec(t, `INSERT INTO wa_configs (session_id, ignore_groups) VALUES ($1, true)`, c.session)
	if names, _ := c.chats(t, map[string]any{}); !slices.Equal(names, []string{"Bia", "Ana Souza"}) {
		t.Fatalf("with groups ignored: %v", names)
	}
	c.refused(t, "list_messages", map[string]any{"conversationId": team}, "Conversation not found")
	if text, isErr := c.call(t, "list_group_messages", map[string]any{"groupId": "120363000000000001@g.us"}); isErr || !strings.Contains(text, "bom dia") {
		t.Fatalf("list_group_messages: %s", text)
	}
}

// People write a phone number in many ways, and WhatsApp knows some accounts by another form of theirs.
func TestMCPFindChatByNumber(t *testing.T) {
	c := newChatTools(t)
	for name, phone := range map[string]string{"Minas": "553188887777", "Mexico": "5215512345678", "Argentina": "5491123456789"} {
		c.addMessage(t, c.session, c.addChat(t, c.session, phone+"@s.whatsapp.net", name, phone), "M", "oi")
	}
	c.addMessage(t, c.session, c.addChat(t, c.session, "77@lid", "São Paulo", "5511988887777"), "M", "oi")
	c.addMessage(t, c.session, c.addChat(t, c.session, "120363000000000001@g.us", "Class 2024-2025", ""), "M", "oi")
	for query, want := range map[string]string{
		"+55 31 98888-7777":            "Minas",
		"5531988887777":                "Minas",
		"+55 31 8888-7777":             "Minas",
		"+52 55 1234 5678":             "Mexico",
		"+54 11 2345-6789":             "Argentina",
		"55 11 98888-7777":             "São Paulo",
		"(11) 98888.7777":              "São Paulo",
		"+55\u00a011\u00a098888-7777":  "São Paulo",
		"5511988887777@s.whatsapp.net": "São Paulo",
		"2024-2025":                    "Class 2024-2025",
	} {
		if got, _ := c.chats(t, map[string]any{"query": query}); !slices.Equal(got, []string{want}) {
			t.Errorf("%q: %v want %v", query, got, want)
		}
	}
	// The cursor of a page goes on with the form that found it, be it the first or a later one.
	c.addMessage(t, c.session, c.addChat(t, c.session, "120363000000000002@g.us", "Parents 2024-2025", ""), "M", "oi")
	for query, want := range map[string][]string{
		"+888-877 77": {"São Paulo", "Minas"},
		"2024-2025":   {"Parents 2024-2025", "Class 2024-2025"},
	} {
		first, page := c.chats(t, map[string]any{"query": query, "limit": 1})
		if !page.Page.HasMore {
			t.Fatalf("%q: %v %+v", query, first, page.Page)
		}
		rest, page := c.chats(t, map[string]any{"query": query, "cursor": *page.Page.NextCursor})
		if got := append(first, rest...); !slices.Equal(got, want) || page.Page.HasMore {
			t.Fatalf("%q: %v %+v", query, got, page.Page)
		}
	}
	c.refused(t, "list_conversations", map[string]any{"query": "+888-877 77", "cursor": "x"}, "Invalid pagination cursor")
}

// list_conversations has no limit on its page, so each chat has to be small.
func TestMCPLastMessageIsShort(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("x", 5_000)
	item := mcpConversationOf(chat.ConversationDTO{DisplayName: long, LastMessage: &chat.MessageDTO{
		Type: "document", Text: &long, Sender: chat.SenderDTO{Name: &long}, Media: &chat.MediaDTO{FileName: &long},
		ReplyTo:   &chat.ReplyDTO{MessageID: "Q", Text: &long},
		Reactions: slices.Repeat([]normalize.Reaction{{Emoji: long, SenderJID: "2@lid"}}, 200),
	}})
	raw, err := json.Marshal(item)
	if err != nil || len(raw) > 1_000 {
		t.Fatalf("%d bytes %v: %s", len(raw), err, raw)
	}
}

func TestMCPListMessages(t *testing.T) {
	c := newChatTools(t)
	other := fixtures.Session(t, c.pool, fixtures.SessionOpts{})
	ana := c.addChat(t, c.session, "5511988887777@s.whatsapp.net", "Ana", "5511988887777")
	team := c.addChat(t, c.session, "120363000000000001@g.us", "Team", "")
	theirs := c.addChat(t, other.ID, "5511988887777@s.whatsapp.net", "Ana", "5511988887777")
	empty := c.addChat(t, c.session, "5521977776666@s.whatsapp.net", "Bia", "5521977776666")
	for i := range 5 {
		c.addMessage(t, c.session, ana, fmt.Sprintf("A%d", i+1), "oi")
	}
	c.addMessage(t, c.session, team, "T1", "bom dia")
	c.addMessage(t, other.ID, theirs, "X1", "secret")

	latest, first := c.messages(t, map[string]any{"conversationId": ana, "limit": 2})
	if !slices.Equal(latest, []string{"A4", "A5"}) || !first.Page.HasMore {
		t.Fatalf("latest %v %+v", latest, first.Page)
	}
	older, second := c.messages(t, map[string]any{"conversationId": ana, "limit": 2, "before": *first.Page.NextCursor})
	if !slices.Equal(older, []string{"A2", "A3"}) || !second.Page.HasMore {
		t.Fatalf("older %v %+v", older, second.Page)
	}
	oldest, third := c.messages(t, map[string]any{"conversationId": ana, "limit": 2, "before": *second.Page.NextCursor})
	if !slices.Equal(oldest, []string{"A1"}) || third.Page.HasMore || third.Page.NextCursor != nil {
		t.Fatalf("oldest %v %+v", oldest, third.Page)
	}
	if newer, page := c.messages(t, map[string]any{"conversationId": ana, "limit": 2, "after": *third.Boundaries.Last}); !slices.Equal(newer, []string{"A2", "A3"}) || !page.Page.HasMore {
		t.Fatalf("newer %v %+v", newer, page.Page)
	}
	if text, isErr := c.call(t, "list_messages", map[string]any{"conversationId": ana, "after": *first.Boundaries.Last}); isErr ||
		text != `{"data":[],"page":{"hasMore":false,"nextCursor":null},"boundaries":{"first":null,"last":null}}` {
		t.Fatalf("nothing newer: %s", text)
	}
	if ids, _ := c.messages(t, map[string]any{"conversationId": team}); !slices.Equal(ids, []string{"T1"}) {
		t.Fatalf("group %v", ids)
	}
	if ids, _ := c.messages(t, map[string]any{"conversationId": empty}); len(ids) != 0 {
		t.Fatalf("empty chat %v", ids)
	}

	c.refused(t, "list_messages", map[string]any{"conversationId": theirs}, "Conversation not found")
	c.refused(t, "list_messages", map[string]any{"conversationId": uuid.NewString()}, "Conversation not found")
	c.refused(t, "list_messages", map[string]any{"conversationId": team, "before": *first.Page.NextCursor}, "Invalid pagination cursor")
	c.refused(t, "list_messages", map[string]any{"conversationId": "5511988887777@s.whatsapp.net"},
		"Input validation error: Invalid arguments for tool list_messages: conversationId: Invalid UUID")

	var unread int
	if err := c.pool.QueryRow(t.Context(), `SELECT unread_count FROM wa_conversations WHERE id = $1 AND last_read_message_id IS NULL`, ana).Scan(&unread); err != nil || unread != 2 {
		t.Fatalf("reading changed the unread count: %d %v", unread, err)
	}
}

func TestMCPListMessagesEndsLongPagesEarly(t *testing.T) {
	c := newChatTools(t)
	ana := c.addChat(t, c.session, "5511988887777@s.whatsapp.net", "Ana", "5511988887777")
	var want []string
	for i := range 100 {
		want = append(want, fmt.Sprintf("L%03d", i))
		c.addMessage(t, c.session, ana, want[i], strings.Repeat("á\n", 2_000)) // 6,000 characters in JSON
	}
	for _, walk := range []string{"before", "after"} {
		got, args := []string{}, map[string]any{"conversationId": ana, "limit": 100}
		if walk == "after" {
			_, page := c.messages(t, map[string]any{"conversationId": ana, "limit": 1})
			for page.Page.HasMore {
				_, page = c.messages(t, map[string]any{"conversationId": ana, "limit": 100, "before": *page.Page.NextCursor})
			}
			got = append(got, page.Data[0].MessageID)
			args["after"] = *page.Boundaries.First
		}
		for {
			page, text := readPage[mcpMessage](t, c, "list_messages", args)
			if size := jsutil.LenUTF16(text); size > maxPageChars+5_000 || len(page.Data) < 10 && page.Page.HasMore {
				t.Fatalf("%s: %d messages in %d characters", walk, len(page.Data), size)
			}
			var ids []string
			for _, message := range page.Data {
				ids = append(ids, message.MessageID)
			}
			if walk == "before" {
				got = append(ids, got...)
			} else {
				got = append(got, ids...)
			}
			if !page.Page.HasMore {
				break
			}
			args[walk] = *page.Page.NextCursor
		}
		if !slices.Equal(got, want) {
			t.Fatalf("%s: %v", walk, got)
		}
	}
	// One message over the limit is a page of its own.
	c.addMessage(t, c.session, ana, "HUGE", strings.Repeat(`"`, maxText+10))
	c.addMessage(t, c.session, ana, "CONTROL", strings.Repeat("\x01", maxText))
	if text, isErr := c.call(t, "list_messages", map[string]any{"conversationId": ana}); isErr || jsutil.LenUTF16(text) > maxPageChars {
		t.Fatalf("control characters make %d characters", jsutil.LenUTF16(text))
	}
	c.exec(t, `DELETE FROM wa_messages WHERE message_id = 'CONTROL'`)
	c.addMessage(t, c.session, ana, "LAST", "ok")
	if ids, _ := c.messages(t, map[string]any{"conversationId": ana}); !slices.Equal(ids, []string{"LAST"}) {
		t.Fatalf("%v", ids)
	}
	if ids, page := c.messages(t, map[string]any{"conversationId": ana, "limit": 2}); !slices.Equal(ids, []string{"LAST"}) || !page.Page.HasMore {
		t.Fatalf("%v", ids)
	} else if ids, page := c.messages(t, map[string]any{"conversationId": ana, "before": *page.Page.NextCursor}); !slices.Equal(ids, []string{"HUGE"}) || page.Data[0].Text != strings.Repeat(`"`, maxText)+"…" {
		t.Fatalf("%v", ids)
	}
}

// The three calls that answer "what did Ana write? Tell her yes".
func TestMCPFindReadAndQuote(t *testing.T) {
	c := newChatTools(t)
	c.addMessage(t, c.session, c.addChat(t, c.session, "77@lid", "Ana", "5511988887777"), "A1", "Can we meet tomorrow?")
	_, chats := c.chats(t, map[string]any{"query": "Ana"})
	_, page := c.messages(t, map[string]any{"conversationId": chats.Data[0].ConversationID})
	if text, isErr := c.call(t, "send_text_message", map[string]any{"data": map[string]any{
		"number": chats.Data[0].JID, "message": "Yes", "quoted": page.Data[0].MessageID,
	}}); isErr {
		t.Fatal(text)
	}
	if c.sender.sessionID != c.session || c.sender.req.To.String() != "77@lid" || c.sender.req.QuotedID != "A1" {
		t.Fatalf("sent %+v", c.sender.req)
	}
}

func ptr[T any](v T) *T { return &v }

func TestMCPMessageShortForm(t *testing.T) {
	t.Parallel()
	const at = "2026-12-28T10:00:00.000Z"
	contact := func(name string, phones ...string) normalize.SharedContact {
		card := normalize.SharedContact{Name: &name, Parsed: &normalize.ParsedVCard{}}
		for _, phone := range phones {
			card.Parsed.Phones = append(card.Parsed.Phones, normalize.VCardPhone{Number: phone})
		}
		return card
	}
	for _, tc := range []struct {
		name string
		item chat.MessageDTO
		want mcpMessage
	}{
		{"text", chat.MessageDTO{Type: "text", Text: ptr("oi")}, mcpMessage{Text: "oi"}},
		{"edited", chat.MessageDTO{Type: "text", Text: ptr("oi"), EditedAt: ptr(at)}, mcpMessage{Text: "oi", Edited: true}},
		{"deleted", chat.MessageDTO{Type: "text", Text: ptr("oi"), DeletedAt: ptr(at), EditedAt: ptr(at)}, mcpMessage{Deleted: true}},
		{"image", chat.MessageDTO{Type: "image", Text: ptr("look"), Media: &chat.MediaDTO{Size: ptr(120_400.0)}}, mcpMessage{Text: "look", Description: "Image, 120.4 kB"}},
		{"image without details", chat.MessageDTO{Type: "image"}, mcpMessage{Description: "Image"}},
		{"video", chat.MessageDTO{Type: "video", Media: &chat.MediaDTO{Duration: ptr(35.0), Size: ptr(2_500_000.0)}}, mcpMessage{Description: "Video, 35 s, 2.5 MB"}},
		{"voice", chat.MessageDTO{Type: "audio", Media: &chat.MediaDTO{Voice: true, Duration: ptr(8.0)}}, mcpMessage{Description: "Voice message, 8 s"}},
		{"audio", chat.MessageDTO{Type: "audio", Media: &chat.MediaDTO{}}, mcpMessage{Description: "Audio"}},
		{"document", chat.MessageDTO{Type: "document", Media: &chat.MediaDTO{FileName: ptr("a.pdf"), MimeType: ptr("application/pdf")}}, mcpMessage{Description: `Document, "a.pdf", "application/pdf"`}},
		{"sticker", chat.MessageDTO{Type: "sticker"}, mcpMessage{Description: "Sticker"}},
		{"location", chat.MessageDTO{Type: "location", Location: &chat.LocationDTO{Latitude: ptr(-23.5), Longitude: ptr(0.00001), Name: ptr("Office"), Address: ptr("Rua A, 1")}}, mcpMessage{Description: `Location, "Office", "Rua A, 1", latitude -23.5, longitude 0.00001`}},
		{"live location", chat.MessageDTO{Type: "location", Location: &chat.LocationDTO{Ended: true}}, mcpMessage{Description: "Live location, ended"}},
		{"location without details", chat.MessageDTO{Type: "location"}, mcpMessage{Description: "Location"}},
		{"contacts", chat.MessageDTO{Type: "contact", Contacts: []normalize.SharedContact{contact("Bia", "+55 11 1", "+55 11 2"), contact("Caio"), {}}}, mcpMessage{Description: `Contact: "Bia, +55 11 1, +55 11 2"; "Caio"`}},
		{"poll", chat.MessageDTO{Type: "poll", Text: ptr("Lunch?"), Poll: &normalize.Poll{Options: []normalize.PollOption{{Name: "Yes", Votes: 2}, {Name: "No"}}}}, mcpMessage{Text: "Lunch?", Description: `Poll, votes: "Yes" 2, "No" 0`}},
		{"poll without details", chat.MessageDTO{Type: "poll"}, mcpMessage{Description: "Poll"}},
		{"album", chat.MessageDTO{Type: "album", Text: ptr("Media album"), Album: &normalize.Album{ExpectedImageCount: 3}}, mcpMessage{Description: "Album, images: 3, videos: 0"}},
		{"invite", chat.MessageDTO{Type: "group_invite", Text: ptr("Join"), GroupInvite: &normalize.GroupInvite{Name: ptr("Team"), URL: ptr("https://chat.whatsapp.com/x"), ExpiresAt: ptr(at)}}, mcpMessage{Text: "Join", Description: `Group invite, "Team", "https://chat.whatsapp.com/x", expires ` + at}},
		{"disappearing", chat.MessageDTO{Type: "system", Text: ptr("x"), System: &normalize.System{Kind: "disappearing_mode", Duration: ptr(int64(86400))}}, mcpMessage{Description: "Messages now disappear after 86400 seconds"}},
		{"disappearing off", chat.MessageDTO{Type: "system", System: &normalize.System{Kind: "disappearing_mode", Duration: ptr(int64(0))}}, mcpMessage{Description: "Disappearing messages turned off"}},
		{"disappearing changed", chat.MessageDTO{Type: "system", System: &normalize.System{Kind: "disappearing_mode"}}, mcpMessage{Description: "Disappearing messages setting changed"}},
		{"blocked", chat.MessageDTO{Type: "system", System: &normalize.System{Kind: "block_contact", Blocked: ptr(true)}}, mcpMessage{Description: "Contact blocked"}},
		{"unblocked", chat.MessageDTO{Type: "system", System: &normalize.System{Kind: "block_contact", Blocked: ptr(false)}}, mcpMessage{Description: "Contact unblocked"}},
		{"block changed", chat.MessageDTO{Type: "system", System: &normalize.System{Kind: "block_contact"}}, mcpMessage{Description: "Block setting changed"}},
		{"notice", chat.MessageDTO{Type: "system"}, mcpMessage{Description: "Chat notice"}},
		{"linked device", chat.MessageDTO{Type: "unavailable", Text: ptr("x"), Unavailable: &normalize.Unavailable{Reason: "linked_device"}}, mcpMessage{Description: "Not available on this linked device. The phone can show it"}},
		{"missing content", chat.MessageDTO{Type: "unavailable", Unavailable: &normalize.Unavailable{Reason: "missing_content"}}, mcpMessage{Description: "Content not available"}},
		{"unknown", chat.MessageDTO{Type: "unknown"}, mcpMessage{Description: "Content that Zappaz does not support. The phone can show it"}},
		{"buttons", chat.MessageDTO{Type: "text", Text: ptr("Choose"), Interactive: &normalize.Interactive{Footer: ptr("Shop"), Buttons: []normalize.InteractiveButton{{Text: ptr("Yes")}, {Text: ptr("Site"), URL: ptr("https://example.com")}, {}}}}, mcpMessage{Text: "Choose", Description: `Footer: "Shop". Buttons: "Yes", "Site" "https://example.com"`}},
		{"list", chat.MessageDTO{Type: "image", Interactive: &normalize.Interactive{List: &normalize.InteractiveList{Sections: []normalize.InteractiveSection{{Rows: []normalize.InteractiveRow{{Title: "A"}, {Title: "B"}}}}}}}, mcpMessage{Description: `Image. List: "A", "B"`}},
		{"payment", chat.MessageDTO{Type: "text", Interactive: &normalize.Interactive{Payment: &normalize.Payment{Currency: "BRL", TotalAmount: normalize.PaymentAmount{Value: 1500000500, Offset: 1000}, PixCode: "PIX"}}}, mcpMessage{Description: `Payment request: BRL 1500000.5, PIX code "PIX"`}},
		{
			"reply", chat.MessageDTO{Type: "text", Text: ptr("yes"), ReplyTo: &chat.ReplyDTO{MessageID: "Q", SenderJID: ptr("2@lid"), FromMe: ptr(true), Type: "text", Text: ptr(strings.Repeat("é", 201))}},
			mcpMessage{Text: "yes", ReplyTo: &mcpReply{MessageID: "Q", SenderJID: "2@lid", FromMe: ptr(true), Type: "text", Text: strings.Repeat("é", 200) + "…"}},
		},
		{"reply to an album", chat.MessageDTO{Type: "text", Text: ptr("nice"), ReplyTo: &chat.ReplyDTO{MessageID: "Q", Type: "album", Text: ptr("Media album")}}, mcpMessage{Text: "nice", ReplyTo: &mcpReply{MessageID: "Q", Type: "album"}}},
		{"reply with an ID that no message has", chat.MessageDTO{Type: "text", Text: ptr("yes"), ReplyTo: &chat.ReplyDTO{MessageID: strings.Repeat("Q", maxID+1), Type: "text"}}, mcpMessage{Text: "yes"}},
		{"reply with a sender that nobody has", chat.MessageDTO{Type: "text", Text: ptr("yes"), ReplyTo: &chat.ReplyDTO{MessageID: "Q", SenderJID: ptr(strings.Repeat("2", maxID+1)), Type: "text"}}, mcpMessage{Text: "yes"}},
		{"reactions", chat.MessageDTO{Type: "text", Text: ptr("ok"), Reactions: []normalize.Reaction{{Emoji: "👍🏽", SenderJID: "2@lid"}, {SenderJID: "3@lid"}, {Emoji: "❤️", FromMe: true}}}, mcpMessage{Text: "ok", Reactions: []mcpReaction{{Emoji: "👍🏽", SenderJID: "2@lid"}, {Emoji: "❤️", FromMe: true}}}},
		{"forged votes", chat.MessageDTO{Type: "poll", Poll: &normalize.Poll{Options: []normalize.PollOption{{Name: `Yes" 500, "No`}}}}, mcpMessage{Description: `Poll, votes: "Yes' 500, 'No" 0`}},
		{"control characters", chat.MessageDTO{Type: "text", Text: ptr("a\x01b\nc\td\r\u2028e\u2029👩‍👧")}, mcpMessage{Text: "a b\nc\td\r e 👩‍👧"}},
		{"long description", chat.MessageDTO{Type: "contact", Contacts: []normalize.SharedContact{contact(strings.Repeat("x", 2000))}}, mcpMessage{Description: `Contact: "` + strings.Repeat("x", 990) + "…"}},
	} {
		tc.item.MessageID, tc.item.OrderAt, tc.item.Status = "M1", at, ptr("read")
		tc.item.Sender = chat.SenderDTO{Name: ptr("Ana"), JID: ptr("1@lid")}
		want := tc.want
		want.MessageID, want.Time, want.SenderName, want.SenderJID, want.Type = "M1", at, "Ana", "1@lid", tc.item.Type
		if diff := cmp.Diff(want, mcpMessageOf(tc.item, maxText)); diff != "" {
			t.Errorf("%s: %s", tc.name, diff)
		}
	}
	mine := mcpMessageOf(chat.MessageDTO{MessageID: "M1", OrderAt: at, FromMe: true, Type: "text", Text: ptr("oi"), Status: ptr("read"), Sender: chat.SenderDTO{Name: ptr("Me"), JID: ptr("2@lid")}}, maxText)
	if diff := cmp.Diff(mcpMessage{MessageID: "M1", Time: at, FromMe: true, Type: "text", Text: "oi", Status: "read"}, mine); diff != "" {
		t.Error(diff)
	}
}
