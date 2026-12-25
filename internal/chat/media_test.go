package chat

import (
	"errors"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
)

func TestParseMediaQuery(t *testing.T) {
	got, err := ParseMediaQuery(nil)
	if err != nil || got.Limit != 50 || got.Kind != "" || got.Cursor != "" {
		t.Fatal(got, err)
	}
	_, err = ParseMediaQuery(url.Values{"limit": {"0"}, "kind": {"nope"}})
	var app *apperr.Error
	if !errors.As(err, &app) || len(app.Issues) != 2 || app.Issues[0].Path != "limit" || app.Issues[1].Path != "kind" || app.Issues[1].Code != "invalid_value" {
		t.Fatal(err)
	}
	got, err = ParseMediaQuery(url.Values{"kind": {"gallery"}})
	if err != nil || got.Kind != "gallery" || got.Limit != 50 {
		t.Fatal(got, err)
	}
}

func TestListMediaPages(t *testing.T) {
	store, pool, sessionID := testStore(t)
	secret := "media-secret"
	conversationID := "00000000-0000-4000-8000-000000000099"
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_conversations (id, session_id, jid, created_at, updated_at)
		VALUES ($1, $2, '551100000099@s.whatsapp.net', now(), now())`, conversationID, sessionID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_messages (id, session_id, conversation_id, message_id, type, order_at, raw_content)
		SELECT '00000000-0000-4000-8000-' || lpad((g + 100)::text, 12, '0'), $1, $2, 'wa-' || g::text,
			CASE WHEN g IN (5, 25, 50) THEN 'audio' WHEN g IN (10, 31) THEN 'document' WHEN g IN (15, 45) THEN 'video' ELSE 'image' END,
			CASE WHEN g < 30 THEN timestamptz '2025-01-01T00:00:00Z' ELSE timestamptz '2025-01-02T00:00:00Z' END,
			'{}'::jsonb
		FROM generate_series(0, 52) g`, sessionID, conversationID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_message_media (id, session_id, conversation_id, message_id, kind)
		SELECT '00000000-0000-4000-8000-' || lpad((53 - g)::text, 12, '0'), $1, $2,
			'00000000-0000-4000-8000-' || lpad((g + 100)::text, 12, '0'),
			CASE WHEN g IN (5, 25, 50) THEN 'audio' WHEN g IN (10, 31) THEN 'document' WHEN g IN (15, 45) THEN 'video' ELSE 'image' END
		FROM generate_series(0, 52) g`, sessionID, conversationID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_messages (id, session_id, conversation_id, message_id, type, order_at, deleted_at, raw_content)
		VALUES ('00000000-0000-4000-8000-000000000980', $1, $2, 'wa-deleted', 'image', timestamptz '2025-01-02T00:00:00Z', timestamptz '2025-01-02T00:00:00Z', '{}'::jsonb)`, sessionID, conversationID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_message_media (id, session_id, conversation_id, message_id, kind)
		VALUES ('00000000-0000-4000-8000-000000000979', $1, $2, '00000000-0000-4000-8000-000000000980', 'image')`, sessionID, conversationID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_messages (id, session_id, conversation_id, message_id, type, order_at, raw_content)
		VALUES ('00000000-0000-4000-8000-000000000991', $1, $2, 'wa-sticker', 'sticker', timestamptz '2025-01-01T00:00:00Z', '{}'::jsonb)`, sessionID, conversationID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_message_media (id, session_id, conversation_id, message_id, kind)
		VALUES ('00000000-0000-4000-8000-000000000990', $1, $2, '00000000-0000-4000-8000-000000000991', 'sticker')`, sessionID, conversationID); err != nil {
		t.Fatal(err)
	}
	otherChat := "00000000-0000-4000-8000-000000000998"
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_conversations (id, session_id, jid, created_at, updated_at)
		VALUES ($1, $2, '551100000998@s.whatsapp.net', now(), now())`, otherChat, sessionID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_messages (id, session_id, conversation_id, message_id, order_at, raw_content)
		VALUES ('00000000-0000-4000-8000-000000000997', $1, $2, 'wa-other', timestamptz '2025-01-03T00:00:00Z', '{}'::jsonb)`, sessionID, otherChat); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_message_media (id, session_id, conversation_id, message_id, kind)
		VALUES ('00000000-0000-4000-8000-000000000996', $1, $2, '00000000-0000-4000-8000-000000000997', 'image')`, sessionID, otherChat); err != nil {
		t.Fatal(err)
	}
	emptyID := "00000000-0000-4000-8000-000000000994"
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_conversations (id, session_id, jid, created_at, updated_at)
		VALUES ($1, $2, '551100000994@s.whatsapp.net', now(), now())`, emptyID, sessionID); err != nil {
		t.Fatal(err)
	}

	rows, err := pool.Query(t.Context(), `
		SELECT md.id, m.id, md.kind, m.order_at
		FROM wa_messages m
		JOIN wa_message_media md ON md.session_id = m.session_id AND md.message_id = m.id
		WHERE m.session_id = $1 AND m.conversation_id = $2 AND m.deleted_at IS NULL`, sessionID, conversationID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var all []mediaFixture
	for rows.Next() {
		var item mediaFixture
		if err := rows.Scan(&item.mediaID, &item.messageID, &item.kind, &item.at); err != nil {
			t.Fatal(err)
		}
		all = append(all, item)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}

	walkMedia(t, store, secret, sessionID, conversationID, "gallery", mediaSorted(all, true, "image", "video", "audio", "document"))
	for _, kind := range []string{"image", "video", "audio", "document", "sticker", ""} {
		var kinds []string
		if kind != "" {
			kinds = []string{kind}
		}
		walkMedia(t, store, secret, sessionID, conversationID, kind, mediaSorted(all, false, kinds...))
	}
	empty, err := store.ListMedia(t.Context(), sessionID, emptyID, secret, MediaQuery{Limit: 24})
	if err != nil || empty.Count != 0 || len(empty.Data) != 0 || empty.HasMore || empty.NextCursor != nil {
		t.Fatalf("empty %+v %v", empty, err)
	}
	if _, err := store.ListMedia(t.Context(), sessionID, "00000000-0000-4000-8000-000000000993", secret, MediaQuery{}); !isNotFound(err, apperr.CodeConversationNotFound, "Conversation not found") {
		t.Fatal(err)
	}
	value := "2025-01-01T00:00:00.000Z"
	for _, scope := range [][]any{
		{"media", sessionID, conversationID, "gallery"},
		{"message-media", "session-b", conversationID, "gallery"},
		{"message-media", sessionID, otherChat, "gallery"},
		{"message-media", sessionID, conversationID, "image"},
	} {
		encoded, err := EncodeCursor(secret, scope, all[0].messageID, &value)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.ListMedia(t.Context(), sessionID, conversationID, secret, MediaQuery{Limit: 24, Kind: "gallery", Cursor: encoded}); !isBadCursor(err) {
			t.Fatal(err)
		}
	}
	if _, err := store.ListMedia(t.Context(), sessionID, conversationID, secret, MediaQuery{Kind: "gallery", Cursor: "tampered"}); !isBadCursor(err) {
		t.Fatal(err)
	}
	other := fixtures.Session(t, pool, fixtures.SessionOpts{})
	if _, err := store.ListMedia(t.Context(), other.ID, conversationID, secret, MediaQuery{}); !isNotFound(err, apperr.CodeConversationNotFound, "Conversation not found") {
		t.Fatal(err)
	}
}

type mediaFixture struct {
	mediaID   string
	messageID string
	kind      string
	at        time.Time
}

func mediaSorted(rows []mediaFixture, desc bool, kinds ...string) []mediaFixture {
	out := make([]mediaFixture, 0, len(rows))
	for _, row := range rows {
		if len(kinds) == 0 || slices.Contains(kinds, row.kind) {
			out = append(out, row)
		}
	}
	slices.SortFunc(out, func(a, b mediaFixture) int {
		if !a.at.Equal(b.at) {
			if desc == a.at.After(b.at) {
				return -1
			}
			return 1
		}
		if desc {
			return strings.Compare(b.messageID, a.messageID)
		}
		return strings.Compare(a.messageID, b.messageID)
	})
	return out
}

func walkMedia(t *testing.T, store *Store, secret, sessionID, conversationID, kind string, want []mediaFixture) {
	t.Helper()
	var cursor string
	var got []string
	for page := 0; ; page++ {
		body, err := store.ListMedia(t.Context(), sessionID, conversationID, secret, MediaQuery{Limit: 24, Cursor: cursor, Kind: kind})
		if err != nil {
			t.Fatal(kind, err)
		}
		if body.Count != len(want) {
			t.Fatalf("%s count %d want %d", kind, body.Count, len(want))
		}
		for _, item := range body.Data {
			if item.Message.Media == nil || item.ID != item.Message.Media.ID || item.MessageRecordID != item.Message.ID {
				t.Fatalf("%s item %+v", kind, item)
			}
			got = append(got, item.ID)
		}
		if body.HasMore != (body.NextCursor != nil) {
			t.Fatalf("%s page flags %+v", kind, body)
		}
		if body.NextCursor == nil {
			break
		}
		cursor = *body.NextCursor
		if page > 10 {
			t.Fatal(kind, "too many pages")
		}
	}
	if len(got) != len(want) {
		t.Fatalf("%s len %d want %d", kind, len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i].mediaID {
			t.Fatalf("%s position %d got %s want %s", kind, i, got[i], want[i].mediaID)
		}
	}
}

func isBadCursor(err error) bool {
	var app *apperr.Error
	return errors.As(err, &app) && app.Status == 400 && app.Message == "Invalid pagination cursor"
}
