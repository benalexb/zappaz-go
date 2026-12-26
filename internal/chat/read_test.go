package chat

import (
	"errors"
	"testing"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestFindRawMessage(t *testing.T) {
	store, _, sessionID := testStore(t)
	first, err := store.StoreMessage(t.Context(), sessionID, textEnv("5511777000001@s.whatsapp.net", "dup", "one", false, 1700000000, "A"), events.SourceLive, "", "")
	if err != nil || first == nil {
		t.Fatal(err, first)
	}
	second, err := store.StoreMessage(t.Context(), sessionID, textEnv("5511777000002@s.whatsapp.net", "dup", "two", false, 1700000001, "B"), events.SourceLive, "", "")
	if err != nil || second == nil {
		t.Fatal(err, second)
	}
	if _, err := store.FindRawMessage(t.Context(), sessionID, "dup", ""); err == nil || !ambiguous(err) {
		t.Fatal(err)
	}
	got, err := store.FindRawMessage(t.Context(), sessionID, "dup", "5511777000001@s.whatsapp.net")
	if err != nil || got == nil || got.ID != first.ID || got.ConversationID != first.ConversationID || got.MessageID != "dup" {
		t.Fatal(err, got)
	}
	if got.Envelope.Info.Message.GetConversation() != "one" {
		t.Fatal(got.Envelope.Info.Message.GetConversation())
	}
	missing, err := store.FindRawMessage(t.Context(), sessionID, "absent", "")
	if err != nil || missing != nil {
		t.Fatal(err, missing)
	}
	linked := textEnv(lidJID, "lid-msg", "lá", false, 1700000002, "")
	linked.RemoteJIDAlt = phoneJID
	if _, err := store.StoreMessage(t.Context(), sessionID, textEnv(phoneJID, "phone-msg", "oi", false, 1700000003, "Ada"), events.SourceLive, "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := store.StoreMessage(t.Context(), sessionID, linked, events.SourceLive, "", ""); err != nil {
		t.Fatal(err)
	}
	byLID, err := store.FindRawMessage(t.Context(), sessionID, "phone-msg", lidJID)
	if err != nil || byLID == nil || byLID.Envelope.Info.Message.GetConversation() != "oi" {
		t.Fatal(err, byLID)
	}
}

func TestReadConversationAndReadState(t *testing.T) {
	store, pool, sessionID := testStore(t)
	changes := collect(t, sessionID)
	history, err := store.StoreMessage(t.Context(), sessionID, textEnv(phoneJID, "h", "hist", false, 1700000100, "Ada"), events.SourceHistory, "", "")
	if err != nil || history == nil {
		t.Fatal(err, history)
	}
	first, err := store.StoreMessage(t.Context(), sessionID, textEnv(phoneJID, "a", "a", false, 1700000200, "Ada"), events.SourceLive, "", "")
	if err != nil || first == nil {
		t.Fatal(err, first)
	}
	second, err := store.StoreMessage(t.Context(), sessionID, textEnv(phoneJID, "b", "b", false, 1700000300, "Ada"), events.SourceLive, "", "")
	if err != nil || second == nil {
		t.Fatal(err, second)
	}
	if _, err := store.StoreMessage(t.Context(), sessionID, textEnv(phoneJID, "me", "me", true, 1700000400, "Ada"), events.SourceLive, "", ""); err != nil {
		t.Fatal(err)
	}
	later, err := store.StoreMessage(t.Context(), sessionID, textEnv(phoneJID, "later", "later", false, 1700000500, "Ada"), events.SourceHistory, "", "")
	if err != nil || later == nil {
		t.Fatal(err, later)
	}
	if err := store.ReadConversation(t.Context(), sessionID, first.ConversationID, first.ID); err != nil {
		t.Fatal(err)
	}
	unread, readID := readState(t, pool, first.ConversationID)
	if unread != 1 || readID != first.ID {
		t.Fatalf("unread %d marker %s", unread, readID)
	}
	before := len(changes())
	revision := conversationRevision(t, pool, first.ConversationID)
	if err := store.ReadConversation(t.Context(), sessionID, first.ConversationID, history.ID); err != nil {
		t.Fatal(err)
	}
	unread, readID = readState(t, pool, first.ConversationID)
	if unread != 1 || readID != first.ID || len(changes()) == before || conversationRevision(t, pool, first.ConversationID) != revision {
		t.Fatalf("unread %d marker %s events %d", unread, readID, len(changes()))
	}
	if err := store.SetReadState(t.Context(), sessionID, first.ConversationID, false); err != nil {
		t.Fatal(err)
	}
	unread, readID = readState(t, pool, first.ConversationID)
	if unread != 1 || readID != "" {
		t.Fatalf("unread %d marker %q", unread, readID)
	}
	if err := store.SetReadState(t.Context(), sessionID, first.ConversationID, true); err != nil {
		t.Fatal(err)
	}
	unread, readID = readState(t, pool, first.ConversationID)
	if unread != 0 || readID != later.ID {
		t.Fatalf("unread %d marker %s", unread, readID)
	}
	if err := store.SetReadState(t.Context(), sessionID, first.ConversationID, false); err != nil {
		t.Fatal(err)
	}
	if err := store.ReadConversation(t.Context(), sessionID, first.ConversationID, second.ID); err != nil {
		t.Fatal(err)
	}
	unread, _ = readState(t, pool, first.ConversationID)
	if unread != 0 {
		t.Fatal(unread)
	}
	list, err := store.StoreMessage(t.Context(), sessionID, textEnv("1700000000@broadcast", "g", "g", false, 1700000600, "Ada"), events.SourceLive, "", "")
	if err != nil || list == nil {
		t.Fatal(err, list)
	}
	if err := store.ReadConversation(t.Context(), sessionID, list.ConversationID, list.ID); !isNotFound(err, apperr.CodeMessageNotFound, "Message not found") {
		t.Fatal(err)
	}
	if err := store.SetReadState(t.Context(), sessionID, list.ConversationID, true); !isNotFound(err, apperr.CodeConversationNotFound, "Conversation not found") {
		t.Fatal(err)
	}
	if err := store.ReadConversation(t.Context(), sessionID, first.ConversationID, "missing"); !isNotFound(err, apperr.CodeMessageNotFound, "Message not found") {
		t.Fatal(err)
	}
	empty, err := store.StoreMessage(t.Context(), sessionID, textEnv("5511666000001@s.whatsapp.net", "only", "x", false, 1700000700, "Ada"), events.SourceLive, "", "")
	if err != nil || empty == nil {
		t.Fatal(err, empty)
	}
	if _, err := pool.Exec(t.Context(), `DELETE FROM wa_messages WHERE conversation_id = $1`, empty.ConversationID); err != nil {
		t.Fatal(err)
	}
	if err := store.SetReadState(t.Context(), sessionID, empty.ConversationID, true); !isNotFound(err, apperr.CodeConversationEmpty, "The conversation has no messages") {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE wa_conversations SET unread_count = 3 WHERE id = $1`, first.ConversationID); err != nil {
		t.Fatal(err)
	}
	if err := store.SetReadState(t.Context(), sessionID, first.ConversationID, false); err != nil {
		t.Fatal(err)
	}
	unread, _ = readState(t, pool, first.ConversationID)
	if unread != 3 {
		t.Fatal(unread)
	}
	if err := store.SetReadState(t.Context(), sessionID, "missing", true); !isNotFound(err, apperr.CodeConversationNotFound, "Conversation not found") {
		t.Fatal(err)
	}
	none, err := store.FindRawMessage(t.Context(), sessionID, "", "")
	if err != nil || none != nil {
		t.Fatal(err, none)
	}
}

func TestReadConversationBreaksEqualTimestampsByID(t *testing.T) {
	store, pool, sessionID := testStore(t)
	left, err := store.StoreMessage(t.Context(), sessionID, textEnv(phoneJID, "left", "l", false, 1700000800, "Ada"), events.SourceLive, "", "")
	if err != nil || left == nil {
		t.Fatal(err, left)
	}
	right, err := store.StoreMessage(t.Context(), sessionID, textEnv(phoneJID, "right", "r", false, 1700000801, "Ada"), events.SourceLive, "", "")
	if err != nil || right == nil {
		t.Fatal(err, right)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE wa_messages SET order_at = $2 WHERE conversation_id = $1`, left.ConversationID, "2026-01-01T00:00:00Z"); err != nil {
		t.Fatal(err)
	}
	earlier, later := left.ID, right.ID
	if later < earlier {
		earlier, later = later, earlier
	}
	if err := store.ReadConversation(t.Context(), sessionID, left.ConversationID, earlier); err != nil {
		t.Fatal(err)
	}
	unread, readID := readState(t, pool, left.ConversationID)
	if unread != 1 || readID != earlier {
		t.Fatalf("unread %d marker %s", unread, readID)
	}
	if err := store.ReadConversation(t.Context(), sessionID, left.ConversationID, later); err != nil {
		t.Fatal(err)
	}
	unread, readID = readState(t, pool, left.ConversationID)
	if unread != 0 || readID != later {
		t.Fatalf("unread %d marker %s", unread, readID)
	}
	if err := store.ReadConversation(t.Context(), sessionID, left.ConversationID, earlier); err != nil {
		t.Fatal(err)
	}
	unread, readID = readState(t, pool, left.ConversationID)
	if unread != 0 || readID != later {
		t.Fatalf("unread %d marker %s", unread, readID)
	}
}

func readState(t *testing.T, pool *pgxpool.Pool, conversationID string) (int, string) {
	t.Helper()
	var unread int
	var id *string
	if err := pool.QueryRow(t.Context(), `
		SELECT unread_count, last_read_message_id FROM wa_conversations WHERE id = $1`, conversationID).Scan(&unread, &id); err != nil {
		t.Fatal(err)
	}
	if id == nil {
		return unread, ""
	}
	return unread, *id
}

func ambiguous(err error) bool {
	var app *apperr.Error
	return errors.As(err, &app) && app.Code == apperr.CodeAmbiguousMessageID && app.Message == "AMBIGUOUS_MESSAGE_ID: specify the conversation"
}
