package wa

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/benalexb/zappaz-go/internal/clock"
	appev "github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/wa/jidutil"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

type connectionUpdate struct {
	Connection     string          `json:"connection"`
	QR             *string         `json:"qr"`
	IsNewLogin     bool            `json:"isNewLogin"`
	LastDisconnect *lastDisconnect `json:"lastDisconnect"`
}

type lastDisconnect struct {
	StatusCode *int   `json:"statusCode"`
	Reason     string `json:"reason"`
	Date       string `json:"date"`
}

func (rt *Runtime) dispatch(ctx context.Context, gen uint64, evt any) bool {
	switch evt := evt.(type) {
	case *events.Connected:
		rt.onConnected(ctx, gen)
	case *events.Disconnected:
		rt.onDisconnected(ctx, gen)
	case *events.PairSuccess:
		rt.onPaired(ctx, gen, evt)
	case *events.StreamReplaced:
		rt.onStreamReplaced(ctx, gen)
	case *events.LoggedOut:
		rt.onLoggedOut(ctx, gen, evt)
	case *events.TemporaryBan:
		rt.onTemporaryBan(ctx, gen, evt)
	case *events.ClientOutdated:
		rt.onClientOutdated(ctx, gen)
	case *events.ConnectFailure:
		rt.onConnectFailure(ctx, gen, evt)
	case *events.ChatPresence:
		rt.onChatPresence(ctx, evt)
	case *events.Presence:
		rt.onPresence(evt)
	case *events.Message:
		if notif := historyNotification(evt); notif != nil && !rt.onHistoryNotification(gen, evt.Info.ID, notif) {
			return false
		}
		return rt.onMessage(ctx, evt)
	case *events.Receipt:
		return rt.onReceipt(ctx, evt)
	case *events.Contact:
		return rt.onContact(ctx, evt)
	case *events.PushName:
		return rt.onPushName(ctx, evt)
	case *events.Picture:
		return rt.onPicture(ctx, evt)
	case *events.ClearChat:
		return rt.onClear(ctx, evt)
	case *events.DeleteForMe:
		return rt.onDeleteForMe(ctx, evt)
	case *events.DeleteChat:
		return rt.onDeleteChat(evt)
	case *events.Archive:
		return rt.onArchive(ctx, evt)
	case *events.Mute:
		return rt.onMute(ctx, evt)
	case *events.Pin:
		return rt.onPin(ctx, evt)
	case *events.MarkChatAsRead:
		return rt.onMarkRead(ctx, evt)
	case *events.CallOffer:
		rt.onCall(ctx, callInput{meta: evt.BasicCallMeta, status: "offer", video: callVideo(evt.Data), offer: true})
	case *events.CallOfferNotice:
		rt.onCall(ctx, callInput{meta: evt.BasicCallMeta, status: "offer", video: evt.Media == "video", group: evt.Type == "group", offer: true})
	case *events.CallAccept:
		rt.onCall(ctx, callInput{meta: evt.BasicCallMeta, status: "accept"})
	case *events.CallReject:
		rt.onCall(ctx, callInput{meta: evt.BasicCallMeta, status: "reject"})
	case *events.CallTerminate:
		status := "terminate"
		if evt.Reason == "timeout" {
			status = "timeout"
		}
		rt.onCall(ctx, callInput{meta: evt.BasicCallMeta, status: status})
	case *events.JoinedGroup:
		return rt.onJoinedGroup(ctx, evt)
	case *events.GroupInfo:
		return rt.onGroupInfo(ctx, evt)
	case *events.Blocklist:
		rt.onBlocklist(evt)
	case *events.LabelEdit:
		rt.onLabelEdit(evt)
	case *events.LabelAssociationChat:
		rt.onLabelAssociation(evt)
	case *events.MediaRetry:
		return rt.onMediaRetry(ctx, evt)
	case *events.KeepAliveTimeout, *events.KeepAliveRestored, *events.StreamError, *events.OfflineSyncPreview, *events.OfflineSyncCompleted, *events.UndecryptableMessage:
		slog.Debug("whatsapp event", "sessionId", rt.id, "type", eventType(evt))
	default:
		slog.Debug("whatsapp event", "sessionId", rt.id, "type", eventType(evt))
	}
	return true
}

func (rt *Runtime) onConnected(ctx context.Context, gen uint64) {
	rt.mu.Lock()
	cli := rt.client
	online := rt.cfg.MarkOnlineOnConnect
	if rt.gen != gen || rt.marked || rt.logout != nil {
		rt.mu.Unlock()
		return
	}
	rt.mu.Unlock()
	user, lid := "", ""
	if cli != nil {
		user = cli.UserJID()
		lid = cli.LID()
	}
	now := clock.Now()
	rt.mu.Lock()
	if rt.gen != gen || rt.marked || rt.logout != nil {
		rt.mu.Unlock()
		return
	}
	rt.status = "open"
	rt.qrCode = ""
	rt.qrB64 = nil
	rt.connected = &now
	rt.disconnected = nil
	if user != "" {
		rt.jid = user
	}
	if lid != "" {
		rt.jidAlt = lid
	}
	rt.changedLocked()
	bg := rt.bg
	rt.mu.Unlock()
	rt.persist(ctx)
	rt.forwardConnection("open", nil, false, nil)
	rt.publishState()
	if cli == nil {
		return
	}
	if err := cli.SendPresence(ctx, online); err != nil && !isNoPushName(err) {
		slog.Debug("send presence", "sessionId", rt.id, "err", err)
	}
	// Best-effort, after presence. A failure must not drop the socket. pending ends in Engine.Stop.
	rt.pending.Add(1)
	go func() {
		defer rt.pending.Done()
		if err := rt.engine.RefreshProfilePicture(bg, rt.id); err != nil {
			slog.Error("Failed to refresh session profile picture", "sessionId", rt.id, "err", err)
		}
		if err := rt.loadGroupNames(bg, cli); err != nil {
			slog.Error("Failed to load group names", "sessionId", rt.id, "err", err)
		}
	}()
}

func (rt *Runtime) onDisconnected(ctx context.Context, gen uint64) {
	if !rt.allowReconnect(gen) {
		return // Stop closed the connection
	}
	now := clock.Now()
	if !rt.setClosed(gen, now, false) {
		return
	}
	rt.persist(ctx)
	code := 428
	rt.forwardConnection("close", nil, false, &lastDisconnect{StatusCode: &code, Reason: "connection_closed", Date: iso(now)})
	rt.publishState()
	rt.mu.Lock()
	// whatsmeow reconnects at the same time. When the session is open again by now, no event would correct connecting.
	if rt.gen != gen || rt.marked || rt.logout != nil || rt.status != "close" {
		rt.mu.Unlock()
		return
	}
	rt.status = "connecting"
	rt.changedLocked()
	rt.mu.Unlock()
	rt.persist(ctx)
	rt.forwardConnection("connecting", nil, false, nil)
	rt.publishState()
}

func (rt *Runtime) onPaired(ctx context.Context, gen uint64, evt *events.PairSuccess) {
	rt.mu.Lock()
	if rt.gen != gen || rt.marked || rt.logout != nil {
		rt.mu.Unlock()
		return
	}
	rt.deviceJID = evt.ID.String()
	rt.qrCode = ""
	rt.qrB64 = nil
	rt.changedLocked()
	rt.mu.Unlock()
	rt.persist(ctx)
	rt.forwardConnection("connecting", nil, true, nil)
	rt.publishState()
}

func (rt *Runtime) onStreamReplaced(ctx context.Context, gen uint64) {
	now := clock.Now()
	rt.mu.Lock()
	cli := rt.client
	if rt.gen != gen || rt.marked || rt.logout != nil {
		rt.mu.Unlock()
		return
	}
	rt.status = "close"
	rt.disconnected = &now
	rt.changedLocked()
	rt.mu.Unlock()
	if cli != nil {
		cli.SetAutoReconnect(false)
		cli.Disconnect()
	}
	rt.persist(ctx)
	code := 440
	rt.forwardConnection("close", nil, false, &lastDisconnect{StatusCode: &code, Reason: "replaced", Date: iso(now)})
	rt.publishState()
}

func (rt *Runtime) onLoggedOut(ctx context.Context, gen uint64, evt *events.LoggedOut) {
	if !evt.OnConnect || evt.Reason == events.ConnectFailureLoggedOut {
		_ = rt.beginLogout(ctx, true)
		return
	}
	reason := "locked"
	code := 403
	if evt.Reason == events.ConnectFailureUnknownLogout {
		reason = "banned"
		code = 406
	}
	rt.keepMessagesClose(ctx, gen, code, reason)
}

func (rt *Runtime) onTemporaryBan(ctx context.Context, gen uint64, evt *events.TemporaryBan) {
	slog.Warn("whatsapp temporary ban", "sessionId", rt.id, "code", int(evt.Code), "expire", evt.Expire.String())
	if cli, device := rt.keepMessagesClose(ctx, gen, 402, "temporary_ban"); cli != nil {
		if err := rt.deleteLogin(ctx, cli, device); err != nil {
			slog.Warn("delete whatsapp login after a ban", "sessionId", rt.id, "err", err)
		}
	}
}

func (rt *Runtime) onClientOutdated(ctx context.Context, gen uint64) {
	slog.Error("WhatsApp rejected the client version; update whatsmeow", "sessionId", rt.id)
	now := clock.Now()
	if !rt.setClosed(gen, now, false) {
		return
	}
	rt.stopReconnect(gen)
	rt.persist(ctx)
	code := 405
	rt.forwardConnection("close", nil, false, &lastDisconnect{StatusCode: &code, Reason: "client_outdated", Date: iso(now)})
	rt.publishState()
}

func (rt *Runtime) onConnectFailure(ctx context.Context, gen uint64, evt *events.ConnectFailure) {
	slog.Warn("whatsapp connect failure", "sessionId", rt.id, "code", int(evt.Reason))
	now := clock.Now()
	if !rt.setClosed(gen, now, false) {
		return
	}
	rt.stopReconnect(gen)
	rt.persist(ctx)
	code := int(evt.Reason)
	rt.forwardConnection("close", nil, false, &lastDisconnect{StatusCode: &code, Reason: "connect_failure", Date: iso(now)})
	rt.publishState()
}

// keepMessagesClose clears the identity columns and leaves chat rows in place. It returns the client that it closed and
// the device, or nil when a logout or a delete already uses that client.
func (rt *Runtime) keepMessagesClose(ctx context.Context, gen uint64, code int, reason string) (cli Client, device string) {
	now := clock.Now()
	rt.mu.Lock()
	if rt.gen != gen || rt.marked || rt.logout != nil {
		rt.mu.Unlock()
		return nil, ""
	}
	cli, device = rt.client, rt.deviceJID
	rt.status = "close"
	rt.jid = ""
	rt.jidAlt = ""
	rt.deviceJID = ""
	rt.connected = nil
	rt.disconnected = &now
	rt.qrCode = ""
	rt.qrB64 = nil
	rt.client = nil
	rt.gen++
	rt.endLoginLocked()
	rt.changedLocked()
	rt.mu.Unlock()
	if cli != nil {
		cli.SetAutoReconnect(false)
		cli.Disconnect()
	}
	rt.persist(ctx)
	rt.forwardConnection("close", nil, false, &lastDisconnect{StatusCode: &code, Reason: reason, Date: iso(now)})
	rt.publishState()
	return cli, device
}

func (rt *Runtime) setClosed(gen uint64, now time.Time, dropIdentity bool) bool {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.gen != gen || rt.marked || rt.logout != nil {
		return false
	}
	rt.status = "close"
	rt.disconnected = &now
	if dropIdentity {
		rt.jid = ""
		rt.deviceJID = ""
		rt.connected = nil
	}
	rt.changedLocked()
	return true
}

func (rt *Runtime) stopReconnect(gen uint64) {
	rt.mu.Lock()
	cli := rt.client
	current := rt.gen == gen
	rt.mu.Unlock()
	if !current || cli == nil {
		return
	}
	cli.SetAutoReconnect(false)
	cli.Disconnect()
}

func (rt *Runtime) forwardConnection(connection string, qr *string, isNew bool, last *lastDisconnect) {
	var qrCopy *string
	if qr != nil {
		s := *qr
		qrCopy = &s
	}
	rt.forward("connection.update", connectionUpdate{
		Connection: connection, QR: qrCopy, IsNewLogin: isNew, LastDisconnect: last,
	})
}

func (rt *Runtime) onChatPresence(ctx context.Context, evt *events.ChatPresence) {
	state := "paused"
	if evt.State == types.ChatPresenceComposing {
		state = "composing"
		if evt.Media == types.ChatPresenceMediaAudio {
			state = "recording"
		}
	}
	sender := evt.Sender.ToNonAD().String()
	chat := evt.Chat.ToNonAD().String()
	rt.forward("presence.update", map[string]any{
		"id": chat,
		"presences": map[string]any{
			sender: map[string]any{"lastKnownPresence": state},
		},
	})
	if !jidutil.IsPrivate(chat) || state != "composing" {
		return
	}
	rt.mu.Lock()
	own := sender == rt.jid || (rt.jidAlt != "" && sender == rt.jidAlt)
	rt.mu.Unlock()
	if own || rt.engine.store == nil {
		return
	}
	conversationID, ok, err := rt.engine.store.PrivateConversation(ctx, rt.id, chat)
	if err != nil {
		slog.Warn("lookup typing conversation", "sessionId", rt.id, "err", err)
		return
	}
	if !ok {
		return
	}
	appev.PublishChat(appev.ChatChange{
		SessionID: rt.id,
		Typing:    &appev.Typing{ConversationID: conversationID},
	})
}

func (rt *Runtime) onPresence(evt *events.Presence) {
	state := "available"
	if evt.Unavailable {
		state = "unavailable"
	}
	entry := map[string]any{"lastKnownPresence": state}
	if !evt.LastSeen.IsZero() {
		entry["lastSeen"] = evt.LastSeen.Unix()
	}
	from := evt.From.ToNonAD().String()
	rt.forward("presence.update", map[string]any{
		"id":        from,
		"presences": map[string]any{from: entry},
	})
}

func iso(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05.000Z")
}

func isNoPushName(err error) bool {
	return errors.Is(err, whatsmeow.ErrNoPushName)
}
