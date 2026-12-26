package chat

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/media"
	"github.com/google/uuid"
)

func TestDeleteConversationLeavesAReceipt(t *testing.T) {
	store, pool, sessionID := testStore(t)
	changes := collect(t, sessionID)
	dir := t.TempDir()
	disk := config.MediaStorage{Driver: "s3", Path: dir}
	saved, err := store.StoreMessage(t.Context(), sessionID, textEnv(phoneJID, "m1", "oi", false, 1700000000, "Ada"), events.SourceLive, "", "")
	if err != nil || saved == nil {
		t.Fatal(err, saved)
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_message_media (id, session_id, conversation_id, message_id, kind, storage, key)
		VALUES ($1,$2,$3,$4,'image','local',$5)`, uuid.NewString(), sessionID, saved.ConversationID, saved.ID, "obj-"+saved.ID); err != nil {
		t.Fatal(err)
	}
	prefix, err := media.ConversationPrefix(sessionID, saved.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, filepath.FromSlash(strings.Trim(prefix, "/")), "note.txt")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	future := time.Now().UTC().Add(time.Hour).Truncate(time.Millisecond)
	if _, err := pool.Exec(t.Context(), `UPDATE wa_conversations SET last_activity_at = $2 WHERE id = $1`, saved.ConversationID, future); err != nil {
		t.Fatal(err)
	}
	first, err := store.DeleteConversation(t.Context(), sessionID, saved.ConversationID, disk)
	if err != nil || first.MediaCleanup != "pending" || first.ConversationID != saved.ConversationID {
		t.Fatal(err, first)
	}
	var names []string
	var historyBefore time.Time
	var finished *time.Time
	if err := pool.QueryRow(t.Context(), `
		SELECT storages, history_before, files_deleted_at
		FROM wa_conversation_deletions WHERE conversation_id = $1`, saved.ConversationID).Scan(&names, &historyBefore, &finished); err != nil {
		t.Fatal(err)
	}
	if len(names) != 2 || names[0] != "local" || names[1] != "s3" || finished != nil || !historyBefore.Equal(future) {
		t.Fatalf("storages %v finished %v before %s", names, finished, historyBefore)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if count(t, pool, `SELECT count(*) FROM wa_conversations WHERE id = $1`, saved.ConversationID) != 0 {
		t.Fatal("conversation remained")
	}
	if count(t, pool, `SELECT count(*) FROM wa_messages WHERE conversation_id = $1`, saved.ConversationID) != 0 {
		t.Fatal("messages remained")
	}
	if count(t, pool, `SELECT count(*) FROM wa_contacts WHERE session_id = $1`, sessionID) != 1 {
		t.Fatal("contact removed")
	}
	dropped, err := store.StoreMessage(t.Context(), sessionID, textEnv(phoneJID, "old", "velha", false, 1700000001, ""), events.SourceHistory, "", "")
	if err != nil || dropped != nil {
		t.Fatal(err, dropped)
	}
	summary, err := store.StoreChatSummaries(t.Context(), sessionID, []ChatSummary{{ID: phoneJID, Name: "Ada"}})
	if err != nil || summary.Processed != 0 {
		t.Fatal(err, summary)
	}
	if count(t, pool, `SELECT count(*) FROM wa_conversations WHERE session_id = $1`, sessionID) != 0 {
		t.Fatal("summary recreated the chat")
	}
	live, err := store.StoreMessage(t.Context(), sessionID, textEnv(phoneJID, "again", "de novo", false, 1700000002, "Ada"), events.SourceLive, "", "")
	if err != nil || live == nil {
		t.Fatal(err, live)
	}
	newer, err := store.StoreMessage(t.Context(), sessionID, textEnv(phoneJID, "future", "depois", false, 4102444800, ""), events.SourceHistory, "", "")
	if err != nil || newer == nil {
		t.Fatal(err, newer)
	}
	if count(t, pool, `SELECT count(*) FROM wa_messages WHERE session_id = $1 AND message_id = 'old'`, sessionID) != 0 {
		t.Fatal("old history stored")
	}
	before := len(changes())
	second, err := store.DeleteConversation(t.Context(), sessionID, saved.ConversationID, disk)
	if err != nil || second.MediaCleanup != "pending" || len(changes()) == before {
		t.Fatal(err, second, len(changes()))
	}
	last := changes()[len(changes())-1]
	if last.DeletedConversation == nil || last.DeletedConversation.ConversationID != saved.ConversationID || last.DeletedConversation.DeletedAt == "" {
		t.Fatal(last)
	}
	list, err := store.StoreMessage(t.Context(), sessionID, textEnv("1700000000@broadcast", "g", "g", false, 1700000003, "Ada"), events.SourceLive, "", "")
	if err != nil || list == nil {
		t.Fatal(err, list)
	}
	if _, err := store.DeleteConversation(t.Context(), sessionID, list.ConversationID, disk); !isNotFound(err, apperr.CodeConversationNotFound, "Conversation not found") {
		t.Fatal(err)
	}
	if _, err := store.DeleteConversation(t.Context(), sessionID, "missing", disk); !isNotFound(err, apperr.CodeConversationNotFound, "Conversation not found") {
		t.Fatal(err)
	}
}

func TestDeleteConversationCompletesLocalCleanup(t *testing.T) {
	store, pool, sessionID := testStore(t)
	saved, err := store.StoreMessage(t.Context(), sessionID, textEnv(phoneJID, "m1", "oi", false, 1700000000, "Ada"), events.SourceLive, "", "")
	if err != nil || saved == nil {
		t.Fatal(err, saved)
	}
	got, err := store.DeleteConversation(t.Context(), sessionID, saved.ConversationID, config.MediaStorage{Driver: "fs", Path: t.TempDir()})
	if err != nil || got.MediaCleanup != "complete" {
		t.Fatal(err, got)
	}
	var finished *time.Time
	if err := pool.QueryRow(t.Context(), `
		SELECT files_deleted_at FROM wa_conversation_deletions WHERE conversation_id = $1`, saved.ConversationID).Scan(&finished); err != nil {
		t.Fatal(err)
	}
	if finished == nil {
		t.Fatal("files still pending")
	}
	again, err := store.DeleteConversation(t.Context(), sessionID, saved.ConversationID, config.MediaStorage{Driver: "fs", Path: t.TempDir()})
	if err != nil || again.MediaCleanup != "complete" {
		t.Fatal(err, again)
	}
}
