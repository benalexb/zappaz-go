package wa

import (
	"context"
	"errors"
	"log/slog"
	"math/rand/v2"
	"net/http"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/clock"
)

const qrCodeLimit = 6

// beginConnect returns a *loggingOutError when a running logout, disable, archive or delete keeps it from dialing.
func (rt *Runtime) beginConnect(ctx context.Context) error { return rt.dial(ctx, false) }

// connectQueued is the session's turn, in the startup queue or after a failed dial. It does nothing when a connect or a
// logout came first, or when ctx has ended.
func (rt *Runtime) connectQueued(ctx context.Context) error { return rt.dial(ctx, true) }

func (rt *Runtime) dial(ctx context.Context, turn bool) error {
	rt.mu.Lock()
	if turn && (!rt.queued || rt.logout != nil || ctx.Err() != nil) {
		rt.mu.Unlock()
		return nil
	}
	// A saved status of open is not a live socket. After a restart the row is still open and client is nil.
	// A terminal close (stream replaced, client outdated, connect failure) leaves its client in place so a
	// later logout or delete can still remove the device. Connecting again replaces that client, but not
	// while a logout holds it: the logout would drop the new client and delete the device under it.
	if rt.logout != nil {
		op := rt.logout
		rt.mu.Unlock()
		return &loggingOutError{op: op}
	}
	if rt.stopping || rt.marked || rt.dialing || (rt.client != nil && rt.status != "close") {
		rt.mu.Unlock()
		return nil
	}
	stale := rt.client
	if stale != nil {
		rt.client = nil
		rt.gen++ // events still arriving from the old client are now stale
	}
	rt.queued = false
	if !turn {
		rt.redials = 0
	}
	started := rt.gen
	rt.dialing = true
	done := make(chan struct{})
	rt.dialDone = done
	rt.mu.Unlock()
	defer func() {
		rt.mu.Lock()
		rt.dialing = false
		rt.dialDone = nil
		rt.mu.Unlock()
		close(done)
	}()
	if stale != nil {
		stale.SetAutoReconnect(false)
		stale.Disconnect()
	}
	rt.loadWebhooks(ctx)
	rt.mu.Lock()
	if rt.abandonedLocked(started) {
		rt.mu.Unlock()
		return nil
	}
	if rt.cancel != nil {
		rt.cancel()
	}
	rt.bg, rt.cancel = context.WithCancel(rt.parent)
	rt.status = "connecting"
	rt.qrCount = 0
	rt.qrCode = ""
	rt.qrB64 = nil
	rt.changedLocked()
	rt.mu.Unlock()
	rt.persist(ctx)
	rt.publishState()

	if rt.engine.opener == nil {
		return errors.New("whatsapp client opener is not configured")
	}
	rt.mu.Lock()
	deviceJID := rt.deviceJID
	rt.mu.Unlock()
	var gen uint64 // set before Connect, and whatsmeow asks only after that
	cli, used, err := rt.engine.opener.Open(rt.bg, rt.id, deviceJID, rt.payloadConfig, func(error) bool {
		return rt.allowReconnect(gen)
	})
	if err != nil {
		rt.failConnect(ctx, nil, started, "connect_failed")
		return err
	}
	if used == "" && deviceJID != "" {
		rt.mu.Lock()
		rt.deviceJID = ""
		rt.endLoginLocked()
		rt.mu.Unlock()
		rt.persist(ctx)
		rt.publishState() // the history progress is gone
	}
	var ok bool
	if gen, ok = rt.adopt(cli, started); !ok {
		return nil
	}
	cli.OnEvent(func(evt any) bool { return rt.handle(gen, evt) })
	qrCh, err := cli.QR(rt.bg)
	if err != nil && !errors.Is(err, ErrAlreadyPaired) {
		if errors.Is(err, ErrQRConnected) {
			slog.Error("qr channel requested while connected", "sessionId", rt.id)
		}
		rt.failConnect(ctx, cli, gen, "connect_failed")
		return err
	}
	rt.mu.Lock()
	abandoned := rt.abandonedLocked(gen)
	// Both add to pending under the lock, as in handle.
	switch {
	case abandoned:
	case err == nil:
		rt.pending.Add(1)
		go rt.consumeQR(rt.bg, gen, cli, qrCh)
	default:
		rt.historyLocked() // for the batches that a server stop left
	}
	rt.mu.Unlock()
	if abandoned {
		return nil
	}
	if err := cli.Connect(); err != nil {
		rt.failConnect(ctx, cli, gen, "connect_failed")
		return err
	}
	rt.mu.Lock()
	abandoned = rt.abandonedLocked(gen)
	rt.mu.Unlock()
	if abandoned {
		cli.Disconnect() // an earlier Disconnect can have come before Connect opened the socket
	}
	return nil
}

// failConnect ends a dial that failed. A paired session dials again after a pause, see redialLocked.
func (rt *Runtime) failConnect(ctx context.Context, cli Client, gen uint64, reason string) {
	if cli != nil {
		cli.Disconnect()
	}
	now := clock.Now()
	rt.mu.Lock()
	if rt.abandonedLocked(gen) {
		rt.mu.Unlock()
		return
	}
	rt.client = nil
	rt.gen++
	gen = rt.gen
	rt.status = "close"
	rt.qrCode = ""
	rt.qrB64 = nil
	rt.disconnected = &now
	rt.changedLocked()
	rt.mu.Unlock()
	rt.persist(ctx)
	rt.forwardConnection("close", nil, false, &lastDisconnect{Reason: reason, Date: iso(now)})
	rt.publishState()
	rt.mu.Lock()
	pause, again := rt.redialLocked(gen)
	rt.mu.Unlock()
	if !again {
		return
	}
	slog.Info("The session connects again later", "sessionId", rt.id, "in", pause.Round(time.Second).String())
	rt.persist(ctx)
	rt.forwardConnection("connecting", nil, false, nil)
	rt.publishState()
}

// A paired session dials again at most redialLimit times. Quick attempts could make WhatsApp refuse for longer.
const (
	redialPause = time.Minute
	redialLimit = 10
)

// redialDelay doubles the pause with each failed dial, up to 60 times base. The random part keeps the sessions that a
// restart connected together from coming back together.
func redialDelay(base time.Duration, failed int) time.Duration {
	pause := min(base<<failed, 60*base)
	return pause + rand.N(pause/2+1) //nolint:gosec // spreads the load, needs no secrecy
}

// redialLocked queues a paired session for another dial, unless that was the last one or something else ended the
// session since gen. whatsmeow repeats a first connection only after errors that it takes for temporary, and HTTP 403
// and 429 are not among them. An unpaired session needs a person for the QR code anyway.
func (rt *Runtime) redialLocked(gen uint64) (pause time.Duration, ok bool) {
	if rt.abandonedLocked(gen) || rt.deviceJID == "" || rt.redials >= redialLimit {
		return 0, false
	}
	pause = redialDelay(rt.engine.redialPause, rt.redials)
	rt.redials++
	rt.queued = true
	rt.status = "connecting"
	rt.changedLocked()
	go rt.redial(rt.bg, rt.dialDone, pause)
	return pause, true
}

// redial waits and takes the session's turn. ctx is the context of the failed connection: another dial, a logout and
// Stop end it. dialed is closed when the failed dial has returned, because until then no other one can start.
func (rt *Runtime) redial(ctx context.Context, dialed <-chan struct{}, pause time.Duration) {
	timer := time.NewTimer(pause)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
		return
	}
	<-dialed
	rt.engine.takeTurn(ctx, rt)
}

func (rt *Runtime) consumeQR(ctx context.Context, gen uint64, cli Client, ch <-chan QRItem) {
	defer rt.pending.Done()
	for {
		select {
		case <-ctx.Done():
			return
		case item, ok := <-ch:
			if !ok || rt.stale(gen) {
				return
			}
			if item.Passkey {
				slog.Warn("WhatsApp requested passkey confirmation; pairing with passkeys is not supported", "sessionId", rt.id)
				rt.failPair(ctx, cli, gen, "passkey_required", nil)
				return
			}
			switch item.Event {
			case "code":
				if rt.acceptCode(ctx, cli, gen, item.Code) {
					return
				}
			case "success":
				return
			case "timeout":
				rt.failPair(ctx, cli, gen, "qr_timeout", intPtr(408))
				return
			default:
				if item.Event == "" {
					continue
				}
				slog.Warn("whatsapp pairing failed", "sessionId", rt.id, "reason", item.Event)
				rt.failPair(ctx, cli, gen, item.Event, nil)
				return
			}
		}
	}
}

// acceptCode stores one QR. It returns true when the code limit closed the session.
func (rt *Runtime) acceptCode(ctx context.Context, cli Client, gen uint64, code string) bool {
	rt.mu.Lock()
	if rt.gen != gen || rt.marked || rt.logout != nil {
		rt.mu.Unlock()
		return true
	}
	rt.qrCount++
	over := rt.qrCount > qrCodeLimit
	rt.mu.Unlock()
	if over {
		rt.failPair(ctx, cli, gen, "qr_timeout", intPtr(408))
		return true
	}
	png, err := QRCodePNG(code)
	if err != nil {
		slog.Warn("qr render failed", "sessionId", rt.id, "err", err)
		return false
	}
	rt.mu.Lock()
	if rt.gen != gen || rt.marked || rt.logout != nil {
		rt.mu.Unlock()
		return true
	}
	rt.qrCode = code
	rt.qrB64 = &png
	rt.changedLocked()
	rt.mu.Unlock()
	rt.persist(ctx)
	raw := code
	rt.forwardConnection("connecting", &raw, false, nil)
	rt.publishState()
	return false
}

func (rt *Runtime) failPair(ctx context.Context, cli Client, gen uint64, reason string, code *int) {
	if cli != nil {
		cli.Disconnect()
	}
	now := clock.Now()
	rt.mu.Lock()
	if rt.gen != gen || rt.marked || rt.logout != nil {
		rt.mu.Unlock()
		return
	}
	rt.client = nil
	rt.gen++
	rt.status = "close"
	rt.qrCode = ""
	rt.qrB64 = nil
	rt.disconnected = &now
	rt.changedLocked()
	rt.mu.Unlock()
	rt.persist(ctx)
	rt.forwardConnection("close", nil, false, &lastDisconnect{StatusCode: code, Reason: reason, Date: iso(now)})
	rt.publishState()
}

func intPtr(n int) *int { return &n }

// logoutWait limits how long a connect waits for a running logout.
const logoutWait = 30 * time.Second

// Connect starts the socket. An app can ask for it as soon as a webhook says that the phone logged the session out,
// while the messages are still being deleted. So it waits for the running logout and then connects.
func (e *Engine) Connect(ctx context.Context, id string) error {
	limit := time.NewTimer(e.logoutWait)
	defer limit.Stop()
	for {
		err := e.connect(ctx, id)
		var out *loggingOutError
		if !errors.As(err, &out) {
			return err
		}
		select {
		case <-out.op.done:
			// The row is read again: after a disable, an archive or a delete, the session must stay closed.
		case <-ctx.Done():
			return ctx.Err()
		case <-limit.C:
			return errLoggingOut()
		case <-e.serving.Done():
			return errLoggingOut()
		}
	}
}

func errLoggingOut() error {
	return apperr.New(http.StatusServiceUnavailable, apperr.CodeSessionLoggingOut, "The session is still being logged out. Try again in a moment.")
}

// connect is one attempt of Connect. It returns a *loggingOutError while a logout runs.
func (e *Engine) connect(ctx context.Context, id string) error {
	if rt := e.runtime(id); rt != nil {
		// During a logout, the row comes first: a session that is already disabled needs no wait.
		var out *loggingOutError
		if dial, err := rt.needsDial(); !dial && !errors.As(err, &out) {
			return err
		}
	}
	row, err := e.store.Get(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return apperr.New(http.StatusBadRequest, apperr.CodeSessionNotFound, "Session not found")
	}
	if err != nil {
		return err
	}
	if !row.Enabled {
		// Adding this row would disable the runtime that the disable or the archive still has to log out.
		return apperr.New(http.StatusBadRequest, apperr.CodeSessionNotEnabled, "Session not enabled")
	}
	rt, err := e.addCurrent(ctx, row)
	if err != nil {
		return err
	}
	if dial, err := rt.needsDial(); !dial {
		return err
	}
	return rt.beginConnect(ctx)
}

// addCurrent adds the runtime of an enabled row and reads the row again. An archive, a disable or a delete can finish
// between the first read and the add. Then this runtime is new, and nothing would stop a client that it dials.
func (e *Engine) addCurrent(ctx context.Context, row Row) (*Runtime, error) {
	before := e.runtime(row.ID)
	rt := e.add(row)
	row, err := e.store.Get(ctx, row.ID)
	if err == nil && row.Enabled {
		return rt, nil
	}
	if rt != before {
		e.dropUnused(rt)
	}
	if errors.Is(err, ErrNotFound) {
		return nil, apperr.New(http.StatusBadRequest, apperr.CodeSessionNotFound, "Session not found")
	}
	if err != nil {
		return nil, err
	}
	return nil, apperr.New(http.StatusBadRequest, apperr.CodeSessionNotEnabled, "Session not enabled")
}

// dropUnused takes a runtime out of the map unless another call has started to use it.
func (e *Engine) dropUnused(rt *Runtime) {
	e.mu.Lock()
	defer e.mu.Unlock()
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if e.runtimes[rt.id] == rt && rt.client == nil && !rt.dialing && !rt.webhooks && rt.logout == nil {
		rt.marked = true
		delete(e.runtimes, rt.id)
	}
}
