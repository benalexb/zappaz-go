package realtime

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/events"
)

const (
	// chatQueueMax bounds the changes of one session that wait to be sent.
	chatQueueMax = 256
	// chatLoads bounds the snapshots that load at the same time, so that history imports leave
	// most of the database pool to the requests.
	chatLoads = 4
)

// Variables for tests.
var (
	// queryTimeout limits the load of a snapshot and each query of an access check. Nothing else
	// ends one that hangs, and the later events of the session wait for it.
	queryTimeout = 5 * time.Second
	// chatWaitMax is how long a change can wait before a reload is the faster way to show it.
	chatWaitMax = 5 * time.Second
)

type queuedChat struct {
	change events.ChatChange
	at     time.Time
}

// onChat queues a change for the sockets that are subscribed to its session. Each session has
// one worker, which keeps its events in order. The sockets do not take a work slot of their
// user: several tabs would use all four for one change, and lose events and refuse requests.
func (h *Hub) onChat(change events.ChatChange) {
	if change.SessionID == "" {
		return
	}
	targets := h.subscribers(change)
	if len(targets) == 0 {
		return
	}
	if h.queueChat(change) {
		// The dropped changes were for all of them, also when this one is for one user.
		armResync(h.subscribers(events.ChatChange{SessionID: change.SessionID}))
	}
}

// queueChat reports whether it had to drop the changes that waited.
func (h *Hub) queueChat(change events.ChatChange) (dropped bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return false
	}
	queue, running := h.chats[change.SessionID]
	if len(queue) >= chatQueueMax {
		// The reload covers all of them. Sending the old ones after it would bring back old
		// states, and dropping the new one would lose the state that is true now.
		queue, dropped = nil, true
	}
	h.chats[change.SessionID] = append(queue, queuedChat{change: change, at: clock.Now()})
	if !running {
		h.wg.Add(1)
		go h.deliverChats(change.SessionID)
	}
	return dropped
}

// deliverChats runs until the session's queue is empty. The map entry exists while it runs.
func (h *Hub) deliverChats(sessionID string) {
	defer h.wg.Done()
	for {
		h.mu.Lock()
		queue := h.chats[sessionID]
		if len(queue) == 0 || h.closed {
			delete(h.chats, sessionID)
			h.mu.Unlock()
			return
		}
		late := len(queue) > 1 && clock.Now().Sub(queue[0].at) > chatWaitMax
		if late {
			queue = queue[len(queue)-1:]
		}
		h.chats[sessionID] = queue[1:]
		h.mu.Unlock()
		if late {
			armResync(h.subscribers(events.ChatChange{SessionID: sessionID}))
		}
		h.deliverChat(queue[0].change)
	}
}

func (h *Hub) deliverChat(change events.ChatChange) {
	targets := h.subscribers(change)
	if len(targets) == 0 {
		return
	}
	snap, err := h.loadChat(change)
	// At the same time, so that a check that hangs does not hold back the other sockets.
	var wg sync.WaitGroup
	for _, item := range targets {
		wg.Go(func() {
			defer item.recoverLog("Chat notification failed")
			if err != nil {
				item.checkFailed("Chat notification failed", err)
				return
			}
			if item.allow(change.SessionID) {
				item.sendChat(change, snap)
			}
		})
	}
	wg.Wait()
}

func (h *Hub) loadChat(change events.ChatChange) (snap ChatSnapshot, err error) {
	if h.loader == nil || change.Typing != nil || change.DeletedConversation != nil || change.ForUser != nil {
		return ChatSnapshot{}, nil
	}
	// For one change only: a long import must not keep the other sessions waiting.
	h.chatSlots <- struct{}{}
	defer func() { <-h.chatSlots }()
	defer func() {
		if rec := recover(); rec != nil {
			err = fmt.Errorf("load chat snapshot: panic: %v", rec)
		}
	}()
	// Not a socket's context: the subscribers share the result, so one that closes must not cancel it.
	ctx, cancel := context.WithTimeout(h.ctx, queryTimeout)
	defer cancel()
	return h.loader.Load(ctx, change)
}

// subscribers are the sockets that get the change.
func (h *Hub) subscribers(change events.ChatChange) []*conn {
	var out []*conn
	for _, item := range h.sockets() {
		if item.hasSession(change.SessionID) && (change.ForUser == nil || item.apiKey == "" && item.userID == change.ForUser.UserID) {
			out = append(out, item)
		}
	}
	return out
}

func armResync(targets []*conn) {
	for _, item := range targets {
		item.armResync()
	}
}

func (c *conn) sendChat(change events.ChatChange, snap ChatSnapshot) {
	if change.Typing != nil {
		c.chatEvent("chat.typing", change.SessionID, map[string]string{"conversationId": change.Typing.ConversationID})
		return
	}
	if change.DeletedConversation != nil {
		c.chatEvent("chat.conversation.deleted", change.SessionID, map[string]string{
			"conversationId": change.DeletedConversation.ConversationID,
			"deletedAt":      change.DeletedConversation.DeletedAt,
		})
		return
	}
	if change.ForUser != nil {
		c.chatEvent(change.ForUser.Event, change.SessionID, change.ForUser.Data)
		return
	}
	if change.State != nil {
		c.chatEvent("chat.session.state", change.SessionID, stateData(change))
	}
	if len(snap.Contact) > 0 {
		c.chatEvent("chat.contact.upserted", change.SessionID, map[string]any{"contact": snap.Contact})
	}
	if len(snap.Message) > 0 {
		source := string(change.Source)
		if source == "" {
			source = string(events.SourceUpdate)
		}
		c.chatEvent("chat.message.upserted", change.SessionID, map[string]any{"message": snap.Message, "source": source})
	}
	if change.MediaID != "" && len(snap.Media) > 0 && len(snap.Message) > 0 {
		c.chatEvent("chat.media.updated", change.SessionID, map[string]any{"media": snap.Media, "message": snap.Message})
	}
	if len(snap.Conversation) > 0 {
		c.chatEvent("chat.conversation.upserted", change.SessionID, map[string]any{"conversation": snap.Conversation})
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
