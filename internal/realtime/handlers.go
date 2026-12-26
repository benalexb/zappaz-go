package realtime

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/auth"
	"github.com/benalexb/zappaz-go/internal/db/dbq"
	"github.com/coder/websocket"
	"github.com/jackc/pgx/v5"
)

func (c *conn) onEmit(frame inbound) {
	if frame.Event == "" {
		c.shutdown(websocket.StatusPolicyViolation, "")
		return
	}
	if frame.Ack == nil && frame.Event != "logs.unsubscribe" {
		return
	}
	inFlight := frame.Event != "chat.session.unsubscribe" && frame.Event != "logs.unsubscribe"
	release := c.hub.budgets.Begin(c.identity, inFlight)
	if release == nil {
		c.limited(frame)
		return
	}
	c.hub.wg.Add(1)
	go func() {
		defer c.hub.wg.Done()
		defer release()
		defer c.recoverLog("Socket subscription failed")
		c.dispatch(frame)
	}()
}

func (c *conn) limited(frame inbound) {
	if frame.Ack == nil {
		return
	}
	switch frame.Event {
	case "chat.presence.subscribe", "chat.sync.acknowledge":
		c.ack(*frame.Ack, map[string]bool{"ok": false})
	default:
		c.ack(*frame.Ack, ackErr(apperr.CodeRateLimited, "Too many subscription requests"))
	}
}

func (c *conn) dispatch(frame inbound) {
	switch frame.Event {
	case "chat.session.subscribe":
		c.sessionSub(frame, true)
	case "chat.session.unsubscribe":
		c.sessionSub(frame, false)
	case "chat.presence.subscribe":
		c.presence(frame)
	case "chat.sync.acknowledge":
		c.syncAck(frame)
	case "logs.subscribe":
		c.logsSub(frame)
	case "logs.unsubscribe":
		c.logsUnsub(frame)
	default:
	}
}

func (c *conn) sessionSub(frame inbound, subscribe bool) {
	if frame.Ack == nil {
		return
	}
	obj, sessionID, ok := oneID(frame.Data, "sessionId")
	if !ok || len(obj) != 1 {
		c.ack(*frame.Ack, ackErr(apperr.CodeValidationError, "Invalid session subscription"))
		return
	}
	if !subscribe {
		c.mu.Lock()
		delete(c.pending, sessionID)
		delete(c.sessions, sessionID)
		delete(c.access, sessionID)
		c.mu.Unlock()
		c.ack(*frame.Ack, ackSub(sessionID, false))
		return
	}
	c.mu.Lock()
	if !c.alive() {
		c.mu.Unlock()
		return
	}
	_, already := c.sessions[sessionID]
	if !already && len(c.sessions) >= maxSubscriptions {
		c.mu.Unlock()
		c.ack(*frame.Ack, ackErr(apperr.CodeRateLimited, "Subscription limit reached"))
		return
	}
	c.pendingSeq++
	token := c.pendingSeq
	c.pending[sessionID] = token
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		if c.pending[sessionID] == token {
			delete(c.pending, sessionID)
		}
		c.mu.Unlock()
	}()
	row, err := dbq.New(c.hub.pool).GetWASession(c.ctx, sessionID)
	if err != nil {
		if c.ctx.Err() != nil {
			return
		}
		if !isNoRows(err) {
			c.subFailed(*frame.Ack, err)
			return
		}
		c.ack(*frame.Ack, ackErr(apperr.CodeForbidden, "Access denied"))
		return
	}
	allowed, err := c.authorize(waSession(row))
	if err != nil {
		if c.ctx.Err() != nil {
			return
		}
		c.subFailed(*frame.Ack, err)
		return
	}
	if !allowed {
		c.ack(*frame.Ack, ackErr(apperr.CodeForbidden, "Access denied"))
		return
	}
	c.mu.Lock()
	if !c.alive() || c.pending[sessionID] != token {
		c.mu.Unlock()
		return
	}
	if _, exists := c.sessions[sessionID]; !exists && len(c.sessions) >= maxSubscriptions {
		c.mu.Unlock()
		c.ack(*frame.Ack, ackErr(apperr.CodeRateLimited, "Subscription limit reached"))
		return
	}
	c.sessions[sessionID] = struct{}{}
	delete(c.pending, sessionID)
	c.mu.Unlock()
	c.ack(*frame.Ack, ackSub(sessionID, true))
	c.chatEvent("chat.session.state", sessionID, c.statePayload(sessionID, row.Enabled))
}

// subFailed answers a subscription whose check could not be completed. The app.resync that follows
// makes the interface subscribe to its open chat or log again.
func (c *conn) subFailed(ack int64, err error) {
	c.checkFailed("Socket subscription failed", err)
	c.ack(ack, ackErr(apperr.CodeInternalServerError, "Subscription failed"))
}

func (c *conn) presence(frame inbound) {
	if frame.Ack == nil {
		return
	}
	sessionID, conversationID, ok := sessionAnd(frame.Data, "conversationId", true)
	if !ok {
		c.ack(*frame.Ack, map[string]bool{"ok": false})
		return
	}
	if !c.allow(sessionID) {
		c.ack(*frame.Ack, map[string]bool{"ok": false})
		return
	}
	if c.hub.engine == nil {
		c.ack(*frame.Ack, map[string]bool{"ok": false})
		return
	}
	ok, err := c.hub.engine.SubscribePresence(c.ctx, sessionID, conversationID)
	if err != nil {
		if c.ctx.Err() == nil {
			slog.Error("Chat presence subscription failed", "err", err)
		}
		c.ack(*frame.Ack, map[string]bool{"ok": false})
		return
	}
	c.ack(*frame.Ack, map[string]bool{"ok": ok})
}

func (c *conn) syncAck(frame inbound) {
	if frame.Ack == nil {
		return
	}
	sessionID, errorID, ok := sessionAnd(frame.Data, "errorId", true)
	if !ok {
		c.ack(*frame.Ack, map[string]bool{"ok": false})
		return
	}
	if !c.allow(sessionID) {
		c.ack(*frame.Ack, map[string]bool{"ok": false})
		return
	}
	if c.hub.engine == nil {
		c.ack(*frame.Ack, map[string]bool{"ok": false})
		return
	}
	if err := c.hub.engine.AckSyncError(c.ctx, sessionID, errorID); err != nil {
		if c.ctx.Err() == nil {
			slog.Error("History sync acknowledgement failed", "err", err)
		}
		c.ack(*frame.Ack, map[string]bool{"ok": false})
		return
	}
	c.ack(*frame.Ack, map[string]bool{"ok": true})
}

func (c *conn) logsSub(frame inbound) {
	if frame.Ack == nil {
		return
	}
	sessionID, webhookID, ok := sessionAnd(frame.Data, "webhookId", false)
	if !ok {
		c.ack(*frame.Ack, ackErr(apperr.CodeValidationError, "Invalid log subscription"))
		return
	}
	c.clearLog()
	version := c.currentLogVersion()
	allowed, err := c.webhookAllowed(sessionID, webhookID)
	if c.ctx.Err() != nil {
		return
	}
	if err != nil {
		c.subFailed(*frame.Ack, err)
		return
	}
	if !allowed {
		c.ack(*frame.Ack, ackErr(apperr.CodeForbidden, "Access denied"))
		return
	}
	c.mu.Lock()
	if !c.alive() || c.logVersion != version {
		c.mu.Unlock()
		return
	}
	c.log = &logSub{sessionID: sessionID, webhookID: webhookID, version: version}
	c.mu.Unlock()
	c.ack(*frame.Ack, ackLog(sessionID, webhookID, true))
}

func (c *conn) logsUnsub(frame inbound) {
	sessionID, webhookID, ok := sessionAnd(frame.Data, "webhookId", false)
	if !ok {
		return
	}
	c.mu.Lock()
	if c.log == nil || (c.log.sessionID == sessionID && c.log.webhookID == webhookID) {
		c.logVersion++
		c.log = nil
	}
	c.mu.Unlock()
	if frame.Ack != nil {
		c.ack(*frame.Ack, ackLog(sessionID, webhookID, false))
	}
}

// webhookAllowed reports whether the socket's caller, read again now, may see the webhook's logs.
// An error means that the check could not be completed.
func (c *conn) webhookAllowed(sessionID, webhookID string) (bool, error) {
	session, found, err := c.webhookSession(sessionID, webhookID)
	if err != nil || !found {
		return false, err
	}
	ok, err := c.authorize(session)
	return ok && c.alive(), err
}

// webhookSession loads the session when the webhook belongs to it. found is false when either
// does not exist. A database failure is returned.
func (c *conn) webhookSession(sessionID, webhookID string) (session auth.WASession, found bool, err error) {
	_, err = dbq.New(c.hub.pool).WebhookBelongsToSession(c.ctx, dbq.WebhookBelongsToSessionParams{
		ID: webhookID, SessionID: sessionID,
	})
	if isNoRows(err) {
		return auth.WASession{}, false, nil
	}
	if err != nil {
		return auth.WASession{}, false, fmt.Errorf("load webhook: %w", err)
	}
	row, err := dbq.New(c.hub.pool).GetWASession(c.ctx, sessionID)
	if isNoRows(err) {
		return auth.WASession{}, false, nil
	}
	if err != nil {
		return auth.WASession{}, false, fmt.Errorf("load session: %w", err)
	}
	return waSession(row), true, nil
}

func (c *conn) clearLog() {
	c.mu.Lock()
	c.logVersion++
	c.log = nil
	c.mu.Unlock()
}

func (c *conn) currentLogVersion() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.logVersion
}

// recheckLog revokes the log subscription when principal, just resolved, may no longer see it.
// An error means that the check could not be completed, and nothing is revoked.
func (c *conn) recheckLog(sub logSub, principal *auth.Principal) error {
	c.mu.Lock()
	current := c.log
	c.mu.Unlock()
	if current == nil || current.version != sub.version {
		return nil
	}
	session, found, err := c.webhookSession(sub.sessionID, sub.webhookID)
	if err != nil {
		return err
	}
	if found && c.hub.auth.SessionAllowed(principal, session) && c.alive() {
		return nil
	}
	c.mu.Lock()
	if c.log != nil && c.log.version == sub.version {
		c.log = nil
		c.logVersion++
	}
	c.mu.Unlock()
	c.send("logs.revoked", map[string]string{"sessionId": sub.sessionID, "webhookId": sub.webhookID})
	return nil
}

func (c *conn) statePayload(sessionID string, enabled bool) map[string]any {
	status := "idle"
	var progress json.RawMessage
	connected := false
	if c.hub.engine != nil {
		connected = c.hub.engine.Connected(sessionID)
		view := c.hub.engine.Sync(sessionID)
		if view.Status != "" {
			status = view.Status
		}
		progress = view.Progress
	}
	payload := map[string]any{
		"sessionId":  sessionID,
		"connected":  connected,
		"enabled":    enabled,
		"syncStatus": status,
	}
	if len(progress) > 0 {
		payload["syncProgress"] = progress
	}
	return payload
}

func (c *conn) recoverLog(message string) {
	if rec := recover(); rec != nil && c.ctx.Err() == nil {
		slog.Error(message, "err", rec)
	}
}

func waSession(row dbq.GetWASessionRow) auth.WASession {
	return auth.WASession{ID: row.ID, UserID: row.UserID, Enabled: row.Enabled}
}

func isNoRows(err error) bool { return errors.Is(err, pgx.ErrNoRows) }

func oneID(raw json.RawMessage, key string) (map[string]json.RawMessage, string, bool) {
	obj, ok := exactFields(raw, key)
	if !ok {
		return nil, "", false
	}
	value, ok := jsonString(obj[key])
	if !ok || !boundedID(value) {
		return nil, "", false
	}
	return obj, value, true
}

func sessionAnd(raw json.RawMessage, extra string, uuidValue bool) (string, string, bool) {
	obj, ok := exactFields(raw, "sessionId", extra)
	if !ok {
		return "", "", false
	}
	sessionID, ok := jsonString(obj["sessionId"])
	if !ok || !boundedID(sessionID) {
		return "", "", false
	}
	value, ok := jsonString(obj[extra])
	if !ok || !boundedID(value) {
		return "", "", false
	}
	if uuidValue && !isUUID(value) {
		return "", "", false
	}
	return sessionID, value, true
}

func exactFields(raw json.RawMessage, keys ...string) (map[string]json.RawMessage, bool) {
	obj, err := jsonObject(raw)
	if err != nil || len(obj) != len(keys) {
		return nil, false
	}
	for _, key := range keys {
		if _, ok := obj[key]; !ok {
			return nil, false
		}
	}
	return obj, true
}

func ackErr(code apperr.Code, message string) map[string]any {
	return map[string]any{"ok": false, "error": map[string]string{"code": string(code), "message": message}}
}

func ackSub(sessionID string, subscribed bool) map[string]any {
	return map[string]any{"ok": true, "data": map[string]any{"sessionId": sessionID, "subscribed": subscribed}}
}

func ackLog(sessionID, webhookID string, subscribed bool) map[string]any {
	return map[string]any{"ok": true, "data": map[string]any{
		"sessionId": sessionID, "webhookId": webhookID, "subscribed": subscribed,
	}}
}
