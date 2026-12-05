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
)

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
	rt.mu.Lock()
	if rt.marked {
		rt.mu.Unlock()
		return
	}
	state := rt.persistedLocked()
	id, userID := rt.id, rt.userID
	rt.mu.Unlock()
	if err := rt.engine.store.Persist(context.WithoutCancel(ctx), id, state); err != nil {
		slog.Error("persist session", "sessionId", id, "err", err)
		return
	}
	// Origin stays empty: this write is the socket, not the HTTP request that caused it.
	events.PublishApp(context.Background(), events.AppInvalidation{
		Resource: events.ResourceSessions, SessionID: id, OwnerID: userID,
	})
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

func (rt *Runtime) beginLogout(ctx context.Context, remote bool) error {
	rt.mu.Lock()
	if rt.logout != nil {
		op := rt.logout
		rt.mu.Unlock()
		select {
		case <-op.done:
			return op.err
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	op := &logoutOp{done: make(chan struct{})}
	rt.logout = op
	rt.mu.Unlock()
	// rt.logout now stops new dials. A dial already running would adopt its client after completeLogout read
	// rt.client, so wait for it and log out the client it opened.
	// When ctx ends first, still clean up locally: completeLogout does not need the request context.
	waitErr := rt.waitDial(ctx)
	op.err = errors.Join(waitErr, rt.completeLogout(ctx, remote))
	close(op.done)
	rt.mu.Lock()
	rt.logout = nil
	rt.mu.Unlock()
	return op.err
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

func (rt *Runtime) completeLogout(ctx context.Context, remote bool) error {
	rt.mu.Lock()
	cli := rt.client
	rt.mu.Unlock()
	var remoteErr error
	if !remote && cli != nil {
		remoteErr = cli.Logout(ctx)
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
	marked := rt.marked
	rt.changedLocked()
	rt.mu.Unlock()
	if !marked {
		rt.persist(ctx)
	}
	if rt.cancel != nil {
		rt.cancel()
	}
	if rel, isRelease := ctx.Value(releaseKey{}).(func()); isRelease {
		rel()
	}
	rt.pending.Wait()
	if cli != nil {
		if err := cli.Delete(context.WithoutCancel(ctx)); err != nil {
			slog.Warn("delete whatsapp device", "sessionId", rt.id, "err", err)
		}
	}
	if rt.engine.sink != nil {
		if err := rt.engine.sink.ClearSessionMessages(context.WithoutCancel(ctx), rt.id); err != nil && remoteErr == nil {
			remoteErr = err
		}
	}
	rt.publishState()
	return remoteErr
}

func (rt *Runtime) forward(event string, payload any) {
	if rt.engine.forward == nil {
		return
	}
	rt.engine.forward.Forward(rt.id, event, payload)
}
