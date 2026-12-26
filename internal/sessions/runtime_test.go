package sessions

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/db"
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/logging"
	"github.com/benalexb/zappaz-go/internal/wa"
)

var (
	disable = map[string]any{"enabled": false}
	enable  = map[string]any{"enabled": true}
)

func rename(name string) map[string]any {
	return map[string]any{"config": map[string]any{"clientConnectionName": name}}
}

// start runs an update in the background.
func (u *updateFixture) start(ctx context.Context, body map[string]any) <-chan error {
	done := make(chan error, 1)
	go func() {
		_, err := u.svc.Update(ctx, u.admin(), u.id, body)
		done <- err
	}()
	return done
}

func (u *updateFixture) updateUsers() int {
	u.svc.locks.mu.Lock()
	defer u.svc.locks.mu.Unlock()
	if lock := u.svc.locks.locks[u.id]; lock != nil {
		return lock.users
	}
	return 0
}

func wait(t *testing.T, what string, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(15 * time.Second):
		t.Fatalf("the %s does not end", what)
		return nil
	}
}

// An enable during the logout of a disable comes after it in the row and in the runtime. One that gives up while it
// waits stores nothing.
func TestEnableWaitsForDisable(t *testing.T) {
	u := newUpdateFixture(t)
	entered, gate := make(chan struct{}), make(chan struct{})
	u.opener.logout = func(context.Context) { close(entered); <-gate }
	u.load(t)
	disabled := u.start(t.Context(), disable)
	<-entered
	u.opener.mu.Lock()
	u.opener.logout = nil
	u.opener.mu.Unlock()

	gaveUp, giveUp := context.WithCancel(t.Context())
	defer giveUp()
	abandoned := u.start(gaveUp, rename("lost"))
	u.eventually(t, "the change does not wait", func() bool { return u.updateUsers() == 2 })
	giveUp()
	if err := wait(t, "abandoned change", abandoned); !errors.Is(err, context.Canceled) {
		t.Fatalf("abandoned change %v", err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	enabled := u.start(ctx, enable)
	u.eventually(t, "the enable does not wait", func() bool { return u.updateUsers() == 2 })
	if u.stored(t).Enabled {
		t.Fatal("the enable is stored before the disable is done")
	}
	close(gate)
	if err := wait(t, "disable", disabled); err != nil {
		t.Fatal(err)
	}
	u.eventually(t, "the enable opened no client", func() bool { return len(u.opener.list()) == 2 })
	cancel() // the wait for a QR code
	_ = wait(t, "enable", enabled)
	u.wantRuns(t, true, "ZappaZ")
	if n := u.updateUsers(); n != 0 || len(u.svc.locks.locks) != 0 {
		t.Fatalf("%d users and %d locks left", n, len(u.svc.locks.locks))
	}
}

// Other updates wait neither for the dial of an enable nor for its QR code.
func TestUpdatesDuringEnable(t *testing.T) {
	u := newUpdateFixture(t)
	u.setEnabled(t, false)
	u.opener.entered, u.opener.gate = make(chan struct{}), make(chan struct{})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	enabled := u.start(ctx, enable)
	<-u.opener.entered
	if err := wait(t, "change during the dial", u.start(t.Context(), rename("Loja"))); err != nil {
		t.Fatal(err)
	}
	close(u.opener.gate)
	u.eventually(t, "the enable opened no client", func() bool { return len(u.opener.list()) == 1 })
	u.wantRuns(t, true, "Loja")
	if err := wait(t, "disable during the wait for a QR code", u.start(t.Context(), disable)); err != nil {
		t.Fatal(err)
	}
	if len(enabled) != 0 {
		t.Fatal("the enable did not wait for a QR code")
	}
	cancel()
	_ = wait(t, "enable", enabled)
	u.wantRuns(t, false, "Loja")
}

// Two changes of different settings are both kept.
func TestSettingsChangedAtOnce(t *testing.T) {
	u := newUpdateFixture(t)
	u.load(t)
	tx, err := u.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := tx.Exec(t.Context(), `SELECT id FROM wa_sessions WHERE id = $1 FOR UPDATE`, u.id); err != nil {
		t.Fatal(err)
	}
	first := u.start(t.Context(), rename("Loja"))
	u.eventually(t, "the first change does not wait for the row", func() bool { return u.lockWaits(t) == 1 })
	second := u.start(t.Context(), map[string]any{"config": map[string]any{"ignoreGroups": true}})
	u.eventually(t, "the second change does not wait for the first", func() bool { return u.updateUsers() == 2 })
	if err := tx.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(wait(t, "first change", first), wait(t, "second change", second)); err != nil {
		t.Fatal(err)
	}
	if !u.stored(t).Config.IgnoreGroups {
		t.Fatal("the second change is not stored")
	}
	u.wantRuns(t, true, "Loja")
}

// The commit fails and the row cannot be read again until the time is up or the server stops. The error says that the
// outcome is unknown, nothing changes in the runtime, and the update can be repeated.
func TestUpdateOutcomeUnknown(t *testing.T) {
	for _, stop := range []bool{false, true} {
		t.Run(fmt.Sprintf("server stops %v", stop), func(t *testing.T) {
			u := newUpdateFixture(t)
			u.load(t)
			serving, end := context.WithCancel(t.Context())
			defer end()
			u.svc.StopWith(serving)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			u.commits.set(func() { cancel(); u.commits.setFail(true) }, nil)
			if stop {
				u.svc.graceWait = 100 * time.Millisecond
			} else {
				u.svc.storeWait = 2 * time.Second
			}
			disabled := u.start(ctx, disable)
			time.Sleep(700 * time.Millisecond) // longer than the pause between two reads
			if len(disabled) != 0 {
				t.Fatalf("the update gave up: %v", <-disabled)
			}
			if stop {
				end()
			}
			err := wait(t, "disable", disabled)
			if !errors.Is(err, db.ErrCommit) || !strings.Contains(err.Error(), "it may not run as it is stored") {
				t.Fatalf("disable %v", err)
			}
			u.wantRuns(t, true, "ZappaZ")
			u.commits.setFail(false)
			u.svc.StopWith(t.Context())
			if err := wait(t, "disable", u.start(t.Context(), disable)); err != nil {
				t.Fatal(err)
			}
			u.wantRuns(t, false, "ZappaZ")
		})
	}
}

// The database restarts at the commit of an update. The runtime follows the row once the database is back.
func TestUpdateDatabaseRestart(t *testing.T) {
	u := newUpdateFixture(t)
	u.load(t)
	u.net.restartAtCommit(700 * time.Millisecond)
	if err := wait(t, "disable", u.start(t.Context(), disable)); !errors.Is(err, db.ErrCommit) {
		t.Fatalf("disable %v", err)
	}
	u.wantRuns(t, false, "ZappaZ")
}

// The database restarts at the commit of a create. The session is stored and started, so the caller gets it.
func TestCreateDatabaseRestart(t *testing.T) {
	for _, enabled := range []bool{true, false} {
		t.Run(fmt.Sprintf("enabled %v", enabled), func(t *testing.T) {
			u := newUpdateFixture(t)
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second) // the wait for a QR code
			defer cancel()
			u.net.restartAtCommit(700 * time.Millisecond)
			got, err := u.svc.Create(ctx, u.admin(), map[string]any{"enabled": enabled, "config": map[string]any{}})
			ids := u.created(t)
			if err != nil || len(ids) != 1 || got.ID != ids[0] || got.Enabled != enabled {
				t.Fatalf("created %+v, %v; stored %v", got, err, ids)
			}
			if u.engine.Loaded(got.ID) != enabled {
				t.Fatalf("loaded %v", !enabled)
			}
		})
	}
}

// The database restarts after the commit: before the engine has read the row of the new runtime, or while it dials.
func TestDatabaseRestartAtLoad(t *testing.T) {
	for _, call := range []string{"create", "enable"} {
		for _, moment := range []string{"after the commit", "during the dial"} {
			t.Run(call+", "+moment, func(t *testing.T) {
				u := newUpdateFixture(t)
				if call == "enable" {
					u.setEnabled(t, false)
				}
				ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second) // the wait for a QR code
				defer cancel()
				if moment == "after the commit" {
					u.commits.set(nil, func() { u.net.restart(0) }) // 0: the next connection works again
				} else {
					u.opener.entered, u.opener.gate = make(chan struct{}, 1), make(chan struct{})
					go func() {
						<-u.opener.entered
						u.net.restart(700 * time.Millisecond)
						close(u.opener.gate)
					}()
				}
				id := u.id
				if call == "create" {
					got, err := u.svc.Create(ctx, u.admin(), map[string]any{"config": map[string]any{}})
					ids := u.created(t)
					if err != nil || len(ids) != 1 || got.ID != ids[0] {
						t.Fatalf("created %+v, %v; stored %v", got, err, ids)
					}
					id = got.ID
				} else if _, err := u.svc.Update(ctx, u.admin(), u.id, enable); err != nil && ctx.Err() == nil {
					t.Fatal(err)
				}
				if !u.engine.Loaded(id) {
					t.Fatal("stored as enabled, not running")
				}
			})
		}
	}
}

// A delete disables the row first. When the answer to that is lost in a restart, the delete fails, but the session
// must not go on running.
func TestRemoveDatabaseRestart(t *testing.T) {
	u := newUpdateFixture(t)
	u.load(t)
	u.commits.onUpdate(func() {
		u.setEnabled(t, false)
		u.net.restart(700 * time.Millisecond)
	})
	if err := u.svc.Remove(t.Context(), u.id); err == nil {
		t.Fatal("the delete did not fail")
	}
	u.wantRuns(t, false, "ZappaZ")
}

// The commit of a create fails, the session is stored and cannot start. Then the caller gets the error.
func TestCreateStoredButNotStarted(t *testing.T) {
	u := newUpdateFixture(t)
	u.opener.err = errors.New("no client")
	u.net.restartAtCommit(time.Millisecond)
	_, err := u.svc.Create(t.Context(), u.admin(), map[string]any{"config": map[string]any{}})
	if ids := u.created(t); !errors.Is(err, db.ErrCommit) || !errors.Is(err, u.opener.err) || len(ids) != 1 {
		t.Fatalf("create %v, stored %v", err, ids)
	}
}

// A connection whose other end is gone gives no answer. One such read must not use up the time for all of them.
func TestReadsHaveLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), storeWait)
		defer cancel()
		reads := 0
		row, err := untilRead(func(ctx context.Context, id string) (wa.Row, error) {
			if reads++; reads == 1 {
				<-ctx.Done()
				return wa.Row{}, ctx.Err()
			}
			return wa.Row{ID: id}, nil
		})(ctx, "s")
		if err != nil || row.ID != "s" || reads != 2 {
			t.Fatalf("row %+v, %v after %d reads", row, err, reads)
		}
	})
}

// A request that the shutdown still waits for ends as usual.
func TestCreateWhileServerStops(t *testing.T) {
	u := newUpdateFixture(t)
	serving, stop := context.WithCancel(t.Context())
	stop()
	u.svc.StopWith(serving)
	// Only the wait for a QR code is cut off.
	err := u.cutOff(t, "after the commit", func(ctx context.Context) error {
		_, err := u.svc.Create(ctx, u.admin(), map[string]any{"config": map[string]any{}})
		return err
	})
	if ids := u.created(t); err != nil || len(ids) != 1 || !u.engine.Loaded(ids[0]) {
		t.Fatalf("create %v, stored %v", err, ids)
	}
}

// WhatsApp does not answer the logout of a disable. The disable gives up on it soon after its request or the server
// has ended, not before, and still cleans up here.
func TestDisableUnlinkLimit(t *testing.T) {
	for _, end := range []string{"after the commit", "during a commit that succeeds", "server stops"} {
		t.Run(end, func(t *testing.T) {
			u := newUpdateFixture(t)
			u.svc.graceWait = 200 * time.Millisecond
			entered := make(chan struct{})
			u.opener.logout = func(ctx context.Context) { close(entered); <-ctx.Done() }
			u.load(t)
			if end != "server stops" {
				start := time.Now()
				_ = u.cutOff(t, end, func(ctx context.Context) error { return <-u.start(ctx, disable) })
				if took := time.Since(start); took < u.svc.graceWait {
					t.Fatalf("no time to unlink the device: %v", took)
				}
			} else {
				serving, stop := context.WithCancel(t.Context())
				defer stop()
				u.svc.StopWith(serving)
				disabled := u.start(t.Context(), disable)
				<-entered
				time.Sleep(2 * u.svc.graceWait)
				if len(disabled) != 0 {
					t.Fatalf("the disable gave up: %v", <-disabled)
				}
				stop()
				if err := wait(t, "disable", disabled); !errors.Is(err, context.Canceled) {
					t.Fatalf("disable %v", err)
				}
			}
			u.wantRuns(t, false, "ZappaZ")
		})
	}
}

// Another tab that reads the session at the event of an update has to find the change, also when the commit fails and
// is stored later.
func TestUpdateEventAfterFailedCommit(t *testing.T) {
	u := newUpdateFixture(t)
	u.load(t)
	var mu sync.Mutex
	var names, owners []string
	stop := events.Default().SubscribeApp(func(inv events.AppInvalidation) {
		if inv.SessionID != u.id {
			return
		}
		name := u.stored(t).Config.ClientConnectionName
		mu.Lock()
		defer mu.Unlock()
		names, owners = append(names, name), append(owners, inv.OwnerID)
	})
	defer stop()
	_ = u.cutOff(t, "during a commit that succeeds", func(ctx context.Context) error { return <-u.start(ctx, rename("Loja")) })
	mu.Lock()
	defer mu.Unlock()
	if !slices.Equal(names, []string{"Loja"}) || owners[0] != u.userID {
		t.Fatalf("names at the events %v, owners %v", names, owners)
	}
}

// An update that comes between the read of the row and its use has to wait, or the older settings would win.
func TestSettingsChangedDuringSettle(t *testing.T) {
	u := newUpdateFixture(t)
	u.load(t)
	var changed <-chan error
	u.commits.set(nil, func() { // the row is read
		changed = u.start(t.Context(), rename("Loja"))
		u.eventually(t, "the change neither ended nor waits", func() bool { return len(changed) == 1 || u.updateUsers() == 2 })
	})
	u.svc.settleAndLog(t.Context(), u.id)
	if err := wait(t, "change", changed); err != nil {
		t.Fatal(err)
	}
	u.wantRuns(t, true, "Loja")
}

// The check after a connect gives up on a row that stays locked, and on a database that is down.
func TestSettleGivesUp(t *testing.T) {
	settle := func(u *updateFixture) <-chan error {
		done := make(chan error, 1)
		go func() { u.svc.settleAndLog(t.Context(), u.id); done <- nil }()
		return done
	}
	t.Run("locked", func(t *testing.T) {
		u := newUpdateFixture(t)
		u.svc.storeWait = 200 * time.Millisecond
		tx, err := u.pool.Begin(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(context.Background()) }()
		if _, err := tx.Exec(t.Context(), `SELECT id FROM wa_sessions WHERE id = $1 FOR UPDATE`, u.id); err != nil {
			t.Fatal(err)
		}
		_ = wait(t, "check", settle(u))
	})
	t.Run("down", func(t *testing.T) {
		u := newUpdateFixture(t)
		u.commits.setFail(true)
		_ = wait(t, "check", settle(u)) // at once, and not after storeWait
	})
}

// The row is gone, as after a delete that failed at its commit.
func TestSettleDeletedSession(t *testing.T) {
	logs := logging.Capture(t)
	u := newUpdateFixture(t)
	u.load(t)
	u.exec(t, `DELETE FROM wa_sessions WHERE id = $1`, u.id)
	u.svc.settleAndLog(t.Context(), u.id)
	if u.engine.Loaded(u.id) || !u.opener.list()[0].closed() || strings.Contains(logs.String(), "match the session runtime") {
		t.Fatalf("loaded %v, logs %s", u.engine.Loaded(u.id), logs.String())
	}
}

// A disable that is stored stops the session even when the database fails right after the commit.
func TestDisableBeforeDatabaseFailure(t *testing.T) {
	u := newUpdateFixture(t)
	u.load(t)
	u.commits.set(nil, func() { u.commits.setFail(true) })
	if err := wait(t, "disable", u.start(t.Context(), disable)); err == nil {
		t.Fatal("the answer needs the database")
	}
	u.wantRuns(t, false, "ZappaZ")
}

// An enable comes when the archive has marked the row and the runtime is still there.
func TestEnableAtTheEndOfArchive(t *testing.T) {
	u := newUpdateFixture(t)
	u.load(t)
	calls := 0
	u.engine.WatchSessions(func(context.Context, string) {}, func(string) {
		if calls++; calls > 1 {
			return
		}
		if err := wait(t, "enable", u.start(t.Context(), enable)); err != nil {
			t.Errorf("enable %v", err)
		}
	})
	if err := u.svc.Archive(t.Context(), u.id); err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("%d unloads", calls)
	}
	u.wantRuns(t, true, "ZappaZ")
}

// An enable comes during a delete that then fails. The session stays, enabled and running.
func TestEnableDuringFailedRemove(t *testing.T) {
	u := newUpdateFixture(t)
	u.load(t)
	u.exec(t, `INSERT INTO wa_conversation_deletions (conversation_id, session_id, jid, history_before, storages)
		VALUES ('gone', $1, '5511888888888@s.whatsapp.net', now(), '{nope}')`, u.id)
	u.engine.WatchSessions(func(context.Context, string) {}, func(string) {
		if err := wait(t, "enable", u.start(t.Context(), enable)); err != nil {
			t.Errorf("enable %v", err)
		}
	})
	var app *apperr.Error
	if err := u.svc.Remove(t.Context(), u.id); !errors.As(err, &app) || app.Code != apperr.CodeStorageUnavailable {
		t.Fatalf("remove %v", err)
	}
	u.wantRuns(t, true, "ZappaZ")
}

// The settings change after a connect has read the row and before it uses it.
func TestSettingsChangedDuringConnect(t *testing.T) {
	u := newUpdateFixture(t)
	store := &hookedStore{Store: wa.NewStore(u.pool)}
	u.useStore(t, store)
	u.opener.err = errDown
	if err := u.engine.Load(t.Context(), u.stored(t)); !errors.Is(err, errDown) {
		t.Fatalf("load %v", err)
	}
	store.after = func() {
		if err := wait(t, "change", u.start(t.Context(), rename("Loja"))); err != nil {
			t.Errorf("change %v", err)
		}
	}
	if _, err := u.svc.Connect(t.Context(), u.id); !errors.Is(err, errDown) {
		t.Fatalf("connect %v", err)
	}
	u.wantRuns(t, true, "Loja")
}

// The session is disabled before an enable loads it, and enabled again before that load takes its runtime back.
func TestEnabledAgainDuringLoad(t *testing.T) {
	u := newUpdateFixture(t)
	store := &hookedStore{Store: wa.NewStore(u.pool)}
	u.useStore(t, store)
	u.opener.err = errDown
	u.setEnabled(t, false)
	u.commits.set(nil, func() { u.setEnabled(t, false) })
	store.after = func() {
		if err := wait(t, "second enable", u.start(t.Context(), enable)); err != nil {
			t.Errorf("second enable %v", err)
		}
	}
	if err := wait(t, "enable", u.start(t.Context(), enable)); !errors.Is(err, errDown) {
		t.Fatalf("enable %v", err)
	}
	u.wantRuns(t, true, "ZappaZ")
}

// hookedStore runs after once, between the first read of a row and the use of it.
type hookedStore struct {
	wa.Store
	after func()
}

func (s *hookedStore) Get(ctx context.Context, id string) (wa.Row, error) {
	row, err := s.Store.Get(ctx, id)
	if hook := s.after; hook != nil {
		s.after = nil
		hook()
	}
	return row, err
}
