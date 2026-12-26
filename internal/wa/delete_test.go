package wa

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/types/events"
)

// guardClient fails the test when two operations use the client at once, or when it is logged out, disconnected or
// deleted a second time.
type guardClient struct {
	*fakeClient
	t       *testing.T
	guardMu sync.Mutex
	running []string
	used    map[string]int
	hold    string // the call that blocks until gate closes, the first time
	held    chan struct{}
	gate    chan struct{}
}

func (c *guardClient) use(name string, call func()) {
	c.guardMu.Lock()
	if len(c.running) != 0 {
		c.t.Errorf("%s during %v", name, c.running)
	}
	c.running = append(c.running, name)
	if c.used[name]++; c.used[name] == 2 {
		c.t.Errorf("a second %s", name)
	}
	wait := c.hold == name
	if wait {
		c.hold = ""
	}
	c.guardMu.Unlock()
	if wait {
		close(c.held)
		<-c.gate
	}
	call()
	c.guardMu.Lock()
	c.running = slices.DeleteFunc(c.running, func(other string) bool { return other == name })
	c.guardMu.Unlock()
}

func (c *guardClient) Logout(ctx context.Context) (err error) {
	c.use("Logout", func() { err = c.fakeClient.Logout(ctx) })
	return err
}

func (c *guardClient) Delete(ctx context.Context) (err error) {
	c.use("Delete", func() { err = c.fakeClient.Delete(ctx) })
	return err
}

func (c *guardClient) Disconnect() { c.use("Disconnect", c.fakeClient.Disconnect) }

func (c *guardClient) wantUsed(t *testing.T, logouts int) {
	t.Helper()
	c.guardMu.Lock()
	defer c.guardMu.Unlock()
	if c.used["Logout"] != logouts || c.used["Disconnect"] != 1 || c.used["Delete"] != 1 {
		t.Errorf("client used %v, want %d logouts", c.used, logouts)
	}
}

// newGuarded is a connected session whose client blocks in the first call named hold.
func newGuarded(t *testing.T, hold string) (*archiveCase, *guardClient) {
	t.Helper()
	a := newArchive(t)
	c := &guardClient{fakeClient: a.cli, t: t, used: map[string]int{}, hold: hold, held: make(chan struct{}), gate: make(chan struct{})}
	a.opener.queue(c)
	a.connect(t)
	return a, c
}

func (a *archiveCase) remove(ctx context.Context) error { return a.unload(ctx, UnloadDelete) }

// sessionEnds are the operations that use up the client of a session. An archive that cannot delete the login reports it.
var sessionEnds = map[string]func(*archiveCase) error{
	"logout":  func(a *archiveCase) error { return a.eng.Logout(context.Background(), "s") },
	"disable": func(a *archiveCase) error { return a.unload(context.Background(), UnloadDisable) },
	"archive": func(a *archiveCase) error { return a.archive(context.Background()) },
	"delete":  func(a *archiveCase) error { return a.remove(context.Background()) },
	"remote logout": func(a *archiveCase) error {
		a.cli.emit(&events.LoggedOut{Reason: events.ConnectFailureLoggedOut})
		return nil
	},
	"ban": func(a *archiveCase) error {
		a.cli.emit(&events.TemporaryBan{Code: events.TempBanBlockedByUsers, Expire: time.Hour})
		return nil
	},
}

func ended(t *testing.T) context.Context {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	return ctx
}

// wantBlocked checks that a call waits. result gets its error back.
func wantBlocked(t *testing.T, name string, result chan error) {
	t.Helper()
	select {
	case err := <-result:
		t.Errorf("the %s did not wait: %v", name, err)
		result <- err
	case <-time.After(50 * time.Millisecond):
	}
}

func wantEnd(t *testing.T, name string, result <-chan error) error {
	t.Helper()
	select {
	case err := <-result:
		return err
	case <-time.After(5 * time.Second):
		t.Fatalf("the %s still waits", name)
		return nil
	}
}

// A delete waits for the operation that already uses the client, even when its own request has ended. It then deletes
// the login that the other one could not delete.
func TestDeleteDuringOther(t *testing.T) {
	t.Parallel()
	for name, end := range sessionEnds {
		unlinks := 1
		stages := []string{"Logout", "Delete"}
		if name == "remote logout" || name == "ban" { // WhatsApp or the ban has already unlinked the device
			unlinks, stages = 0, stages[1:]
		}
		for _, stage := range stages {
			for _, canceled := range []bool{false, true} {
				for _, failing := range []bool{false, true} {
					t.Run(fmt.Sprintf("%s in %s, canceled %v, failing %v", name, stage, canceled, failing), func(t *testing.T) {
						t.Parallel()
						a, c := newGuarded(t, stage)
						if failing {
							a.cli.deleteErr = errors.New("database down")
						}
						ctx := t.Context()
						if canceled {
							ctx = ended(t)
						}
						first, deleted := make(chan error, 1), make(chan error, 1)
						go func() { first <- end(a) }()
						<-c.held
						go func() { deleted <- a.remove(ctx) }()
						wantBlocked(t, "delete", deleted)
						close(c.gate)
						if err := wantEnd(t, name, first); err != nil && (name != "archive" || !errors.Is(err, a.cli.deleteErr)) {
							t.Errorf("%s: %v", name, err)
						}
						if err := wantEnd(t, "delete", deleted); err != nil || a.eng.Loaded("s") {
							t.Errorf("delete %v loaded %v", err, a.eng.Loaded("s"))
						}
						c.wantUsed(t, unlinks)
						if got := a.devices.list(); slices.Contains(got, "device") != failing {
							t.Errorf("deleted devices %v", got)
						}
						if !failing {
							a.wantClosedRow(t, "")
						}
					})
				}
			}
		}
	}
}

// An operation that starts during a delete waits for it, and then finds the session gone.
func TestOtherDuringDelete(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"logout", "disable", "archive"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a, c := newGuarded(t, "Logout")
			deleted, other := make(chan error, 1), make(chan error, 1)
			go func() { deleted <- a.remove(context.Background()) }()
			<-c.held
			go func() { other <- sessionEnds[name](a) }()
			wantBlocked(t, name, other)
			close(c.gate)
			if err := errors.Join(wantEnd(t, "delete", deleted), wantEnd(t, name, other)); err != nil {
				t.Error(err)
			}
			if a.eng.Loaded("s") {
				t.Error("still loaded")
			}
			c.wantUsed(t, 1)
			a.wantClosedRow(t, "")
		})
	}
}

// An event handler can pass the check for a running logout just before the delete starts. It must leave the client to
// the delete, which waits for it.
func TestHandlerDuringDelete(t *testing.T) {
	t.Parallel()
	for name, evt := range map[string]any{
		"remote logout": &events.LoggedOut{Reason: events.ConnectFailureLoggedOut},
		"ban":           &events.TemporaryBan{Code: events.TempBanBlockedByUsers, Expire: time.Hour},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a, c := newGuarded(t, "Logout")
			rt := a.eng.runtime("s")
			// As in handle, up to the dispatch.
			rt.mu.Lock()
			gen, bg := rt.gen, rt.bg
			rt.pending.Add(1)
			rt.mu.Unlock()
			release := sync.OnceFunc(rt.pending.Done)
			deleted, handled := make(chan error, 1), make(chan error, 1)
			go func() { deleted <- a.remove(context.Background()) }()
			<-c.held
			go func() {
				defer release()
				rt.dispatch(context.WithValue(bg, releaseKey{}, release), gen, evt)
				handled <- nil
			}()
			if name == "ban" { // it has nothing left to do
				_ = wantEnd(t, name, handled)
				handled <- nil
			}
			wantBlocked(t, "delete", deleted)
			close(c.gate)
			if err := errors.Join(wantEnd(t, "delete", deleted), wantEnd(t, name, handled)); err != nil || a.eng.Loaded("s") {
				t.Errorf("%v, loaded %v", err, a.eng.Loaded("s"))
			}
			c.wantUsed(t, 1)
			a.wantClosedRow(t, "")
		})
	}
}

// Every operation at once. The race detector and the client check them.
func TestConcurrentEnds(t *testing.T) {
	t.Parallel()
	for range 200 {
		a, c := newGuarded(t, "")
		var wg sync.WaitGroup
		for _, end := range sessionEnds {
			wg.Go(func() { _ = end(a) })
		}
		wg.Go(func() { _ = a.remove(ended(t)) })
		wg.Wait()
		// sessions unloads a second time, after it deleted the row. An archive can have added a runtime since the first.
		if err := a.remove(t.Context()); err != nil || a.eng.Loaded("s") {
			t.Fatalf("delete %v loaded %v", err, a.eng.Loaded("s"))
		}
		c.guardMu.Lock()
		if c.used["Disconnect"] != 1 || c.used["Delete"] != 1 {
			t.Errorf("client used %v", c.used)
		}
		c.guardMu.Unlock()
		if t.Failed() {
			return
		}
	}
}

// The row no longer names a login that a logout could not delete. When the delete cannot delete it either, the row
// names it again, so that the delete can be repeated.
func TestDeleteNamesLoginLeftByLogout(t *testing.T) {
	t.Parallel()
	a := newArchive(t)
	a.connect(t)
	a.cli.deleteErr = errors.New("database down")
	if err := a.eng.Logout(t.Context(), "s"); err != nil {
		t.Fatal(err)
	}
	a.wantClosedRow(t, "")
	a.devices.fail(errors.New("still down"))
	if err := a.remove(t.Context()); err != nil || a.eng.Loaded("s") {
		t.Fatalf("delete %v loaded %v", err, a.eng.Loaded("s"))
	}
	a.wantClosedRow(t, "device")
	a.devices.fail(nil)
	if err := a.remove(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := a.devices.list(); !slices.Equal(got, []string{"device"}) {
		t.Fatalf("deleted %v", got)
	}
}

// replaceWhileDeleteWaits lets another operation remove the runtime while a delete waits for it. The test holds that
// operation itself, so the order is fixed.
func replaceWhileDeleteWaits(t *testing.T, replace func(a *archiveCase)) (*archiveCase, error) {
	t.Helper()
	a := newArchive(t)
	a.connect(t)
	rt := a.eng.runtime("s")
	op, mine := rt.claimLogout()
	if !mine {
		t.Fatal("busy")
	}
	deleted := make(chan error, 1)
	go func() { deleted <- a.eng.Unload(context.Background(), "s", UnloadDelete) }()
	select {
	case err := <-deleted:
		t.Fatalf("did not wait: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	// The other operation removes the runtime. The row is closed and still names the device.
	a.store.mu.Lock()
	row := a.store.rows["s"]
	row.Status = "close"
	a.store.rows["s"] = row
	a.store.mu.Unlock()
	a.eng.drop(rt)
	replace(a)
	rt.finishLogout(op, nil)
	select {
	case err := <-deleted:
		return a, err
	case <-time.After(5 * time.Second):
		t.Fatal("still waits")
		return nil, nil
	}
}

// The delete takes the runtime that replaced the removed one as well.
func TestDeleteAlsoTakesTheReplacement(t *testing.T) {
	t.Parallel()
	fresh := newFake(true)
	a, err := replaceWhileDeleteWaits(t, func(a *archiveCase) {
		a.opener.queue(fresh)
		if err := a.eng.Connect(context.Background(), "s"); err != nil {
			t.Error(err)
		}
	})
	if err != nil || a.eng.Loaded("s") || !fresh.deleted() || fresh.disconnects() == 0 {
		t.Errorf("err %v loaded %v deleted %v disconnects %d", err, a.eng.Loaded("s"), fresh.deleted(), fresh.disconnects())
	}
}

// When no runtime is left, the delete takes the login that the row still names.
func TestDeleteTakesTheLoginOfTheRow(t *testing.T) {
	t.Parallel()
	a, err := replaceWhileDeleteWaits(t, func(*archiveCase) {})
	if got := a.devices.list(); err != nil || len(got) != 1 || got[0] != "device" {
		t.Errorf("err %v deleted %v", err, got)
	}
}
