package media

import (
	"context"
	"errors"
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

func TestReconcileOrphansNilStore(t *testing.T) {
	if err := ReconcileOrphans(t.Context(), nil, nil); err != nil {
		t.Fatal(err)
	}
}

func TestReconcileOrphansReturnsListError(t *testing.T) {
	buf := logging.Capture(t)
	store, err := New(config.MediaStorage{Path: t.TempDir()}, "fs")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err = ReconcileOrphans(ctx, nil, store)
	if !errors.Is(err, context.Canceled) || strings.Contains(buf.String(), "Media orphan cleanup failed") {
		t.Fatal(err, buf.String())
	}
}

func TestReconcileOrphans(t *testing.T) {
	pool := testdb.New(t)
	session := fixtures.Session(t, pool, fixtures.SessionOpts{})
	conv := fixtures.Conversation(t, pool, session.ID)
	dir := t.TempDir()
	store, err := New(config.MediaStorage{Path: dir}, "fs")
	if err != nil {
		t.Fatal(err)
	}
	old := clock.Now().Add(-25 * time.Hour)
	recent := clock.Now().Add(-time.Hour)
	liveKey := mustKey(t, session.ID, conv.ID, "WALIVE")
	goneKey := mustKey(t, session.ID, conv.ID, "WAGONE")
	missingKey := mustKey(t, session.ID, conv.ID, "WAMISSING")
	recentKey := mustKey(t, session.ID, conv.ID, "WARECENT")
	encodedKey := mustKey(t, session.ID, conv.ID, "id.with.dot")
	otherKey := mustKey(t, session.ID, uuid.NewString(), "WALIVE")
	// !YQ decodes to "a", which StorageKey would store without the '!' prefix.
	foreignKey := "!YQ/" + conv.ID + "/foreign"
	badB64Key := "!%%%/" + conv.ID + "/badb64"
	shortKey := "only/two"
	longKey := session.ID + "/" + conv.ID + "/extra/tail"
	insertWAMessage(t, pool, session.ID, conv.ID, "WALIVE", false)
	insertWAMessage(t, pool, session.ID, conv.ID, "WAGONE", true)
	for _, item := range []struct {
		key  string
		when time.Time
	}{
		{liveKey, old},
		{goneKey, old},
		{missingKey, old},
		{recentKey, recent},
		{encodedKey, old},
		{otherKey, old},
		{foreignKey, old},
		{badB64Key, old},
		{shortKey, old},
		{longKey, old},
	} {
		putAged(t, store, dir, item.key, item.when)
	}
	if err := ReconcileOrphans(t.Context(), pool, store); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{liveKey, recentKey, foreignKey, badB64Key, shortKey, longKey} {
		if !mediaExists(t, store, key) {
			t.Fatalf("deleted %s", key)
		}
	}
	for _, key := range []string{goneKey, missingKey, encodedKey, otherKey} {
		if mediaExists(t, store, key) {
			t.Fatalf("kept %s", key)
		}
	}
}

func TestReconcileOrphansDeleteError(t *testing.T) {
	buf := logging.Capture(t)
	pool := testdb.New(t)
	dir := t.TempDir()
	store, err := New(config.MediaStorage{Path: dir}, "fs")
	if err != nil {
		t.Fatal(err)
	}
	old := clock.Now().Add(-25 * time.Hour)
	// AAA sorts before ZZZ. WalkDir is lexical, so the failure is visited first.
	failKey := mustKey(t, "sessdel01", "convdel01", "AAA_FAIL")
	okKey := mustKey(t, "sessdel01", "convdel01", "ZZZ_OK")
	putAged(t, store, dir, failKey, old)
	putAged(t, store, dir, okKey, old)
	err = ReconcileOrphans(t.Context(), pool, failDelete{Storage: store, fail: failKey})
	if err != nil {
		t.Fatal(err)
	}
	text := buf.String()
	if !strings.Contains(text, "Media orphan cleanup failed; inventory will retry") || strings.Contains(text, "AAA_FAIL") || strings.Contains(text, failKey) {
		t.Fatal(text)
	}
	if !mediaExists(t, store, failKey) {
		t.Fatal("failed delete removed the object")
	}
	if mediaExists(t, store, okKey) {
		t.Fatal("later orphan kept")
	}
}

type failDelete struct {
	Storage
	fail string
}

func (f failDelete) Delete(ctx context.Context, key string) error {
	if key == f.fail {
		return errors.New("remove failed")
	}
	return f.Storage.Delete(ctx, key)
}

func mustKey(t *testing.T, sessionID, conversationID, waID string) string {
	t.Helper()
	key, err := StorageKey(sessionID, conversationID, waID)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func putAged(t *testing.T, store Storage, root, key string, when time.Time) {
	t.Helper()
	const body = "x"
	if err := store.Put(t.Context(), key, strings.NewReader(body), int64(len(body)), "application/octet-stream"); err != nil {
		t.Fatalf("%s: %v", key, err)
	}
	path := filepath.Join(root, filepath.FromSlash(key))
	if err := os.Chtimes(path, when, when); err != nil {
		t.Fatal(err)
	}
	info, err := store.Stat(t.Context(), key)
	if err != nil {
		t.Fatal(err)
	}
	if info.ModTime.Sub(when).Abs() >= 2*time.Second {
		t.Fatalf("%s modtime %s want %s", key, info.ModTime, when)
	}
}

func insertWAMessage(t *testing.T, pool *pgxpool.Pool, sessionID, conversationID, waID string, deleted bool) {
	t.Helper()
	var deletedAt *time.Time
	if deleted {
		at := clock.Now()
		deletedAt = &at
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_messages (id, session_id, conversation_id, message_id, order_at, deleted_at, raw_content)
		VALUES ($1, $2, $3, $4, $5, $6, '{}'::jsonb)`,
		uuid.NewString(), sessionID, conversationID, waID, clock.Now(), deletedAt); err != nil {
		t.Fatal(err)
	}
}

func mediaExists(t *testing.T, store Storage, key string) bool {
	t.Helper()
	_, err := store.Stat(t.Context(), key)
	if err == nil {
		return true
	}
	if errors.Is(err, ErrNotExist) {
		return false
	}
	t.Fatal(err)
	return false
}
