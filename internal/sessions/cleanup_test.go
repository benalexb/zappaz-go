package sessions

import (
	"context"
	"errors"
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

func TestClearSessionMessagesResetsConversations(t *testing.T) {
	pool := testdb.New(t)
	user := fixtures.User(t, pool, fixtures.UserOpts{})
	session := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: user.ID})
	conv := fixtures.Conversation(t, pool, session.ID)
	fixtures.Message(t, pool, session.ID, conv.ID)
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
}

func TestCreateQuotaUnderConcurrency(t *testing.T) {
	pool := testdb.New(t)
	user := fixtures.User(t, pool, fixtures.UserOpts{})
	svc := New(pool, config.MediaStorage{Driver: "fs", Path: t.TempDir()}, &quotaEngine{}, nil)
	caller := Caller{UserID: user.ID, Role: "ADMIN"}
	body := map[string]any{"config": map[string]any{}}
	var wg sync.WaitGroup
	codes := make([]int, 21)
	for i := 0; i < 21; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, err := svc.Create(context.Background(), caller, body)
			if err == nil {
				return
			}
			var app *apperr.Error
			if asApp(err, &app) {
				codes[i] = app.Status
			} else {
				codes[i] = 1
			}
		}(i)
	}
	wg.Wait()
	limited := 0
	other := 0
	for _, code := range codes {
		if code == 429 {
			limited++
			continue
		}
		if code != 0 {
			other++
		}
	}
	var n int
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM wa_sessions WHERE user_id = $1`, user.ID).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 20 || limited != 1 || other != 0 {
		t.Fatalf("rows %d limited %d other %d", n, limited, other)
	}
}

func TestScopedCreateIsRejectedBeforeInsert(t *testing.T) {
	svc := New(nil, config.MediaStorage{}, nil, nil)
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
	svc := New(pool, config.MediaStorage{Driver: "fs", Path: t.TempDir()}, &quotaEngine{}, nil)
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
	svc := New(pool, config.MediaStorage{Driver: "fs", Path: t.TempDir()}, &quotaEngine{}, nil)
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
