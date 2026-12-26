package wa

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

func TestEngineWebhookRuntime(t *testing.T) {
	e := NewWith(Deps{})
	if e.Loaded("s") || e.Enabled("s") {
		t.Fatal("missing runtime looked loaded")
	}
	status, jid := e.Snapshot("s")
	if status != "" || jid != nil {
		t.Fatalf("snapshot %q %#v", status, jid)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 150*time.Millisecond)
	defer cancel()
	if _, ok := e.WaitJID(ctx, "s"); ok {
		t.Fatal("missing runtime returned a jid")
	}

	e.add(Row{ID: "s", Enabled: true, Status: "open", JID: "5511999999999@s.whatsapp.net"})
	if !e.Loaded("s") || !e.Enabled("s") {
		t.Fatal("open runtime")
	}
	status, jid = e.Snapshot("s")
	if status != "open" || jid == nil || *jid != "5511999999999@s.whatsapp.net" {
		t.Fatalf("snapshot %q %#v", status, jid)
	}
	e.add(Row{ID: "s", Enabled: false})
	if !e.Loaded("s") || e.Enabled("s") {
		t.Fatal("disabled runtime")
	}
}

func TestEngineWaitJID(t *testing.T) {
	e := NewWith(Deps{})
	e.add(Row{ID: "s", Enabled: true, Status: "open"})
	go func() {
		time.Sleep(300 * time.Millisecond)
		rt := e.runtime("s")
		rt.mu.Lock()
		rt.jid = "5511999999999@s.whatsapp.net"
		rt.mu.Unlock()
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()
	got, ok := e.WaitJID(ctx, "s")
	if !ok || got != "5511999999999@s.whatsapp.net" {
		t.Fatalf("jid %q ok %v", got, ok)
	}
}

func TestEngineSessionWatch(t *testing.T) {
	e := NewWith(Deps{})
	var loads atomic.Int32
	var unloads atomic.Int32
	e.WatchSessions(func(context.Context, string) { loads.Add(1) }, func(string) { unloads.Add(1) })
	rt := e.add(Row{ID: "s", Enabled: true})
	rt.loadWebhooks(t.Context())
	e.drop(rt)
	e.drop(rt)
	if loads.Load() != 1 || unloads.Load() != 1 {
		t.Fatalf("loads %d unloads %d", loads.Load(), unloads.Load())
	}
	if e.Loaded("s") {
		t.Fatal("runtime remained")
	}
	// A dial can claim the runtime just before it is dropped, and get here after that.
	rt = e.add(Row{ID: "s", Enabled: true})
	e.drop(rt)
	rt.loadWebhooks(t.Context())
	if loads.Load() != 1 {
		t.Fatalf("a dropped runtime loaded webhooks: %d loads", loads.Load())
	}
}
