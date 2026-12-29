package sessions

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/benalexb/zappaz-go/internal/db"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
	"github.com/benalexb/zappaz-go/internal/wa"
)

func TestCleanupKeepsRowsWhenStorageIsUnknown(t *testing.T) {
	pool := testdb.New(t)
	user := fixtures.User(t, pool, fixtures.UserOpts{})
	session := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: user.ID})
	_, err := pool.Exec(context.Background(), `
		INSERT INTO wa_conversation_deletions (conversation_id, session_id, jid, history_before, storages)
		VALUES ($1, $2, $3, now(), $4)`,
		"conv-1", session.ID, "5511999999999@s.whatsapp.net", []string{"nope"})
	if err != nil {
		t.Fatal(err)
	}
	clean := NewCleaner(pool, config.MediaStorage{Driver: "fs", Path: t.TempDir()})
	err = clean.DeleteSessionData(context.Background(), session.ID)
	var app *apperr.Error
	if err == nil || !asApp(err, &app) || app.Code != apperr.CodeStorageUnavailable {
		t.Fatalf("cleanup %v", err)
	}
	var n int
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM wa_sessions WHERE id = $1`, session.ID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("session rows %d", n)
	}
}

// An app that connects holds its code and then reads the session row. The deletion must not hold that row while it
// waits for the code, or the two wait for each other.
func TestCleanupDuringOAuthExchange(t *testing.T) {
	pool := testdb.New(t)
	ctx := t.Context()
	user := fixtures.User(t, pool, fixtures.UserOpts{})
	session := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: user.ID})
	if _, err := pool.Exec(ctx, `
		INSERT INTO oauth_codes (code_hash, user_id, session_id, client_id, redirect_uri, code_challenge, resource, expires_at)
		VALUES ('\x01', $1, $2, 'client', 'redirect', 'challenge', 'resource', now())`, user.ID, session.ID); err != nil {
		t.Fatal(err)
	}
	exchange, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = exchange.Rollback(context.Background()) }()
	if _, err := exchange.Exec(ctx, `SELECT 1 FROM oauth_codes FOR UPDATE`); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		done <- NewCleaner(pool, config.MediaStorage{Driver: "fs", Path: t.TempDir()}).DeleteSessionData(ctx, session.ID)
	}()
	for waiting := 0; waiting == 0; time.Sleep(5 * time.Millisecond) {
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := exchange.Exec(ctx, `SELECT 1 FROM wa_sessions FOR KEY SHARE NOWAIT`); err != nil {
		t.Fatalf("the deletion already holds the session: %v", err)
	}
	if err := exchange.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	var left int
	if err := pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM wa_sessions) + (SELECT count(*) FROM oauth_codes)`).Scan(&left); err != nil || left != 0 {
		t.Fatalf("%d rows left %v", left, err)
	}
}

func TestClearSessionMessagesResetsConversations(t *testing.T) {
	pool := testdb.New(t)
	user := fixtures.User(t, pool, fixtures.UserOpts{})
	session := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: user.ID})
	conv := fixtures.Conversation(t, pool, session.ID)
	fixtures.Message(t, pool, session.ID, conv.ID)
	store := wa.NewStore(pool)
	if err := store.AddHistoryBatch(context.Background(), session.ID, "device", "late", []byte("batch"), false); err != nil {
		t.Fatal(err)
	}
	clean := NewCleaner(pool, config.MediaStorage{Driver: "fs", Path: t.TempDir()})
	if err := clean.ClearSessionMessages(context.Background(), session.ID); err != nil {
		t.Fatal(err)
	}
	var messages, unread int
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM wa_messages WHERE session_id = $1`, session.ID).Scan(&messages); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(context.Background(), `SELECT unread_count FROM wa_conversations WHERE id = $1`, conv.ID).Scan(&unread); err != nil {
		t.Fatal(err)
	}
	if messages != 0 || unread != 0 {
		t.Fatalf("messages %d unread %d", messages, unread)
	}
	if batch, err := store.NextHistoryBatch(context.Background(), session.ID, "device", false); err != nil || batch != nil {
		t.Fatalf("history batch %+v, %v", batch, err)
	}
}

func TestCreateQuotaUnderConcurrency(t *testing.T) {
	pool := testdb.New(t)
	for _, quota := range []int64{1, 3, 20, 25} {
		for _, role := range []string{"ADMIN", "USER"} {
			t.Run(fmt.Sprintf("%d %s", quota, role), func(t *testing.T) {
				user := fixtures.User(t, pool, fixtures.UserOpts{})
				svc := New(pool, config.MediaStorage{Driver: "fs", Path: t.TempDir()}, quota, &quotaEngine{}, nil)
				raceCreates(t, svc, Caller{UserID: user.ID, Role: role}, quota)
				var n int64
				if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM wa_sessions WHERE user_id = $1`, user.ID).Scan(&n); err != nil {
					t.Fatal(err)
				}
				if n != quota {
					t.Fatalf("rows %d, quota %d", n, quota)
				}
			})
		}
	}
}

// raceCreates starts quota+2 creates at once and expects exactly two to be over the limit.
func raceCreates(t *testing.T, svc *Service, caller Caller, quota int64) {
	t.Helper()
	const extra = 2
	errs := make([]error, quota+extra)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Go(func() {
			_, errs[i] = svc.Create(t.Context(), caller, map[string]any{"config": map[string]any{}, "enabled": true})
		})
	}
	wg.Wait()
	limited := 0
	for _, err := range errs {
		if err == nil {
			continue
		}
		var app *apperr.Error
		if !asApp(err, &app) || app.Status != http.StatusTooManyRequests || app.Code != apperr.CodeSessionLimitReached ||
			app.Message != fmt.Sprintf("Maximum %d sessions per user", quota) {
			t.Fatalf("create: %v", err)
		}
		limited++
	}
	if limited != extra {
		t.Fatalf("limited %d, want %d", limited, extra)
	}
}

// A user above the limit, after the operator lowered it, keeps the sessions and cannot add one.
// Archived sessions count too.
func TestCreateAboveLoweredQuota(t *testing.T) {
	pool := testdb.New(t)
	user := fixtures.User(t, pool, fixtures.UserOpts{})
	for range 3 {
		fixtures.Session(t, pool, fixtures.SessionOpts{UserID: user.ID})
	}
	if _, err := pool.Exec(t.Context(), `UPDATE wa_sessions SET archived = true, enabled = false`); err != nil {
		t.Fatal(err)
	}
	svc := New(pool, config.MediaStorage{Driver: "fs", Path: t.TempDir()}, 2, &quotaEngine{}, nil)
	_, err := svc.Create(t.Context(), Caller{UserID: user.ID, Role: "ADMIN"}, map[string]any{"config": map[string]any{}})
	var app *apperr.Error
	if !asApp(err, &app) || app.Message != "Maximum 2 sessions per user" {
		t.Fatalf("create: %v", err)
	}
	var n int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM wa_sessions WHERE user_id = $1`, user.ID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 3 {
		t.Fatalf("session rows %d", n)
	}
}

func TestScopedCreateIsRejectedBeforeInsert(t *testing.T) {
	svc := New(nil, config.MediaStorage{}, 20, nil, nil)
	_, err := svc.Create(context.Background(), Caller{UserID: "user", Role: "ADMIN", ScopeSession: "session"}, map[string]any{})
	var app *apperr.Error
	if !asApp(err, &app) || app.Message != "Scoped API keys cannot create sessions" {
		t.Fatalf("%v", err)
	}
}

// A caller that was blocked or removed after authentication cannot create a session (§9.4).
func TestCreateRejectsBlockedOrRemovedCaller(t *testing.T) {
	pool := testdb.New(t)
	blocked := fixtures.User(t, pool, fixtures.UserOpts{Banned: true})
	svc := New(pool, config.MediaStorage{Driver: "fs", Path: t.TempDir()}, 20, &quotaEngine{}, nil)
	for name, id := range map[string]string{"blocked": blocked.ID, "removed": "missing"} {
		_, err := svc.Create(context.Background(), Caller{UserID: id, Role: "USER"}, map[string]any{"config": map[string]any{}})
		var app *apperr.Error
		if !asApp(err, &app) || app.Status != 401 {
			t.Errorf("%s: %v", name, err)
		}
	}
	var n int
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM wa_sessions`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("session rows %d", n)
	}
}

// TestCreateSeesBlockCommittedWhileItWaited: the caller is checked under the lock, not before it.
func TestCreateSeesBlockCommittedWhileItWaited(t *testing.T) {
	pool := testdb.New(t)
	user := fixtures.User(t, pool, fixtures.UserOpts{})
	svc := New(pool, config.MediaStorage{Driver: "fs", Path: t.TempDir()}, 20, &quotaEngine{}, nil)
	ctx := t.Context()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if err := db.LockXact(ctx, tx, db.SessionQuotaLockKey(user.ID)); err != nil {
		t.Fatal(err)
	}
	created := make(chan error, 1)
	go func() {
		_, err := svc.Create(ctx, Caller{UserID: user.ID, Role: "USER"}, map[string]any{"config": map[string]any{}})
		created <- err
	}()
	deadline := time.Now().Add(10 * time.Second)
	for {
		var waiting int
		if err := pool.QueryRow(ctx, `SELECT count(*) FROM pg_locks WHERE locktype = 'advisory' AND NOT granted
			AND database = (SELECT oid FROM pg_database WHERE datname = current_database())`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
		if waiting > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the create did not wait for the lock")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if _, err := tx.Exec(ctx, `UPDATE users SET banned = true WHERE id = $1`, user.ID); err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-created:
		var app *apperr.Error
		if !asApp(err, &app) || app.Status != 401 {
			t.Fatalf("create after the block: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the create did not finish")
	}
	var n int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM wa_sessions`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Fatalf("session rows %d", n)
	}
}

func asApp(err error, target **apperr.Error) bool {
	return errors.As(err, target)
}

type quotaEngine struct{}

func (quotaEngine) Load(context.Context, wa.Row) error                       { return nil }
func (quotaEngine) WaitForQR(context.Context, string, time.Duration) *string { return nil }
func (quotaEngine) Connect(context.Context, string) error                    { return nil }
func (quotaEngine) Logout(context.Context, string) error                     { return nil }
func (quotaEngine) Unload(context.Context, string, wa.UnloadMode) error      { return nil }
func (quotaEngine) Archive(ctx context.Context, _ string, mark func(context.Context) error) error {
	return mark(ctx)
}
func (quotaEngine) Enabled(string) bool                        { return false }
func (quotaEngine) Reconfigure(string, wa.Config, string)      {}
func (quotaEngine) Info(string) (wa.RuntimeInfo, bool)         { return wa.RuntimeInfo{}, false }
func (quotaEngine) QRCodeBase64(string) *string                { return nil }
func (quotaEngine) Status(string) (string, bool)               { return "", false }
func (quotaEngine) SyncState(string) wa.SyncState              { return wa.SyncState{Status: "idle"} }
func (quotaEngine) AcknowledgeHistorySyncError(string, string) {}
func (quotaEngine) SubscribeConversationPresence(context.Context, string, string) (bool, error) {
	return false, nil
}
func (quotaEngine) IsConnected(string) bool { return false }
