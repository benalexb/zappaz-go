package chat

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestRequireGroupJID(t *testing.T) {
	t.Parallel()
	const pattern = `Invalid string: must match pattern /^[\d-]+@g\.us$/`
	const long = "Too big: expected string to have <=128 characters"
	digits := func(n int) string { return strings.Repeat("1", n) + "@g.us" }
	cases := map[string][]string{
		"120363000000000000@g.us":       nil,
		"5511999999999-1234567890@g.us": nil,
		digits(123):                     nil,
		digits(124):                     {long},
		strings.Repeat("x", 129):        {pattern, long},
		"":                              {pattern},
		"@g.us":                         {pattern},
		"5511999999999@s.whatsapp.net":  {pattern},
		"120363000000000000%40g.us":     {pattern},
		"120363000000000000@g.us\n":     {pattern},
		"120363000000000000@gxus":       {pattern},
	}
	for jid, want := range cases {
		err := RequireGroupJID(jid)
		if len(want) == 0 {
			if err != nil {
				t.Errorf("%q: %v", jid, err)
			}
			continue
		}
		var app *apperr.Error
		if !errors.As(err, &app) || app.Status != 400 || app.Code != apperr.CodeValidationError {
			t.Errorf("%q: %v", jid, err)
			continue
		}
		var got []string
		for _, issue := range app.Issues {
			if issue.Path != "jid" {
				t.Errorf("%q: path %q", jid, issue.Path)
			}
			got = append(got, issue.Message)
		}
		if !slices.Equal(got, want) {
			t.Errorf("%q: got %q want %q", jid, got, want)
		}
	}
}

func TestListGroupMessagesPages(t *testing.T) {
	store, pool, sessionID := testStore(t)
	const secret = "test-secret"
	const group, otherGroup = "120363000000000001@g.us", "120363000000000002@g.us"
	const groupID, otherID = "01900000-0000-7000-8000-000000000010", "01900000-0000-7000-8000-000000000011"
	insertGroup(t, pool, sessionID, groupID, group)
	insertGroup(t, pool, sessionID, otherID, otherGroup)
	at := time.Date(2026, 1, 2, 0, 0, 1, 0, time.UTC)
	ids := []string{
		"01900000-0000-7000-8000-000000000001", "01900000-0000-7000-8000-000000000002",
		"01900000-0000-7000-8000-000000000003", "01900000-0000-7000-8000-000000000004",
	}
	insertPageMessage(t, pool, sessionID, groupID, ids[0], at, false)
	insertPageMessage(t, pool, sessionID, groupID, ids[1], at.Add(time.Second), false)
	// Two messages in the same millisecond are ordered by id.
	insertPageMessage(t, pool, sessionID, groupID, ids[2], at.Add(time.Second), true)
	insertPageMessage(t, pool, sessionID, groupID, ids[3], at.Add(2*time.Second), false)
	insertPageMessage(t, pool, sessionID, otherID, "01900000-0000-7000-8000-000000000005", at, false)
	if _, err := pool.Exec(t.Context(), `
		UPDATE wa_messages SET sender_jid = '5511999999999@s.whatsapp.net', sender_name = 'Ana' WHERE id = $1`, ids[3]); err != nil {
		t.Fatal(err)
	}
	list := func(jid string, query MessageQuery) (MessageList, error) {
		return store.ListGroupMessages(t.Context(), sessionID, jid, secret, query)
	}

	page, err := list(group, MessageQuery{Limit: 2})
	if err != nil || !page.HasMore || !slices.Equal(idsOfMessages(page.Data), ids[2:]) {
		t.Fatal(err, idsOfMessages(page.Data), page.HasMore)
	}
	if page.NextCursor == nil || page.First == nil || page.Last == nil || *page.NextCursor != *page.First {
		t.Fatalf("cursors %+v", page)
	}
	sender := page.Data[1].Sender
	if sender.JID == nil || *sender.JID != "5511999999999@s.whatsapp.net" || sender.Name == nil || *sender.Name != "Ana" {
		t.Fatalf("sender %+v", sender)
	}
	older, err := list(group, MessageQuery{Limit: 2, Before: *page.NextCursor})
	if err != nil || older.HasMore || older.NextCursor != nil || !slices.Equal(idsOfMessages(older.Data), ids[:2]) {
		t.Fatal(err, idsOfMessages(older.Data), older.HasMore)
	}
	newer, err := list(group, MessageQuery{Limit: 1, After: *older.Last})
	if err != nil || !newer.HasMore || newer.NextCursor == nil || !slices.Equal(idsOfMessages(newer.Data), ids[2:3]) {
		t.Fatal(err, idsOfMessages(newer.Data), newer.HasMore)
	}
	newest, err := list(group, MessageQuery{Limit: 1, After: *newer.NextCursor})
	if err != nil || newest.HasMore || !slices.Equal(idsOfMessages(newest.Data), ids[3:]) {
		t.Fatal(err, idsOfMessages(newest.Data), newest.HasMore)
	}

	// A cursor belongs to one session, one group and one kind of history.
	if _, err := list(otherGroup, MessageQuery{Limit: 2, Before: *page.NextCursor}); !isInvalidCursor(err) {
		t.Fatalf("cursor from another group: %v", err)
	}
	secondSession := fixtures.Session(t, pool, fixtures.SessionOpts{})
	insertGroup(t, pool, secondSession.ID, "01900000-0000-7000-8000-000000000013", group)
	if _, err := store.ListGroupMessages(t.Context(), secondSession.ID, group, secret, MessageQuery{Limit: 2, Before: *page.NextCursor}); !isInvalidCursor(err) {
		t.Fatalf("cursor from the same group in another session: %v", err)
	}
	private, err := EncodeCursor(secret, []any{"messages", sessionID, groupID}, ids[3], timePtr(at))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := list(group, MessageQuery{Limit: 2, Before: private}); !isInvalidCursor(err) {
		t.Fatalf("cursor from the private history: %v", err)
	}

	emptyGroup := "120363000000000003@g.us"
	insertGroup(t, pool, sessionID, "01900000-0000-7000-8000-000000000012", emptyGroup)
	empty, err := list(emptyGroup, MessageQuery{Limit: 2})
	if err != nil || empty.Data == nil || len(empty.Data) != 0 || empty.HasMore || empty.First != nil || empty.Last != nil || empty.NextCursor != nil {
		t.Fatal(err, empty)
	}
}

func TestListGroupMessagesNotFound(t *testing.T) {
	store, pool, sessionID := testStore(t)
	const group, private = "120363000000000001@g.us", "5511999999999@s.whatsapp.net"
	other := fixtures.Session(t, pool, fixtures.SessionOpts{})
	groupID := "01900000-0000-7000-8000-000000000010"
	insertGroup(t, pool, other.ID, groupID, group)
	fixtures.Message(t, pool, other.ID, groupID)
	chat := fixtures.Conversation(t, pool, sessionID)
	fixtures.Message(t, pool, sessionID, chat.ID)
	if chat.JID != private {
		t.Fatalf("fixture jid %s", chat.JID)
	}
	for name, jid := range map[string]string{
		"unknown group": "120363999999999999@g.us", "another session's group": group, "private chat": private,
	} {
		if _, err := store.ListGroupMessages(t.Context(), sessionID, jid, "test-secret", MessageQuery{Limit: 2}); !isNotFound(err, apperr.CodeNotFound, "Group not found") {
			t.Errorf("%s: %v", name, err)
		}
	}
	if list, err := store.ListGroupMessages(t.Context(), other.ID, group, "test-secret", MessageQuery{Limit: 2}); err != nil || len(list.Data) != 1 {
		t.Fatal(err, idsOfMessages(list.Data))
	}
}

func TestListGroupMessagesMediaPath(t *testing.T) {
	store, pool, sessionID := testStore(t)
	const group, groupID = "120363000000000001@g.us", "01900000-0000-7000-8000-000000000010"
	insertGroup(t, pool, sessionID, groupID, group)
	at := time.Date(2026, 1, 2, 0, 0, 1, 0, time.UTC)
	text, image, deleted := "01900000-0000-7000-8000-000000000001", "01900000-0000-7000-8000-000000000002", "01900000-0000-7000-8000-000000000003"
	insertPageMessage(t, pool, sessionID, groupID, text, at, false)
	insertPageMessage(t, pool, sessionID, groupID, image, at.Add(time.Second), false)
	insertPageMessage(t, pool, sessionID, groupID, deleted, at.Add(2*time.Second), true)
	if _, err := pool.Exec(t.Context(), `UPDATE wa_messages SET message_id = 'WA 4/5' WHERE id = $1`, image); err != nil {
		t.Fatal(err)
	}
	for i, message := range []string{image, deleted} {
		if _, err := pool.Exec(t.Context(), `
			INSERT INTO wa_message_media (id, session_id, conversation_id, message_id, kind)
			VALUES ($1, $2, $3, $4, 'image')`, []string{"01900000-0000-7000-8000-0000000000a1", "01900000-0000-7000-8000-0000000000a2"}[i], sessionID, groupID, message); err != nil {
			t.Fatal(err)
		}
	}
	list, err := store.ListGroupMessages(t.Context(), sessionID, group, "test-secret", MessageQuery{Limit: 10})
	if err != nil || len(list.Data) != 3 {
		t.Fatal(err, idsOfMessages(list.Data))
	}
	if list.Data[0].Media != nil || list.Data[2].Media != nil {
		t.Fatalf("media on a text or deleted message: %+v %+v", list.Data[0].Media, list.Data[2].Media)
	}
	want := "/api/v1/session/" + sessionID + "/message/WA%204%2F5/media/binary"
	if media := list.Data[1].Media; media == nil || media.ContentPath != want {
		t.Fatalf("media %+v want %s", media, want)
	}
}

func insertGroup(t *testing.T, pool *pgxpool.Pool, sessionID, id, jid string) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_conversations (id, session_id, jid, is_group, created_at, updated_at)
		VALUES ($1, $2, $3, true, now(), now())`, id, sessionID, jid); err != nil {
		t.Fatal(err)
	}
}
