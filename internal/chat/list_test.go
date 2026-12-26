package chat

import (
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestParseConversationQuery(t *testing.T) {
	got, err := ParseConversationQuery(nil)
	if err != nil || got.Limit != 50 || got.Q != "" || got.Cursor != "" || got.LabelID != "" {
		t.Fatal(got, err)
	}
	id := uuid.Must(uuid.NewV7()).String()
	values := url.Values{"limit": {"10"}, "q": {"Maria"}, "labelId": {id}, "cursor": {""}}
	got, err = ParseConversationQuery(values)
	if err != nil || got.Limit != 10 || got.Q != "Maria" || got.LabelID != id || got.Cursor != "" {
		t.Fatal(got, err)
	}
	values = url.Values{"limit": {"0x10"}}
	got, err = ParseConversationQuery(values)
	if err != nil || got.Limit != 16 {
		t.Fatal(got, err)
	}
	values = url.Values{"limit": {"0"}, "q": {strings.Repeat("x", 201)}, "labelId": {"bad"}}
	_, err = ParseConversationQuery(values)
	var app *apperr.Error
	if !errors.As(err, &app) || len(app.Issues) != 3 || app.Issues[0].Message != "Too small: expected number to be >=1" || app.Issues[1].Path != "q" || app.Issues[2].Message != "Invalid UUID" {
		t.Fatal(err)
	}
	values = url.Values{"limit": {"1.5"}}
	_, err = ParseConversationQuery(values)
	if !errors.As(err, &app) || len(app.Issues) != 1 || app.Issues[0].Message != "Invalid input: expected int, received number" {
		t.Fatal(err)
	}
	values = url.Values{"limit": {"1e21"}}
	_, err = ParseConversationQuery(values)
	if !errors.As(err, &app) || len(app.Issues) != 2 {
		t.Fatal(err)
	}
	values = url.Values{"limit": {"Infinity"}}
	_, err = ParseConversationQuery(values)
	if !errors.As(err, &app) || app.Issues[0].Message != "Invalid input: expected number, received Infinity" {
		t.Fatal(err)
	}
}

func TestListConversationsPages(t *testing.T) {
	store, pool, sessionID := testStore(t)
	secret := "test-secret"
	t3 := time.Date(2026, 1, 2, 0, 0, 3, 0, time.UTC)
	t2 := t3.Add(-time.Second)
	t1 := t3.Add(-2 * time.Second)
	maria := insertListedChat(t, pool, sessionID, "01900000-0000-7000-8000-000000000003", "551100000003@s.whatsapp.net", &t3, "", "", "")
	ada := insertListedChat(t, pool, sessionID, "01900000-0000-7000-8000-000000000002", "551100000002@s.whatsapp.net", &t2, "Maria", "5511999", "AbC")
	old := insertListedChat(t, pool, sessionID, "01900000-0000-7000-8000-000000000001", "551100000001@s.whatsapp.net", &t1, "", "", "")
	nullB := insertListedChat(t, pool, sessionID, "01900000-0000-7000-8000-00000000000b", "55110000000b@s.whatsapp.net", nil, "", "", "")
	nullA := insertListedChat(t, pool, sessionID, "01900000-0000-7000-8000-00000000000a", "55110000000a@s.whatsapp.net", nil, "", "", "")
	insertListedChat(t, pool, sessionID, "01900000-0000-7000-8000-00000000000f", "120363000@newsletter", &t3, "", "", "")
	if _, err := pool.Exec(t.Context(), `UPDATE wa_conversations SET is_group = true WHERE id = $1`, "01900000-0000-7000-8000-00000000000f"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_conversations (id, session_id, jid, created_at, updated_at)
		VALUES ('01900000-0000-7000-8000-00000000000e', $1, '55110000000e@s.whatsapp.net', $2, $2)`, sessionID, t1); err != nil {
		t.Fatal(err)
	}
	labelID := uuid.Must(uuid.NewV7()).String()
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_conversation_labels (id, session_id, name, description, color) VALUES ($1, $2, 'Sales', '', '#112233')`, labelID, sessionID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_conversation_label_links (session_id, conversation_id, label_id) VALUES ($1, $2, $3)`, sessionID, old, labelID); err != nil {
		t.Fatal(err)
	}
	other := fixtures.Session(t, pool, fixtures.SessionOpts{})
	percent := insertListedChat(t, pool, other.ID, "01900000-0000-7000-8000-00000000000c", "55110000000c@s.whatsapp.net", &t3, "100%", "", "")
	insertListedChat(t, pool, other.ID, "01900000-0000-7000-8000-00000000000d", "55110000000d@s.whatsapp.net", &t3, "100X", "", "")

	page, err := store.ListConversations(t.Context(), sessionID, secret, ConversationQuery{Limit: 2})
	if err != nil || !page.HasMore || page.NextCursor == nil || len(page.Data) != 2 {
		t.Fatal(err, page.HasMore, len(page.Data))
	}
	if page.Data[0].ID != maria || page.Data[1].ID != ada || page.Data[1].DisplayName != "Maria" || page.Data[1].LastMessage == nil || page.Data[1].LastMessage.Text == nil || *page.Data[1].LastMessage.Text != "oi" {
		t.Fatalf("%s %s %+v", page.Data[0].ID, page.Data[1].ID, page.Data[1])
	}
	next, err := store.ListConversations(t.Context(), sessionID, secret, ConversationQuery{Limit: 2, Cursor: *page.NextCursor})
	if err != nil || len(next.Data) != 2 || next.Data[0].ID != old || next.Data[1].ID != nullB || !next.HasMore {
		t.Fatal(err, idsOf(next.Data), next.HasMore)
	}
	if len(next.Data[0].LabelIDs) != 1 || next.Data[0].LabelIDs[0] != labelID {
		t.Fatal(next.Data[0].LabelIDs)
	}
	tail, err := store.ListConversations(t.Context(), sessionID, secret, ConversationQuery{Limit: 2, Cursor: *next.NextCursor})
	if err != nil || len(tail.Data) != 1 || tail.Data[0].ID != nullA || tail.HasMore || tail.NextCursor != nil {
		t.Fatal(err, idsOf(tail.Data), tail.HasMore)
	}
	found, err := store.ListConversations(t.Context(), sessionID, secret, ConversationQuery{Limit: 50, Q: "maria"})
	if err != nil || len(found.Data) != 1 || found.Data[0].ID != ada {
		t.Fatal(err, idsOf(found.Data))
	}
	caseFold, err := store.ListConversations(t.Context(), sessionID, secret, ConversationQuery{Limit: 50, Q: "abc"})
	if err != nil || len(caseFold.Data) != 0 {
		t.Fatal(err, idsOf(caseFold.Data))
	}
	lid, err := store.ListConversations(t.Context(), sessionID, secret, ConversationQuery{Limit: 50, Q: "AbC"})
	if err != nil || len(lid.Data) != 1 || lid.Data[0].ID != ada {
		t.Fatal(err, idsOf(lid.Data))
	}
	labeled, err := store.ListConversations(t.Context(), sessionID, secret, ConversationQuery{Limit: 50, LabelID: labelID})
	if err != nil || len(labeled.Data) != 1 || labeled.Data[0].ID != old {
		t.Fatal(err, idsOf(labeled.Data))
	}
	escaped, err := store.ListConversations(t.Context(), other.ID, secret, ConversationQuery{Limit: 50, Q: "100%"})
	if err != nil || len(escaped.Data) != 1 || escaped.Data[0].ID != percent {
		t.Fatal(err, idsOf(escaped.Data))
	}
	foreign, err := EncodeCursor(secret, []any{"conversations", sessionID, "other", nil}, ada, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ListConversations(t.Context(), sessionID, secret, ConversationQuery{Limit: 50, Cursor: foreign}); !isInvalidCursor(err) {
		t.Fatal(err)
	}
}

func TestConversationListUsesTheIndex(t *testing.T) {
	_, pool, sessionID := testStore(t)
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_conversations (id, session_id, jid, last_activity_at, created_at, updated_at)
		SELECT 'c' || g, $1, g::text || '@s.whatsapp.net', now(), now(), now()
		FROM generate_series(1, 100000) g`, sessionID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_messages (id, session_id, conversation_id, message_id, raw_content)
		SELECT 'm' || g, $1, 'c' || g, 'w' || g, '{}'::jsonb
		FROM generate_series(1, 100000) g`, sessionID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `ANALYZE wa_conversations, wa_messages`); err != nil {
		t.Fatal(err)
	}
	sql, args := conversationListSQL(sessionID, ConversationQuery{Limit: 50}, "", nil)
	rows, err := pool.Query(t.Context(), "EXPLAIN "+sql, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var plan strings.Builder
	for rows.Next() {
		var line string
		if err := rows.Scan(&line); err != nil {
			t.Fatal(err)
		}
		plan.WriteString(line)
		plan.WriteByte('\n')
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plan.String(), "wa_conversations_list_idx") {
		t.Fatal(plan.String())
	}
}

func insertListedChat(t *testing.T, pool *pgxpool.Pool, sessionID, id, jid string, activity *time.Time, local, phone, lid string) string {
	t.Helper()
	var contactID *string
	if local != "" || phone != "" || lid != "" {
		cid := uuid.NewString()
		contactID = &cid
		var phoneValue, lidValue, localValue *string
		if phone != "" {
			phoneValue = &phone
		}
		if lid != "" {
			lidValue = &lid
		}
		if local != "" {
			localValue = &local
		}
		if _, err := pool.Exec(t.Context(), `
			INSERT INTO wa_contacts (id, session_id, jid, phone_number, lid, local_name, revision, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, $6, 1, now(), now())`, cid, sessionID, jid, phoneValue, lidValue, localValue); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_conversations (id, session_id, contact_id, jid, last_message_id, last_activity_at, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, $6, now(), now())`, id, sessionID, contactID, jid, id+"-m", activity); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_messages (id, session_id, conversation_id, message_id, text, raw_content)
		VALUES ($1, $2, $3, 'wa', 'oi', '{}'::jsonb)`, id+"-m", sessionID, id); err != nil {
		t.Fatal(err)
	}
	return id
}

func idsOf(rows []ConversationDTO) []string {
	out := make([]string, len(rows))
	for i, row := range rows {
		out[i] = row.ID
	}
	return out
}
