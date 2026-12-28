package db_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/db"
	"github.com/benalexb/zappaz-go/internal/db/dbq"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
)

func TestInTxCommitRollbackAndPanic(t *testing.T) {
	t.Parallel()
	pool := testdb.New(t)
	ctx := context.Background()
	now := clock.Now()

	err := db.InTx(ctx, pool, func(q *dbq.Queries, _ pgx.Tx) error {
		return q.InsertUser(ctx, userParams("commit@example.com", "ADMIN", false, now))
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := countUsers(t, pool, "commit@example.com"); got != 1 {
		t.Fatalf("committed rows %d", got)
	}

	err = db.InTx(ctx, pool, func(q *dbq.Queries, _ pgx.Tx) error {
		if err := q.InsertUser(ctx, userParams("rollback@example.com", "USER", false, now)); err != nil {
			return err
		}
		return errors.New("reject")
	})
	if err == nil || err.Error() != "reject" {
		t.Fatalf("rollback err %v", err)
	}
	if got := countUsers(t, pool, "rollback@example.com"); got != 0 {
		t.Fatalf("rolled-back rows %d", got)
	}

	func() {
		defer func() {
			if recover() == nil {
				t.Fatal("expected panic")
			}
		}()
		_ = db.InTx(ctx, pool, func(q *dbq.Queries, _ pgx.Tx) error {
			if err := q.InsertUser(ctx, userParams("panic@example.com", "USER", false, now)); err != nil {
				t.Fatal(err)
			}
			panic("boom")
		})
	}()
	if got := countUsers(t, pool, "panic@example.com"); got != 0 {
		t.Fatalf("panic rows %d", got)
	}
}

// Only a failed commit leaves open if the changes are stored.
func TestInTxCommitError(t *testing.T) {
	t.Parallel()
	pool := testdb.New(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	err := db.InTx(ctx, pool, func(*dbq.Queries, pgx.Tx) error {
		cancel()
		return nil
	})
	if !errors.Is(err, db.ErrCommit) || !errors.Is(err, context.Canceled) {
		t.Fatalf("commit %v", err)
	}
	failed := errors.New("statement")
	err = db.InTx(t.Context(), pool, func(*dbq.Queries, pgx.Tx) error { return failed })
	if errors.Is(err, db.ErrCommit) || !errors.Is(err, failed) {
		t.Fatalf("statement %v", err)
	}
	if err := db.InTx(ctx, pool, func(*dbq.Queries, pgx.Tx) error { return nil }); err == nil || errors.Is(err, db.ErrCommit) {
		t.Fatalf("begin %v", err)
	}
}

func TestMapError(t *testing.T) {
	t.Parallel()
	pool := testdb.New(t)
	ctx := context.Background()
	q := dbq.New(pool)
	now := clock.Now()
	if err := q.InsertUser(ctx, userParams("same@example.com", "USER", false, now)); err != nil {
		t.Fatal(err)
	}
	err := db.MapError(q.InsertUser(ctx, userParams("same@example.com", "USER", false, now)))
	var app *apperr.Error
	if !errors.As(err, &app) || app.Status != 409 || app.Code != apperr.CodeConflict || app.Message != "A resource with the same unique fields already exists" {
		t.Fatalf("%#v", err)
	}

	missing := db.MapError(pgx.ErrNoRows)
	if !errors.As(missing, &app) || app.Status != 404 || app.Message != "Resource not found" {
		t.Fatalf("%#v", missing)
	}
	if !errors.Is(missing, pgx.ErrNoRows) {
		t.Fatal("cause was dropped")
	}
}

func TestLastAdminTrigger(t *testing.T) {
	t.Parallel()
	pool := testdb.New(t)
	ctx := context.Background()
	q := dbq.New(pool)
	now := clock.Now()
	if err := q.InsertUser(ctx, userParams("admin@example.com", "ADMIN", false, now)); err != nil {
		t.Fatal(err)
	}
	id := userID(t, pool, "admin@example.com")

	for _, tc := range []struct {
		name string
		run  func() error
	}{
		{"demote", func() error {
			return q.UpdateUserAccess(ctx, dbq.UpdateUserAccessParams{ID: id, Role: "USER", Now: now})
		}},
		{"ban", func() error {
			return q.UpdateUserAccess(ctx, dbq.UpdateUserAccessParams{ID: id, Role: "ADMIN", Banned: true, Now: now})
		}},
		{"delete", func() error { return q.DeleteUser(ctx, id) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := db.MapError(tc.run())
			var app *apperr.Error
			if !errors.As(err, &app) || app.Status != 409 || app.Code != apperr.CodeLastAdmin || app.Message != "The last administrator cannot be removed." {
				t.Fatalf("%#v", err)
			}
		})
	}
	if role, banned := access(t, pool, id); role != "ADMIN" || banned {
		t.Fatalf("last admin changed to %s banned=%v", role, banned)
	}

	if err := q.InsertUser(ctx, userParams("other@example.com", "ADMIN", false, now)); err != nil {
		t.Fatal(err)
	}
	other := userID(t, pool, "other@example.com")
	if err := q.UpdateUserAccess(ctx, dbq.UpdateUserAccessParams{ID: other, Role: "USER", Now: now}); err != nil {
		t.Fatal(err)
	}
	if role, _ := access(t, pool, other); role != "USER" {
		t.Fatalf("other admin role %s", role)
	}
	if err := q.InsertUser(ctx, userParams("plain@example.com", "USER", false, now)); err != nil {
		t.Fatal(err)
	}
	if err := q.DeleteUser(ctx, userID(t, pool, "plain@example.com")); err != nil {
		t.Fatal(err)
	}
}

// The cascade from a message to its media is covered by TestPruneMessages in internal/chat.
func TestChatConstraints(t *testing.T) {
	t.Parallel()
	pool := testdb.New(t)
	ctx := context.Background()
	sessionA := fixtures.Session(t, pool, fixtures.SessionOpts{}).ID
	sessionB := fixtures.Session(t, pool, fixtures.SessionOpts{}).ID

	const (
		insertContact      = `INSERT INTO wa_contacts (id, session_id, jid) VALUES ($1, $2, $1)`
		insertConversation = `INSERT INTO wa_conversations (id, session_id, contact_id, jid) VALUES ($1, $2, $3, $1)`
		insertMessage      = `INSERT INTO wa_messages (id, session_id, conversation_id, message_id, raw_content) VALUES ($1, $2, $3, $4, '{}')`
		insertMedia        = `INSERT INTO wa_message_media (id, session_id, conversation_id, message_id, kind) VALUES ($1, $2, $3, $4, 'image')`
		foreignKey         = "23503"
		unique             = "23505"
	)
	insert := func(sql string, args ...any) string {
		t.Helper()
		id := uuid.NewString()
		if _, err := pool.Exec(ctx, sql, append([]any{id}, args...)...); err != nil {
			t.Fatal(err)
		}
		return id
	}

	contactA := insert(insertContact, sessionA)
	conversationA := insert(insertConversation, sessionA, contactA)
	conversationA2 := insert(insertConversation, sessionA, nil)
	conversationB := insert(insertConversation, sessionB, nil)
	// A WhatsApp message ID may repeat in another conversation and in another session.
	const whatsappID = "same-whatsapp-id"
	messageA := insert(insertMessage, sessionA, conversationA, whatsappID)
	insert(insertMessage, sessionA, conversationA2, whatsappID)
	insert(insertMessage, sessionB, conversationB, whatsappID)
	// messageA stays without media, so its cases below reach the foreign keys and not the unique key.
	messageWithMedia := insert(insertMessage, sessionA, conversationA, "with-media")
	insert(insertMedia, sessionA, conversationA, messageWithMedia)

	const mediaMessageKey = "wa_message_media_session_id_conversation_id_message_id_fkey"
	for _, tc := range []struct {
		name       string
		sql        string
		args       []any
		code       string
		constraint string // empty when the row breaks two constraints and either may be reported
	}{
		{"conversation with a contact from another session", insertConversation, []any{sessionB, contactA}, foreignKey, "wa_conversations_session_id_contact_id_fkey"},
		{"message in a conversation from another session", insertMessage, []any{sessionB, conversationA, "new-id"}, foreignKey, "wa_messages_session_id_conversation_id_fkey"},
		{"repeated WhatsApp ID in one conversation", insertMessage, []any{sessionA, conversationA, whatsappID}, unique, "wa_messages_session_id_conversation_id_message_id_key"},
		{"media in another conversation than its message", insertMedia, []any{sessionA, conversationA2, messageA}, foreignKey, mediaMessageKey},
		{"media in another session and conversation than its message", insertMedia, []any{sessionB, conversationB, messageA}, foreignKey, mediaMessageKey},
		{"media in another session than its conversation", insertMedia, []any{sessionB, conversationA, messageA}, foreignKey, ""},
		{"second media for one message", insertMedia, []any{sessionA, conversationA, messageWithMedia}, unique, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// Rolled back, so a row accepted by mistake cannot change the result of the next case.
			tx, err := pool.Begin(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(ctx) }()
			_, err = tx.Exec(ctx, tc.sql, append([]any{uuid.NewString()}, tc.args...)...)
			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) || pgErr.Code != tc.code || (tc.constraint != "" && pgErr.ConstraintName != tc.constraint) {
				t.Fatalf("got %v, want %s on %q", err, tc.code, tc.constraint)
			}
		})
	}
}

func TestAdvisoryLockKeys(t *testing.T) {
	t.Parallel()
	pool := testdb.New(t)
	ctx := context.Background()
	cases := []struct {
		name string
		key  string
		hash int64
	}{
		{"session", db.SessionLockKey("sess-1"), 3018236251312441482},
		{"media-session", db.MediaSessionLockKey("sess-1"), 4811726184248428683},
		{"media", db.MediaLockKey("sess-1", "conv-1"), -2059267390807643836},
		{"session-quota", db.SessionQuotaLockKey("user-1"), 4806400229382010207},
		{"webhook-quota", db.WebhookQuotaLockKey("user-1"), -6976015366616720902},
		{"global-webhook", db.GlobalWebhookQuotaLockKey(), 8962191926295110329},
		{"admin-setup", db.AdminSetupLockKey(), 6969016455412293981},
		{"last-admin", db.LastAdminLockKey(), -6570615438537411933},
		{"whatsapp", db.WhatsAppLockKey(), -3224191591698314393},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got int64
			if err := pool.QueryRow(ctx, `SELECT hashtextextended($1::text, 0)`, tc.key).Scan(&got); err != nil {
				t.Fatal(err)
			}
			if got != tc.hash {
				t.Fatalf("hash %d", got)
			}
		})
	}
	err := db.InTx(ctx, pool, func(_ *dbq.Queries, tx pgx.Tx) error {
		if err := db.LockXact(ctx, tx, db.SessionLockKey("sess-1")); err != nil {
			return err
		}
		return db.LockXactShared(ctx, tx, db.MediaSessionLockKey("sess-1"))
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestGooseDownThenUp(t *testing.T) {
	t.Parallel()
	pool := testdb.New(t)
	ctx := context.Background()
	sqlDB := stdlib.OpenDBFromPool(pool)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.DownTo(ctx, sqlDB, 0); err != nil {
		t.Fatal(err)
	}
	if tableExists(t, pool, "users") {
		t.Fatal("users survived down")
	}
	if !tableExists(t, pool, "whatsmeow_device") {
		t.Fatal("whatsmeow table was dropped with the app schema")
	}
	if err := db.Up(ctx, sqlDB); err != nil {
		t.Fatal(err)
	}
	if !tableExists(t, pool, "users") || !tableExists(t, pool, "wa_messages") {
		t.Fatal("up did not restore the app schema")
	}
}

// The groups of an existing database count as read, so that the cleanup of old messages does not count the others.
func TestGroupsGetReadMarker(t *testing.T) {
	t.Parallel()
	pool := testdb.New(t)
	ctx := context.Background()
	sqlDB := stdlib.OpenDBFromPool(pool)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.DownTo(ctx, sqlDB, 4); err != nil {
		t.Fatal(err)
	}
	session := fixtures.Session(t, pool, fixtures.SessionOpts{}).ID
	for _, chat := range []struct {
		id    string
		group bool
	}{{"group", true}, {"private", false}} {
		if _, err := pool.Exec(ctx, `INSERT INTO wa_conversations (id, session_id, jid, is_group) VALUES ($1, $2, $1, $3)`, chat.id, session, chat.group); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `INSERT INTO wa_messages (id, session_id, conversation_id, message_id, raw_content) VALUES ($1 || '-last', $2, $1, 'm', '{}')`, chat.id, session); err != nil {
			t.Fatal(err)
		}
		if _, err := pool.Exec(ctx, `UPDATE wa_conversations SET last_message_id = $1 || '-last' WHERE id = $1`, chat.id); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Up(ctx, sqlDB); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{"group": "group-last", "private": ""} {
		var marker string
		var dated bool
		if err := pool.QueryRow(ctx, `SELECT COALESCE(last_read_message_id, ''), last_read_order_at IS NOT NULL FROM wa_conversations WHERE id = $1`, id).Scan(&marker, &dated); err != nil {
			t.Fatal(err)
		}
		if marker != want || dated != (want != "") {
			t.Errorf("%s has the marker %q", id, marker)
		}
	}
}

func userParams(email, role string, banned bool, now time.Time) dbq.InsertUserParams {
	return dbq.InsertUserParams{
		ID: email, Email: email, FirstName: "Ada", LastName: "Lovelace",
		PasswordHash: "fixture-password-hash", Role: role, Banned: banned, Now: now,
	}
}

func countUsers(t *testing.T, pool *pgxpool.Pool, email string) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), `SELECT count(*) FROM users WHERE email = $1`, email).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func userID(t *testing.T, pool *pgxpool.Pool, email string) string {
	t.Helper()
	var id string
	if err := pool.QueryRow(context.Background(), `SELECT id FROM users WHERE email = $1`, email).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func access(t *testing.T, pool *pgxpool.Pool, id string) (string, bool) {
	t.Helper()
	var role string
	var banned bool
	if err := pool.QueryRow(context.Background(), `SELECT role, banned FROM users WHERE id = $1`, id).Scan(&role, &banned); err != nil {
		t.Fatal(err)
	}
	return role, banned
}

func tableExists(t *testing.T, pool *pgxpool.Pool, name string) bool {
	t.Helper()
	var ok bool
	if err := pool.QueryRow(context.Background(), `SELECT to_regclass($1) IS NOT NULL`, "public."+name).Scan(&ok); err != nil {
		t.Fatal(err)
	}
	return ok
}
