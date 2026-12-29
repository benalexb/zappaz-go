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
	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/events"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
)

// logoutResult separates what failed, because an archive must not hide data that is still here.
type logoutResult struct {
	unlink error // WhatsApp did not confirm that the device was unlinked
	login  error // the row or the stored device was not cleared
	data   error // the messages or the media were not cleared
}

type logoutOp struct {
	done chan struct{}
	err  error
}

// loggingOutError says that a session cannot connect while op runs.
type loggingOutError struct{ op *logoutOp }

func (*loggingOutError) Error() string { return "the session is being logged out" }

// errUnfinished is what the waiters of a logout get when it panicked.
var errUnfinished = errors.New("the session cleanup did not finish")

type releaseKey struct{}

// Runtime is one loaded session. mu is never held across a socket, database or file call.
type Runtime struct {
	saveMu      sync.Mutex // held from reading the state until it is stored. Lock it before mu
	webhooksMu  sync.Mutex // held while the webhooks load or unload. Lock it before Engine.mu and mu
	engine      *Engine
	id          string
	userID      string
	displayName string
	enabled     bool
	cfg         Config

	mu           sync.Mutex
	status       string
	qrCode       string
	qrB64        *string
	qrCount      int
	jid          string
	jidAlt       string
	picture      string
	groupsLogin  string // the device whose group names were loaded
	admins       map[types.JID]groupAdmins
	deviceJID    string
	undeleted    string // a stored device that no row names, because deleting it failed
	connected    *time.Time
	disconnected *time.Time
	client       Client
	queued       bool // no dial runs yet: the startup queue or the pause after a failed dial comes first. status is connecting
	redials      int  // the dials since the last one that someone asked for
	dialing      bool
	dialDone     chan struct{} // closed when the running beginConnect returns; nil when none runs
	gen          uint64
	loginGen     uint64 // the clients before this generation belong to a login that has ended
	marked       bool
	stopping     bool
	drained      bool // Stop waits for pending, so no new work may start
	webhooks     bool // the session's webhooks are loaded
	logout       *logoutOp
	notify       chan struct{}
	pending      sync.WaitGroup
	history      *historySync
	// pollDecryptMiss logs a missing DecryptPollVote once. That gap is a wiring bug, not a missing secret.
	pollDecryptMiss sync.Once
	calls           map[string]callOffer
	parent          context.Context
	bg              context.Context // the context of the current connection. A new dial replaces it
	cancel          context.CancelFunc
}

func newRuntime(engine *Engine, row Row, parent context.Context) *Runtime {
	bg, cancel := context.WithCancel(parent)
	status := row.Status
	if status == "" {
		status = "close"
	}
	return &Runtime{
		engine: engine, id: row.ID, userID: row.UserID, displayName: row.DisplayName,
		enabled: row.Enabled, cfg: row.Config, status: status, jid: row.JID, deviceJID: row.DeviceJID,
		notify: make(chan struct{}), parent: parent, bg: bg, cancel: cancel,
	}
}

func (rt *Runtime) statusNow() string {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.status
}

func (rt *Runtime) enabledNow() bool {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.enabled
}

func (rt *Runtime) changedLocked() {
	close(rt.notify)
	rt.notify = make(chan struct{})
}

func (rt *Runtime) qrSnapshot() (b64 *string, open bool, ch <-chan struct{}) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.qrB64 != nil {
		s := *rt.qrB64
		b64 = &s
	}
	return b64, rt.status == "open", rt.notify
}

func (rt *Runtime) info() RuntimeInfo {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	info := RuntimeInfo{Status: rt.status, QR: rt.qrCode, JID: rt.jid, JIDAlt: rt.jidAlt, ProfilePictureURL: rt.picture}
	if rt.qrB64 != nil {
		s := *rt.qrB64
		info.QRBase64 = &s
	}
	return info
}

func (rt *Runtime) stale(gen uint64) bool {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.staleLocked(gen)
}

func (rt *Runtime) staleLocked(gen uint64) bool {
	return gen != rt.gen || rt.marked || rt.logout != nil
}

// allowReconnect reports whether the client that was adopted as gen may connect again.
func (rt *Runtime) allowReconnect(gen uint64) bool {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return !rt.stopping && !rt.staleLocked(gen)
}

// loadWebhooks loads the session's webhooks, unless an earlier dial did or the runtime is being removed.
func (rt *Runtime) loadWebhooks(ctx context.Context) {
	rt.webhooksMu.Lock()
	defer rt.webhooksMu.Unlock()
	rt.mu.Lock()
	skip := rt.webhooks || rt.marked
	rt.mu.Unlock()
	if skip {
		return
	}
	rt.engine.mu.RLock()
	fn := rt.engine.onLoad
	rt.engine.mu.RUnlock()
	if fn != nil {
		// The dial that follows goes on after the request ends, and it needs the webhooks.
		fn(context.WithoutCancel(ctx), rt.id)
	}
	rt.mu.Lock()
	rt.webhooks = true
	rt.mu.Unlock()
}

func (rt *Runtime) payloadConfig() (string, bool) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	name := rt.cfg.ClientConnectionName
	if name == "" {
		name = "ZappaZ"
	}
	return name, rt.cfg.SyncFullHistory
}

// adopt makes cli the session's client. ok is false when the dial that opened it was abandoned.
func (rt *Runtime) adopt(cli Client, dial uint64) (gen uint64, ok bool) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.abandonedLocked(dial) {
		return 0, false
	}
	rt.gen++
	rt.client = cli
	return rt.gen, true
}

// abandonedLocked reports that the engine is stopping, or that a logout or a delete finished without waiting for
// the dial that started at gen, because its request ended first. Nobody else would disconnect that dial's client.
func (rt *Runtime) abandonedLocked(gen uint64) bool { return rt.stopping || rt.gen != gen }

// needsDial reports whether a connect has work to do. An open session is an error, and so is a running logout, as a
// *loggingOutError. A queued one is connecting by status only, so a connect takes its turn.
func (rt *Runtime) needsDial() (bool, error) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	switch {
	case rt.logout != nil: // first, because the status is the one of the login that ends
		return false, &loggingOutError{op: rt.logout}
	case rt.queued:
		return true, nil
	case rt.status == "connecting":
		return false, nil
	case rt.status == "open":
		return false, apperr.New(http.StatusBadRequest, apperr.CodeSessionAlreadyConnected, "Session is already connected")
	}
	return true, nil
}

func (rt *Runtime) persistedLocked() Persisted {
	status := rt.status
	return Persisted{
		Status: &status, JID: strPtr(rt.jid), DeviceJID: strPtr(rt.deviceJID),
		Picture: strPtr(rt.picture), Connected: rt.connected, Disconnected: rt.disconnected,
	}
}

func (rt *Runtime) persist(ctx context.Context) {
	if err := rt.save(ctx); err != nil {
		slog.Error("persist session", "sessionId", rt.id, "err", err)
	}
}

// save stores the current state. A runtime that left the engine no longer owns the row, so it stores nothing.
func (rt *Runtime) save(ctx context.Context) error {
	// Without this lock, a slow write of an older state could land after a newer one.
	rt.saveMu.Lock()
	rt.mu.Lock()
	if rt.marked {
		rt.mu.Unlock()
		rt.saveMu.Unlock()
		return nil
	}
	state := rt.persistedLocked()
	id, userID := rt.id, rt.userID
	rt.mu.Unlock()
	err := rt.engine.store.Persist(context.WithoutCancel(ctx), id, state)
	rt.saveMu.Unlock()
	if err != nil {
		return fmt.Errorf("save session state: %w", err)
	}
	// Origin stays empty: this write is the socket, not the HTTP request that caused it.
	events.PublishApp(context.Background(), events.AppInvalidation{
		Resource: events.ResourceSessions, SessionID: id, OwnerID: userID,
	})
	return nil
}

func (rt *Runtime) publishState() {
	status, progress := rt.syncSnapshot()
	rt.mu.Lock()
	state := events.SessionState{
		Connected: rt.status == "open", Enabled: rt.enabled, SyncStatus: status, SyncProgress: progress,
	}
	id := rt.id
	rt.mu.Unlock()
	events.PublishChat(events.ChatChange{SessionID: id, State: &state})
}

func (rt *Runtime) handle(gen uint64, evt any) (ok bool) {
	// A logout, a delete and Stop change what is checked here before they wait for pending, so with both under the
	// lock no Add runs at the same time as Wait.
	rt.mu.Lock()
	// A history notification from an earlier client of the same login is as good as one from the current client.
	history := gen >= rt.loginGen && historyNotification(evt) != nil
	current := gen
	if history {
		current = rt.gen
	}
	if rt.staleLocked(current) {
		rt.mu.Unlock()
		return !history // the login can survive an archive that is running, and then WhatsApp has to send it again
	}
	if rt.drained {
		rt.mu.Unlock()
		return false // not processed: WhatsApp sends it again after the restart
	}
	rt.pending.Add(1)
	bg := rt.bg
	rt.mu.Unlock()
	released := false
	release := func() {
		if released {
			return
		}
		released = true
		rt.pending.Done()
	}
	defer func() {
		if rec := recover(); rec != nil {
			slog.Error("WhatsApp event processing failed", "sessionId", rt.id, "type", eventType(evt), "err", rec)
			ok = true
		}
		release()
	}()
	ctx := context.WithValue(bg, releaseKey{}, release)
	return rt.dispatch(ctx, gen, evt)
}

func eventType(evt any) string {
	if evt == nil {
		return "nil"
	}
	return fmt.Sprintf("%T", evt)
}

// claimLogout starts a logout. mine is false when another one is running, and op is that one.
func (rt *Runtime) claimLogout() (op *logoutOp, mine bool) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.logout != nil {
		return rt.logout, false
	}
	rt.logout = &logoutOp{done: make(chan struct{})}
	rt.queued = false // no turn comes any more: the session stays closed until someone connects it again
	return rt.logout, true
}

// awaitLogout starts a logout after the running ones. It waits even when the request ends: the row is disabled by then,
// and a runtime left behind would still count as enabled. The logouts end by themselves, unless the database hangs:
// each of their network calls has a time limit.
func (rt *Runtime) awaitLogout() *logoutOp {
	for {
		op, mine := rt.claimLogout()
		if mine {
			return op
		}
		<-op.done
	}
}

// finishLogout clears rt.logout before it wakes the waiters, so that a waiting operation can claim it.
func (rt *Runtime) finishLogout(op *logoutOp, err error) {
	op.err = err
	rt.mu.Lock()
	rt.logout = nil
	rt.mu.Unlock()
	close(op.done)
}

func (op *logoutOp) wait(ctx context.Context) error {
	select {
	case <-op.done:
		return op.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (rt *Runtime) beginLogout(ctx context.Context, remote bool) (err error) {
	op, mine := rt.claimLogout()
	if !mine {
		return op.wait(ctx)
	}
	err = errUnfinished
	defer func() { rt.finishLogout(op, err) }()
	return rt.runLogout(ctx, remote)
}

// runLogout waits for a running dial and cleans up. The caller holds the logout.
func (rt *Runtime) runLogout(ctx context.Context, remote bool) error {
	// rt.logout now stops new dials. A dial already running would adopt its client after completeLogout read
	// rt.client, so wait for it and log out the client it opened.
	// When ctx ends first, still clean up locally: completeLogout does not need the request context.
	waitErr := rt.waitDial(ctx)
	res := rt.completeLogout(ctx, remote)
	if res.unlink != nil && !errors.Is(res.unlink, whatsmeow.ErrNotLoggedIn) {
		slog.Warn("Remote logout failed; the device stays listed on the phone", "sessionId", rt.id, "err", res.unlink)
	}
	if res.login != nil {
		// The startup removes a device that no session row names.
		slog.Error("delete whatsapp login", "sessionId", rt.id, "err", res.login)
	}
	return errors.Join(waitErr, res.unlink, res.data)
}

// archive logs out and reports only what is left here. The caller holds the logout and waited for the dial.
// After an error the runtime is closed and can connect or be archived again.
func (rt *Runtime) archive(ctx context.Context) error {
	rt.mu.Lock()
	device := rt.deviceJID
	rt.mu.Unlock()
	res := rt.completeLogout(ctx, false)
	if res.unlink != nil && !errors.Is(res.unlink, whatsmeow.ErrNotLoggedIn) { // ErrNotLoggedIn: it never paired
		// Not an error: the login is deleted below either way, so a retry could not unlink the device.
		slog.Warn("Remote logout failed while archiving; the device stays listed on the phone", "sessionId", rt.id, "err", res.unlink)
	}
	if res.login != nil && device != "" {
		// Keep the row pointing at the device, or a retry would not know what to delete.
		rt.mu.Lock()
		rt.deviceJID = device
		rt.mu.Unlock()
		rt.persist(ctx)
	}
	return errors.Join(res.login, res.data)
}

// waitDial returns once no beginConnect is running. Call it after claiming the logout, which stops new dials.
func (rt *Runtime) waitDial(ctx context.Context) error {
	rt.mu.Lock()
	done := rt.dialDone
	rt.mu.Unlock()
	if done == nil {
		return nil
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("wait for connect to finish: %w", ctx.Err())
	}
}

func (rt *Runtime) completeLogout(ctx context.Context, remote bool) logoutResult {
	rt.mu.Lock()
	cli := rt.client
	device := rt.deviceJID
	rt.mu.Unlock()
	var res logoutResult
	if !remote && cli != nil {
		res.unlink = cli.Logout(ctx)
	}
	now := rt.forget(cli)
	saveErr := rt.save(ctx)
	if rel, isRelease := ctx.Value(releaseKey{}).(func()); isRelease {
		rel()
	}
	rt.pending.Wait()
	if remote {
		// After the handlers, so that a Disconnected still being handled cannot send connecting after this. Before the
		// cleanup, which can take long or fail. A requested logout sends nothing: the caller has its answer.
		rt.forwardConnection("close", nil, false, &lastDisconnect{StatusCode: intPtr(401), Reason: "logged_out", Date: iso(now)})
	}
	res.login = errors.Join(saveErr, rt.deleteLogin(ctx, cli, device))
	if rt.engine.sink != nil {
		res.data = rt.engine.sink.ClearSessionMessages(context.WithoutCancel(ctx), rt.id)
	}
	rt.publishState()
	return res
}

// forget drops the identity and the client, which is cli, and closes it for good. After it, the caller can wait for
// pending and delete the device. It returns the time that it stored as disconnected.
func (rt *Runtime) forget(cli Client) time.Time {
	now := clock.Now()
	rt.mu.Lock()
	rt.client = nil
	rt.gen++
	rt.endLoginLocked()
	rt.status = "close"
	rt.picture = ""
	rt.qrCode = ""
	rt.qrB64 = nil
	rt.jid = ""
	rt.jidAlt = ""
	rt.deviceJID = ""
	rt.connected = nil
	rt.disconnected = &now
	rt.changedLocked()
	cancel := rt.cancel
	rt.mu.Unlock()
	// In this order. whatsmeow can be reconnecting in the background, and a Disconnect alone does not stop that. Once
	// the context has ended it opens no connection, and Disconnect waits for one that it was opening.
	cancel()
	if cli != nil {
		cli.Disconnect()
	}
	return now
}

// deleteLogin removes the stored device. A session that failed to connect has one but no client.
// It also retries the one that an earlier logout or ban could not delete.
func (rt *Runtime) deleteLogin(ctx context.Context, cli Client, device string) error {
	ctx = context.WithoutCancel(ctx)
	rt.mu.Lock()
	old := rt.undeleted
	rt.mu.Unlock()
	var err error
	if cli != nil {
		err = cli.Delete(ctx)
	} else {
		if device != "" {
			warnNotUnlinked(rt.id)
		}
		err = rt.engine.deleteDevice(ctx, device)
	}
	if err == nil && old != device {
		device = old
		err = rt.engine.deleteDevice(ctx, old)
	}
	if err != nil {
		if device != "" {
			old = device
		}
		err = fmt.Errorf("delete whatsapp device: %w", err)
	} else {
		old = ""
	}
	rt.mu.Lock()
	rt.undeleted = old
	rt.mu.Unlock()
	return err
}

// warnNotUnlinked reports a login that goes without a connection to unlink the device through. An earlier attempt
// can have unlinked it, so the message does not claim more.
func warnNotUnlinked(id string) {
	slog.Warn("Deleting a WhatsApp login without unlinking the device; it may stay listed on the phone", "sessionId", id)
}

func (e *Engine) deleteDevice(ctx context.Context, id string) error {
	if id == "" || e.devices == nil {
		return nil
	}
	return e.devices.Delete(ctx, id)
}

func (rt *Runtime) forward(event string, payload any) {
	if rt.engine.forward == nil {
		return
	}
	rt.engine.forward.Forward(rt.id, event, payload)
}
