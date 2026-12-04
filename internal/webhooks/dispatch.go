package webhooks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	queueCap     = 1000
	dropLogEvery = time.Minute
	jidWait      = 5 * time.Second
)

// Runtime is the session view Forward and Retry need.
// WaitJID blocks until the JID is known or ctx ends. The dispatcher does not poll.
type Runtime interface {
	Loaded(sessionID string) bool
	Enabled(sessionID string) bool
	Snapshot(sessionID string) (status string, jid *string)
	WaitJID(ctx context.Context, sessionID string) (jid string, ok bool)
}

// Publish receives a stored session delivery.
// Nil funcs are skipped. Global deliveries do not publish.
type Publish struct {
	Log func(LogDTO)
	App func(ctx context.Context, resource, sessionID, webhookID, ownerID string)
}

// Poster posts one webhook body.
// *outbound.Client is not named here: outbound imports media, media imports events, and events imports this package.
// Copy Status, Header, Body, and Truncated from outbound.Response into PostResult.
type Poster interface {
	Do(ctx context.Context, req *http.Request, maxBody int64) (*PostResult, error)
}

// PostResult is what a delivery records. Nil means the call produced no HTTP response.
type PostResult struct {
	Status    int
	Header    http.Header
	Body      []byte
	Truncated bool
}

// Dispatcher fans events out to one worker per webhook.
type Dispatcher struct {
	pool   *pgxpool.Pool
	rt     Runtime
	client Poster
	pub    Publish

	root   context.Context
	cancel context.CancelFunc

	mu       sync.Mutex
	closed   bool
	sessions map[string]map[string]*worker
	globals  map[string]*worker
}

type hookConfig struct {
	id          string
	sessionID   string
	ownerID     string
	url         string
	displayName *string
	headers     map[string]string
	enabled     bool
	events      map[string]bool
	global      bool
}

type delivery struct {
	event       string
	payload     json.RawMessage
	sessionID   string
	status      string
	jid         *string
	omitPayload bool
	url         string
	parentLogID *string
}

type worker struct {
	id       string
	disp     *Dispatcher
	cfg      atomic.Pointer[hookConfig]
	queue    chan delivery
	ctx      context.Context
	cancel   context.CancelFunc
	done     chan struct{}
	stop     chan struct{}
	stopOnce sync.Once
	// shut is the deadline context for Shutdown. Unload leaves it nil and discards the queue.
	shut atomic.Pointer[ctxHold]

	dropMu   sync.Mutex
	dropped  int
	lastDrop time.Time
}

// NewDispatcher starts with no workers. Reload and ReloadGlobal create them.
func NewDispatcher(pool *pgxpool.Pool, rt Runtime, client Poster, pub Publish) *Dispatcher {
	root, cancel := context.WithCancel(context.Background())
	return &Dispatcher{
		pool:     pool,
		rt:       rt,
		client:   client,
		pub:      pub,
		root:     root,
		cancel:   cancel,
		sessions: map[string]map[string]*worker{},
		globals:  map[string]*worker{},
	}
}

// Forward queues the event and returns. It never delivers inline.
func (d *Dispatcher) Forward(sessionID, event string, payload any) {
	if !KnownEvent(event) {
		return
	}
	if d.rt == nil || !d.rt.Enabled(sessionID) {
		slog.Warn(fmt.Sprintf("Prevented forwarding event: %s, session must be enabled.", event), "sessionId", sessionID)
		return
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		slog.Error("webhook payload marshal failed", "event", event, "sessionId", sessionID, "error", err.Error())
		return
	}
	// Snapshot with the payload so a later runtime change cannot rewrite this event.
	status, jid := d.rt.Snapshot(sessionID)
	jid = cloneOptional(jid)
	globalStatus, omit, sendGlobal := globalPlan(event, raw, status)

	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return
	}
	sessionWorkers := matching(d.sessions[sessionID], event)
	var globalWorkers []*worker
	if sendGlobal {
		globalWorkers = matching(d.globals, event)
	}
	d.mu.Unlock()

	item := delivery{event: event, payload: raw, sessionID: sessionID, status: status, jid: jid}
	for _, w := range sessionWorkers {
		w.enqueue(item)
	}
	if !sendGlobal {
		return
	}
	globalItem := item
	globalItem.status = globalStatus
	globalItem.omitPayload = omit
	for _, w := range globalWorkers {
		w.enqueue(globalItem)
	}
}

// Reload replaces the session's workers with the current rows.
func (d *Dispatcher) Reload(ctx context.Context, sessionID string) error {
	cfgs, err := d.loadSession(ctx, sessionID)
	if err != nil {
		return err
	}
	d.apply(sessionID, cfgs, false)
	return nil
}

// ReloadGlobal replaces global workers with the current rows.
func (d *Dispatcher) ReloadGlobal(ctx context.Context) error {
	cfgs, err := d.loadGlobal(ctx)
	if err != nil {
		return err
	}
	d.apply("", cfgs, true)
	return nil
}

// Unload stops one session's workers and discards their queues. Global workers stay.
func (d *Dispatcher) Unload(sessionID string) {
	d.mu.Lock()
	set := d.sessions[sessionID]
	delete(d.sessions, sessionID)
	d.mu.Unlock()
	for _, w := range set {
		w.halt()
	}
}

// Shutdown delivers work already queued, then stops. ctx is the drain deadline.
// When it ends, in-flight posts are cancelled and whatever is still queued is dropped.
func (d *Dispatcher) Shutdown(ctx context.Context) {
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return
	}
	d.closed = true
	workers := make([]*worker, 0)
	for _, set := range d.sessions {
		for _, w := range set {
			workers = append(workers, w)
		}
	}
	for _, w := range d.globals {
		workers = append(workers, w)
	}
	d.sessions = map[string]map[string]*worker{}
	d.globals = map[string]*worker{}
	d.mu.Unlock()
	for _, w := range workers {
		w.shut.Store(&ctxHold{ctx: ctx})
		w.stopOnce.Do(func() { close(w.stop) })
	}
	done := make(chan struct{})
	go func() {
		for _, w := range workers {
			<-w.done
		}
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}
	// Unload and a missed deadline both end the root context, which aborts posts still using it.
	d.cancel()
}

func matching(set map[string]*worker, event string) []*worker {
	if len(set) == 0 {
		return nil
	}
	out := make([]*worker, 0, len(set))
	for _, w := range set {
		cfg := w.cfg.Load()
		if cfg != nil && cfg.enabled && cfg.events[event] {
			out = append(out, w)
		}
	}
	return out
}

// globalPlan decides the global snapshot from the marshaled payload.
// connection.update skips globals when connection is missing or connecting, and omits payload otherwise.
func globalPlan(event string, payload json.RawMessage, runtimeStatus string) (status string, omit bool, send bool) {
	if event != "connection.update" {
		return runtimeStatus, false, true
	}
	conn, ok := jsonPathString(payload, "connection")
	if !ok || conn == "connecting" {
		return "", false, false
	}
	return conn, true, true
}

func (d *Dispatcher) loadSession(ctx context.Context, sessionID string) ([]*hookConfig, error) {
	if d.pool == nil {
		return nil, errors.New("reload session webhooks: nil pool")
	}
	rows, err := d.pool.Query(ctx, `
		SELECT w.id, w.url, w.display_name, w.enabled, w.events, w.headers, s.user_id
		FROM webhooks w
		JOIN wa_sessions s ON s.id = w.wa_session_id
		WHERE w.wa_session_id = $1
	`, sessionID)
	if err != nil {
		return nil, fmt.Errorf("reload session webhooks: %w", err)
	}
	defer rows.Close()
	var out []*hookConfig
	for rows.Next() {
		var id, endpoint string
		var display, owner *string
		var enabled bool
		var events, headers json.RawMessage
		if err := rows.Scan(&id, &endpoint, &display, &enabled, &events, &headers, &owner); err != nil {
			return nil, fmt.Errorf("reload session webhooks: %w", err)
		}
		cfg, err := newHook(id, sessionID, endpoint, display, owner, enabled, events, headers, false)
		if err != nil {
			return nil, err
		}
		out = append(out, cfg)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reload session webhooks: %w", err)
	}
	return out, nil
}

func (d *Dispatcher) loadGlobal(ctx context.Context) ([]*hookConfig, error) {
	if d.pool == nil {
		return nil, errors.New("reload global webhooks: nil pool")
	}
	rows, err := d.pool.Query(ctx, `
		SELECT id, url, enabled, events, headers
		FROM global_webhooks
	`)
	if err != nil {
		return nil, fmt.Errorf("reload global webhooks: %w", err)
	}
	defer rows.Close()
	var out []*hookConfig
	for rows.Next() {
		var id, endpoint string
		var enabled bool
		var events, headers json.RawMessage
		if err := rows.Scan(&id, &endpoint, &enabled, &events, &headers); err != nil {
			return nil, fmt.Errorf("reload global webhooks: %w", err)
		}
		cfg, err := newHook(id, "", endpoint, nil, nil, enabled, events, headers, true)
		if err != nil {
			return nil, err
		}
		out = append(out, cfg)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("reload global webhooks: %w", err)
	}
	return out, nil
}

func newHook(id, sessionID, endpoint string, display, owner *string, enabled bool, events, headers json.RawMessage, global bool) (*hookConfig, error) {
	flags, err := NormalizeEvents(events)
	if err != nil {
		return nil, fmt.Errorf("webhook %s events: %w", id, err)
	}
	hdrs, err := decodeHeaders(headers)
	if err != nil {
		return nil, fmt.Errorf("webhook %s: %w", id, err)
	}
	ownerID := ""
	if owner != nil {
		ownerID = *owner
	}
	return &hookConfig{
		id: id, sessionID: sessionID, ownerID: ownerID, url: endpoint,
		displayName: cloneOptional(display), headers: hdrs, enabled: enabled, events: flags, global: global,
	}, nil
}

func (d *Dispatcher) apply(sessionID string, cfgs []*hookConfig, global bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return
	}
	var current map[string]*worker
	if global {
		current = d.globals
	} else {
		current = d.sessions[sessionID]
	}
	next := make(map[string]*worker, len(cfgs))
	for _, cfg := range cfgs {
		if w := current[cfg.id]; w != nil {
			w.cfg.Store(cfg)
			next[cfg.id] = w
			continue
		}
		next[cfg.id] = d.startWorker(cfg)
	}
	for id, w := range current {
		if next[id] == nil {
			w.halt()
		}
	}
	if global {
		d.globals = next
		return
	}
	if len(next) == 0 {
		delete(d.sessions, sessionID)
		return
	}
	d.sessions[sessionID] = next
}

func (d *Dispatcher) startWorker(cfg *hookConfig) *worker {
	ctx, cancel := context.WithCancel(d.root)
	w := &worker{
		id:     cfg.id,
		disp:   d,
		queue:  make(chan delivery, queueCap),
		ctx:    ctx,
		cancel: cancel,
		done:   make(chan struct{}),
		stop:   make(chan struct{}),
	}
	w.cfg.Store(cfg)
	go w.loop()
	return w
}

func (w *worker) loop() {
	defer close(w.done)
	for {
		select {
		case <-w.ctx.Done():
			return
		case <-w.stop:
			w.drain()
			return
		case item := <-w.queue:
			if w.ctx.Err() != nil {
				return
			}
			w.deliver(item)
		}
	}
}

// drain sends what is already queued. A cancelled deadline drops the rest.
// Unload never reaches this: it cancels w.ctx and the loop returns.
func (w *worker) drain() {
	for {
		if w.deliveryCtx().Err() != nil {
			return
		}
		select {
		case item := <-w.queue:
			w.deliver(item)
		default:
			return
		}
	}
}

func (w *worker) deliver(item delivery) {
	ctx := w.deliveryCtx()
	if ctx.Err() != nil {
		return
	}
	cfg := w.cfg.Load()
	if cfg == nil {
		return
	}
	if cfg.global {
		w.disp.deliverGlobal(ctx, cfg, item)
		return
	}
	// deliverSession logs marshal, policy, and insert failures before returning them.
	_, _ = w.disp.deliverSession(ctx, cfg, item)
}

func (w *worker) deliveryCtx() context.Context {
	if hold := w.shut.Load(); hold != nil && hold.ctx != nil {
		return hold.ctx
	}
	return w.ctx
}

func (w *worker) enqueue(item delivery) {
	if w.ctx.Err() != nil {
		return
	}
	select {
	case w.queue <- item:
	default:
		w.noteDrop(item)
	}
}

func (w *worker) noteDrop(item delivery) {
	w.dropMu.Lock()
	defer w.dropMu.Unlock()
	w.dropped++
	now := clock.Now()
	if !w.lastDrop.IsZero() && now.Sub(w.lastDrop) < dropLogEvery {
		return
	}
	w.lastDrop = now
	slog.Warn("Webhook delivery queue full; events dropped",
		"webhookId", w.id,
		"sessionId", item.sessionID,
		"event", item.event,
		"count", w.dropped,
	)
}

func (w *worker) halt() { w.cancel() }

// ctxHold keeps a context in an atomic pointer. The interface itself cannot.
type ctxHold struct {
	ctx context.Context
}

func cloneOptional(v *string) *string {
	if v == nil {
		return nil
	}
	cp := *v
	return &cp
}
