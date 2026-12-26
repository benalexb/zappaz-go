package chat

import (
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestParseMessageQuery(t *testing.T) {
	got, err := ParseMessageQuery(nil)
	if err != nil || got.Limit != 50 || got.Before != "" || got.After != "" {
		t.Fatal(got, err)
	}
	values := url.Values{"before": {"a"}, "after": {"b"}, "limit": {"0"}}
	_, err = ParseMessageQuery(values)
	var app *apperr.Error
	if !errors.As(err, &app) || len(app.Issues) != 2 || app.Issues[0].Path != "limit" || app.Issues[1].Message != "before and after are mutually exclusive" || app.Issues[1].Path != "" {
		t.Fatal(err)
	}
	got, err = ParseMessageQuery(url.Values{"before": {""}, "after": {"b"}})
	if err != nil || got.Before != "" || got.After != "b" {
		t.Fatal(got, err)
	}
}

func TestListMessagesPages(t *testing.T) {
	store, pool, sessionID := testStore(t)
	secret := "test-secret"
	conversationID := "01900000-0000-7000-8000-000000000010"
	t1 := time.Date(2026, 1, 2, 0, 0, 1, 0, time.UTC)
	t2 := t1.Add(time.Second)
	t3 := t1.Add(2 * time.Second)
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_conversations (id, session_id, jid, created_at, updated_at)
		VALUES ($1, $2, '551100000010@s.whatsapp.net', now(), now())`, conversationID, sessionID); err != nil {
		t.Fatal(err)
	}
	insertPageMessage(t, pool, sessionID, conversationID, "01900000-0000-7000-8000-000000000001", t1, false)
	insertPageMessage(t, pool, sessionID, conversationID, "01900000-0000-7000-8000-000000000002", t2, false)
	insertPageMessage(t, pool, sessionID, conversationID, "01900000-0000-7000-8000-000000000003", t2, true)
	insertPageMessage(t, pool, sessionID, conversationID, "01900000-0000-7000-8000-000000000004", t3, false)
	listID := "01900000-0000-7000-8000-000000000011"
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_conversations (id, session_id, jid, is_group, created_at, updated_at)
		VALUES ($1, $2, '120363000@newsletter', true, now(), now())`, listID, sessionID); err != nil {
		t.Fatal(err)
	}

	page, err := store.ListMessages(t.Context(), sessionID, conversationID, secret, MessageQuery{Limit: 2})
	if err != nil || !page.HasMore || len(page.Data) != 2 || page.Data[0].ID != "01900000-0000-7000-8000-000000000003" || page.Data[1].ID != "01900000-0000-7000-8000-000000000004" {
		t.Fatal(err, idsOfMessages(page.Data), page.HasMore)
	}
	if page.Data[0].DeletedAt == nil || page.NextCursor == nil || page.First == nil || *page.NextCursor != *page.First || page.Last == nil {
		t.Fatalf("cursors %+v", page)
	}
	older, err := store.ListMessages(t.Context(), sessionID, conversationID, secret, MessageQuery{Limit: 2, Before: *page.NextCursor})
	if err != nil || older.HasMore || len(older.Data) != 2 || older.Data[0].ID != "01900000-0000-7000-8000-000000000001" || older.Data[1].ID != "01900000-0000-7000-8000-000000000002" || older.NextCursor != nil {
		t.Fatal(err, idsOfMessages(older.Data), older.HasMore)
	}
	newer, err := store.ListMessages(t.Context(), sessionID, conversationID, secret, MessageQuery{Limit: 2, After: *older.Last})
	if err != nil || len(newer.Data) != 2 || newer.Data[0].ID != "01900000-0000-7000-8000-000000000003" || newer.Data[1].ID != "01900000-0000-7000-8000-000000000004" || newer.HasMore {
		t.Fatal(err, idsOfMessages(newer.Data), newer.HasMore)
	}
	foreign, err := EncodeCursor(secret, []any{"messages", sessionID, uuid.Must(uuid.NewV7()).String()}, older.Data[0].ID, timePtr(t1))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ListMessages(t.Context(), sessionID, conversationID, secret, MessageQuery{Limit: 2, Before: foreign}); !isInvalidCursor(err) {
		t.Fatal(err)
	}
	if _, err := store.ListMessages(t.Context(), sessionID, listID, secret, MessageQuery{Limit: 2}); !isNotFound(err, apperr.CodeConversationNotFound, "Conversation not found") {
		t.Fatal(err)
	}
	if _, err := store.ListMessages(t.Context(), sessionID, "nope", secret, MessageQuery{Limit: 2}); !isInvalidID(err) {
		t.Fatal(err)
	}
	emptyID := "01900000-0000-7000-8000-000000000012"
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_conversations (id, session_id, jid, created_at, updated_at)
		VALUES ($1, $2, '551100000012@s.whatsapp.net', now(), now())`, emptyID, sessionID); err != nil {
		t.Fatal(err)
	}
	empty, err := store.ListMessages(t.Context(), sessionID, emptyID, secret, MessageQuery{Limit: 2})
	if err != nil || len(empty.Data) != 0 || empty.HasMore || empty.First != nil || empty.Last != nil || empty.NextCursor != nil {
		t.Fatal(err, empty)
	}
}

func TestMessagePageUsesTheIndex(t *testing.T) {
	_, pool, sessionID := testStore(t)
	conversationID := "01900000-0000-7000-8000-000000000020"
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_conversations (id, session_id, jid, created_at, updated_at)
		VALUES ($1, $2, '551100000020@s.whatsapp.net', now(), now()),
		       ($3, $2, '551100000021@s.whatsapp.net', now(), now())`, conversationID, sessionID, "01900000-0000-7000-8000-000000000021"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_messages (id, session_id, conversation_id, message_id, order_at, raw_content)
		SELECT 'a' || g, $1, $2, 'a' || g, now() - interval '2 days' + (g::text || ' milliseconds')::interval, '{}'::jsonb
		FROM generate_series(1, 100000) g`, sessionID, conversationID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_messages (id, session_id, conversation_id, message_id, order_at, raw_content)
		SELECT 'b' || g, $1, $2, 'b' || g, now() + (g::text || ' milliseconds')::interval, '{}'::jsonb
		FROM generate_series(1, 100000) g`, sessionID, "01900000-0000-7000-8000-000000000021"); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `ANALYZE wa_messages`); err != nil {
		t.Fatal(err)
	}
	sql, args := messageListSQL(sessionID, conversationID, 51, "", nil, false)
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
	if !strings.Contains(plan.String(), "wa_messages_conversation_order_idx") {
		t.Fatal(plan.String())
	}
}

func insertPageMessage(t *testing.T, pool *pgxpool.Pool, sessionID, conversationID, id string, at time.Time, deleted bool) {
	t.Helper()
	var deletedAt *time.Time
	if deleted {
		deletedAt = &at
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_messages (id, session_id, conversation_id, message_id, text, order_at, deleted_at, raw_content)
		VALUES ($1, $2, $3, $1, 'oi', $4, $5, '{}'::jsonb)`, id, sessionID, conversationID, at, deletedAt); err != nil {
		t.Fatal(err)
	}
}

func idsOfMessages(rows []MessageDTO) []string {
	out := make([]string, len(rows))
	for i, row := range rows {
		out[i] = row.ID
	}
	return out
}

func isNotFound(err error, code apperr.Code, message string) bool {
	var app *apperr.Error
	return errors.As(err, &app) && app.Status == 404 && app.Code == code && app.Message == message
}

func isInvalidID(err error) bool {
	var app *apperr.Error
	return errors.As(err, &app) && len(app.Issues) == 1 && app.Issues[0].Message == "Invalid UUID"
}
