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
	mu          sync.RWMutex
	runtimes    map[string]*Runtime
	store       Store
	devices     Devices
	opener      Opener
	sink        MessageSink
	forward     Forwarder
	onLoad      func(context.Context, string)
	onUnload    func(string)
	ctx         context.Context
	cancel      context.CancelFunc
	stopping    bool
	startup     sync.WaitGroup  // the connections that Start left running
	serving     context.Context // see Start
	logoutWait  time.Duration
	redialPause time.Duration
}

// startupDials is how many sessions the startup connects at a time.
const startupDials = 4

// NewWith builds an engine from replaceable edges. Tests and Open use it.
func NewWith(deps Deps) *Engine {
	if deps.Forward == nil {
		deps.Forward = logForwarder{}
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Engine{
		runtimes:    map[string]*Runtime{},
		store:       deps.Store,
		devices:     deps.Devices,
		opener:      deps.Opener,
		sink:        deps.Sink,
		forward:     deps.Forward,
		ctx:         ctx,
		cancel:      cancel,
		serving:     context.Background(),
		logoutWait:  logoutWait,
		redialPause: redialPause,
	}
}

// Start removes orphan devices, loads the enabled sessions and returns. They connect in the background, at most
// startupDials at a time, until serving ends. When Start returns, every enabled session has a runtime and none is
// stored as open. Call Stop only after that.
// The end of serving also limits the sends, see boundSendContext. Call Start before the first send.
func (e *Engine) Start(ctx, serving context.Context) error {
	e.serving = serving
	if err := e.deleteOrphans(ctx); err != nil {
		return err
	}
	rows, err := e.store.Active(ctx)
	if err != nil {
		return err
	}
	// The rows still hold the status from before the restart, which can be open.
	if err := e.store.MarkConnecting(ctx); err != nil {
		return err
	}
	queue := make(chan *Runtime, len(rows))
	for _, row := range rows {
		if !row.Enabled {
			continue
		}
		row.Status = "connecting"
		rt := e.add(row)
		rt.mu.Lock()
		rt.queued = true
		rt.mu.Unlock()
		rt.loadWebhooks(e.ctx)
		queue <- rt
	}
	close(queue)
	slog.Info(fmt.Sprintf("Loaded %d whatsapp session(s)", len(rows)))
	for range startupDials {
		e.startup.Go(func() {
			for rt := range queue {
				e.takeTurn(e.ctx, rt)
			}
		})
	}
	return nil
}

// takeTurn dials a queued session, unless the server is stopping.
func (e *Engine) takeTurn(ctx context.Context, rt *Runtime) {
	if e.serving.Err() != nil {
		return
	}
	// An error after Stop comes from the interruption.
	if err := rt.connectQueued(ctx); err != nil && e.ctx.Err() == nil {
		slog.Error("connect session", "sessionId", rt.id, "err", err)
	}
}

// RepairStatus stores the state of each session whose row says another status than its runtime. That happens when a
// write failed, or when an older server that did not wait its turn wrote last. Nothing else would correct the row until
// the next change of the connection, and the session list shows the row.
func (e *Engine) RepairStatus(ctx context.Context) error {
	rows, err := e.store.Active(ctx)
	if err != nil {
		return fmt.Errorf("list sessions: %w", err)
	}
	var failed error
	for _, row := range rows {
		rt := e.runtime(row.ID)
		if rt == nil {
			continue
		}
		status := rt.statusNow()
		if status == row.Status {
			continue
		}
		// It can also have changed just now. Then this stores the new state once more.
		if err := rt.save(ctx); err != nil {
			failed = errors.Join(failed, fmt.Errorf("repair session %s: %w", row.ID, err))
			continue
		}
		slog.Info("Corrected the stored session status", "sessionId", row.ID, "from", row.Status, "to", status)
	}
	return failed
}

// Stop disconnects every client and waits up to 10s for running connects and handler work. It never logs a
// device out. A second call does nothing.
func (e *Engine) Stop(ctx context.Context) {
	wait, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	e.mu.Lock()
	if e.stopping {
		e.mu.Unlock()
		return
	}
	e.stopping = true
	for _, rt := range e.runtimes {
		rt.mu.Lock()
		rt.stopping = true
		rt.mu.Unlock()
	}
	// Before the disconnects: whatsmeow then opens no other connection. It acknowledges nothing after this either, so
	// WhatsApp sends a message that is being handled again after the restart.
	e.cancel()
	var work sync.WaitGroup
	for _, rt := range e.runtimes {
		rt.mu.Lock()
		cli := rt.client
		rt.mu.Unlock()
		work.Go(func() {
			if cli != nil {
				cli.Disconnect() // whatsmeow blocks here while this client is still connecting
			}
			// A dial can add to pending, so it has to end first.
			if rt.waitDial(wait) == nil {
				rt.mu.Lock()
				rt.drained = true // events still arriving must not add to pending either
				rt.mu.Unlock()
				rt.pending.Wait()
			}
		})
	}
	e.mu.Unlock()
	work.Go(e.startup.Wait)
	done := make(chan struct{})
	go func() {
		work.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-wait.Done():
	}
}

// Load starts an enabled session. A disabled row gets no runtime.
func (e *Engine) Load(ctx context.Context, row Row) error {
	if !row.Enabled {
		return nil
	}
	rt, err := e.addCurrent(ctx, row)
	if err != nil {
		return err
	}
	err = rt.beginConnect(ctx)
	var out *loggingOutError
	if errors.As(err, &out) {
		return nil // an archive that started meanwhile decides what becomes of the session
	}
	return err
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

// WatchSessions runs onLoad once for each session runtime, before its first dial, and onUnload when the runtime is
// removed. Webhook workers follow that lifetime. onLoad must not call back into the engine.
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
	switch mode {
	case UnloadDisable:
		rt := e.runtime(id)
		if rt == nil {
			return nil
		}
		return e.disable(ctx, rt)
	case UnloadDelete:
		return e.delete(ctx, id)
	default:
		return nil
	}
}

// disable logs out and drops the runtime. It holds the logout until the runtime is gone, so that a connect that
// already holds this runtime cannot dial it in between or later. Nothing would close that client.
func (e *Engine) disable(ctx context.Context, rt *Runtime) (err error) {
	op := rt.awaitLogout()
	err = errUnfinished
	defer func() { rt.finishLogout(op, err) }()
	if e.runtime(rt.id) != rt { // another disable, a delete or an archive removed it first
		return nil
	}
	err = rt.runLogout(ctx, false)
	e.drop(rt)
	return err
}

// delete unlinks the device, deletes the login and drops the runtime. sessions deletes the data.
func (e *Engine) delete(ctx context.Context, id string) error {
	for {
		rt := e.runtime(id)
		if rt == nil {
			return e.deleteStoredLogin(ctx, id)
		}
		if e.deleteRuntime(ctx, rt) {
			return nil
		}
	}
}

// deleteRuntime does the work of delete for one runtime. Like disable, it holds the logout until the runtime is gone.
// It returns false when another operation removed the runtime first.
func (e *Engine) deleteRuntime(ctx context.Context, rt *Runtime) (dropped bool) {
	op := rt.awaitLogout()
	err := errUnfinished
	defer func() { rt.finishLogout(op, err) }()
	if e.runtime(rt.id) != rt {
		// After a disable, only this runtime still knows a login that could not be deleted.
		if err := rt.deleteLogin(ctx, nil, ""); err != nil {
			slog.Warn("delete whatsapp login", "sessionId", rt.id, "err", err)
		}
		err = nil
		return false
	}
	if err := rt.waitDial(ctx); err != nil {
		slog.Warn("delete session while connecting", "sessionId", rt.id, "err", err)
	}
	rt.mu.Lock()
	cli := rt.client
	status := rt.status
	device := rt.deviceJID
	rt.mu.Unlock()
	if cli != nil && status != "close" {
		if err := cli.Logout(ctx); err != nil {
			slog.Warn("Remote logout failed during session deletion", "sessionId", rt.id, "err", err)
		}
	}
	if cli != nil && status == "close" && device != "" {
		warnNotUnlinked(rt.id)
	}
	rt.forget(cli)
	rt.pending.Wait()
	if err := rt.deleteLogin(ctx, cli, device); err != nil {
		slog.Warn("delete whatsapp login", "sessionId", rt.id, "err", err)
		rt.mu.Lock()
		rt.deviceJID = rt.undeleted // the row names it, for another delete
		rt.mu.Unlock()
	}
	// When the data cannot be deleted, the row stays. A dial can have stored connecting in it meanwhile.
	rt.persist(ctx)
	e.drop(rt)
	err = nil
	return true
}

// drop takes a runtime out of the map for good. The caller holds its logout.
func (e *Engine) drop(rt *Runtime) {
	rt.mu.Lock()
	rt.marked = true
	rt.mu.Unlock()
	e.remove(rt)
}

// deleteStoredLogin deletes the login of a session without a runtime, such as one whose first delete did not finish.
func (e *Engine) deleteStoredLogin(ctx context.Context, id string) error {
	row, err := e.store.Get(ctx, id)
	if errors.Is(err, ErrNotFound) || (err == nil && row.DeviceJID == "") {
		return nil
	}
	if err != nil {
		return err
	}
	warnNotUnlinked(id)
	if err := e.deleteDevice(context.WithoutCancel(ctx), row.DeviceJID); err != nil {
		// The startup removes a device that no session row names.
		slog.Warn("delete whatsapp login", "sessionId", id, "err", err)
	}
	return nil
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
			rt = e.addMissing(row)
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
		return e.archiveClaimed(ctx, rt, op, mark)
	}
}

// archiveClaimed archives the session whose logout op the caller holds, and finishes op.
func (e *Engine) archiveClaimed(ctx context.Context, rt *Runtime, op *logoutOp, mark func(context.Context) error) (err error) {
	err = errUnfinished
	defer func() { rt.finishLogout(op, err) }()
	// A logout cleans up even when ctx ends during a dial. Here the session is still intact, so keep it.
	if err := rt.waitDial(ctx); err != nil {
		return err
	}
	err = rt.archive(ctx)
	if err == nil {
		// The data is gone, so mark the row even if the request ended meanwhile. The runtime is still
		// claimed and in the map: a connect that comes later reads a disabled row.
		markCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		err = mark(markCtx)
		cancel()
	}
	// After a failure, an enabled session keeps its runtime and its webhooks, so that it can connect again.
	if err == nil || !rt.enabledNow() {
		e.drop(rt)
	}
	return err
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
	h := rt.history
	rt.mu.Unlock()
	if h != nil {
		h.login.check() // full sync can be off now
	}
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

// addMissing is add for a row that can be out of date: a runtime that was added meanwhile stays as it is.
func (e *Engine) addMissing(row Row) *Runtime {
	e.mu.Lock()
	defer e.mu.Unlock()
	if rt := e.runtimes[row.ID]; rt != nil {
		return rt
	}
	return e.newLocked(row)
}

func (e *Engine) newLocked(row Row) *Runtime {
	rt := newRuntime(e, row, e.ctx)
	rt.stopping = e.stopping // Stop has already taken its list of clients to disconnect
	e.runtimes[row.ID] = rt
	return rt
}

func (e *Engine) add(row Row) *Runtime {
	e.mu.Lock()
	defer e.mu.Unlock()
	if rt := e.runtimes[row.ID]; rt != nil {
		rt.mu.Lock()
		rt.enabled = row.Enabled
		rt.displayName = row.DisplayName
		rt.cfg = row.Config
		// Not the numbers and the device. Only the runtime writes those columns, so the row can still name a login that
		// has ended, and a connect would open that one again.
		rt.userID = row.UserID
		rt.mu.Unlock()
		return rt
	}
	return e.newLocked(row)
}

// remove unloads the webhooks and takes rt, which is marked, out of the map. In this order, and with webhooksMu held,
// it cannot unload the webhooks of a runtime that replaces rt.
func (e *Engine) remove(rt *Runtime) {
	rt.webhooksMu.Lock()
	defer rt.webhooksMu.Unlock()
	e.mu.RLock()
	current, fn := e.runtimes[rt.id] == rt, e.onUnload
	e.mu.RUnlock()
	if !current {
		return
	}
	if fn != nil {
		fn(rt.id)
	}
	e.mu.Lock()
	delete(e.runtimes, rt.id)
	e.mu.Unlock()
}
