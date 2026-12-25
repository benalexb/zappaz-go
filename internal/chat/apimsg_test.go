package chat

import (
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestParseAPIMessagesQuery(t *testing.T) {
	got, err := ParseAPIMessagesQuery(nil)
	if err != nil || got.Limit != 50 || got.Before != "" || got.After != "" || got.PhoneNumber != "" {
		t.Fatal(got, err)
	}
	got, err = ParseAPIMessagesQuery(url.Values{"before": {""}, "after": {"b"}, "phoneNumber": {"5511900000001"}})
	if err != nil || got.Before != "" || got.After != "b" || got.PhoneNumber != "5511900000001" {
		t.Fatal(got, err)
	}
	_, err = ParseAPIMessagesQuery(url.Values{"phoneNumber": {"abc"}})
	requireIssues(t, err, []apperr.Issue{{Path: "phoneNumber", Code: "invalid_format", Message: `Invalid string: must match pattern /^\d{1,15}$/`}})
	_, err = ParseAPIMessagesQuery(url.Values{"lid": {"nope"}})
	requireIssues(t, err, []apperr.Issue{{Path: "lid", Code: "invalid_format", Message: `Invalid string: must match pattern /^\d+@lid$/`}})
	_, err = ParseAPIMessagesQuery(url.Values{"jid": {"abc@g.us"}})
	requireIssues(t, err, []apperr.Issue{{Path: "jid", Code: "invalid_format", Message: `Invalid string: must match pattern /^\d+@(s\.whatsapp\.net|lid)$/`}})
	_, err = ParseAPIMessagesQuery(url.Values{"conversationId": {"nope"}})
	requireIssues(t, err, []apperr.Issue{{Path: "conversationId", Code: "invalid_format", Message: "Invalid UUID"}})
	_, err = ParseAPIMessagesQuery(url.Values{"before": {"a"}, "after": {"b"}})
	requireIssues(t, err, []apperr.Issue{{Path: "", Code: "custom", Message: "before and after are mutually exclusive"}})
	_, err = ParseAPIMessagesQuery(url.Values{"limit": {"0"}, "phoneNumber": {"x"}})
	requireIssues(t, err, []apperr.Issue{
		{Path: "limit", Code: "too_small", Message: "Too small: expected number to be >=1"},
		{Path: "phoneNumber", Code: "invalid_format", Message: `Invalid string: must match pattern /^\d{1,15}$/`},
	})
	long := strings.Repeat("a", 4097)
	_, err = ParseAPIMessagesQuery(url.Values{"before": {long}, "after": {long}, "lid": {"nope"}})
	requireIssues(t, err, []apperr.Issue{
		{Path: "before", Code: "too_big", Message: "Too big: expected string to have <=4096 characters"},
		{Path: "after", Code: "too_big", Message: "Too big: expected string to have <=4096 characters"},
		{Path: "lid", Code: "invalid_format", Message: `Invalid string: must match pattern /^\d+@lid$/`},
		{Path: "", Code: "custom", Message: "before and after are mutually exclusive"},
	})
	_, err = ParseAPIMessagesQuery(url.Values{
		"conversationId": {"nope"}, "phoneNumber": {"abc"}, "lid": {"nope"}, "jid": {"bad"}, "before": {"a"}, "after": {"b"},
	})
	requireIssues(t, err, []apperr.Issue{
		{Path: "conversationId", Code: "invalid_format", Message: "Invalid UUID"},
		{Path: "phoneNumber", Code: "invalid_format", Message: `Invalid string: must match pattern /^\d{1,15}$/`},
		{Path: "lid", Code: "invalid_format", Message: `Invalid string: must match pattern /^\d+@lid$/`},
		{Path: "jid", Code: "invalid_format", Message: `Invalid string: must match pattern /^\d+@(s\.whatsapp\.net|lid)$/`},
		{Path: "", Code: "custom", Message: "before and after are mutually exclusive"},
	})
	_, err = ParseAPIMessagesQuery(url.Values{"jid": {strings.Repeat("1", 120) + "@s.whatsapp.net"}})
	requireIssues(t, err, []apperr.Issue{{Path: "jid", Code: "too_big", Message: "Too big: expected string to have <=128 characters"}})
	_, err = ParseAPIMessagesQuery(url.Values{"lid": {strings.Repeat("👍", 60)}})
	requireIssues(t, err, []apperr.Issue{{Path: "lid", Code: "invalid_format", Message: `Invalid string: must match pattern /^\d+@lid$/`}})
	_, err = ParseAPIMessagesQuery(url.Values{"lid": {strings.Repeat("👍", 65)}})
	requireIssues(t, err, []apperr.Issue{
		{Path: "lid", Code: "invalid_format", Message: `Invalid string: must match pattern /^\d+@lid$/`},
		{Path: "lid", Code: "too_big", Message: "Too big: expected string to have <=128 characters"},
	})

	_, err = ParseAPIMessageLookup(nil)
	requireIssues(t, err, []apperr.Issue{{Path: "", Code: "custom", Message: "At least one conversation filter is required"}})
	_, err = ParseAPIMessageLookup(url.Values{"before": {"a"}, "after": {"b"}})
	requireIssues(t, err, []apperr.Issue{{Path: "", Code: "custom", Message: "At least one conversation filter is required"}})
	_, err = ParseAPIMessageLookup(url.Values{"phoneNumber": {""}})
	requireIssues(t, err, []apperr.Issue{{Path: "phoneNumber", Code: "invalid_format", Message: `Invalid string: must match pattern /^\d{1,15}$/`}})
	filters, err := ParseAPIMessageLookup(url.Values{"conversationId": {"01900000-0000-7000-8000-000000000010"}, "limit": {"0"}})
	if err != nil || filters.ConversationID != "01900000-0000-7000-8000-000000000010" {
		t.Fatal(filters, err)
	}
	requireIssues(t, ValidateAPIMessageID(""), []apperr.Issue{{Path: "messageId", Code: "too_small", Message: "Too small: expected string to have >=1 characters"}})
	requireIssues(t, ValidateAPIMessageID(strings.Repeat("a", 129)), []apperr.Issue{{Path: "messageId", Code: "too_big", Message: "Too big: expected string to have <=128 characters"}})
	requireIssues(t, ValidateAPIMessageID(strings.Repeat("👍", 65)), []apperr.Issue{{Path: "messageId", Code: "too_big", Message: "Too big: expected string to have <=128 characters"}})
	if err := ValidateAPIMessageID(strings.Repeat("👍", 64)); err != nil {
		t.Fatal(err)
	}
	if err := ValidateAPIMessageID(strings.Repeat("a", 128)); err != nil {
		t.Fatal(err)
	}
}

func TestAPIMessageReads(t *testing.T) {
	store, pool, sessionID := testStore(t)
	secret := "test-secret"
	_, err := ParseAPIMessagesQuery(url.Values{"phoneNumber": {"abc"}})
	requireIssues(t, err, []apperr.Issue{{Path: "phoneNumber", Code: "invalid_format", Message: `Invalid string: must match pattern /^\d{1,15}$/`}})

	contact1 := seedContact(t, pool, sessionID, "1000000000001@lid", "5511900000001", "1000000000001@lid", time.Unix(1, 0).UTC())
	conv1 := seedConversation(t, pool, sessionID, contact1, "1000000000001@lid")
	contact2 := seedContact(t, pool, sessionID, "5511900000002@s.whatsapp.net", "5511900000002", "1000000000002@lid", time.Unix(2, 0).UTC())
	conv2 := seedConversation(t, pool, sessionID, contact2, "5511900000002@s.whatsapp.net")
	t1 := time.Date(2026, 3, 1, 0, 0, 1, 0, time.UTC)
	e1 := "01900000-0000-7000-8000-000000000001"
	e2 := "01900000-0000-7000-8000-000000000002"
	e3 := "01900000-0000-7000-8000-000000000003"
	e4 := "01900000-0000-7000-8000-000000000004"
	e5 := "01900000-0000-7000-8000-000000000005"
	e6 := "01900000-0000-7000-8000-000000000006"
	insertAPIMessage(t, pool, sessionID, conv1, e1, "wa-1", "oi", t1, false)
	insertAPIMessage(t, pool, sessionID, conv2, e2, "wa-2", "oi", t1.Add(time.Second), false)
	insertAPIMessage(t, pool, sessionID, conv1, e3, "wa-3", "oi", t1.Add(2*time.Second), true)
	insertAPIMessage(t, pool, sessionID, conv2, e4, "wa-4", "oi", t1.Add(3*time.Second), false)
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_message_media (id, session_id, conversation_id, message_id, kind, mime_type)
		VALUES ($1, $2, $3, $4, 'image', 'image/jpeg')`,
		"01900000-0000-7000-8000-0000000000d4", sessionID, conv2, e4); err != nil {
		t.Fatal(err)
	}
	groupID := "01900000-0000-7000-8000-0000000000b1"
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_conversations (id, session_id, jid, is_group, created_at, updated_at)
		VALUES ($1, $2, '120363019000000000@g.us', true, $3, $3)`, groupID, sessionID, t1); err != nil {
		t.Fatal(err)
	}
	insertAPIMessage(t, pool, sessionID, groupID, e5, "wa-5", "group", t1.Add(4*time.Second), false)
	other := fixtures.Session(t, pool, fixtures.SessionOpts{})
	otherConv := "01900000-0000-7000-8000-0000000000b2"
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_conversations (id, session_id, jid, created_at, updated_at)
		VALUES ($1, $2, '5511900000099@s.whatsapp.net', $3, $3)`, otherConv, other.ID, t1); err != nil {
		t.Fatal(err)
	}
	insertAPIMessage(t, pool, other.ID, otherConv, e6, "wa-6", "other", t1.Add(5*time.Second), false)

	page, err := store.ListAPIMessages(t.Context(), sessionID, secret, APIMessageQuery{MessageQuery: MessageQuery{Limit: 2}})
	if err != nil || !page.HasMore || !sameIDs(page.Data, e3, e4) {
		t.Fatal(err, idsOfMessages(page.Data), page.HasMore)
	}
	if page.Data[0].Text != nil || page.Data[0].DeletedAt == nil || page.Data[0].Media != nil {
		t.Fatalf("deleted %+v", page.Data[0])
	}
	if page.Data[1].Text == nil || *page.Data[1].Text != "oi" || page.Data[1].Media == nil || page.Data[1].Media.Kind != "image" {
		t.Fatalf("media %+v", page.Data[1])
	}
	if page.NextCursor == nil || page.First == nil || *page.NextCursor != *page.First || page.Last == nil {
		t.Fatalf("cursors %+v", page)
	}
	older, err := store.ListAPIMessages(t.Context(), sessionID, secret, APIMessageQuery{MessageQuery: MessageQuery{Limit: 2, Before: *page.NextCursor}})
	if err != nil || older.HasMore || older.NextCursor != nil || !sameIDs(older.Data, e1, e2) {
		t.Fatal(err, idsOfMessages(older.Data), older.HasMore, older.NextCursor)
	}
	newer, err := store.ListAPIMessages(t.Context(), sessionID, secret, APIMessageQuery{MessageQuery: MessageQuery{Limit: 2, After: *older.Last}})
	if err != nil || newer.HasMore || !sameIDs(newer.Data, e3, e4) {
		t.Fatal(err, idsOfMessages(newer.Data), newer.HasMore)
	}
	forward, err := store.ListAPIMessages(t.Context(), sessionID, secret, APIMessageQuery{MessageQuery: MessageQuery{Limit: 2, After: *older.First}})
	if err != nil || !forward.HasMore || !sameIDs(forward.Data, e2, e3) || forward.NextCursor == nil || forward.Last == nil || *forward.NextCursor != *forward.Last {
		t.Fatal(err, idsOfMessages(forward.Data), forward.HasMore, forward.NextCursor, forward.Last)
	}
	order := page.Data[0].OrderAt
	foreign, err := EncodeCursor(secret, []any{"session-messages", sessionID, nil, "5511900000001", nil, nil}, page.Data[0].ID, &order)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ListAPIMessages(t.Context(), sessionID, secret, APIMessageQuery{MessageQuery: MessageQuery{Limit: 2, Before: foreign}}); !isInvalidCursor(err) {
		t.Fatal(err)
	}

	phone, err := store.ListAPIMessages(t.Context(), sessionID, secret, APIMessageQuery{
		MessageQuery: MessageQuery{Limit: 10}, APIMessageFilters: APIMessageFilters{PhoneNumber: "5511900000001"},
	})
	if err != nil || !sameIDs(phone.Data, e1, e3) || phone.Data[0].ConversationID != conv1 || phone.Data[1].Text != nil {
		t.Fatal(err, idsOfMessages(phone.Data))
	}
	lid, err := store.ListAPIMessages(t.Context(), sessionID, secret, APIMessageQuery{
		MessageQuery: MessageQuery{Limit: 10}, APIMessageFilters: APIMessageFilters{LID: "1000000000002@lid"},
	})
	if err != nil || !sameIDs(lid.Data, e2, e4) || lid.Data[0].ConversationID != conv2 {
		t.Fatal(err, idsOfMessages(lid.Data))
	}
	jid, err := store.ListAPIMessages(t.Context(), sessionID, secret, APIMessageQuery{
		MessageQuery: MessageQuery{Limit: 10}, APIMessageFilters: APIMessageFilters{JID: "5511900000002@s.whatsapp.net"},
	})
	if err != nil || !sameIDs(jid.Data, e2, e4) {
		t.Fatal(err, idsOfMessages(jid.Data))
	}
	miss, err := store.ListAPIMessages(t.Context(), sessionID, secret, APIMessageQuery{
		MessageQuery: MessageQuery{Limit: 10}, APIMessageFilters: APIMessageFilters{ConversationID: conv2, PhoneNumber: "5511900000001"},
	})
	if err != nil || len(miss.Data) != 0 || miss.HasMore || miss.First != nil || miss.NextCursor != nil {
		t.Fatal(err, miss)
	}
	group, err := store.ListAPIMessages(t.Context(), sessionID, secret, APIMessageQuery{
		MessageQuery: MessageQuery{Limit: 10}, APIMessageFilters: APIMessageFilters{ConversationID: groupID},
	})
	if err != nil || len(group.Data) != 0 {
		t.Fatal(err, idsOfMessages(group.Data))
	}
	absent := "01900000-0000-7000-8000-000000000099"
	emptyConv, err := store.ListAPIMessages(t.Context(), sessionID, secret, APIMessageQuery{
		MessageQuery: MessageQuery{Limit: 10}, APIMessageFilters: APIMessageFilters{ConversationID: absent},
	})
	if err != nil || len(emptyConv.Data) != 0 {
		t.Fatal(err, emptyConv)
	}

	one, err := store.GetAPIMessage(t.Context(), sessionID, "wa-1", APIMessageFilters{PhoneNumber: "5511900000001"})
	if err != nil || one.ID != e1 || one.MessageID != "wa-1" || one.Text == nil || *one.Text != "oi" {
		t.Fatal(err, one.ID, one.MessageID, one.Text)
	}
	deleted, err := store.GetAPIMessage(t.Context(), sessionID, "wa-3", APIMessageFilters{PhoneNumber: "5511900000001"})
	if err != nil || deleted.Text != nil || deleted.DeletedAt == nil {
		t.Fatal(err, deleted.Text, deleted.DeletedAt)
	}
	withMedia, err := store.GetAPIMessage(t.Context(), sessionID, "wa-4", APIMessageFilters{JID: "5511900000002@s.whatsapp.net"})
	if err != nil || withMedia.Media == nil || withMedia.Media.Kind != "image" {
		t.Fatal(err, withMedia.Media)
	}
	if _, err := store.GetAPIMessage(t.Context(), sessionID, e1, APIMessageFilters{PhoneNumber: "5511900000001"}); !isNotFound(err, apperr.CodeMessageNotFound, "Message not found") {
		t.Fatal(err)
	}
	if _, err := store.GetAPIMessage(t.Context(), sessionID, "missing", APIMessageFilters{PhoneNumber: "5511900000001"}); !isNotFound(err, apperr.CodeMessageNotFound, "Message not found") {
		t.Fatal(err)
	}
	_, err = store.GetAPIMessage(t.Context(), sessionID, "wa-1", APIMessageFilters{})
	requireIssues(t, err, []apperr.Issue{{Path: "", Code: "custom", Message: "At least one conversation filter is required"}})
	_, err = store.GetAPIMessage(t.Context(), sessionID, "", APIMessageFilters{PhoneNumber: "5511900000001"})
	requireIssues(t, err, []apperr.Issue{{Path: "messageId", Code: "too_small", Message: "Too small: expected string to have >=1 characters"}})
	if _, err := store.GetAPIMessage(t.Context(), sessionID, strings.Repeat("a", 128), APIMessageFilters{PhoneNumber: "5511900000001"}); !isNotFound(err, apperr.CodeMessageNotFound, "Message not found") {
		t.Fatal(err)
	}

	contact3 := seedContact(t, pool, sessionID, "5511900000003@s.whatsapp.net", "", "1000000000003@lid", time.Unix(3, 0).UTC())
	conv3 := seedConversation(t, pool, sessionID, contact3, "5511900000003@s.whatsapp.net")
	contact4 := seedContact(t, pool, sessionID, "1000000000004@lid", "5511900000003", "1000000000004@lid", time.Unix(4, 0).UTC())
	conv4 := seedConversation(t, pool, sessionID, contact4, "1000000000004@lid")
	d1 := "01900000-0000-7000-8000-000000000021"
	d2 := "01900000-0000-7000-8000-000000000022"
	insertAPIMessage(t, pool, sessionID, conv3, d1, "dup", "a", t1, false)
	insertAPIMessage(t, pool, sessionID, conv4, d2, "dup", "b", t1.Add(time.Second), false)
	shared, err := store.ListAPIMessages(t.Context(), sessionID, secret, APIMessageQuery{
		MessageQuery: MessageQuery{Limit: 10}, APIMessageFilters: APIMessageFilters{JID: "5511900000003@s.whatsapp.net"},
	})
	if err != nil || !sameIDs(shared.Data, d1, d2) {
		t.Fatal(err, idsOfMessages(shared.Data))
	}
	dup, err := store.GetAPIMessage(t.Context(), sessionID, "dup", APIMessageFilters{JID: "5511900000003@s.whatsapp.net"})
	if err != nil || dup.MessageID != "dup" || (dup.ID != d1 && dup.ID != d2) {
		t.Fatal(err, dup.ID, dup.MessageID)
	}
}

func insertAPIMessage(t *testing.T, pool *pgxpool.Pool, sessionID, conversationID, id, waID, text string, at time.Time, deleted bool) {
	t.Helper()
	var deletedAt *time.Time
	if deleted {
		deletedAt = &at
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_messages (id, session_id, conversation_id, message_id, text, order_at, deleted_at, raw_content)
		VALUES ($1, $2, $3, $4, $5, $6, $7, '{}'::jsonb)`, id, sessionID, conversationID, waID, text, at, deletedAt); err != nil {
		t.Fatal(err)
	}
}

func sameIDs(rows []MessageDTO, ids ...string) bool {
	if len(rows) != len(ids) {
		return false
	}
	for i, row := range rows {
		if row.ID != ids[i] {
			return false
		}
	}
	return true
}

func requireIssues(t *testing.T, err error, want []apperr.Issue) {
	t.Helper()
	var app *apperr.Error
	if err == nil || !errors.As(err, &app) || app.Status != 400 || app.Code != apperr.CodeValidationError || app.Message != "Invalid request data" || len(app.Issues) != len(want) {
		t.Fatalf("%v", err)
	}
	for i := range want {
		if app.Issues[i] != want[i] {
			t.Fatalf("issue %d got %#v want %#v", i, app.Issues[i], want[i])
		}
	}
}
