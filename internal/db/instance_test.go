package db_test

import (
	"context"
	"errors"
	"io"
	"net"
	"sync/atomic"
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

// Another server waits when the connection of the first one breaks, and gets the lock before it.
func TestInstanceLockIsLost(t *testing.T) {
	t.Parallel()
	pool := testdb.New(t)
	lock := db.NewInstanceLock(pool)
	defer lock.Release()
	if ok, err := lock.TryAcquire(t.Context()); !ok || err != nil {
		t.Fatalf("%v %v", ok, err)
	}
	// PostgreSQL gives a lock to the statement that waits for it at once, so this one is always faster.
	taken := make(chan error, 1)
	go func() {
		_, err := pool.Exec(t.Context(), `SELECT pg_advisory_lock(hashtextextended($1::text, 0))`, db.WhatsAppLockKey())
		taken <- err
	}()
	for waiting := false; !waiting; time.Sleep(10 * time.Millisecond) {
		if err := pool.QueryRow(t.Context(), `
			SELECT EXISTS (SELECT FROM pg_locks WHERE locktype = 'advisory' AND NOT granted
			  AND database = (SELECT oid FROM pg_database WHERE datname = current_database()))`).Scan(&waiting); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pool.Exec(t.Context(), `SELECT pg_terminate_backend($1)`, lockHolder(t, pool)); err != nil {
		t.Fatal(err)
	}
	if err := <-taken; err != nil {
		t.Fatal(err)
	}
	select {
	case <-lock.Lost():
	case <-time.After(10 * time.Second):
		t.Fatal("the loss was not reported")
	}
	if lock.Held() {
		t.Fatal("still held")
	}
}

// The network fails, and the database does not notice that yet. The holder is then our own old connection, not another
// server.
func TestInstanceLockHeldByBrokenConnection(t *testing.T) {
	t.Parallel()
	pool := testdb.New(t)
	config := pool.Config()
	dial := config.ConnConfig.DialFunc
	conns := make(chan *cutConn, 100)
	config.ConnConfig.DialFunc = func(ctx context.Context, network, addr string) (net.Conn, error) {
		conn, err := dial(ctx, network, addr)
		if err != nil {
			return nil, err
		}
		cut := &cutConn{Conn: conn}
		conns <- cut
		return cut, nil
	}
	cutPool, err := pgxpool.NewWithConfig(t.Context(), config)
	if err != nil {
		t.Fatal(err)
	}
	defer cutPool.Close()
	lock := db.NewInstanceLock(cutPool)
	defer lock.Release()
	if ok, err := lock.TryAcquire(t.Context()); !ok || err != nil {
		t.Fatalf("%v %v", ok, err)
	}
	before := lockHolder(t, pool)
	(<-conns).cut()
	select {
	case <-lock.Lost():
		t.Fatal("took its own connection for another server")
	case <-time.After(1500 * time.Millisecond):
	}
	if lock.Held() || lockHolder(t, pool) != before {
		t.Fatal("the broken connection does not have the lock")
	}
	if _, err := pool.Exec(t.Context(), `SELECT pg_terminate_backend($1)`, before); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); !lock.Held(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the lock was not taken again")
		}
	}
}

// cutConn fails here after cut, while the database keeps its end open.
type cutConn struct {
	net.Conn
	gone atomic.Bool
}

func (c *cutConn) cut() {
	c.gone.Store(true)
	_ = c.SetReadDeadline(time.Now()) // ends the read that runs
}

func (c *cutConn) Read(b []byte) (int, error) {
	n, err := c.Conn.Read(b)
	if c.gone.Load() {
		return 0, io.ErrUnexpectedEOF
	}
	return n, err
}

func (c *cutConn) Write(b []byte) (int, error) {
	if c.gone.Load() {
		return 0, io.ErrClosedPipe
	}
	return c.Conn.Write(b)
}

func (c *cutConn) Close() error {
	if c.gone.Load() {
		return nil
	}
	return c.Conn.Close()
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
