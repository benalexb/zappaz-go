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
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/jsutil"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"
)

// read decodes the result of a call that has to succeed.
func read[T any](t *testing.T, c *chatTools, tool string, args map[string]any) T {
	t.Helper()
	text, isErr := c.call(t, tool, args)
	var out T
	if err := json.Unmarshal([]byte(text), &out); isErr || err != nil {
		t.Fatalf("%s %v: %v %s", tool, args, err, text)
	}
	return out
}

func (c *chatTools) addLabel(t *testing.T, sessionID, name string) string {
	t.Helper()
	id := uuid.NewString()
	c.exec(t, `INSERT INTO wa_conversation_labels (id, session_id, name, description, color) VALUES ($1, $2, $3, '', '#ffffff')`, id, sessionID, name)
	return id
}

// changes counts the events that tell an open web app about a chat or a contact of the session.
func (c *chatTools) changes(t *testing.T) func() int {
	t.Helper()
	seen := make(chan struct{}, 100)
	t.Cleanup(events.Default().SubscribeChat(func(change events.ChatChange) {
		if change.SessionID == c.session {
			seen <- struct{}{}
		}
	}))
	return func() int {
		n := 0
		for {
			select {
			case <-seen:
				n++
			case <-time.After(50 * time.Millisecond):
				return n
			}
		}
	}
}

func TestMCPLabels(t *testing.T) {
	c := newChatTools(t)
	other := fixtures.Session(t, c.pool, fixtures.SessionOpts{})
	theirs := c.addLabel(t, other.ID, "Theirs")
	if text, isErr := c.call(t, "list_labels", map[string]any{}); isErr || text != `{"data":[]}` {
		t.Fatalf("no labels: %s", text)
	}
	paid, vip := c.addLabel(t, c.session, "Paid"), c.addLabel(t, c.session, "VIP")
	c.exec(t, `UPDATE wa_conversation_labels SET description = 'Pays first' WHERE id = $1`, vip)
	want := `{"data":[{"labelId":"` + paid + `","name":"Paid"},{"labelId":"` + vip + `","name":"VIP","description":"Pays first"}]}`
	if text, _ := c.call(t, "list_labels", map[string]any{}); text != want {
		t.Fatal(cmp.Diff(want, text))
	}

	ana := c.addChat(t, c.session, "5511988887777@s.whatsapp.net", "Ana", "5511988887777")
	bia := c.addChat(t, c.session, "5521977776666@s.whatsapp.net", "Bia", "5521977776666")
	foreign := c.addChat(t, other.ID, "5511988887777@s.whatsapp.net", "Ana", "5511988887777")
	c.addMessage(t, c.session, ana, "A1", "oi")
	c.addMessage(t, c.session, bia, "B1", "oi")
	changed := c.changes(t)
	chatOf := read[mcpConversation](t, c, "set_conversation_labels", map[string]any{"conversationId": ana, "labelIds": []string{vip, paid}})
	slices.Sort(chatOf.LabelIDs)
	both := []string{paid, vip}
	slices.Sort(both)
	if chatOf.ConversationID != ana || chatOf.LastMessage == nil || !slices.Equal(chatOf.LabelIDs, both) || changed() == 0 {
		t.Fatalf("%+v", chatOf)
	}
	if names, page := c.chats(t, map[string]any{"labelId": vip}); !slices.Equal(names, []string{"Ana"}) || len(page.Data[0].LabelIDs) != 2 {
		t.Fatalf("by label: %v", names)
	}
	if names, _ := c.chats(t, map[string]any{"labelId": vip, "query": "bia"}); len(names) != 0 {
		t.Fatalf("by label and name: %v", names)
	}
	if text, _ := c.call(t, "set_conversation_labels", map[string]any{"conversationId": ana, "labelIds": []string{}}); strings.Contains(text, "labelIds") {
		t.Fatalf("labels are left: %s", text)
	}

	bad := func(tool, problem string) string {
		return "Input validation error: Invalid arguments for tool " + tool + ": " + problem
	}
	c.refused(t, "list_conversations", map[string]any{"labelId": "VIP"}, bad("list_conversations", "labelId: Invalid UUID"))
	c.refused(t, "set_conversation_labels", map[string]any{"conversationId": ana, "labelIds": []string{"VIP"}}, bad("set_conversation_labels", "labelIds.0: Invalid UUID"))
	c.refused(t, "set_conversation_labels", map[string]any{"conversationId": ana, "labelIds": []string{vip, vip}}, bad("set_conversation_labels", "labelIds: Duplicate labels"))
	c.refused(t, "set_conversation_labels", map[string]any{"conversationId": "Ana", "labelIds": []string{}}, bad("set_conversation_labels", "conversationId: Invalid UUID"))
	c.refused(t, "set_conversation_labels", map[string]any{"conversationId": ana}, bad("set_conversation_labels", "labelIds: Invalid input: expected array, received undefined"))
	c.refused(t, "set_conversation_labels", map[string]any{"conversationId": ana, "labelIds": []string{theirs}}, "Label not found in this session")
	c.refused(t, "set_conversation_labels", map[string]any{"conversationId": foreign, "labelIds": []string{}}, "Conversation not found")
}

func TestMCPMarkConversation(t *testing.T) {
	c := newChatTools(t)
	other := fixtures.Session(t, c.pool, fixtures.SessionOpts{})
	ana := c.addChat(t, c.session, "5511988887777@s.whatsapp.net", "Ana", "5511988887777")
	empty := c.addChat(t, c.session, "5521977776666@s.whatsapp.net", "Bia", "5521977776666")
	foreign := c.addChat(t, other.ID, "5511988887777@s.whatsapp.net", "Ana", "5511988887777")
	c.addMessage(t, c.session, ana, "A1", "oi")
	changed := c.changes(t)
	for _, step := range []struct {
		read bool
		want int32
	}{{true, 0}, {true, 0}, {false, 1}, {true, 0}} {
		got := read[mcpConversation](t, c, "mark_conversation", map[string]any{"conversationId": ana, "read": step.read})
		if got.ConversationID != ana || got.UnreadCount != step.want || changed() == 0 {
			t.Fatalf("read %v: %+v", step.read, got)
		}
	}
	c.refused(t, "mark_conversation", map[string]any{"conversationId": empty, "read": true}, "The conversation has no messages")
	c.refused(t, "mark_conversation", map[string]any{"conversationId": foreign, "read": true}, "Conversation not found")
	c.refused(t, "mark_conversation", map[string]any{"conversationId": "x", "read": true},
		"Input validation error: Invalid arguments for tool mark_conversation: conversationId: Invalid UUID")
	c.refused(t, "mark_conversation", map[string]any{"conversationId": ana},
		"Input validation error: Invalid arguments for tool mark_conversation: read: Invalid input: expected boolean, received undefined")
}

func TestMCPContacts(t *testing.T) {
	c := newChatTools(t)
	other := fixtures.Session(t, c.pool, fixtures.SessionOpts{})
	c.addMessage(t, c.session, c.addChat(t, c.session, "77@lid", "Ana from her phone", ""), "A1", "oi")
	c.addChat(t, other.ID, "78@lid", "Foreign", "")
	if text, isErr := c.call(t, "list_contacts", map[string]any{}); isErr || text != `{"data":[],"page":{"hasMore":false,"nextCursor":null}}` {
		t.Fatalf("nobody is saved: %s", text)
	}

	// Ana has a chat and no known phone number, so only the ID of the contact can name her.
	_, page := c.chats(t, map[string]any{"query": "Ana"})
	id := page.Data[0].ContactID
	changed := c.changes(t)
	ana := read[mcpContact](t, c, "save_contact", map[string]any{"contactId": id, "name": " Ana Souza ", "email": "ana@example.com", "annotations": "Prefers\nmornings\x00"})
	if want := (mcpContact{ContactID: id, Name: "Ana Souza", JID: "77@lid", Email: "ana@example.com", Annotations: "Prefers\nmornings\ufffd"}); ana != want || changed() == 0 {
		t.Fatal(cmp.Diff(want, ana))
	}
	if names, _ := c.chats(t, map[string]any{}); !slices.Equal(names, []string{"Ana Souza"}) {
		t.Fatalf("name of the chat: %v", names)
	}
	// What is left out stays, and an empty text removes.
	ana = read[mcpContact](t, c, "save_contact", map[string]any{"contactId": id, "name": "Ana", "email": ""})
	if ana.Name != "Ana" || ana.Email != "" || ana.Annotations != "Prefers\nmornings\ufffd" {
		t.Fatalf("%+v", ana)
	}

	bia := read[mcpContact](t, c, "save_contact", map[string]any{"phoneNumber": "+55 (31) 8888-7777", "name": "Bia"})
	if bia.PhoneNumber != "553188887777" || bia.JID != "553188887777@s.whatsapp.net" || bia.ContactID == "" {
		t.Fatalf("%+v", bia)
	}
	for query, want := range map[string][]string{
		"": {"Ana", "Bia"}, "an": {"Ana"}, "77@lid": {"Ana"}, "+55 31 98888-7777": {"Bia"}, "%": {}, "Ana from her phone": {},
	} {
		page, _ := readPage[mcpContact](t, c, "list_contacts", map[string]any{"query": query})
		got := []string{}
		for _, item := range page.Data {
			got = append(got, item.Name)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%q: %v want %v", query, got, want)
		}
	}

	bad := "Input validation error: Invalid arguments for tool save_contact: "
	c.refused(t, "save_contact", map[string]any{"phoneNumber": "553188887777", "name": "Someone else"}, "This phone number is already saved in the contacts of this session")
	c.refused(t, "save_contact", map[string]any{"name": "Ana"}, "Send either contactId or phoneNumber")
	c.refused(t, "save_contact", map[string]any{"contactId": id, "phoneNumber": "553188887777", "name": "Ana"}, "Send either contactId or phoneNumber")
	c.refused(t, "save_contact", map[string]any{"phoneNumber": "8888-7777x", "name": "Ana"}, bad+"phoneNumber: Enter the phone number with country code and area code")
	c.refused(t, "save_contact", map[string]any{"contactId": id, "name": "Ana", "email": "ana"}, bad+"email: Invalid email address")
	c.refused(t, "save_contact", map[string]any{"contactId": "Ana", "name": "Ana"}, bad+"contactId: Invalid UUID")
	c.refused(t, "save_contact", map[string]any{"contactId": id}, bad+"name: Invalid input: expected string, received undefined")
	c.refused(t, "save_contact", map[string]any{"contactId": uuid.NewString(), "name": "Ana"}, "Contact not found")
	var foreign string
	if err := c.pool.QueryRow(t.Context(), `SELECT id FROM wa_contacts WHERE session_id = $1`, other.ID).Scan(&foreign); err != nil {
		t.Fatal(err)
	}
	c.refused(t, "save_contact", map[string]any{"contactId": foreign, "name": "Mine"}, "Contact not found")
}

// Notes are up to 5,000 characters long, and an agent that sees only a part of them would save the part.
func TestMCPContactsWithLongNotes(t *testing.T) {
	c := newChatTools(t)
	notes := strings.Repeat("á\n", 2_500)
	for i := range 40 {
		read[mcpContact](t, c, "save_contact", map[string]any{"phoneNumber": fmt.Sprintf("55119888877%02d", i), "name": fmt.Sprintf("C%02d", i), "annotations": notes})
	}
	total, args := 0, map[string]any{"limit": 100}
	for {
		page, text := readPage[mcpContact](t, c, "list_contacts", args)
		for i, item := range page.Data {
			if item.Name != fmt.Sprintf("C%02d", total+i) || len(item.Annotations) != len(strings.TrimSpace(notes)) {
				t.Fatalf("%s has %d bytes of notes", item.Name, len(item.Annotations))
			}
		}
		total += len(page.Data)
		if jsutil.LenUTF16(text) > maxPageChars+1_000 {
			t.Fatalf("%d characters", jsutil.LenUTF16(text))
		}
		if !page.Page.HasMore {
			break
		}
		args["cursor"] = *page.Page.NextCursor
	}
	if total != 40 {
		t.Fatalf("%d contacts", total)
	}
}

// olderPhone answers every request with one message that it stores.
type olderPhone struct {
	store func()
	err   error
}

func (p olderPhone) OlderMessages(context.Context, string, normalize.Key, time.Time, time.Time) (bool, error) {
	if p.err != nil {
		return false, p.err
	}
	p.store()
	return true, nil
}

func TestMCPFetchOlderMessages(t *testing.T) {
	c := newChatTools(t)
	other := fixtures.Session(t, c.pool, fixtures.SessionOpts{})
	ana := c.addChat(t, c.session, "5511988887777@s.whatsapp.net", "Ana", "5511988887777")
	foreign := c.addChat(t, other.ID, "5511988887777@s.whatsapp.net", "Ana", "5511988887777")
	phone := olderPhone{store: func() {
		c.exec(t, `INSERT INTO wa_messages (id, session_id, conversation_id, message_id, type, text, sender_jid, order_at, sent_at, raw_content)
			VALUES ($1, $2, $3, 'OLD', 'text', 'before', '1@lid', '2025-01-01', '2025-01-01', '{}')`, uuid.NewString(), c.session, ana)
	}}
	c.backend.older = phone
	if text, isErr := c.call(t, "fetch_older_messages", map[string]any{"conversationId": ana}); isErr || text != `{"imported":0,"hasMore":false}` {
		t.Fatalf("empty chat: %s", text)
	}
	c.addMessage(t, c.session, ana, "A1", "oi")
	if text, isErr := c.call(t, "fetch_older_messages", map[string]any{"conversationId": ana}); isErr || text != `{"imported":1,"hasMore":true}` {
		t.Fatalf("older messages: %s", text)
	}
	if ids, _ := c.messages(t, map[string]any{"conversationId": ana}); !slices.Equal(ids, []string{"OLD", "A1"}) {
		t.Fatalf("stored %v", ids)
	}
	c.refused(t, "fetch_older_messages", map[string]any{"conversationId": foreign}, "Conversation not found")
	c.refused(t, "fetch_older_messages", map[string]any{"conversationId": "Ana"},
		"Input validation error: Invalid arguments for tool fetch_older_messages: conversationId: Invalid UUID")
}

// Only fetch_older_messages needs WhatsApp.
func TestMCPOrganizeOffline(t *testing.T) {
	c := newChatTools(t)
	ana := c.addChat(t, c.session, "5511988887777@s.whatsapp.net", "Ana", "5511988887777")
	c.addMessage(t, c.session, ana, "A1", "oi")
	c.client = mcpClient(t, c.backend, mcpGate{session: auth.WASession{ID: c.session}}, map[string]string{
		"X-Zappaz-Preset": "session", "X-Zappaz-Session-Id": c.session, "X-Api-Key": "key",
	})
	for tool, args := range map[string]map[string]any{
		"list_labels": {}, "list_contacts": {}, "mark_conversation": {"conversationId": ana, "read": true},
		"set_conversation_labels": {"conversationId": ana, "labelIds": []string{}},
		"save_contact":            {"phoneNumber": "5531988887777", "name": "Bia"},
	} {
		if text, isErr := c.call(t, tool, args); isErr {
			t.Errorf("%s: %s", tool, text)
		}
	}
	c.refused(t, "fetch_older_messages", map[string]any{"conversationId": ana}, "Session not enabled")
}
