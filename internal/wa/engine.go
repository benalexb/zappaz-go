package wa

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
)

// Engine owns one runtime per enabled session.
type Engine struct {
	mu       sync.RWMutex
	runtimes map[string]*Runtime
	store    Store
	devices  Devices
	opener   Opener
	sink     MessageSink
	forward  Forwarder
	onLoad   func(context.Context, string)
	onUnload func(string)
	ctx      context.Context
	cancel   context.CancelFunc
	stopping bool
}

// NewWith builds an engine from replaceable edges. Tests and Open use it.
func NewWith(deps Deps) *Engine {
	if deps.Forward == nil {
		deps.Forward = logForwarder{}
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Engine{
		runtimes: map[string]*Runtime{},
		store:    deps.Store,
		devices:  deps.Devices,
		opener:   deps.Opener,
		sink:     deps.Sink,
		forward:  deps.Forward,
		ctx:      ctx,
		cancel:   cancel,
	}
}

// Start removes orphan devices, then connects enabled sessions with at most four in flight.
func (e *Engine) Start(ctx context.Context) error {
	if err := e.deleteOrphans(ctx); err != nil {
		return err
	}
	rows, err := e.store.Active(ctx)
	if err != nil {
		return err
	}
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for _, row := range rows {
		if !row.Enabled {
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(row Row) {
			defer wg.Done()
			defer func() { <-sem }()
			rt := e.add(row)
			e.sessionLoaded(e.ctx, row.ID)
			if err := rt.beginConnect(e.ctx); err != nil {
				slog.Error("connect session", "sessionId", row.ID, "err", err)
			}
		}(row)
	}
	wg.Wait()
	slog.Info(fmt.Sprintf("Loaded %d whatsapp session(s)", len(rows)))
	return nil
}

// Stop disconnects every client and waits up to 10s for handler work. It never logs a device out.
func (e *Engine) Stop(ctx context.Context) {
	e.mu.Lock()
	e.stopping = true
	rts := make([]*Runtime, 0, len(e.runtimes))
	clients := make([]Client, 0, len(e.runtimes))
	for _, rt := range e.runtimes {
		rt.mu.Lock()
		rt.stopping = true
		if rt.client != nil {
			clients = append(clients, rt.client)
		}
		rt.mu.Unlock()
		rts = append(rts, rt)
	}
	e.mu.Unlock()
	e.cancel()
	for _, cli := range clients {
		cli.Disconnect()
	}
	wait, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	for _, rt := range rts {
		done := make(chan struct{})
		go func(rt *Runtime) {
			rt.pending.Wait()
			close(done)
		}(rt)
		select {
		case <-done:
		case <-wait.Done():
			return
		}
	}
}

// Load starts an enabled session. A disabled row gets no runtime.
func (e *Engine) Load(ctx context.Context, row Row) error {
	if !row.Enabled {
		return nil
	}
	rt := e.add(row)
	e.sessionLoaded(ctx, row.ID)
	return rt.beginConnect(ctx)
}

// SetForwarder installs the webhook forwarder. Call it before Start.
func (e *Engine) SetForwarder(f Forwarder) {
	if f == nil {
		return
	}
	e.mu.Lock()
	e.forward = f
	e.mu.Unlock()
}

// WatchSessions runs onLoad after a session runtime is added and onUnload after it is removed.
// Webhook workers follow that lifetime. onLoad must not call back into the engine.
func (e *Engine) WatchSessions(onLoad func(context.Context, string), onUnload func(string)) {
	e.mu.Lock()
	e.onLoad = onLoad
	e.onUnload = onUnload
	e.mu.Unlock()
}

// Loaded reports a runtime, including one whose session row is disabled.
func (e *Engine) Loaded(id string) bool { return e.runtime(id) != nil }

// Enabled is false when the runtime is missing or the session is disabled.
func (e *Engine) Enabled(id string) bool {
	rt := e.runtime(id)
	if rt == nil {
		return false
	}
	return rt.enabledNow()
}

// Snapshot is the status and user JID at this moment. An unknown session has an empty status.
func (e *Engine) Snapshot(id string) (string, *string) {
	rt := e.runtime(id)
	if rt == nil {
		return "", nil
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.jid == "" {
		return rt.status, nil
	}
	jid := rt.jid
	return rt.status, &jid
}

// WaitJID polls every 500ms until the user JID is set or ctx ends.
func (e *Engine) WaitJID(ctx context.Context, id string) (string, bool) {
	if jid, ok := e.currentJID(id); ok {
		return jid, true
	}
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return "", false
		case <-ticker.C:
			if jid, ok := e.currentJID(id); ok {
				return jid, true
			}
		}
	}
}

func (e *Engine) currentJID(id string) (string, bool) {
	_, jid := e.Snapshot(id)
	if jid == nil || *jid == "" {
		return "", false
	}
	return *jid, true
}

func (e *Engine) sessionLoaded(ctx context.Context, id string) {
	e.mu.RLock()
	fn := e.onLoad
	e.mu.RUnlock()
	if fn == nil {
		return
	}
	fn(ctx, id)
}

// WaitForQR returns when a QR exists or the session is open. The maximum wait is max.
func (e *Engine) WaitForQR(ctx context.Context, id string, max time.Duration) *string {
	ctx, cancel := context.WithTimeout(ctx, max)
	defer cancel()
	rt := e.runtime(id)
	if rt == nil {
		return nil
	}
	for {
		b64, open, ch := rt.qrSnapshot()
		if b64 != nil || open {
			return b64
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ch:
		}
	}
}

// Logout unlinks the device and clears the session's chat rows.
func (e *Engine) Logout(ctx context.Context, id string) error {
	rt := e.runtime(id)
	if rt == nil {
		return apperr.New(http.StatusBadRequest, apperr.CodeSessionNotFound, "Session not found")
	}
	return rt.beginLogout(ctx, false)
}

// Unload applies Disable or Delete. Archive has its own method.
func (e *Engine) Unload(ctx context.Context, id string, mode UnloadMode) error {
	rt := e.runtime(id)
	if rt == nil {
		return nil
	}
	switch mode {
	case UnloadDisable:
		err := rt.beginLogout(ctx, false)
		e.remove(id)
		return err
	case UnloadDelete:
		rt.mu.Lock()
		rt.marked = true
		rt.mu.Unlock()
		if err := rt.waitDial(ctx); err != nil {
			slog.Warn("delete session while connecting", "sessionId", id, "err", err)
		}
		rt.mu.Lock()
		cli := rt.client
		status := rt.status
		rt.mu.Unlock()
		if cli != nil && status != "close" {
			if err := cli.Logout(ctx); err != nil {
				slog.Warn("Remote logout failed during session deletion", "sessionId", id, "err", err)
			}
		}
		if cli != nil {
			cli.Disconnect()
		}
		rt.mu.Lock()
		rt.client = nil
		rt.gen++
		rt.mu.Unlock()
		if rt.cancel != nil {
			rt.cancel()
		}
		rt.pending.Wait()
		if cli != nil {
			if err := cli.Delete(context.WithoutCancel(ctx)); err != nil {
				slog.Warn("delete whatsapp device", "sessionId", id, "err", err)
			}
		}
		e.remove(id)
		return nil
	default:
		return nil
	}
}

// Archive logs the device out, clears the login and the chat data, calls mark to archive the row, and drops the
// runtime. An error means that something is still here or that the row was not marked, and the call can be repeated.
// It works on a session without a runtime too: a disabled one can hold data that an earlier cleanup left.
func (e *Engine) Archive(ctx context.Context, id string, mark func(context.Context) error) error {
	for {
		rt := e.runtime(id)
		if rt == nil {
			row, err := e.store.Get(ctx, id)
			if errors.Is(err, ErrNotFound) {
				return apperr.New(http.StatusBadRequest, apperr.CodeSessionNotFound, "Session not found")
			}
			if err != nil {
				return err
			}
			// In the map, a connect finds this runtime and cannot dial while the cleanup runs.
			rt = e.add(row)
		}
		op, mine := rt.claimLogout()
		if !mine {
			// A logout only logs a login that it could not delete, so run the cleanup again after it.
			_ = op.wait(ctx)
			if ctx.Err() != nil {
				return ctx.Err()
			}
			continue
		}
		if e.runtime(id) != rt { // another archive finished first and removed it
			rt.finishLogout(op, nil)
			continue
		}
		// A logout cleans up even when ctx ends during a dial. Here the session is still intact, so keep it.
		if err := rt.waitDial(ctx); err != nil {
			rt.finishLogout(op, err)
			return err
		}
		err := rt.archive(ctx)
		if err == nil {
			// The data is gone, so mark the row even if the request ended meanwhile. The runtime is still
			// claimed and in the map: a connect that comes later reads a disabled row.
			markCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
			err = mark(markCtx)
			cancel()
		}
		// After a failure, an enabled session keeps its runtime and its webhooks, so that it can connect again.
		if err == nil || !rt.enabledNow() {
			// A connect that already holds this runtime must not dial it after it leaves the map.
			rt.mu.Lock()
			rt.marked = true
			rt.mu.Unlock()
			e.remove(id)
		}
		rt.finishLogout(op, err)
		return err
	}
}

// Reconfigure applies a saved config to a running runtime.
func (e *Engine) Reconfigure(id string, cfg Config, displayName string) {
	rt := e.runtime(id)
	if rt == nil {
		return
	}
	rt.mu.Lock()
	rt.cfg = cfg
	if displayName != "" {
		rt.displayName = displayName
	}
	rt.mu.Unlock()
}

// Info returns the runtime snapshot. ok is false when the session is not loaded.
func (e *Engine) Info(id string) (RuntimeInfo, bool) {
	rt := e.runtime(id)
	if rt == nil {
		return RuntimeInfo{}, false
	}
	return rt.info(), true
}

// IsConnected reports status open.
func (e *Engine) IsConnected(id string) bool {
	rt := e.runtime(id)
	if rt == nil {
		return false
	}
	return rt.statusNow() == "open"
}

// QRCodeBase64 is set only while the runtime is connecting.
func (e *Engine) QRCodeBase64(id string) *string {
	rt := e.runtime(id)
	if rt == nil {
		return nil
	}
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.status != "connecting" {
		return nil
	}
	if rt.qrB64 == nil {
		return nil
	}
	s := *rt.qrB64
	return &s
}

// Status is the runtime status. ok is false when nothing is loaded.
func (e *Engine) Status(id string) (string, bool) {
	rt := e.runtime(id)
	if rt == nil {
		return "", false
	}
	return rt.statusNow(), true
}

// SyncState is the history-sync snapshot for one session. A missing runtime is idle.
func (e *Engine) SyncState(id string) SyncState {
	rt := e.runtime(id)
	if rt == nil {
		return SyncState{Status: "idle"}
	}
	status, progress := rt.syncSnapshot()
	return SyncState{Status: status, Progress: progress}
}

// AcknowledgeHistorySyncError clears a failed sync when errorID is the current one.
func (e *Engine) AcknowledgeHistorySyncError(sessionID, errorID string) {
	rt := e.runtime(sessionID)
	if rt == nil {
		return
	}
	rt.mu.Lock()
	h := rt.history
	rt.mu.Unlock()
	if h == nil {
		return
	}
	h.acknowledge(errorID)
}

// SubscribeConversationPresence subscribes to a private chat. A failed precondition is false, not an error.
func (e *Engine) SubscribeConversationPresence(ctx context.Context, sessionID, conversationID string) (bool, error) {
	rt := e.runtime(sessionID)
	if rt == nil || !rt.enabledNow() || rt.statusNow() != "open" || e.store == nil {
		return false, nil
	}
	jid, group, ok, err := e.store.Conversation(ctx, sessionID, conversationID)
	if err != nil || !ok || group || jid == "" {
		return false, err
	}
	rt.mu.Lock()
	cli := rt.client
	rt.mu.Unlock()
	if cli == nil {
		return false, nil
	}
	if err := cli.SubscribePresence(ctx, jid); err != nil {
		return false, err
	}
	return true, nil
}

func (e *Engine) deleteOrphans(ctx context.Context) error {
	if e.devices == nil || e.store == nil {
		return nil
	}
	known, err := e.store.DeviceJIDs(ctx)
	if err != nil {
		return err
	}
	ids, err := e.devices.IDs(ctx)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if _, ok := known[id]; ok {
			continue
		}
		if err := e.devices.Delete(ctx, id); err != nil {
			return fmt.Errorf("delete orphan device: %w", err)
		}
		slog.Info("Deleted orphan WhatsApp device")
	}
	return nil
}

func (e *Engine) runtime(id string) *Runtime {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.runtimes[id]
}

func (e *Engine) add(row Row) *Runtime {
	e.mu.Lock()
	defer e.mu.Unlock()
	if rt := e.runtimes[row.ID]; rt != nil {
		rt.mu.Lock()
		rt.enabled = row.Enabled
		rt.displayName = row.DisplayName
		rt.cfg = row.Config
		if row.JID != "" {
			rt.jid = row.JID
		}
		if row.DeviceJID != "" {
			rt.deviceJID = row.DeviceJID
		}
		rt.userID = row.UserID
		rt.mu.Unlock()
		return rt
	}
	rt := newRuntime(e, row, e.ctx)
	e.runtimes[row.ID] = rt
	return rt
}

func (e *Engine) remove(id string) {
	e.mu.Lock()
	delete(e.runtimes, id)
	fn := e.onUnload
	e.mu.Unlock()
	if fn != nil {
		fn(id)
	}
}
