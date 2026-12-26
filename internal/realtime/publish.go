package realtime

import (
	"context"
	"sync"
	"time"

	"github.com/benalexb/zappaz-go/internal/events"
)

// loadTimeout is a variable for tests.
var loadTimeout = 15 * time.Second

func (h *Hub) onChat(change events.ChatChange) {
	if change.SessionID == "" {
		return
	}
	var targets []*conn
	for _, item := range h.sockets() {
		if item.hasSession(change.SessionID) {
			targets = append(targets, item)
		}
	}
	var once sync.Once
	var snap ChatSnapshot
	var loadErr error
	for _, item := range targets {
		release := h.budgets.Acquire(item.budget)
		if release == nil {
			item.armResync()
			continue
		}
		h.wg.Add(1)
		go func() {
			defer h.wg.Done()
			defer release()
			defer item.recoverLog("Chat notification failed")
			if change.Typing != nil {
				if item.allow(change.SessionID) {
					item.chatEvent("chat.typing", change.SessionID, map[string]string{"conversationId": change.Typing.ConversationID})
				}
				return
			}
			if change.DeletedConversation != nil {
				if item.allow(change.SessionID) {
					item.chatEvent("chat.conversation.deleted", change.SessionID, map[string]string{
						"conversationId": change.DeletedConversation.ConversationID,
						"deletedAt":      change.DeletedConversation.DeletedAt,
					})
				}
				return
			}
			once.Do(func() {
				if h.loader == nil {
					return
				}
				// The subscribers share it, so one socket that closes must not cancel it.
				// A deadline, because nothing else ends a load that hangs: it holds a slot of every subscriber.
				ctx, cancel := context.WithTimeout(h.ctx, loadTimeout)
				defer cancel()
				snap, loadErr = h.loader.Load(ctx, change)
			})
			if loadErr != nil {
				item.checkFailed("Chat notification failed", loadErr)
				return
			}
			if !item.allow(change.SessionID) {
				return
			}
			if change.State != nil {
				item.chatEvent("chat.session.state", change.SessionID, stateData(change))
			}
			if len(snap.Contact) > 0 {
				item.chatEvent("chat.contact.upserted", change.SessionID, map[string]any{"contact": snap.Contact})
			}
			if len(snap.Message) > 0 {
				source := string(change.Source)
				if source == "" {
					source = string(events.SourceUpdate)
				}
				item.chatEvent("chat.message.upserted", change.SessionID, map[string]any{"message": snap.Message, "source": source})
			}
			if change.MediaID != "" && len(snap.Media) > 0 && len(snap.Message) > 0 {
				item.chatEvent("chat.media.updated", change.SessionID, map[string]any{"media": snap.Media, "message": snap.Message})
			}
			if len(snap.Conversation) > 0 {
				item.chatEvent("chat.conversation.upserted", change.SessionID, map[string]any{"conversation": snap.Conversation})
			}
		}()
	}
}

func (h *Hub) onApp(change events.AppInvalidation) {
	var webhookID *string
	if change.WebhookID != "" {
		webhookID = &change.WebhookID
	}
	event := map[string]any{
		"version":   1,
		"eventId":   eventID(),
		"resource":  change.Resource,
		"sessionId": change.SessionID,
		"webhookId": webhookID,
		"deleted":   change.Deleted,
	}
	for _, item := range h.sockets() {
		if !item.alive() {
			continue
		}
		release := h.budgets.Acquire(item.budget)
		if release == nil {
			item.armResync()
			continue
		}
		h.wg.Add(1)
		go func() {
			defer h.wg.Done()
			defer release()
			defer item.recoverLog("App notification failed")
			principal, _, err := item.principal(false)
			if err != nil {
				item.checkFailed("App notification failed", err)
				return
			}
			if principal == nil || !item.alive() {
				return
			}
			if principal.User.Role != "ADMIN" && principal.User.ID != change.OwnerID {
				return
			}
			if principal.Scope != nil && principal.Scope.Kind == "session" && principal.Scope.SessionID != change.SessionID {
				return
			}
			if change.Origin != nil && change.Origin.SocketID == item.id && change.Origin.UserID == principal.User.ID {
				return
			}
			item.send("app.invalidate", event)
		}()
	}
}

func (h *Hub) onLog(created events.WebhookLogCreated) {
	if created.Log.SessionID == nil || *created.Log.SessionID == "" {
		return
	}
	sessionID := *created.Log.SessionID
	webhookID := created.Log.WebhookID
	payload := map[string]any{"version": 1, "type": "webhook-log.created", "data": created.Log}
	for _, item := range h.sockets() {
		sub := item.logSubscription()
		if sub == nil || sub.sessionID != sessionID || sub.webhookID != webhookID || !item.alive() {
			continue
		}
		release := h.budgets.Acquire(item.budget)
		if release == nil {
			item.armResync()
			continue
		}
		h.wg.Add(1)
		go func() {
			defer h.wg.Done()
			defer release()
			defer item.recoverLog("Log notification failed")
			allowed, err := item.webhookAllowed(sessionID, webhookID)
			if err != nil {
				item.checkFailed("Log notification failed", err)
				return
			}
			item.mu.Lock()
			same := item.log != nil && item.log.version == sub.version
			if same && !allowed {
				item.log = nil
				item.logVersion++
			}
			item.mu.Unlock()
			if !same || !item.alive() {
				return
			}
			if !allowed {
				item.send("logs.revoked", map[string]string{"sessionId": sessionID, "webhookId": webhookID})
				return
			}
			item.send("logs.entry", payload)
		}()
	}
}

func (c *conn) chatEvent(event, sessionID string, data any) {
	c.send(event, map[string]any{
		"version":    1,
		"eventId":    eventID(),
		"occurredAt": isoNow(),
		"sessionId":  sessionID,
		"data":       data,
	})
}

func stateData(change events.ChatChange) map[string]any {
	payload := map[string]any{
		"sessionId":  change.SessionID,
		"connected":  change.State.Connected,
		"enabled":    change.State.Enabled,
		"syncStatus": change.State.SyncStatus,
	}
	if len(change.State.SyncProgress) > 0 {
		payload["syncProgress"] = change.State.SyncProgress
	}
	return payload
}
