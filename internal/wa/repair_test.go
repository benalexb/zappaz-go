package wa

import (
	"errors"
	"testing"

	"go.mau.fi/whatsmeow/types/events"
)

// The connection is open, but the write that says so failed, or an older server wrote close after it.
func TestRepairStatus(t *testing.T) {
	t.Parallel()
	b := newBoot(t, 2)
	b.release()
	b.start(t)
	b.turnsOver(t)
	down := errors.New("database down")
	b.store.fail(down)
	b.client("s0").emit(&events.Connected{})
	b.store.fail(nil)
	b.client("s1").emit(&events.Connected{})
	b.closeRow("s1")
	disabled := b.store.put(Row{ID: "off", Status: "open"})

	b.store.fail(down)
	if err := b.eng.RepairStatus(t.Context()); !errors.Is(err, down) {
		t.Fatalf("repair %v", err)
	}
	b.store.fail(nil)
	if err := b.eng.RepairStatus(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"s0", "s1"} {
		if row, _ := b.store.Get(t.Context(), id); row.Status != "open" || row.DeviceJID != "device-"+id {
			t.Fatalf("%s is stored as %+v", id, row)
		}
	}
	if row, _ := b.store.Get(t.Context(), "off"); row != disabled {
		t.Fatalf("a session without a runtime changed to %+v", row)
	}
}

// whatsmeow connects again while the drop is still being handled. The session must not go back to connecting: no event
// would come to correct that, and a connect does nothing for a session that is connecting.
func TestReconnectDuringDisconnected(t *testing.T) {
	t.Parallel()
	b := newBoot(t, 1)
	b.release()
	b.start(t)
	b.turnsOver(t)
	cli := b.client("s0")
	cli.emit(&events.Connected{})
	again := false
	b.fwd.on = func() {
		if !again {
			again = true
			cli.emit(&events.Connected{})
		}
	}
	cli.emit(&events.Disconnected{})
	if status, _ := b.eng.Status("s0"); status != "open" {
		t.Fatalf("status %s", status)
	}
	if row, _ := b.store.Get(t.Context(), "s0"); row.Status != "open" {
		t.Fatalf("stored as %s", row.Status)
	}
}

// A final close arrives while the drop is still being handled. Nothing connects after it, so connecting would stay for
// good, and a connect does nothing for a session that is connecting.
func TestFinalCloseDuringDisconnected(t *testing.T) {
	t.Parallel()
	for name, final := range map[string]any{
		"stream replaced": &events.StreamReplaced{},
		"connect failure": &events.ConnectFailure{Reason: events.ConnectFailureServiceUnavailable},
		"client outdated": &events.ClientOutdated{},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := newBoot(t, 1)
			b.release()
			b.start(t)
			b.turnsOver(t)
			cli := b.client("s0")
			cli.emit(&events.Connected{})
			done := false
			b.fwd.on = func() {
				if !done {
					done = true
					cli.emit(final)
				}
			}
			cli.emit(&events.Disconnected{})
			if status, _ := b.eng.Status("s0"); status != "close" {
				t.Fatalf("status %s", status)
			}
			if row, _ := b.store.Get(t.Context(), "s0"); row.Status != "close" {
				t.Fatalf("stored as %s", row.Status)
			}
		})
	}
}
