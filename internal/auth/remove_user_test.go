package auth_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/benalexb/zappaz-go/internal/db"
	"github.com/benalexb/zappaz-go/internal/httpapi"
	"github.com/benalexb/zappaz-go/internal/sessions"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
	"github.com/benalexb/zappaz-go/internal/wa"
	"github.com/jackc/pgx/v5/pgxpool"
)

const removeUserPath = "/api/auth/admin/remove-user"

// TestRemoveUserFailureLeavesAccountBlocked covers the §9.4 remove-user sequence:
// the block outlives a failed cleanup, and repeating the call finishes the job.
func TestRemoveUserFailureLeavesAccountBlocked(t *testing.T) {
	// The administrator case also needs the second call to pass the last-administrator check
	// when the blocked account leaves only one active administrator.
	for _, role := range []string{"USER", "ADMIN"} {
		t.Run(role, func(t *testing.T) {
			pool := testdb.New(t)
			srv, _ := removalServer(t, pool, nil)
			insertLogin(t, pool, "admin@example.com", "password1", "ADMIN", false)
			insertLogin(t, pool, "maria@example.com", "password1", role, false)
			admin := signIn(t, srv, "admin@example.com", "password1")
			cookie := signIn(t, srv, "maria@example.com", "password1")
			_, key := createKey(t, srv, cookie, `{"name":"k","metadata":{"scope":"global"}}`)
			maria := userID(t, pool, "maria@example.com")
			// Sessions are removed in id order, and ids are UUIDv7.
			removed := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: maria})
			stuck := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: maria})
			breakCleanup(t, pool, stuck.ID)

			for attempt := 1; attempt <= 2; attempt++ {
				res := post(t, srv, removeUserPath, `{"userId":"`+maria+`"}`, admin)
				if res.Code != http.StatusServiceUnavailable || !strings.Contains(res.Body.String(), "STORAGE_UNAVAILABLE") {
					t.Fatalf("attempt %d: %d %s", attempt, res.Code, res.Body)
				}
				if !listedBanned(t, srv, admin, maria) {
					t.Fatalf("attempt %d: the user list shows the account as active", attempt)
				}
				if n := count(t, pool, `SELECT count(*) FROM auth_sessions WHERE user_id = $1`, maria); n != 0 {
					t.Fatalf("attempt %d: %d logins left", attempt, n)
				}
				if res := postJSON(t, srv, "/api/auth/sign-in/email", `{"email":"maria@example.com","password":"password1"}`, "http://localhost:3001"); res.Code != http.StatusForbidden || !strings.Contains(res.Body.String(), "BANNED_USER") {
					t.Fatalf("attempt %d: sign-in %d %s", attempt, res.Code, res.Body)
				}
				if res := get(t, srv, "/api/v1/session", cookie); res.Code != http.StatusUnauthorized {
					t.Fatalf("attempt %d: old login %d %s", attempt, res.Code, res.Body)
				}
				if res := keyCall(srv, key); res.Code != http.StatusUnauthorized {
					t.Fatalf("attempt %d: API key %d %s", attempt, res.Code, res.Body)
				}
				if n := count(t, pool, `SELECT count(*) FROM wa_sessions WHERE id = $1`, removed.ID); n != 0 {
					t.Fatalf("attempt %d: the session before the failure is back", attempt)
				}
				if n := count(t, pool, `SELECT count(*) FROM wa_sessions WHERE id = $1`, stuck.ID); n != 1 {
					t.Fatalf("attempt %d: the session that failed lost its row", attempt)
				}
			}

			repairCleanup(t, pool, stuck.ID)
			if res := post(t, srv, removeUserPath, `{"userId":"`+maria+`"}`, admin); res.Code != http.StatusOK || res.Body.String() != `{"success":true}` {
				t.Fatalf("retry %d %s", res.Code, res.Body)
			}
			if n := count(t, pool, `SELECT count(*) FROM users WHERE id = $1`, maria); n != 0 {
				t.Fatal("the user survived the retry")
			}
			if n := count(t, pool, `SELECT count(*) FROM wa_sessions WHERE id = $1`, stuck.ID); n != 0 {
				t.Fatal("the session survived the retry")
			}
			if res := post(t, srv, removeUserPath, `{"userId":"`+maria+`"}`, admin); res.Code != http.StatusNotFound {
				t.Fatalf("call after the removal %d %s", res.Code, res.Body)
			}
		})
	}
}

// TestRemoveUserRejectionBlocksNobody: the checks share the transaction with the block.
func TestRemoveUserRejectionBlocksNobody(t *testing.T) {
	pool := testdb.New(t)
	srv, _ := removalServer(t, pool, nil)
	insertLogin(t, pool, "admin@example.com", "password1", "ADMIN", false)
	cookie := signIn(t, srv, "admin@example.com", "password1")
	admin := userID(t, pool, "admin@example.com")
	if res := post(t, srv, removeUserPath, `{"userId":"`+admin+`"}`, cookie); res.Code != http.StatusConflict {
		t.Fatalf("last administrator %d %s", res.Code, res.Body)
	}
	insertLogin(t, pool, "boss@example.com", "password1", "ADMIN", false)
	if res := post(t, srv, removeUserPath, `{"userId":"`+admin+`"}`, cookie); res.Code != http.StatusBadRequest {
		t.Fatalf("own account %d %s", res.Code, res.Body)
	}
	if listedBanned(t, srv, cookie, admin) {
		t.Fatal("a rejected removal blocked the account")
	}
}

func TestRemoveUserTwiceAtOnce(t *testing.T) {
	pool := testdb.New(t)
	entered := make(chan struct{}, 2)
	proceed := make(chan struct{})
	// Also on failure: closing the pool waits for the calls that are still running.
	release := sync.OnceFunc(func() { close(proceed) })
	srv, _ := removalServer(t, pool, func(context.Context, string) error {
		entered <- struct{}{}
		<-proceed
		return nil
	})
	t.Cleanup(release)
	insertLogin(t, pool, "admin@example.com", "password1", "ADMIN", false)
	insertLogin(t, pool, "maria@example.com", "password1", "USER", false)
	admin := signIn(t, srv, "admin@example.com", "password1")
	maria := userID(t, pool, "maria@example.com")
	fixtures.Session(t, pool, fixtures.SessionOpts{UserID: maria})

	results := make(chan *httptest.ResponseRecorder, 2)
	for range 2 {
		go func() { results <- post(t, srv, removeUserPath, `{"userId":"`+maria+`"}`, admin) }()
	}
	// Both calls are past the block and inside the cleanup of the same session.
	for range 2 {
		receive(t, entered)
	}
	release()
	for range 2 {
		if res := receive(t, results); res.Code != http.StatusOK {
			t.Errorf("remove %d %s", res.Code, res.Body)
		}
	}
	if n := count(t, pool, `SELECT count(*) FROM users WHERE id = $1`, maria); n != 0 {
		t.Fatal("the user survived")
	}
}

func TestRemoveUserAdministratorsRemoveEachOther(t *testing.T) {
	pool := testdb.New(t)
	srv, _ := removalServer(t, pool, nil)
	insertLogin(t, pool, "ana@example.com", "password1", "ADMIN", false)
	insertLogin(t, pool, "bia@example.com", "password1", "ADMIN", false)
	ana, bia := userID(t, pool, "ana@example.com"), userID(t, pool, "bia@example.com")
	anaCookie := signIn(t, srv, "ana@example.com", "password1")
	biaCookie := signIn(t, srv, "bia@example.com", "password1")

	var wg sync.WaitGroup
	codes := make([]int, 2)
	wg.Go(func() { codes[0] = post(t, srv, removeUserPath, `{"userId":"`+bia+`"}`, anaCookie).Code })
	wg.Go(func() { codes[1] = post(t, srv, removeUserPath, `{"userId":"`+ana+`"}`, biaCookie).Code })
	wg.Wait()
	if (codes[0] == http.StatusOK) == (codes[1] == http.StatusOK) {
		t.Fatalf("one removal must win: %v", codes)
	}
	if n := count(t, pool, `SELECT count(*) FROM users WHERE role = 'ADMIN' AND NOT banned`); n != 1 {
		t.Fatalf("%d active administrators", n)
	}
}

// TestRemoveUserRejectsSessionCreatedDuringRemoval: a create request that passed
// authentication before the block must not add a session behind the cleanup.
func TestRemoveUserRejectsSessionCreatedDuringRemoval(t *testing.T) {
	pool := testdb.New(t)
	var svc *sessions.Service
	var maria string
	var createErr error
	srv, svc := removalServer(t, pool, func(ctx context.Context, _ string) error {
		// Disabled, so a create that is accepted by mistake does not reach the engine.
		_, createErr = svc.Create(ctx, sessions.Caller{UserID: maria, Role: "ADMIN"}, map[string]any{"enabled": false, "config": map[string]any{}})
		return nil
	})
	insertLogin(t, pool, "admin@example.com", "password1", "ADMIN", false)
	insertLogin(t, pool, "maria@example.com", "password1", "USER", false)
	admin := signIn(t, srv, "admin@example.com", "password1")
	maria = userID(t, pool, "maria@example.com")
	fixtures.Session(t, pool, fixtures.SessionOpts{UserID: maria})

	res := post(t, srv, removeUserPath, `{"userId":"`+maria+`"}`, admin)
	if res.Code != http.StatusOK {
		t.Fatalf("remove %d %s", res.Code, res.Body)
	}
	var app *apperr.Error
	if !errors.As(createErr, &app) || app.Status != http.StatusUnauthorized {
		t.Fatalf("create during the removal: %v", createErr)
	}
	if n := count(t, pool, `SELECT count(*) FROM wa_sessions`); n != 0 {
		t.Fatalf("%d sessions left", n)
	}
}

// TestRemoveUserWaitsForSessionBeingCreated: a session inserted by a transaction that is
// still open when the removal starts is cleaned too.
func TestRemoveUserWaitsForSessionBeingCreated(t *testing.T) {
	pool := testdb.New(t)
	srv, _ := removalServer(t, pool, nil)
	insertLogin(t, pool, "admin@example.com", "password1", "ADMIN", false)
	insertLogin(t, pool, "maria@example.com", "password1", "USER", false)
	admin := signIn(t, srv, "admin@example.com", "password1")
	maria := userID(t, pool, "maria@example.com")

	// The same steps as sessions.Service.Create, stopped before the commit.
	ctx := t.Context()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	if err := db.LockXact(ctx, tx, db.SessionQuotaLockKey(maria)); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(ctx, `INSERT INTO wa_sessions (id, user_id, created_at, updated_at) VALUES ('late', $1, now(), now())`, maria); err != nil {
		t.Fatal(err)
	}

	results := make(chan *httptest.ResponseRecorder, 1)
	go func() { results <- post(t, srv, removeUserPath, `{"userId":"`+maria+`"}`, admin) }()
	deadline := time.Now().Add(10 * time.Second)
	for count(t, pool, `SELECT count(*) FROM pg_locks WHERE locktype = 'advisory' AND NOT granted
		AND database = (SELECT oid FROM pg_database WHERE datname = current_database())`) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the removal did not wait for the session being created")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if res := receive(t, results); res.Code != http.StatusOK {
		t.Fatalf("remove %d %s", res.Code, res.Body)
	}
	if n := count(t, pool, `SELECT count(*) FROM wa_sessions`); n != 0 {
		t.Fatalf("%d sessions left", n)
	}
}

// TestRemoveUserSkipsSessionRemovedMeanwhile: another request may remove a listed session first.
func TestRemoveUserSkipsSessionRemovedMeanwhile(t *testing.T) {
	pool := testdb.New(t)
	var svc *sessions.Service
	var second string
	srv, svc := removalServer(t, pool, func(ctx context.Context, id string) error {
		if id == second {
			return nil
		}
		return svc.Remove(ctx, second)
	})
	insertLogin(t, pool, "admin@example.com", "password1", "ADMIN", false)
	insertLogin(t, pool, "maria@example.com", "password1", "USER", false)
	admin := signIn(t, srv, "admin@example.com", "password1")
	maria := userID(t, pool, "maria@example.com")
	fixtures.Session(t, pool, fixtures.SessionOpts{UserID: maria})
	second = fixtures.Session(t, pool, fixtures.SessionOpts{UserID: maria}).ID

	if res := post(t, srv, removeUserPath, `{"userId":"`+maria+`"}`, admin); res.Code != http.StatusOK {
		t.Fatalf("remove %d %s", res.Code, res.Body)
	}
	if n := count(t, pool, `SELECT count(*) FROM users WHERE id = $1`, maria); n != 0 {
		t.Fatal("the user survived")
	}
}

// TestRemoveUserFailureKeepsLaterSessions: the first failure stops the removal.
func TestRemoveUserFailureKeepsLaterSessions(t *testing.T) {
	pool := testdb.New(t)
	srv, _ := removalServer(t, pool, nil)
	insertLogin(t, pool, "admin@example.com", "password1", "ADMIN", false)
	insertLogin(t, pool, "maria@example.com", "password1", "USER", false)
	admin := signIn(t, srv, "admin@example.com", "password1")
	maria := userID(t, pool, "maria@example.com")
	stuck := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: maria})
	later := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: maria})
	breakCleanup(t, pool, stuck.ID)
	if res := post(t, srv, removeUserPath, `{"userId":"`+maria+`"}`, admin); res.Code != http.StatusServiceUnavailable {
		t.Fatalf("remove %d %s", res.Code, res.Body)
	}
	if n := count(t, pool, `SELECT count(*) FROM wa_sessions WHERE id = $1 AND enabled`, later.ID); n != 1 {
		t.Fatal("the session after the failure was touched")
	}
}

// removalServer uses the real session cleanup. onUnload runs when it stops a session's socket.
func removalServer(t *testing.T, pool *pgxpool.Pool, onUnload func(context.Context, string) error) (*httpapi.Server, *sessions.Service) {
	t.Helper()
	svc := sessions.New(pool, config.MediaStorage{Driver: "fs", Path: t.TempDir()}, 20, removalEngine{onUnload: onUnload}, nil)
	srv := httpapi.New(testConfig(false), pool, httpapi.WithSessions(svc))
	t.Cleanup(srv.Close)
	return srv, svc
}

// removalEngine has no sockets. The nil interface makes any other call panic.
type removalEngine struct {
	sessions.Engine
	onUnload func(context.Context, string) error
}

func (e removalEngine) Unload(ctx context.Context, id string, _ wa.UnloadMode) error {
	if e.onUnload == nil {
		return nil
	}
	return e.onUnload(ctx, id)
}

// Enabled says that no session is running. A failed removal asks.
func (removalEngine) Enabled(string) bool { return false }

// breakCleanup makes sessions.Remove fail with STORAGE_UNAVAILABLE: the receipt names a storage that does not exist.
func breakCleanup(t *testing.T, pool *pgxpool.Pool, sessionID string) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_conversation_deletions (conversation_id, session_id, jid, history_before, storages)
		VALUES ('conv', $1, '5511999999999@s.whatsapp.net', now(), $2)`, sessionID, []string{"nope"}); err != nil {
		t.Fatal(err)
	}
}

func repairCleanup(t *testing.T, pool *pgxpool.Pool, sessionID string) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), `DELETE FROM wa_conversation_deletions WHERE session_id = $1`, sessionID); err != nil {
		t.Fatal(err)
	}
}

func listedBanned(t *testing.T, srv *httpapi.Server, cookie *http.Cookie, id string) bool {
	t.Helper()
	res := get(t, srv, "/api/auth/admin/list-users", cookie)
	var body struct {
		Users []struct {
			ID     string `json:"id"`
			Banned bool   `json:"banned"`
		} `json:"users"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	for _, user := range body.Users {
		if user.ID == id {
			return user.Banned
		}
	}
	t.Fatalf("user %s is not in the list: %s", id, res.Body)
	return false
}

func count(t *testing.T, pool *pgxpool.Pool, query string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func receive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(10 * time.Second):
		t.Fatal("timed out")
	}
	panic("unreachable")
}
