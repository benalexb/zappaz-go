package realtime

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/auth"
	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/coder/websocket"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Timings overrides the production intervals. Zero fields keep the default.
type Timings struct {
	Ping      time.Duration
	Pong      time.Duration
	Refresh   time.Duration
	Resync    time.Duration
	AuthCache time.Duration
}

// SyncView is the history-sync half of chat.session.state.
type SyncView struct {
	Status   string
	Progress json.RawMessage
}

// Engine is the WhatsApp runtime. Nil until the engine exists: nothing is connected.
type Engine interface {
	Connected(sessionID string) bool
	Sync(sessionID string) SyncView
	SubscribePresence(ctx context.Context, sessionID, conversationID string) (bool, error)
	AckSyncError(ctx context.Context, sessionID, errorID string) error
}

// ChatSnapshot is the DTO payload for one ChatChange. Empty fields are not emitted.
type ChatSnapshot struct {
	Conversation json.RawMessage
	Contact      json.RawMessage
	Message      json.RawMessage
	Media        json.RawMessage
}

// ChatLoader loads the snapshot once per change.
type ChatLoader interface {
	Load(ctx context.Context, change events.ChatChange) (ChatSnapshot, error)
}

// Option configures a Hub.
type Option func(*Hub)

// WithBus subscribes the hub to bus. The default is the process bus.
func WithBus(bus *events.Bus) Option {
	return func(h *Hub) { h.bus = bus }
}

// WithLoader sets the chat snapshot loader. Without one, no contact, message, media or
// conversation event is sent.
func WithLoader(loader ChatLoader) Option {
	return func(h *Hub) { h.loader = loader }
}

// WithEngine sets the WhatsApp runtime.
func WithEngine(engine Engine) Option {
	return func(h *Hub) { h.engine = engine }
}

// WithTimings overrides heartbeat, refresh, resync and auth-cache intervals.
func WithTimings(timings Timings) Option {
	return func(h *Hub) {
		if timings.Ping > 0 {
			h.pingEvery = timings.Ping
		}
		if timings.Pong > 0 {
			h.pongWait = timings.Pong
		}
		if timings.Refresh > 0 {
			h.refreshEvery = timings.Refresh
		}
		if timings.Resync > 0 {
			h.resyncAfter = timings.Resync
		}
		if timings.AuthCache > 0 {
			h.authCache = timings.AuthCache
		}
	}
}

// WithOutbound sets the per-socket frame queue length.
func WithOutbound(n int) Option {
	return func(h *Hub) {
		if n > 0 {
			h.outbound = n
		}
	}
}

// Hub is the /api/ws endpoint.
type Hub struct {
	cfg          *config.Config
	auth         *auth.Auth
	pool         *pgxpool.Pool
	bus          *events.Bus
	budgets      *Store
	engine       Engine
	loader       ChatLoader
	pingEvery    time.Duration
	pongWait     time.Duration
	refreshEvery time.Duration
	resyncAfter  time.Duration
	authCache    time.Duration
	outbound     int
	beforeWrite  func()

	ctx    context.Context
	cancel context.CancelFunc
	once   sync.Once
	mu     sync.Mutex
	closed bool
	conns  map[*conn]struct{}
	chats  map[string][]queuedChat // waiting changes by session; see deliverChats
	wg     sync.WaitGroup
	unsub  []func()

	chatSlots chan struct{}
}

// New subscribes to the bus and serves until Close.
func New(cfg *config.Config, sessions *auth.Auth, pool *pgxpool.Pool, opts ...Option) *Hub {
	ctx, cancel := context.WithCancel(context.Background())
	h := &Hub{
		cfg:          cfg,
		auth:         sessions,
		pool:         pool,
		bus:          events.Default(),
		budgets:      NewStore(),
		pingEvery:    15 * time.Second,
		pongWait:     10 * time.Second,
		refreshEvery: 15 * time.Second,
		resyncAfter:  time.Second,
		authCache:    5 * time.Second,
		outbound:     256,
		ctx:          ctx,
		cancel:       cancel,
		conns:        map[*conn]struct{}{},
		chats:        map[string][]queuedChat{},
		chatSlots:    make(chan struct{}, chatLoads),
	}
	for _, opt := range opts {
		opt(h)
	}
	h.unsub = []func(){
		h.bus.SubscribeChat(h.onChat),
		h.bus.SubscribeApp(h.onApp),
		h.bus.SubscribeWebhook(h.onLog),
	}
	return h
}

// Close closes every socket with 1001 and waits for its goroutines.
func (h *Hub) Close() {
	h.once.Do(func() {
		h.mu.Lock()
		h.closed = true
		conns := make([]*conn, 0, len(h.conns))
		for item := range h.conns {
			conns = append(conns, item)
		}
		h.mu.Unlock()
		for _, unsub := range h.unsub {
			unsub()
		}
		// Close each socket before canceling the hub context. Socket contexts derive from it,
		// and a canceled read drops the TCP connection, so clients saw EOF instead of 1001.
		// The closes run together: each waits for its peer's close frame.
		var closing sync.WaitGroup
		for _, item := range conns {
			closing.Go(func() { item.shutdown(websocket.StatusGoingAway, "") })
		}
		closing.Wait()
		h.cancel()
		h.wg.Wait()
	})
}

// ServeHTTP upgrades one realtime connection.
func (h *Hub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	origin := r.Header.Get("Origin")
	if origin != "" && !originAllowed(origin, h.cfg.AllowedOrigins) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	for key := range r.URL.Query() {
		if credentialKey.MatchString(key) {
			http.Error(w, "Forbidden", http.StatusForbidden)
			return
		}
	}
	ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		OriginPatterns:  originHosts(h.cfg.AllowedOrigins),
		CompressionMode: websocket.CompressionDisabled,
	})
	if err != nil {
		return
	}
	ws.SetReadLimit(maxFrame)
	cookie := r.Header.Get("Cookie")
	apiKey := r.Header.Get("X-Api-Key")
	ip := clientIP(r)
	h.mu.Lock()
	if h.closed {
		h.mu.Unlock()
		_ = ws.Close(websocket.StatusGoingAway, "")
		return
	}
	h.wg.Add(1)
	h.mu.Unlock()
	go func() {
		defer h.wg.Done()
		h.handshake(ws, cookie, apiKey, ip)
	}()
}

func (h *Hub) handshake(ws *websocket.Conn, cookie, apiKey, ip string) {
	releaseAddr := h.budgets.Begin("address:"+ip, true)
	if releaseAddr == nil {
		reject(ws, limitedFrame(), closeLimited, "")
		return
	}
	defer releaseAddr()
	ctx, cancel := context.WithTimeout(h.ctx, 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://localhost/api/ws", nil)
	if err != nil {
		reject(ws, deniedFrame(), closeUnauthorized, "")
		return
	}
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	if apiKey != "" {
		req.Header.Set("X-Api-Key", apiKey)
	}
	// Before the read, like conn.principal: a slow lookup must not make its result look newer.
	at := clock.Now()
	principal, err := h.auth.RequestUser(req)
	if err != nil || principal == nil {
		if err != nil && !authFailure(err) {
			slog.Error("Socket authentication failed", "err", err)
		}
		// UNAUTHORIZED would make the web app sign out and delete its drafts. A login that could not be read,
		// because the database failed or the server stops, says nothing about access.
		if err != nil && (authRate(err) || !authFailure(err)) {
			reject(ws, limitedFrame(), closeLimited, "")
			return
		}
		reject(ws, deniedFrame(), closeUnauthorized, "")
		return
	}
	identity := "user:" + principal.User.ID
	releaseOp := h.budgets.Begin(identity, true)
	if releaseOp == nil {
		reject(ws, limitedFrame(), closeLimited, "")
		return
	}
	item, releaseConn := h.budgets.Connect(identity)
	releaseOp()
	if releaseConn == nil {
		reject(ws, limitedFrame(), closeLimited, "")
		return
	}
	c := newConn(h, ws, item, releaseConn, cookie, apiKey, principal, at)
	if !c.enqueue(openFrame(c.id)) || !h.track(c) {
		c.releaseConn()
		_ = ws.Close(websocket.StatusGoingAway, "")
		return
	}
	c.start()
}

func (h *Hub) track(c *conn) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return false
	}
	h.conns[c] = struct{}{}
	h.wg.Add(3)
	return true
}

func (h *Hub) forget(c *conn) {
	h.mu.Lock()
	delete(h.conns, c)
	h.mu.Unlock()
}

func (h *Hub) sockets() []*conn {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]*conn, 0, len(h.conns))
	for item := range h.conns {
		out = append(out, item)
	}
	return out
}

func reject(ws *websocket.Conn, frame []byte, code websocket.StatusCode, reason string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = ws.Write(ctx, websocket.MessageText, frame)
	_ = ws.Close(code, reason)
}

func authFailure(err error) bool {
	var app *apperr.Error
	return errors.As(err, &app) && (app.Code == apperr.CodeUnauthorized || app.Code == apperr.CodeRateLimited)
}

func authRate(err error) bool {
	var app *apperr.Error
	return errors.As(err, &app) && app.Code == apperr.CodeRateLimited
}

func clientIP(r *http.Request) string {
	if ip := r.Header.Get("X-Zappaz-Client-Ip"); ip != "" {
		return ip
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil || host == "" {
		if r.RemoteAddr != "" {
			return r.RemoteAddr
		}
		return "unknown"
	}
	return host
}

func originAllowed(origin string, allowed []string) bool {
	for _, item := range allowed {
		if item == origin {
			return true
		}
	}
	return false
}

func originHosts(allowed []string) []string {
	hosts := make([]string, 0, len(allowed))
	for _, item := range allowed {
		parsed, err := url.Parse(item)
		if err != nil || parsed.Host == "" {
			continue
		}
		hosts = append(hosts, parsed.Host)
	}
	return hosts
}

func newSocketID() (string, error) {
	var buf [15]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf[:]), nil
}

func openFrame(id string) []byte {
	frame, _ := encode(map[string]string{"t": "open", "id": id})
	return frame
}

func deniedFrame() []byte {
	frame, _ := encode(map[string]any{
		"t":    "connect_error",
		"data": map[string]string{"code": string(apperr.CodeUnauthorized), "message": "Access denied"},
	})
	return frame
}

func limitedFrame() []byte {
	frame, _ := encode(map[string]any{
		"t": "connect_error",
		"data": map[string]any{
			"code":         apperr.CodeRateLimited,
			"message":      "Too many realtime requests",
			"retryAfterMs": 10000,
		},
	})
	return frame
}
