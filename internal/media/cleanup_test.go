package media

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/benalexb/zappaz-go/internal/logging"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
	"github.com/google/uuid"
)

func TestConversationPrefixEncodesSeparators(t *testing.T) {
	t.Parallel()
	got, err := ConversationPrefix("a.b", "c/d")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, ".") || strings.Contains(got, "c/d") || !strings.HasPrefix(got, "!") {
		t.Fatal(got)
	}
	if !strings.HasSuffix(got, "/") {
		t.Fatal(got)
	}
}

func TestCleanupConversationRemovesLocalFiles(t *testing.T) {
	pool := testdb.New(t)
	session := fixtures.Session(t, pool, fixtures.SessionOpts{})
	dir := t.TempDir()
	conversationID := uuid.NewString()
	prefix, err := ConversationPrefix(session.ID, conversationID)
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
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_conversation_deletions
			(conversation_id, session_id, jid, deleted_at, history_before, storages)
		VALUES ($1,$2,'5511888000001@s.whatsapp.net',$3,$3,ARRAY['local'])`,
		conversationID, session.ID, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	store := config.MediaStorage{Driver: "fs", Path: dir}
	if !CleanupConversation(t.Context(), pool, store, session.ID, conversationID) {
		t.Fatal("cleanup pending")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	var finished *time.Time
	if err := pool.QueryRow(t.Context(), `
		SELECT files_deleted_at FROM wa_conversation_deletions WHERE conversation_id = $1`, conversationID).Scan(&finished); err != nil {
		t.Fatal(err)
	}
	if finished == nil {
		t.Fatal("files still pending")
	}
	if !CleanupConversation(t.Context(), pool, store, session.ID, "missing") {
		t.Fatal("missing receipt")
	}
}

func TestCleanupConversationKeepsUnknownStoragePending(t *testing.T) {
	buf := logging.Capture(t)
	pool := testdb.New(t)
	session := fixtures.Session(t, pool, fixtures.SessionOpts{})
	conversationID := uuid.NewString()
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_conversation_deletions
			(conversation_id, session_id, jid, deleted_at, history_before, storages)
		VALUES ($1,$2,'5511888000001@s.whatsapp.net',$3,$3,ARRAY['nope'])`,
		conversationID, session.ID, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	if CleanupConversation(t.Context(), pool, config.MediaStorage{Driver: "fs", Path: t.TempDir()}, session.ID, conversationID) {
		t.Fatal("unknown storage completed")
	}
	if !strings.Contains(buf.String(), "Conversation media cleanup pending; durable job will retry") {
		t.Fatal(buf.String())
	}
	var finished *time.Time
	if err := pool.QueryRow(t.Context(), `
		SELECT files_deleted_at FROM wa_conversation_deletions WHERE conversation_id = $1`, conversationID).Scan(&finished); err != nil {
		t.Fatal(err)
	}
	if finished != nil {
		t.Fatal("files marked deleted")
	}
}
