package webhooks

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/buildinfo"
	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/pgtext"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

const (
	maxWebhookResponse = 64 * 1024
	postTimeout        = 15 * time.Second
	acceptHeader       = "application/json, text/plain, */*"
	msgRetryMissing    = "Webhook log not found or has no payload to retry"
)

// Session deliveries use event, payload, session. Global deliveries use event, session, payload.
// connection.update globals omit payload. Session objects differ in key order.
type sessionEnvelope struct {
	Event   string          `json:"event"`
	Payload json.RawMessage `json:"payload"`
	Session sessionObject   `json:"session"`
}

type sessionObject struct {
	ID     string  `json:"id"`
	Status string  `json:"status"`
	JID    *string `json:"jid"`
}

type globalEnvelope struct {
	Event   string          `json:"event"`
	Session globalObject    `json:"session"`
	Payload json.RawMessage `json:"payload"`
}

type globalConnectionEnvelope struct {
	Event   string       `json:"event"`
	Session globalObject `json:"session"`
}

type globalObject struct {
	ID     string  `json:"id"`
	JID    *string `json:"jid"`
	Status string  `json:"status"`
}

type responseLog struct {
	Status  *int `json:"status"`
	Data    any  `json:"data"`
	Headers any  `json:"headers"`
}

var errJIDNotReady = errors.New("session jid not ready")

// Retry delivers one stored payload now, ignoring enabled and the event map.
func (d *Dispatcher) Retry(ctx context.Context, sessionID, webhookID, logID string) (LogDTO, error) {
	if d.rt == nil || !d.rt.Loaded(sessionID) {
		return LogDTO{}, apperr.New(http.StatusNotFound, apperr.CodeSessionNotEnabled, "Session not enabled")
	}
	if d.pool == nil {
		return LogDTO{}, errors.New("retry webhook: nil pool")
	}
	row, err := d.loadRetry(ctx, sessionID, webhookID, logID)
	if err != nil {
		return LogDTO{}, err
	}
	if !KnownEvent(row.event) {
		slog.Warn(fmt.Sprintf("WebhookLog has unknown event: %s", row.event),
			"sessionId", sessionID, "webhookId", webhookID, "logId", logID)
		return LogDTO{}, apperr.New(http.StatusNotFound, apperr.CodeWebhookLogNotFound, msgRetryMissing)
	}
	status, jid := d.rt.Snapshot(sessionID)
	parent := logID
	item := delivery{
		event: row.event, payload: row.payload, sessionID: sessionID,
		status: status, jid: cloneOptional(jid), url: row.endpoint, parentLogID: &parent,
	}
	dto, err := d.deliverSession(ctx, row.cfg, item)
	if policyRefusal(err) {
		return LogDTO{}, apperr.New(http.StatusNotFound, apperr.CodeWebhookLogNotFound, msgRetryMissing)
	}
	if err != nil {
		return LogDTO{}, err
	}
	return dto, nil
}

type retryRow struct {
	event    string
	payload  json.RawMessage
	endpoint string
	cfg      *hookConfig
}

func (d *Dispatcher) loadRetry(ctx context.Context, sessionID, webhookID, logID string) (retryRow, error) {
	var event, logURL *string
	var payload json.RawMessage
	var hookURL string
	var display *string
	var headers json.RawMessage
	var owner *string
	err := d.pool.QueryRow(ctx, `
		SELECT l.event, l.url, l.payload, w.url, w.display_name, w.headers, s.user_id
		FROM webhook_logs l
		JOIN webhooks w ON w.id = l.webhook_id
		JOIN wa_sessions s ON s.id = w.wa_session_id
		WHERE l.id = $1 AND l.webhook_id = $2 AND l.session_id = $3
	`, logID, webhookID, sessionID).Scan(&event, &logURL, &payload, &hookURL, &display, &headers, &owner)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && len(payload) == 0) {
		return retryRow{}, apperr.New(http.StatusNotFound, apperr.CodeWebhookLogNotFound, msgRetryMissing)
	}
	if err != nil {
		return retryRow{}, fmt.Errorf("load webhook log %s: %w", logID, err)
	}
	cfg, err := newHook(webhookID, sessionID, hookURL, display, owner, true, json.RawMessage(`{}`), cloneRaw(headers), false)
	if err != nil {
		return retryRow{}, err
	}
	name := ""
	if event != nil {
		name = *event
	}
	endpoint := hookURL
	if logURL != nil && *logURL != "" {
		endpoint = *logURL
	}
	return retryRow{event: name, payload: cloneRaw(payload), endpoint: endpoint, cfg: cfg}, nil
}

func (d *Dispatcher) deliverSession(ctx context.Context, cfg *hookConfig, item delivery) (LogDTO, error) {
	endpoint := cfg.url
	if item.url != "" {
		endpoint = item.url
	}
	body, err := sessionBody(item)
	if err != nil {
		slog.Error("webhook payload marshal failed", "event", item.event, "sessionId", item.sessionID, "error", err.Error())
		return LogDTO{}, err
	}
	resp, err := d.post(ctx, endpoint, cfg.headers, body)
	if policyRefusal(err) {
		logSession(item.event, cfg.id, endpoint, item.sessionID, err, nil)
		return LogDTO{}, err
	}
	dto, ierr := d.insertLog(ctx, cfg, item, endpoint, resp)
	if ierr != nil {
		slog.Warn(fmt.Sprintf("Error logging webhook event: %s, webhook: %s", item.event, cfg.id),
			"sessionId", item.sessionID, "error", ierr.Error())
		logSession(item.event, cfg.id, endpoint, item.sessionID, err, resp)
		return LogDTO{}, ierr
	}
	if d.pub.Log != nil {
		d.pub.Log(dto)
	}
	if d.pub.App != nil {
		d.pub.App(ctx, "logs", item.sessionID, cfg.id, cfg.ownerID)
	}
	logSession(item.event, cfg.id, endpoint, item.sessionID, err, resp)
	return dto, nil
}

func (d *Dispatcher) deliverGlobal(ctx context.Context, cfg *hookConfig, item delivery) {
	jid, err := d.readyJID(ctx, item)
	if err != nil {
		logGlobal(item, cfg, err, nil)
		return
	}
	body, err := globalBody(item, jid)
	if err != nil {
		slog.Error("webhook payload marshal failed", "event", item.event, "sessionId", item.sessionID, "error", err.Error())
		return
	}
	resp, err := d.post(ctx, cfg.url, cfg.headers, body)
	logGlobal(item, cfg, err, resp)
}

// readyJID waits only in the worker. An open session with no JID gets one WaitJID call.
func (d *Dispatcher) readyJID(ctx context.Context, item delivery) (*string, error) {
	if item.status != "open" || !jidEmpty(item.jid) {
		return item.jid, nil
	}
	if d.rt == nil {
		return nil, errJIDNotReady
	}
	waitCtx, cancel := context.WithTimeout(ctx, jidWait)
	defer cancel()
	got, ok := d.rt.WaitJID(waitCtx, item.sessionID)
	if !ok || got == "" {
		return nil, errJIDNotReady
	}
	return &got, nil
}

func (d *Dispatcher) post(ctx context.Context, endpoint string, headers map[string]string, body []byte) (*PostResult, error) {
	ctx, cancel := context.WithTimeout(ctx, postTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", acceptHeader)
	req.Header.Set("User-Agent", "zappaz/"+buildinfo.Version)
	for name, value := range headers {
		req.Header.Set(name, value)
	}
	if d.client == nil {
		return nil, errors.New("nil outbound client")
	}
	return d.client.Do(ctx, req, maxWebhookResponse)
}

func (d *Dispatcher) insertLog(ctx context.Context, cfg *hookConfig, item delivery, endpoint string, resp *PostResult) (LogDTO, error) {
	response, err := json.Marshal(responseLog{Status: statusCode(resp), Headers: headerValue(resp)})
	if err != nil {
		return LogDTO{}, fmt.Errorf("encode webhook response: %w", err)
	}
	id, err := uuid.NewV7()
	if err != nil {
		return LogDTO{}, fmt.Errorf("webhook log id: %w", err)
	}
	payload := item.payload
	if len(payload) == 0 {
		payload = json.RawMessage("null")
	}
	payload = pgtext.CleanJSON(payload)
	dto, err := scanLog(d.pool.QueryRow(ctx, `
		INSERT INTO webhook_logs (
			id, webhook_id, parent_log_id, session_id, event, url,
			webhook_display_name, response, payload, message_id, created_at
		) VALUES (
			$1, $2, $3, $4, $5, $6, $7, $8::jsonb, $9::jsonb, $10, $11
		)
		RETURNING id, webhook_id, created_at, response, url, event, session_id,
		          webhook_display_name, payload, message_id, parent_log_id
	`, id.String(), cfg.id, item.parentLogID, item.sessionID, item.event, endpoint,
		cfg.displayName, string(response), string(payload), messageID(payload), clock.Now()))
	if err != nil {
		return LogDTO{}, fmt.Errorf("insert webhook log: %w", err)
	}
	dto.Response = cloneRaw(dto.Response)
	dto.Payload = cloneRaw(dto.Payload)
	return dto, nil
}

func sessionBody(item delivery) ([]byte, error) {
	return json.Marshal(sessionEnvelope{
		Event:   item.event,
		Payload: nullPayload(item.payload),
		Session: sessionObject{ID: item.sessionID, Status: item.status, JID: item.jid},
	})
}

func globalBody(item delivery, jid *string) ([]byte, error) {
	session := globalObject{ID: item.sessionID, JID: jid, Status: item.status}
	if item.omitPayload {
		return json.Marshal(globalConnectionEnvelope{Event: item.event, Session: session})
	}
	return json.Marshal(globalEnvelope{Event: item.event, Session: session, Payload: nullPayload(item.payload)})
}

func nullPayload(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return json.RawMessage("null")
	}
	return raw
}

func statusCode(resp *PostResult) *int {
	if resp == nil {
		return nil
	}
	status := resp.Status
	return &status
}

func headerValue(resp *PostResult) any {
	if resp == nil {
		return nil
	}
	return foldHeaders(resp.Header)
}

func foldHeaders(h http.Header) any {
	if h == nil {
		return nil
	}
	out := make(map[string]any, len(h))
	for key, values := range h {
		if len(values) == 0 {
			continue
		}
		name := strings.ToLower(key)
		if len(values) == 1 {
			out[name] = values[0]
			continue
		}
		if name == "set-cookie" {
			copied := make([]string, len(values))
			copy(copied, values)
			out[name] = copied
			continue
		}
		out[name] = strings.Join(values, ", ")
	}
	return out
}

func messageID(payload json.RawMessage) *string {
	if value, ok := jsonPathString(payload, "message", "messageId"); ok {
		return &value
	}
	if value, ok := jsonPathString(payload, "data", "key", "id"); ok {
		return &value
	}
	return nil
}

func jsonPathString(raw json.RawMessage, path ...string) (string, bool) {
	cur := raw
	for i, key := range path {
		if len(cur) == 0 || cur[0] != '{' {
			return "", false
		}
		var obj map[string]json.RawMessage
		if err := json.Unmarshal(cur, &obj); err != nil {
			return "", false
		}
		next, ok := obj[key]
		if !ok {
			return "", false
		}
		if i == len(path)-1 {
			if len(next) == 0 || next[0] != '"' {
				return "", false
			}
			var value string
			if err := json.Unmarshal(next, &value); err != nil {
				return "", false
			}
			return value, true
		}
		cur = next
	}
	return "", false
}

func policyRefusal(err error) bool {
	// ErrNotPermitted cannot be named here. Its Error string, and the two sibling refusals, are exact.
	for err != nil {
		switch err.Error() {
		case "Invalid outbound URL", "Outbound destination is not permitted", "Outbound transport headers cannot be overridden":
			return true
		}
		err = errors.Unwrap(err)
	}
	return false
}

func logSession(event, webhookID, endpoint, sessionID string, err error, resp *PostResult) {
	status := statusCode(resp)
	if err == nil && status != nil && *status >= 200 && *status < 300 {
		slog.Info(fmt.Sprintf("Forwarded event: %s, webhook: %s", event, webhookID))
		return
	}
	slog.Warn(fmt.Sprintf("Error forwarding event: %s, webhook: %s", event, webhookID),
		"url", stripURL(endpoint), "sessionId", sessionID, "error", outcomeError(err, status))
}

func logGlobal(item delivery, cfg *hookConfig, err error, resp *PostResult) {
	status := statusCode(resp)
	fields := []any{
		"sessionId", item.sessionID,
		"sessionStatus", item.status,
		"webhookId", cfg.id,
		"webhookUrl", stripURL(cfg.url),
	}
	if err == nil && status != nil && *status == http.StatusOK {
		slog.Info(fmt.Sprintf("Forwarded event: %s, global webhook: %s", item.event, cfg.id), fields...)
		return
	}
	fields = append(fields, "error", outcomeError(err, status))
	slog.Warn(fmt.Sprintf("Error forwarding event: %s, global webhook: %s", item.event, cfg.id), fields...)
}

func outcomeError(err error, status *int) string {
	if err != nil {
		return err.Error()
	}
	if status == nil {
		return "no response"
	}
	return fmt.Sprintf("status: %d", *status)
}

func stripURL(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	parsed.User = nil
	parsed.RawQuery = ""
	parsed.ForceQuery = false
	parsed.Fragment = ""
	return parsed.String()
}

func jidEmpty(jid *string) bool {
	return jid == nil || *jid == ""
}

func cloneRaw(raw json.RawMessage) json.RawMessage {
	if raw == nil {
		return nil
	}
	return append(json.RawMessage(nil), raw...)
}
