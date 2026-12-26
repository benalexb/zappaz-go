package sessions

import (
	"context"
	"sync"
	"testing"

	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
	"github.com/benalexb/zappaz-go/internal/wa"
)

// TestUpdateReconfiguresRunningSession: a config edit on a loaded, enabled session reaches the
// running engine through Reconfigure. It is not reloaded, reconnected or unloaded (§14.10).
func TestUpdateReconfiguresRunningSession(t *testing.T) {
	pool := testdb.New(t)
	user := fixtures.User(t, pool, fixtures.UserOpts{})
	engine := &liveEngine{}
	svc := New(pool, config.MediaStorage{Driver: "fs", Path: t.TempDir()}, 20, engine, nil)
	caller := Caller{UserID: user.ID, Role: "USER"}
	created, err := svc.Create(context.Background(), caller, map[string]any{"config": map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	// The create checks its new runtime against the row, and that applies the same settings again.
	afterCreate := engine.snapshot()

	body := map[string]any{
		"displayName": "Vendas",
		"config":      map[string]any{"ignoreGroups": true, "rejectCalls": true, "markOnlineOnConnect": true, "messageOnCall": "ocupado"},
	}
	if _, err := svc.Update(context.Background(), caller, created.ID, body); err != nil {
		t.Fatal(err)
	}
	got := engine.snapshot()
	calls := got.reconfigured[len(afterCreate.reconfigured):]
	if len(calls) != 1 {
		t.Fatalf("reconfigure calls %d", len(calls))
	}
	call := calls[0]
	if call.id != created.ID || call.name != "Vendas" {
		t.Fatalf("reconfigure %s %q", call.id, call.name)
	}
	cfg := call.cfg
	if !cfg.IgnoreGroups || !cfg.RejectCalls || !cfg.MarkOnlineOnConnect || cfg.MessageOnCall != "ocupado" {
		t.Fatalf("config %+v", cfg)
	}
	if got.loads != afterCreate.loads || got.connects != 0 || got.unloads != 0 {
		t.Fatalf("loads %d (after create %d) connects %d unloads %d", got.loads, afterCreate.loads, got.connects, got.unloads)
	}

	// A partial edit keeps the stored values it does not name.
	if _, err := svc.Update(context.Background(), caller, created.ID, map[string]any{"config": map[string]any{"rejectCalls": false}}); err != nil {
		t.Fatal(err)
	}
	calls = engine.snapshot().reconfigured[len(afterCreate.reconfigured):]
	if len(calls) != 2 {
		t.Fatalf("reconfigure calls %d", len(calls))
	}
	cfg = calls[1].cfg
	if !cfg.IgnoreGroups || cfg.RejectCalls || !cfg.MarkOnlineOnConnect || cfg.MessageOnCall != "ocupado" {
		t.Fatalf("partial config %+v", cfg)
	}
}

type reconfigureCall struct {
	id, name string
	cfg      wa.Config
}

type liveCalls struct {
	loads, connects, unloads int
	reconfigured             []reconfigureCall
}

// liveEngine reports every session as loaded and open.
type liveEngine struct {
	quotaEngine
	mu    sync.Mutex
	calls liveCalls
}

func (e *liveEngine) Load(context.Context, wa.Row) error {
	e.mu.Lock()
	e.calls.loads++
	e.mu.Unlock()
	return nil
}

func (e *liveEngine) Connect(context.Context, string) error {
	e.mu.Lock()
	e.calls.connects++
	e.mu.Unlock()
	return nil
}

func (e *liveEngine) Unload(context.Context, string, wa.UnloadMode) error {
	e.mu.Lock()
	e.calls.unloads++
	e.mu.Unlock()
	return nil
}

func (e *liveEngine) Reconfigure(id string, cfg wa.Config, name string) {
	e.mu.Lock()
	e.calls.reconfigured = append(e.calls.reconfigured, reconfigureCall{id: id, name: name, cfg: cfg})
	e.mu.Unlock()
}

func (e *liveEngine) Status(string) (string, bool) { return "open", true }
func (e *liveEngine) Enabled(string) bool          { return true }
func (e *liveEngine) IsConnected(string) bool      { return true }

func (e *liveEngine) snapshot() liveCalls {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := e.calls
	out.reconfigured = append([]reconfigureCall(nil), e.calls.reconfigured...)
	return out
}
