package chat

import (
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPruneMessages(t *testing.T) {
	store, pool, sessionA := testStore(t)
	sessionB := fixtures.Session(t, pool, fixtures.SessionOpts{})
	cutoff := time.Date(2024, 6, 1, 12, 0, 0, 0, time.UTC)
	stay := cutoff.Add(time.Hour)
	t0 := cutoff.Add(-2 * time.Hour)
	t1 := cutoff.Add(time.Hour)
	t2 := cutoff.Add(2 * time.Hour)
	t3 := cutoff.Add(3 * time.Hour)
	t4 := cutoff.Add(4 * time.Hour)
	oldUpdated := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)

	var got []events.ChatChange
	stop := events.Default().SubscribeChat(func(change events.ChatChange) {
		if change.SessionID == sessionA || change.SessionID == sessionB.ID {
			got = append(got, change)
		}
	})
	t.Cleanup(stop)

	n, err := store.PruneMessages(t.Context(), cutoff, "")
	if err != nil || n != 0 || len(got) != 0 {
		t.Fatalf("empty n=%d err=%v events=%d", n, err, len(got))
	}

	keepID := newConversation(t, pool, sessionA)
	wipeID := newConversation(t, pool, sessionA)
	freshID := newConversation(t, pool, sessionA)
	otherID := newConversation(t, pool, sessionB.ID)

	early := insertChatMessage(t, pool, sessionA, keepID, false, true, t0, stay)
	marker := insertChatMessage(t, pool, sessionA, keepID, true, false, t1, stay)
	inbound := insertChatMessage(t, pool, sessionA, keepID, false, true, t2, stay)
	newest := insertChatMessage(t, pool, sessionA, keepID, true, true, t3, stay)
	doomed := insertChatMessage(t, pool, sessionA, keepID, false, true, t4, cutoff)
	wipeMsg := insertChatMessage(t, pool, sessionA, wipeID, false, true, t0, cutoff)
	freshMsg := insertChatMessage(t, pool, sessionA, freshID, false, true, t1, stay)
	otherMsg := insertChatMessage(t, pool, sessionB.ID, otherID, false, true, t0, cutoff)
	insertChatMedia(t, pool, sessionA, keepID, doomed)
	insertChatMedia(t, pool, sessionA, keepID, newest)
	setConversation(t, pool, keepID, &doomed, &t4, 9, &marker, &t1, oldUpdated)
	setConversation(t, pool, wipeID, &wipeMsg, &t0, 4, nil, nil, oldUpdated)
	setConversation(t, pool, freshID, &freshMsg, &t1, 3, nil, nil, oldUpdated)
	setConversation(t, pool, otherID, &otherMsg, &t0, 2, nil, nil, oldUpdated)

	n, err = store.PruneMessages(t.Context(), cutoff, "missing-session")
	if err != nil || n != 0 || len(got) != 0 {
		t.Fatalf("missing n=%d err=%v events=%d", n, err, len(got))
	}

	n, err = store.PruneMessages(t.Context(), cutoff, sessionA)
	if err != nil || n != 2 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	assertPruned(t, got, sessionA, []string{keepID, wipeID})
	keep := loadConversation(t, pool, keepID)
	if keep.last == nil || *keep.last != newest || keep.activity == nil || !keep.activity.Equal(t3) || keep.unread != 1 {
		t.Fatalf("keep last=%v unread=%d", keep.last, keep.unread)
	}
	if keep.readID == nil || *keep.readID != marker || keep.readAt == nil || !keep.readAt.Equal(t1) || keep.revision != 2 || !keep.updated.After(oldUpdated) {
		t.Fatalf("keep revision=%d", keep.revision)
	}
	wipe := loadConversation(t, pool, wipeID)
	if wipe.last != nil || wipe.activity != nil || wipe.unread != 0 || wipe.revision != 2 || !wipe.updated.After(oldUpdated) {
		t.Fatalf("wipe unread=%d last=%v", wipe.unread, wipe.last)
	}
	fresh := loadConversation(t, pool, freshID)
	if fresh.last == nil || *fresh.last != freshMsg || fresh.unread != 3 || fresh.revision != 1 || !fresh.updated.Equal(oldUpdated) {
		t.Fatalf("fresh revision=%d unread=%d", fresh.revision, fresh.unread)
	}
	other := loadConversation(t, pool, otherID)
	if other.last == nil || *other.last != otherMsg || other.revision != 1 || !other.updated.Equal(oldUpdated) {
		t.Fatal("other session changed")
	}
	for _, id := range []string{early, marker, inbound, newest, freshMsg, otherMsg} {
		if messageExists(t, pool, id) != 1 {
			t.Fatalf("missing %s", id)
		}
	}
	for _, id := range []string{doomed, wipeMsg} {
		if messageExists(t, pool, id) != 0 {
			t.Fatalf("kept %s", id)
		}
	}
	if mediaExists(t, pool, doomed) != 0 || mediaExists(t, pool, newest) != 1 {
		t.Fatal("media cascade")
	}

	got = nil
	n, err = store.PruneMessages(t.Context(), cutoff, "")
	if err != nil || n != 1 {
		t.Fatalf("n=%d err=%v", n, err)
	}
	assertPruned(t, got, sessionB.ID, []string{otherID})
	if messageExists(t, pool, otherMsg) != 0 {
		t.Fatal("other message stayed")
	}
	other = loadConversation(t, pool, otherID)
	if other.last != nil || other.activity != nil || other.unread != 0 || other.revision != 2 {
		t.Fatalf("other unread=%d", other.unread)
	}
	if messageExists(t, pool, newest) != 1 {
		t.Fatal("kept message went on the second prune")
	}
}

type conversationState struct {
	last     *string
	activity *time.Time
	unread   int
	readID   *string
	readAt   *time.Time
	revision int
	updated  time.Time
}

func newConversation(t *testing.T, pool *pgxpool.Pool, sessionID string) string {
	t.Helper()
	row := fixtures.Conversation(t, pool, sessionID)
	if _, err := pool.Exec(t.Context(), `UPDATE wa_conversations SET jid = $2 WHERE id = $1`, row.ID, row.ID+"@s.whatsapp.net"); err != nil {
		t.Fatal(err)
	}
	return row.ID
}

func insertChatMessage(t *testing.T, pool *pgxpool.Pool, sessionID, conversationID string, fromMe, live bool, orderAt, createdAt time.Time) string {
	t.Helper()
	id := uuid.NewString()
	content := `{"liveReceived":false}`
	if live {
		content = `{"liveReceived":true}`
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_messages (
			id, session_id, conversation_id, message_id, from_me, type,
			content, raw_content, order_at, created_at, updated_at
		) VALUES ($1,$2,$3,$1,$4,'text',$5::jsonb,'{}'::jsonb,$6,$7,$7)`,
		id, sessionID, conversationID, fromMe, content, orderAt, createdAt); err != nil {
		t.Fatal(err)
	}
	return id
}

func insertChatMedia(t *testing.T, pool *pgxpool.Pool, sessionID, conversationID, messageID string) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_message_media (id, session_id, conversation_id, message_id, kind)
		VALUES ($1,$2,$3,$4,'image')`, uuid.NewString(), sessionID, conversationID, messageID); err != nil {
		t.Fatal(err)
	}
}

func setConversation(t *testing.T, pool *pgxpool.Pool, id string, last *string, activity *time.Time, unread int, readID *string, readAt *time.Time, updated time.Time) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), `
		UPDATE wa_conversations
		SET last_message_id = $2, last_activity_at = $3, unread_count = $4,
		    last_read_message_id = $5, last_read_order_at = $6, updated_at = $7
		WHERE id = $1`, id, last, activity, unread, readID, readAt, updated); err != nil {
		t.Fatal(err)
	}
}

func loadConversation(t *testing.T, pool *pgxpool.Pool, id string) conversationState {
	t.Helper()
	var state conversationState
	if err := pool.QueryRow(t.Context(), `
		SELECT last_message_id, last_activity_at, unread_count, last_read_message_id,
		       last_read_order_at, revision, updated_at
		FROM wa_conversations WHERE id = $1`, id).Scan(
		&state.last, &state.activity, &state.unread, &state.readID, &state.readAt, &state.revision, &state.updated); err != nil {
		t.Fatal(err)
	}
	return state
}

func messageExists(t *testing.T, pool *pgxpool.Pool, id string) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM wa_messages WHERE id = $1`, id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func mediaExists(t *testing.T, pool *pgxpool.Pool, messageID string) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM wa_message_media WHERE message_id = $1`, messageID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func assertPruned(t *testing.T, changes []events.ChatChange, sessionID string, want []string) {
	t.Helper()
	got := map[string]int{}
	for _, change := range changes {
		if change.SessionID != sessionID || !change.MessagesPruned || change.ContactID != "" || change.MessageID != "" || change.MediaID != "" || change.Source != "" || change.Typing != nil || change.DeletedConversation != nil || change.State != nil {
			t.Fatalf("conversation %s", change.ConversationID)
		}
		got[change.ConversationID]++
	}
	if len(got) != len(want) {
		t.Fatalf("events %d", len(got))
	}
	for _, id := range want {
		if got[id] != 1 {
			t.Fatalf("conversation %s count %d", id, got[id])
		}
	}
}
