package db

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// instancePoll is the pause between two attempts to take the lock.
const instancePoll = 500 * time.Millisecond

// instanceWarnEvery is how often a process that still waits says so.
const instanceWarnEvery = time.Minute

// instanceTry limits one attempt. A connection whose other end is gone gives no answer.
const instanceTry = 10 * time.Second

// instanceClose limits the goodbye to the database. The lock ends with the connection either way.
const instanceClose = 5 * time.Second

// InstanceLock lets one process at a time run the WhatsApp sessions of a database. WhatsApp keeps one connection for
// each device, so two processes would close each other's, and both store the status in the same rows.
// The lock belongs to a connection of its own. It ends with the process, also when that one is killed.
type InstanceLock struct {
	config *pgx.ConnConfig
	conn   *pgx.Conn
	own    []int32 // the database processes of our connections; the last one that broke can still have the lock
	held   atomic.Bool
	lost   chan struct{}
	cancel context.CancelFunc
	done   chan struct{}
}

// NewInstanceLock prepares the lock for the pool's database.
func NewInstanceLock(pool *pgxpool.Pool) *InstanceLock {
	return &InstanceLock{config: pool.Config().ConnConfig, lost: make(chan struct{})}
}

// Held reports whether this process has the lock now.
func (l *InstanceLock) Held() bool { return l.held.Load() }

// Lost is closed when the connection broke and another process, which was waiting, took the lock before this one could.
// This process must then disconnect the WhatsApp sessions.
func (l *InstanceLock) Lost() <-chan struct{} { return l.lost }

// TryAcquire takes the lock if no other process has it. After a true result, the lock is kept until Release: when its
// connection breaks, it is taken again, unless another process was faster (see Lost).
func (l *InstanceLock) TryAcquire(ctx context.Context) (bool, error) {
	ok, err := l.try(ctx)
	if !ok || err != nil {
		return false, err
	}
	keep, cancel := context.WithCancel(context.Background())
	l.cancel, l.done = cancel, make(chan struct{})
	go func() {
		defer close(l.done)
		l.keep(keep)
	}()
	return true, nil
}

// Acquire waits until the other process has released the lock, or until ctx ends.
func (l *InstanceLock) Acquire(ctx context.Context) error {
	return l.poll(ctx, l.TryAcquire)
}

// Release gives the lock up. Call it after the WhatsApp sessions have been disconnected.
func (l *InstanceLock) Release() {
	if l.cancel != nil {
		l.cancel()
		<-l.done
	}
	l.disconnect()
}

func (l *InstanceLock) try(ctx context.Context) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, instanceTry)
	defer cancel()
	if l.conn == nil {
		conn, err := pgx.ConnectConfig(ctx, l.config.Copy())
		if err != nil {
			return false, fmt.Errorf("connect for the instance lock: %w", err)
		}
		l.conn = conn
		// Without these, a database on another host can keep the lock of a host that went away for two hours.
		if _, err := conn.Exec(ctx, `SET tcp_keepalives_idle = 15; SET tcp_keepalives_interval = 5; SET tcp_keepalives_count = 3`, pgx.QueryExecModeSimpleProtocol); err != nil {
			l.disconnect()
			return false, fmt.Errorf("prepare the instance lock: %w", err)
		}
		var pid int32
		if err := conn.QueryRow(ctx, `SELECT pg_backend_pid()`).Scan(&pid); err != nil {
			l.disconnect()
			return false, fmt.Errorf("prepare the instance lock: %w", err)
		}
		l.own = append(l.own, pid)
	}
	var ok bool
	if err := l.conn.QueryRow(ctx, `SELECT pg_try_advisory_lock(hashtextextended($1::text, 0))`, WhatsAppLockKey()).Scan(&ok); err != nil {
		l.disconnect()
		return false, fmt.Errorf("take the instance lock: %w", err)
	}
	if ok {
		l.own = l.own[len(l.own)-1:]
	}
	l.held.Store(ok)
	return ok, nil
}

// retake is try after the connection broke. taken reports that another process has the lock now. The database can also
// still count our broken connection as the holder, until it notices that nobody is there.
func (l *InstanceLock) retake(ctx context.Context) (ok, taken bool, err error) {
	if ok, err = l.try(ctx); ok || err != nil {
		return ok, false, err
	}
	ctx, cancel := context.WithTimeout(ctx, instanceTry)
	defer cancel()
	var ours bool
	err = l.conn.QueryRow(ctx, `
		SELECT pid = ANY($2::int[]) FROM pg_locks
		WHERE locktype = 'advisory' AND objsubid = 1 AND granted
		  AND database = (SELECT oid FROM pg_database WHERE datname = current_database())
		  AND (classid::bigint << 32 | objid::bigint) = hashtextextended($1::text, 0)`, WhatsAppLockKey(), l.own).Scan(&ours)
	switch {
	case errors.Is(err, pgx.ErrNoRows): // released in the meantime
		return false, false, nil
	case err != nil:
		l.disconnect()
		return false, false, fmt.Errorf("find the holder of the instance lock: %w", err)
	case ours:
		return false, false, errors.New("the database has not ended the broken connection yet")
	}
	return false, true, nil
}

// poll repeats take until it succeeds or ctx ends. A database error does not end it, because the database can be
// restarting too.
func (l *InstanceLock) poll(ctx context.Context, take func(context.Context) (bool, error)) error {
	for since, warned := time.Duration(0), false; ; since += instancePoll {
		ok, err := take(ctx)
		if ok {
			return nil
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !warned || since >= instanceWarnEvery {
			since, warned = 0, true
			if err != nil {
				slog.Warn("Could not check whether another server runs the WhatsApp sessions; trying again", "err", err)
			} else {
				slog.Warn("Another server on this database runs the WhatsApp sessions; waiting for it to stop")
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(instancePoll):
		}
	}
}

// keep notices when the connection breaks and takes the lock again.
func (l *InstanceLock) keep(ctx context.Context) {
	for {
		// Nothing notifies this connection, so this returns only when it breaks or ctx ends.
		_, err := l.conn.WaitForNotification(ctx)
		if ctx.Err() != nil {
			return
		}
		if err == nil {
			continue
		}
		l.disconnect()
		slog.Warn("Lost the database connection that reserves the WhatsApp sessions; connecting again", "err", err)
		taken := false
		if l.poll(ctx, func(ctx context.Context) (ok bool, err error) {
			ok, taken, err = l.retake(ctx)
			return ok || taken, err
		}) != nil {
			return
		}
		if taken {
			close(l.lost)
			return
		}
		slog.Info("The WhatsApp sessions are reserved again")
	}
}

func (l *InstanceLock) disconnect() {
	l.held.Store(false)
	if l.conn == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), instanceClose)
	defer cancel()
	_ = l.conn.Close(ctx)
	l.conn = nil
}
