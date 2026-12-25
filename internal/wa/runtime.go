package wa

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/events"
	"go.mau.fi/whatsmeow"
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

type releaseKey struct{}

// Runtime is one loaded session. The mutex is never held across a socket, database or file call.
type Runtime struct {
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
	deviceJID    string
	undeleted    string // a stored device that no row names, because deleting it failed
	connected    *time.Time
	disconnected *time.Time
	client       Client
	dialing      bool
	dialDone     chan struct{} // closed when the running beginConnect returns; nil when none runs
	gen          uint64
	marked       bool
	stopping     bool
	logout       *logoutOp
	notify       chan struct{}
	pending      sync.WaitGroup
	history      *historySync
	// pollDecryptMiss logs a missing DecryptPollVote once. That gap is a wiring bug, not a missing secret.
	pollDecryptMiss sync.Once
	calls           map[string]callOffer
	parent          context.Context
	bg              context.Context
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
	return gen != rt.gen || rt.marked || rt.logout != nil
}

func (rt *Runtime) allowReconnect() bool {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return !rt.stopping && !rt.marked && rt.logout == nil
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

func (rt *Runtime) adopt(cli Client) uint64 {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	rt.gen++
	rt.client = cli
	return rt.gen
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

func (rt *Runtime) save(ctx context.Context) error {
	rt.mu.Lock()
	if rt.marked {
		rt.mu.Unlock()
		return nil
	}
	state := rt.persistedLocked()
	id, userID := rt.id, rt.userID
	rt.mu.Unlock()
	if err := rt.engine.store.Persist(context.WithoutCancel(ctx), id, state); err != nil {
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
	if rt.stale(gen) {
		return true
	}
	rt.pending.Add(1)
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
	ctx := context.WithValue(rt.bg, releaseKey{}, release)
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
	return rt.logout, true
}

// finishLogout clears rt.logout before it wakes the waiters, so that a waiting archive can claim it.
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

func (rt *Runtime) beginLogout(ctx context.Context, remote bool) error {
	op, mine := rt.claimLogout()
	if !mine {
		return op.wait(ctx)
	}
	// rt.logout now stops new dials. A dial already running would adopt its client after completeLogout read
	// rt.client, so wait for it and log out the client it opened.
	// When ctx ends first, still clean up locally: completeLogout does not need the request context.
	waitErr := rt.waitDial(ctx)
	res := rt.completeLogout(ctx, remote)
	if res.login != nil {
		// The startup removes a device that no session row names.
		slog.Error("delete whatsapp login", "sessionId", rt.id, "err", res.login)
	}
	err := errors.Join(waitErr, res.unlink, res.data)
	rt.finishLogout(op, err)
	return err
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

// waitDial returns once no beginConnect is running. Call it after setting logout or marked, which stop new dials.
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
	if cli != nil {
		cli.Disconnect()
	}
	now := clock.Now()
	rt.mu.Lock()
	rt.client = nil
	rt.gen++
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
	rt.mu.Unlock()
	saveErr := rt.save(ctx)
	if rt.cancel != nil {
		rt.cancel()
	}
	if rel, isRelease := ctx.Value(releaseKey{}).(func()); isRelease {
		rel()
	}
	rt.pending.Wait()
	res.login = errors.Join(saveErr, rt.deleteLogin(ctx, cli, device))
	if rt.engine.sink != nil {
		res.data = rt.engine.sink.ClearSessionMessages(context.WithoutCancel(ctx), rt.id)
	}
	rt.publishState()
	return res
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
