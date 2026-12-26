package realtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/benalexb/zappaz-go/internal/auth"
	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/db/dbq"
	"github.com/coder/websocket"
	"github.com/jackc/pgx/v5"
)

type accessEntry struct {
	at time.Time
	ok bool
}

type logSub struct {
	sessionID string
	webhookID string
	version   uint64
}

type conn struct {
	hub         *Hub
	ws          *websocket.Conn
	id          string
	identity    string
	userID      string
	cookie      string
	apiKey      string
	budget      *budget
	releaseConn func()
	ctx         context.Context
	cancel      context.CancelFunc
	out         chan []byte
	resyncC     chan struct{}
	stop        sync.Once

	mu              sync.Mutex
	sessions        map[string]struct{}
	pending         map[string]uint64
	pendingSeq      uint64
	log             *logSub
	logVersion      uint64
	awaitingPong    bool
	refreshing      bool
	resyncArmed     bool
	principalSet    bool
	principalAt     time.Time
	principalCached *auth.Principal
	access          map[string]accessEntry
}

func newConn(h *Hub, ws *websocket.Conn, item *budget, release func(), cookie, apiKey string, principal *auth.Principal, principalAt time.Time) *conn {
	id, err := newSocketID()
	if err != nil {
		id = eventID()
	}
	ctx, cancel := context.WithCancel(h.ctx)
	c := &conn{
		hub:             h,
		ws:              ws,
		id:              id,
		identity:        "user:" + principal.User.ID,
		userID:          principal.User.ID,
		cookie:          cookie,
		apiKey:          apiKey,
		budget:          item,
		releaseConn:     release,
		ctx:             ctx,
		cancel:          cancel,
		out:             make(chan []byte, h.outbound),
		resyncC:         make(chan struct{}, 1),
		sessions:        map[string]struct{}{},
		pending:         map[string]uint64{},
		access:          map[string]accessEntry{},
		principalSet:    true,
		principalAt:     principalAt,
		principalCached: principal,
	}
	return c
}

func (c *conn) start() {
	go c.writer()
	go c.reader()
	go c.heartbeat()
}

func (c *conn) shutdown(code websocket.StatusCode, reason string) {
	c.stop.Do(func() {
		// Close while the read context is still live. Canceling first makes Read
		// drop the TCP connection, and the peer then sees EOF instead of this code.
		_ = c.ws.Close(code, reason)
		c.cancel()
		if c.releaseConn != nil {
			c.releaseConn()
		}
		c.hub.forget(c)
	})
}

func (c *conn) enqueue(frame []byte) bool {
	if len(frame) == 0 || c.ctx.Err() != nil {
		return false
	}
	select {
	case c.out <- frame:
		return true
	default:
		c.armResync()
		return false
	}
}

func (c *conn) armResync() {
	c.mu.Lock()
	if c.resyncArmed || c.ctx.Err() != nil {
		c.mu.Unlock()
		return
	}
	c.resyncArmed = true
	c.mu.Unlock()
	time.AfterFunc(c.hub.resyncAfter, func() {
		select {
		case <-c.ctx.Done():
		case c.resyncC <- struct{}{}:
		}
	})
}

func (c *conn) writer() {
	defer c.hub.wg.Done()
	resync, _ := encode(map[string]any{"t": "event", "event": "app.resync", "data": map[string]int{"version": 1}})
	for {
		select {
		case <-c.ctx.Done():
			return
		case <-c.resyncC:
			c.mu.Lock()
			c.resyncArmed = false
			c.mu.Unlock()
			c.writeRaw(resync)
		case frame := <-c.out:
			c.writeRaw(frame)
		}
	}
}

func (c *conn) writeRaw(frame []byte) {
	if c.hub.beforeWrite != nil {
		c.hub.beforeWrite()
	}
	if c.ctx.Err() != nil {
		return
	}
	ctx, cancel := context.WithTimeout(c.ctx, 10*time.Second)
	defer cancel()
	if err := c.ws.Write(ctx, websocket.MessageText, frame); err != nil {
		c.shutdown(websocket.StatusNormalClosure, "")
	}
}

func (c *conn) reader() {
	defer c.hub.wg.Done()
	defer c.shutdown(websocket.StatusNormalClosure, "")
	for {
		kind, data, err := c.ws.Read(c.ctx)
		if err != nil {
			if websocket.CloseStatus(err) == -1 && c.ctx.Err() == nil {
				c.shutdown(websocket.StatusPolicyViolation, "")
			}
			return
		}
		if kind != websocket.MessageText {
			c.shutdown(websocket.StatusUnsupportedData, "")
			return
		}
		c.onFrame(data)
	}
}

func (c *conn) heartbeat() {
	defer c.hub.wg.Done()
	ping, _ := encode(map[string]string{"t": "ping"})
	pingTick := time.NewTicker(c.hub.pingEvery)
	refreshTick := time.NewTicker(c.hub.refreshEvery)
	defer pingTick.Stop()
	defer refreshTick.Stop()
	timer := time.NewTimer(time.Hour)
	timer.Stop()
	defer timer.Stop()
	for {
		select {
		case <-c.ctx.Done():
			return
		case <-pingTick.C:
			if c.enqueue(ping) {
				c.mu.Lock()
				c.awaitingPong = true
				c.mu.Unlock()
				if !timer.Stop() {
					select {
					case <-timer.C:
					default:
					}
				}
				timer.Reset(c.hub.pongWait)
			}
		case <-refreshTick.C:
			c.refresh()
		case <-timer.C:
			c.mu.Lock()
			waiting := c.awaitingPong
			c.mu.Unlock()
			if waiting {
				c.shutdown(closeHeartbeat, "")
				return
			}
		}
	}
}

func (c *conn) refresh() {
	c.mu.Lock()
	if c.refreshing {
		c.mu.Unlock()
		return
	}
	release := c.hub.budgets.Acquire(c.budget)
	if release == nil {
		c.mu.Unlock()
		return
	}
	c.refreshing = true
	c.hub.wg.Add(1)
	c.mu.Unlock()
	go func() {
		defer c.hub.wg.Done()
		defer release()
		defer func() {
			c.mu.Lock()
			c.refreshing = false
			c.mu.Unlock()
		}()
		principal, at, err := c.principal(true)
		if err != nil || principal == nil {
			if err != nil && !authFailure(err) {
				slog.Error("Socket authorization refresh failed", "err", err)
			}
			c.shutdown(closeRevoked, "server disconnect")
			return
		}
		for _, id := range c.sessionIDs() {
			c.recheckSession(id, principal, at)
		}
		if sub := c.logSubscription(); sub != nil {
			c.recheckLog(*sub, principal)
		}
	}()
}

func (c *conn) onFrame(data []byte) {
	var frame inbound
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&frame); err != nil || moreJSON(dec) || frame.T == "" {
		c.shutdown(websocket.StatusPolicyViolation, "")
		return
	}
	switch frame.T {
	case "pong":
		c.mu.Lock()
		c.awaitingPong = false
		c.mu.Unlock()
	case "emit":
		c.onEmit(frame)
	default:
		c.shutdown(websocket.StatusPolicyViolation, "")
	}
}

func (c *conn) request() *http.Request {
	r, err := http.NewRequestWithContext(c.ctx, http.MethodGet, "http://localhost/api/ws", nil)
	if err != nil {
		c.shutdown(websocket.StatusInternalError, "")
		r, _ = http.NewRequestWithContext(context.Background(), http.MethodGet, "http://localhost/api/ws", nil)
	}
	if c.cookie != "" {
		r.Header.Set("Cookie", c.cookie)
	}
	if c.apiKey != "" {
		r.Header.Set("X-Api-Key", c.apiKey)
	}
	return r
}

// principal resolves the stored credentials without charging the API key's rate limit, and
// reports when it started to read them. The handshake was charged already.
// Lookups can overlap, and the last one to finish is cached even if it read an older state, so
// a caller that needs the result of its own lookup must not read it back from the cache.
func (c *conn) principal(bypass bool) (*auth.Principal, time.Time, error) {
	if !bypass {
		c.mu.Lock()
		if c.principalSet && clock.Now().Sub(c.principalAt) < c.hub.authCache {
			principal, at := c.principalCached, c.principalAt
			c.mu.Unlock()
			return principal, at, nil
		}
		c.mu.Unlock()
	}
	at := clock.Now()
	principal, err := c.hub.auth.RecheckUser(c.request())
	if err != nil {
		return nil, at, err
	}
	c.mu.Lock()
	c.principalSet = true
	c.principalAt = at
	c.principalCached = principal
	c.mu.Unlock()
	return principal, at, nil
}

// authorize reports whether the socket's caller, read again now, may see the session.
// Rejected credentials are (false, nil). Other failures are returned.
func (c *conn) authorize(session auth.WASession) (bool, error) {
	principal, _, err := c.principal(true)
	if err != nil {
		if authFailure(err) {
			return false, nil
		}
		return false, err
	}
	return c.hub.auth.SessionAllowed(principal, session), nil
}

// allow reports whether the socket is subscribed to the session and may still see it, and
// revokes the subscription when it may not. The answer can be as old as the auth cache.
func (c *conn) allow(sessionID string) bool {
	if !c.alive() || !c.hasSession(sessionID) {
		return false
	}
	if c.accessFresh(sessionID) {
		return c.alive() && c.hasSession(sessionID)
	}
	principal, at, err := c.principal(false)
	if err != nil {
		if c.ctx.Err() == nil && !authFailure(err) {
			slog.Error("Socket authorization refresh failed", "err", err)
		}
		c.revoke(sessionID)
		return false
	}
	return c.recheckSession(sessionID, principal, at)
}

// recheckSession is allow for a caller that is already resolved: principal, read at the time at.
func (c *conn) recheckSession(sessionID string, principal *auth.Principal, at time.Time) bool {
	if !c.alive() || !c.hasSession(sessionID) {
		return false
	}
	row, err := dbq.New(c.hub.pool).GetWASession(c.ctx, sessionID)
	if err != nil {
		if c.ctx.Err() == nil && !errors.Is(err, pgx.ErrNoRows) {
			slog.Error("Socket authorization refresh failed", "err", err)
		}
		c.revoke(sessionID)
		return false
	}
	if principal == nil || !c.hub.auth.SessionAllowed(principal, waSession(row)) || !c.alive() || !c.hasSession(sessionID) {
		c.revoke(sessionID)
		return false
	}
	c.mu.Lock()
	// As old as the principal it used: a later time would keep a revoked caller past the cache.
	c.access[sessionID] = accessEntry{at: at, ok: true}
	c.mu.Unlock()
	return true
}

func (c *conn) accessFresh(sessionID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.access[sessionID]
	return ok && entry.ok && clock.Now().Sub(entry.at) < c.hub.authCache
}

func (c *conn) alive() bool { return c.ctx.Err() == nil }

func (c *conn) hasSession(id string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, ok := c.sessions[id]
	return ok
}

func (c *conn) sessionIDs() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]string, 0, len(c.sessions))
	for id := range c.sessions {
		out = append(out, id)
	}
	return out
}

func (c *conn) revoke(id string) {
	c.mu.Lock()
	_, ok := c.sessions[id]
	delete(c.sessions, id)
	delete(c.access, id)
	c.mu.Unlock()
	if ok {
		c.send("chat.session.revoked", map[string]string{"sessionId": id})
	}
}

func (c *conn) send(event string, data any) {
	frame, err := encode(map[string]any{"t": "event", "event": event, "data": data})
	if err != nil {
		return
	}
	c.enqueue(frame)
}

func (c *conn) ack(id int64, data any) {
	frame, err := encode(map[string]any{"t": "ack", "ack": id, "data": data})
	if err != nil {
		return
	}
	c.enqueue(frame)
}

func (c *conn) logSubscription() *logSub {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.log == nil {
		return nil
	}
	copyOf := *c.log
	return &copyOf
}

func moreJSON(dec *json.Decoder) bool {
	var extra json.RawMessage
	return dec.Decode(&extra) != io.EOF
}
