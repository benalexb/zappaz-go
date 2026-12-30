package sessions

import (
	"context"
	"errors"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/wa"
)

// The caller gives up while the session is connecting. The session stays, disabled and closed, and cannot connect. A
// second delete finishes.
func TestRemoveCanceledWhileConnecting(t *testing.T) {
	a := newArchiveFixture(t)
	opener := &heldOpener{entered: make(chan struct{}), gate: make(chan struct{})}
	a.serve(t, opener)
	connected := make(chan error, 1)
	go func() { connected <- a.engine.Connect(context.Background(), a.id) }()
	<-opener.entered
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	removed := make(chan error, 1)
	go func() { removed <- a.svc.Remove(ctx, a.id) }()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
		if _, enabled, _, _ := a.row(t); !enabled {
			break
		}
		if time.Now().After(deadline) {
			t.Error("the row was not disabled before the wait for the connect")
			break
		}
	}
	cancel()
	err := <-removed
	close(opener.gate)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("remove %v", err)
	}
	if err := <-connected; !errors.Is(err, errDown) {
		t.Fatalf("connect %v", err)
	}
	a.wantOff(t)
	a.wantNoConnect(t, opener)
	a.wantRemoved(t)
}

// The caller gives up while the row is being disabled. The row is still disabled.
func TestRemoveCanceledWhileDisabling(t *testing.T) {
	a := newArchiveFixture(t)
	tx, err := a.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	if _, err := tx.Exec(t.Context(), `SELECT id FROM wa_sessions WHERE id = $1 FOR UPDATE`, a.id); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	removed := make(chan error, 1)
	go func() { removed <- a.svc.Remove(ctx, a.id) }()
	for deadline := time.Now().Add(10 * time.Second); a.lockWaits(t) == 0; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the delete does not wait for the row")
		}
	}
	cancel()
	time.Sleep(50 * time.Millisecond) // a write that ends with the request has ended now
	if err := tx.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-removed; !errors.Is(err, context.Canceled) {
		t.Fatalf("remove %v", err)
	}
	if _, enabled, _, _ := a.row(t); enabled {
		t.Fatal("the session is still enabled")
	}
}

func (a *archiveFixture) lockWaits(t *testing.T) (n int) {
	t.Helper()
	if err := a.pool.QueryRow(t.Context(), `SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// An enable that comes after the unload, while the row still exists, must not leave a runtime for the deleted session.
func TestEnableDuringRemove(t *testing.T) {
	a := newArchiveFixture(t)
	a.engine.Stop(context.Background())
	devices := &hookedDevices{archiveDevices: a.devices}
	a.engine = wa.NewWith(wa.Deps{Store: wa.NewStore(a.pool), Devices: devices, Opener: &heldOpener{}, Sink: a.sink})
	t.Cleanup(func() { a.engine.Stop(context.Background()) })
	a.svc = New(a.pool, a.media, 20, a.engine, a.clean)
	enabled := false
	devices.onDelete = func() {
		if enabled {
			return
		}
		enabled = true
		if _, err := a.svc.Update(t.Context(), Caller{UserID: a.userID, Role: "ADMIN"}, a.id, map[string]any{"enabled": true}); !errors.Is(err, errDown) {
			t.Errorf("enable %v", err)
		}
		if !a.engine.Loaded(a.id) {
			t.Error("the enable did not load the session")
		}
	}
	if err := a.svc.Remove(t.Context(), a.id); err != nil {
		t.Fatal(err)
	}
	if !enabled || a.engine.Loaded(a.id) {
		t.Fatalf("enabled %v loaded %v", enabled, a.engine.Loaded(a.id))
	}
}

// hookedDevices runs onDelete before it deletes a device.
type hookedDevices struct {
	*archiveDevices
	onDelete func()
}

func (d *hookedDevices) Delete(ctx context.Context, id string) error {
	d.onDelete()
	return d.archiveDevices.Delete(ctx, id)
}

// A connect that comes when the runtime has just gone must not open a client for the deleted session.
func TestConnectDuringRemove(t *testing.T) {
	a := newArchiveFixture(t)
	opener := &heldOpener{}
	a.serve(t, opener)
	a.loadRefused(t)
	opener.opens.Store(0)
	var connect error
	a.engine.WatchSessions(func(context.Context, string) {}, func(id string) { connect = a.engine.Connect(context.Background(), id) })
	if err := a.svc.Remove(t.Context(), a.id); err != nil {
		t.Fatal(err)
	}
	var app *apperr.Error
	if !errors.As(connect, &app) || app.Code != apperr.CodeSessionNotEnabled || opener.opens.Load() != 0 || a.engine.Loaded(a.id) {
		t.Fatalf("connect %v, %d clients, loaded %v", connect, opener.opens.Load(), a.engine.Loaded(a.id))
	}
}

// After a storage failure the session is logged out and off, and the delete can be repeated.
func TestRemoveCleanupFailure(t *testing.T) {
	a := newArchiveFixture(t)
	opener := &heldOpener{}
	a.serve(t, opener)
	a.loadRefused(t)
	a.exec(t, `INSERT INTO wa_conversation_deletions (conversation_id, session_id, jid, history_before, storages)
		VALUES ('gone', $1, '5511888888888@s.whatsapp.net', now(), '{nope}')`, a.id)
	for range 2 {
		var app *apperr.Error
		if err := a.svc.Remove(t.Context(), a.id); !errors.As(err, &app) || app.Code != apperr.CodeStorageUnavailable {
			t.Fatalf("remove %v", err)
		}
		a.wantOff(t)
		a.wantNoConnect(t, opener)
	}
	a.exec(t, `DELETE FROM wa_conversation_deletions WHERE session_id = $1`, a.id)
	a.wantRemoved(t)
}

// Two deletes at once both end. The second one can find that the row is already gone.
func TestConcurrentRemoves(t *testing.T) {
	a := newArchiveFixture(t)
	a.loadRefused(t)
	removed := make(chan error, 2)
	for range 2 {
		go func() { removed <- a.svc.Remove(context.Background(), a.id) }()
	}
	succeeded := 0
	for range 2 {
		err := <-removed
		var app *apperr.Error
		if err == nil {
			succeeded++
		} else if !errors.As(err, &app) || app.Code != apperr.CodeSessionNotFound {
			t.Errorf("remove %v", err)
		}
	}
	if succeeded == 0 || a.engine.Loaded(a.id) || a.count(t, "wa_messages") != 0 {
		t.Fatalf("%d deletes succeeded, loaded %v", succeeded, a.engine.Loaded(a.id))
	}
	if _, found, err := a.svc.Owner(t.Context(), a.id); err != nil || found {
		t.Fatalf("row left %v, %v", found, err)
	}
}

// The process ended after the row was disabled. The session has no runtime after the restart, and its login is still
// stored.
func TestRemoveAfterRestart(t *testing.T) {
	a := newArchiveFixture(t)
	a.exec(t, `UPDATE wa_sessions SET enabled = false WHERE id = $1`, a.id)
	a.restart(t)
	a.wantRemoved(t)
}

// serve replaces the engine with one that opens clients through opener.
func (a *archiveFixture) serve(t *testing.T, opener wa.Opener) {
	t.Helper()
	a.engine.Stop(context.Background())
	a.engine = wa.NewWith(wa.Deps{Store: wa.NewStore(a.pool), Devices: a.devices, Opener: opener, Sink: a.sink})
	engine := a.engine
	t.Cleanup(func() { engine.Stop(context.Background()) })
	a.svc = New(a.pool, a.media, 20, a.engine, a.clean)
}

// wantOff expects a session that was logged out and disabled but not deleted.
func (a *archiveFixture) wantOff(t *testing.T) {
	t.Helper()
	archived, enabled, status, device := a.row(t)
	if archived || enabled || status != "close" || device != nil || a.engine.Loaded(a.id) {
		t.Fatalf("archived %v enabled %v status %s device linked %v loaded %v", archived, enabled, status, device != nil, a.engine.Loaded(a.id))
	}
}

func (a *archiveFixture) wantNoConnect(t *testing.T, opener *heldOpener) {
	t.Helper()
	before := opener.opens.Load()
	_, err := a.svc.Connect(t.Context(), a.id)
	var app *apperr.Error
	if !errors.As(err, &app) || app.Code != apperr.CodeSessionNotEnabled || opener.opens.Load() != before {
		t.Fatalf("connect %v", err)
	}
}

// wantRemoved deletes the session and expects nothing to be left of it.
func (a *archiveFixture) wantRemoved(t *testing.T) {
	t.Helper()
	if err := a.svc.Remove(t.Context(), a.id); err != nil {
		t.Fatal(err)
	}
	var rows int
	if err := a.pool.QueryRow(t.Context(), `SELECT count(*) FROM wa_sessions WHERE id = $1`, a.id).Scan(&rows); err != nil {
		t.Fatal(err)
	}
	if rows != 0 {
		t.Fatal("the session is still stored")
	}
	a.wantCleared(t)
	if got := a.devices.list(); !slices.Equal(got, []string{archiveDevice}) {
		t.Fatalf("deleted devices %v", got)
	}
}

// heldOpener fails like downOpener. With a gate, it waits for it first.
type heldOpener struct {
	entered, gate chan struct{}
	opens         atomic.Int32
}

func (o *heldOpener) Open(context.Context, string, string, func() (string, bool), func(error) bool) (wa.Client, string, error) {
	o.opens.Add(1)
	if o.gate != nil {
		close(o.entered)
		<-o.gate
	}
	return nil, "", errDown
}
