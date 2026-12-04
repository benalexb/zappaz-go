package media

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/benalexb/zappaz-go/internal/logging"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestCleanupPendingReceipts(t *testing.T) {
	pool := testdb.New(t)
	session := fixtures.Session(t, pool, fixtures.SessionOpts{})
	dir := t.TempDir()
	conversationID := uuid.NewString()
	path := writeConversationFile(t, dir, session.ID, conversationID)
	insertReceipt(t, pool, session.ID, conversationID, clock.Now())
	store := config.MediaStorage{Driver: "fs", Path: dir}
	if err := CleanupPendingReceipts(t.Context(), pool, store); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("file: %v", err)
	}
	if !receiptFinished(t, pool, conversationID) {
		t.Fatal("files still pending")
	}
	if err := CleanupPendingReceipts(t.Context(), pool, store); err != nil {
		t.Fatal(err)
	}
	if !receiptFinished(t, pool, conversationID) {
		t.Fatal("second call cleared the receipt")
	}
}

func TestCleanupPendingReceiptsQueryFailure(t *testing.T) {
	buf := logging.Capture(t)
	pool := testdb.New(t)
	session := fixtures.Session(t, pool, fixtures.SessionOpts{})
	conversationID := uuid.NewString()
	insertReceipt(t, pool, session.ID, conversationID, clock.Now())
	store := config.MediaStorage{Driver: "fs", Path: t.TempDir()}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err := CleanupPendingReceipts(ctx, pool, store)
	if err == nil || !strings.Contains(buf.String(), "Conversation cleanup worker failed") {
		t.Fatal(err, buf.String())
	}
	if receiptFinished(t, pool, conversationID) {
		t.Fatal("marked deleted after query failure")
	}
	if err := CleanupPendingReceipts(t.Context(), pool, store); err != nil {
		t.Fatal(err)
	}
	if !receiptFinished(t, pool, conversationID) {
		t.Fatal("flag stuck after error")
	}
}

func TestCleanupPendingReceiptsOverlap(t *testing.T) {
	if !cleanupRunning.CompareAndSwap(false, true) {
		t.Fatal("cleanup already running")
	}
	t.Cleanup(func() { cleanupRunning.Store(false) })
	pool := testdb.New(t)
	session := fixtures.Session(t, pool, fixtures.SessionOpts{})
	conversationID := uuid.NewString()
	insertReceipt(t, pool, session.ID, conversationID, clock.Now())
	store := config.MediaStorage{Driver: "fs", Path: t.TempDir()}
	if err := CleanupPendingReceipts(t.Context(), pool, store); err != nil {
		t.Fatal(err)
	}
	if receiptFinished(t, pool, conversationID) {
		t.Fatal("overlapped")
	}
	cleanupRunning.Store(false)
	if err := CleanupPendingReceipts(t.Context(), pool, store); err != nil {
		t.Fatal(err)
	}
	if !receiptFinished(t, pool, conversationID) {
		t.Fatal("pending after free run")
	}
}

func TestCleanupPendingReceiptsOldestBatch(t *testing.T) {
	pool := testdb.New(t)
	session := fixtures.Session(t, pool, fixtures.SessionOpts{})
	ids := make([]string, 51)
	ats := make([]time.Time, len(ids))
	base := clock.Now()
	for i := range ids {
		ids[i] = fmt.Sprintf("c%03d", i)
		ats[i] = base.Add(time.Duration(i) * time.Millisecond)
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_conversation_deletions
			(conversation_id, session_id, jid, deleted_at, history_before, storages)
		SELECT id, $1, '5511888000001@s.whatsapp.net', at, at, ARRAY['local']
		FROM unnest($2::text[], $3::timestamptz[]) AS receipt(id, at)`,
		session.ID, ids, ats); err != nil {
		t.Fatal(err)
	}
	store := config.MediaStorage{Driver: "fs", Path: t.TempDir()}
	if err := CleanupPendingReceipts(t.Context(), pool, store); err != nil {
		t.Fatal(err)
	}
	var pending, done int
	if err := pool.QueryRow(t.Context(), `
		SELECT count(*) FILTER (WHERE files_deleted_at IS NULL),
		       count(*) FILTER (WHERE files_deleted_at IS NOT NULL)
		FROM wa_conversation_deletions`).Scan(&pending, &done); err != nil {
		t.Fatal(err)
	}
	if pending != 1 || done != 50 {
		t.Fatalf("pending %d done %d", pending, done)
	}
	var left string
	if err := pool.QueryRow(t.Context(), `
		SELECT conversation_id FROM wa_conversation_deletions WHERE files_deleted_at IS NULL`).Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left != "c050" {
		t.Fatal(left)
	}
	if err := CleanupPendingReceipts(t.Context(), pool, store); err != nil {
		t.Fatal(err)
	}
	if !receiptFinished(t, pool, "c050") {
		t.Fatal("newest still pending")
	}
}

func insertReceipt(t *testing.T, pool *pgxpool.Pool, sessionID, conversationID string, at time.Time) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_conversation_deletions
			(conversation_id, session_id, jid, deleted_at, history_before, storages)
		VALUES ($1, $2, '5511888000001@s.whatsapp.net', $3, $3, ARRAY['local'])`,
		conversationID, sessionID, at); err != nil {
		t.Fatal(err)
	}
}

func writeConversationFile(t *testing.T, dir, sessionID, conversationID string) string {
	t.Helper()
	prefix, err := ConversationPrefix(sessionID, conversationID)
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
	return path
}

func receiptFinished(t *testing.T, pool *pgxpool.Pool, conversationID string) bool {
	t.Helper()
	var finished *time.Time
	if err := pool.QueryRow(t.Context(), `
		SELECT files_deleted_at FROM wa_conversation_deletions WHERE conversation_id = $1`, conversationID).Scan(&finished); err != nil {
		t.Fatal(err)
	}
	return finished != nil
}
