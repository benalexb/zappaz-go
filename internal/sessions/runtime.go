package sessions

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/db"
	"github.com/benalexb/zappaz-go/internal/db/dbq"
	"github.com/benalexb/zappaz-go/internal/wa"
	"github.com/jackc/pgx/v5"
)

// storeWait limits a database step that goes on after the request has ended.
const storeWait = 30 * time.Second

// startWait is how long a change of a session waits until the sessions are loaded. That takes longer than a moment only
// while an old server still runs them.
const startWait = 30 * time.Second

// graceWait is how long a step that goes on after its request can still take once the server stops. A disable also
// stops trying to unlink the device that long after its request has ended. The shutdown waits 20 s for the requests,
// and Docker kills a container after 10 s.
const graceWait = 5 * time.Second

// readPause is the pause between two reads of a row whose commit failed.
const readPause = 500 * time.Millisecond

// readLimit limits one of these reads. A connection whose other end is gone gives no answer.
const readLimit = 5 * time.Second

// loadPause is the pause before a load that did not leave a runtime is repeated.
const loadPause = 20 * time.Millisecond

// storeContext is for a database step that goes on after the request.
func (s *Service) storeContext(ctx context.Context) (context.Context, context.CancelFunc) {
	out, cancel := context.WithTimeout(context.WithoutCancel(ctx), s.storeWait)
	stop := context.AfterFunc(s.serving, func() { time.AfterFunc(s.graceWait, cancel) })
	return out, func() { stop(); cancel() }
}

// unlinkContext ends graceWait after the request has ended or the server stops.
func (s *Service) unlinkContext(ctx context.Context) (context.Context, context.CancelFunc) {
	out, cancel := context.WithCancel(context.WithoutCancel(ctx))
	end := func() { time.AfterFunc(s.graceWait, cancel) }
	stopRequest, stopServing := context.AfterFunc(ctx, end), context.AfterFunc(s.serving, end)
	return out, func() { stopRequest(); stopServing(); cancel() }
}

// sessionLocks holds one lock for each session with an update in progress. It is held from the read of the row until
// the runtime follows the change, so that updates reach both in the same order. Dials and QR waits run without it.
type sessionLocks struct {
	mu    sync.Mutex
	locks map[string]*sessionLock
}

type sessionLock struct {
	slot  chan struct{}
	users int // the holder and the waiters
}

// lock waits for the session's lock, or until ctx ends.
func (l *sessionLocks) lock(ctx context.Context, id string) (unlock func(), err error) {
	l.mu.Lock()
	if l.locks == nil {
		l.locks = map[string]*sessionLock{}
	}
	lock := l.locks[id]
	if lock == nil {
		lock = &sessionLock{slot: make(chan struct{}, 1)}
		l.locks[id] = lock
	}
	lock.users++
	l.mu.Unlock()
	leave := func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		lock.users--
		if lock.users == 0 {
			delete(l.locks, id)
		}
	}
	select {
	case lock.slot <- struct{}{}:
		return func() { <-lock.slot; leave() }, nil
	case <-ctx.Done():
		leave()
		return nil, fmt.Errorf("wait for another update of the session: %w", ctx.Err())
	}
}

// apply brings the runtime in line with row and reports whether one was running. The caller holds the session's lock.
// It does not load a missing runtime, because a dial takes long: see load.
func (s *Service) apply(ctx context.Context, row wa.Row) (loaded bool, err error) {
	// An archive gives a disabled session a runtime for its cleanup. That one does not count as loaded.
	if s.engine == nil || !s.engine.Enabled(row.ID) {
		return false, nil
	}
	if row.Enabled {
		s.engine.Reconfigure(row.ID, row.Config, row.DisplayName)
		return true, nil
	}
	// The row is disabled for good, so an ended request must not cut the logout short at once. When the time is up, the
	// engine still closes the client and cleans up.
	ctx, cancel := s.unlinkContext(ctx)
	defer cancel()
	return true, s.engine.Unload(ctx, row.ID, wa.UnloadDisable)
}

// load starts the runtime of an enabled row, even when the request has ended. It does not hold the session's lock, so
// a change that comes meanwhile can miss the new runtime. That is why it reads the row again.
func (s *Service) load(ctx context.Context, row wa.Row) error {
	if s.engine == nil {
		return nil
	}
	for deadline := clock.Now().Add(s.storeWait); ; {
		loadCtx, cancel := s.storeContext(ctx) // for its read of the row. The dial has its own limits
		err := s.engine.Load(loadCtx, row)
		cancel()
		stored, missing, syncErr := s.sync(ctx, row.ID, untilRead(s.storedRow))
		switch {
		case err == nil:
			if syncErr != nil {
				// It runs. After an error, the caller of a create would create a second session.
				slog.Error("check the loaded session", "sessionId", row.ID, "err", syncErr)
			}
			return nil
		case syncErr != nil || !missing || clock.Now().After(deadline) || s.serving.Err() != nil:
			return errors.Join(err, syncErr)
		}
		// The load could not read the row. Or the session was disabled before the load and enabled again, and that
		// enable can have found the runtime that the load then took back.
		row = stored
		time.Sleep(loadPause)
	}
}

// readRow reads the stored row. A deleted session, or one that was never stored, reads as a disabled one without a user.
type readRow func(ctx context.Context, id string) (wa.Row, error)

// settle makes the runtime match the stored row, for a caller that cannot know what is stored or running now.
func (s *Service) settle(ctx context.Context, id string, read readRow) (wa.Row, error) {
	row, missing, err := s.sync(ctx, id, read)
	if err == nil && missing {
		err = s.load(ctx, row)
	}
	return row, err
}

// settleAndLog is settle for a call whose own result does not depend on it.
func (s *Service) settleAndLog(ctx context.Context, id string) {
	if _, err := s.settle(ctx, id, s.storedRow); err != nil {
		slog.Error("match the session runtime with the stored row", "sessionId", id, "err", err)
	}
}

// settleCommit is settle after a commit that failed.
func (s *Service) settleCommit(ctx context.Context, id string, read readRow) (wa.Row, error) {
	return s.settle(ctx, id, untilRead(read))
}

// untilRead reads until one read succeeds or the time is up. What broke a commit, such as a restart of the database,
// can break the next reads too.
func untilRead(read readRow) readRow {
	return func(ctx context.Context, id string) (wa.Row, error) {
		for {
			attempt, cancel := context.WithTimeout(ctx, readLimit)
			row, err := read(attempt, id)
			cancel()
			if err == nil {
				return row, nil
			}
			select {
			case <-ctx.Done():
				return wa.Row{}, err
			case <-time.After(readPause):
			}
		}
	}
}

// sync reads the row and applies it. missing reports an enabled session without a runtime.
func (s *Service) sync(ctx context.Context, id string, read readRow) (row wa.Row, missing bool, err error) {
	unlock, err := s.locks.lock(context.WithoutCancel(ctx), id)
	if err != nil {
		return wa.Row{}, false, err
	}
	defer unlock()
	readCtx, cancel := s.storeContext(ctx)
	defer cancel()
	row, err = read(readCtx, id)
	if err != nil {
		return wa.Row{}, false, fmt.Errorf("read the session again; it may not run as it is stored: %w", err)
	}
	loaded, err := s.apply(ctx, row)
	return row, row.Enabled && !loaded, err
}

// storedRow reads the row once no other transaction is changing it. When a connection breaks during a commit, the
// database can still be working on it.
func (s *Service) storedRow(ctx context.Context, id string) (wa.Row, error) {
	return s.lockedRow(ctx, id, func(q *dbq.Queries, _ pgx.Tx) error { return q.LockWASessionShared(ctx, id) })
}

// newRow is storedRow for a session that userID creates. The row cannot be seen while the commit of its insert is
// still running, but that transaction holds the quota lock.
func (s *Service) newRow(userID string) readRow {
	return func(ctx context.Context, id string) (wa.Row, error) {
		return s.lockedRow(ctx, id, func(_ *dbq.Queries, tx pgx.Tx) error {
			return db.LockXact(ctx, tx, db.SessionQuotaLockKey(userID))
		})
	}
}

func (s *Service) lockedRow(ctx context.Context, id string, lock func(*dbq.Queries, pgx.Tx) error) (wa.Row, error) {
	var row dbq.GetRuntimeSessionRow
	err := db.InTx(ctx, s.pool, func(q *dbq.Queries, tx pgx.Tx) error {
		if err := lock(q, tx); err != nil {
			return err
		}
		var err error
		row, err = q.GetRuntimeSession(ctx, id)
		return err
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return wa.Row{ID: id}, nil
	}
	if err != nil {
		return wa.Row{}, err
	}
	return runtimeFromGet(row), nil
}
