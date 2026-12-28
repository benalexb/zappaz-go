package db_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/db"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestInstanceLock(t *testing.T) {
	t.Parallel()
	pool := testdb.New(t)
	first, second := db.NewInstanceLock(pool), db.NewInstanceLock(pool)
	defer first.Release()
	defer second.Release()
	if ok, err := first.TryAcquire(t.Context()); !ok || err != nil || !first.Held() {
		t.Fatalf("first: %v %v", ok, err)
	}
	if ok, err := second.TryAcquire(t.Context()); ok || err != nil || second.Held() {
		t.Fatalf("second while the first has it: %v %v", ok, err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	got := make(chan error, 1)
	go func() { got <- second.Acquire(ctx) }()
	select {
	case err := <-got:
		t.Fatalf("it did not wait: %v", err)
	case <-time.After(700 * time.Millisecond):
	}
	cancel()
	if err := <-got; !errors.Is(err, context.Canceled) || second.Held() {
		t.Fatalf("canceled wait: %v", err)
	}

	go func() { got <- second.Acquire(t.Context()) }()
	first.Release()
	if err := <-got; err != nil || !second.Held() || first.Held() {
		t.Fatalf("after the release: %v", err)
	}
}

// Another database has other sessions, so its server does not wait.
func TestInstanceLockIsPerDatabase(t *testing.T) {
	t.Parallel()
	for range 2 {
		lock := db.NewInstanceLock(testdb.New(t))
		t.Cleanup(lock.Release)
		if ok, err := lock.TryAcquire(t.Context()); !ok || err != nil {
			t.Fatalf("%v %v", ok, err)
		}
	}
}

// A restart of the database ends the lock, but not the server that had it.
func TestInstanceLockIsTakenAgain(t *testing.T) {
	t.Parallel()
	pool := testdb.New(t)
	lock := db.NewInstanceLock(pool)
	defer lock.Release()
	if ok, err := lock.TryAcquire(t.Context()); !ok || err != nil {
		t.Fatalf("%v %v", ok, err)
	}
	before := lockHolder(t, pool)
	if _, err := pool.Exec(t.Context(), `SELECT pg_terminate_backend($1)`, before); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if pid := lockHolder(t, pool); pid != 0 && pid != before && lock.Held() {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the lock was not taken again")
		}
	}
}

// lockHolder is the process that has the only session lock of this database, or 0.
func lockHolder(t *testing.T, pool *pgxpool.Pool) (pid int) {
	t.Helper()
	if err := pool.QueryRow(t.Context(), `
		SELECT COALESCE(max(pid), 0) FROM pg_locks
		WHERE locktype = 'advisory' AND granted
		  AND database = (SELECT oid FROM pg_database WHERE datname = current_database())`).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	return pid
}
