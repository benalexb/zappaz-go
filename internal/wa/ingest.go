package wa

import (
	"context"
	"database/sql/driver"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/clock"
	appev "github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"github.com/jackc/pgx/v5/pgconn"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

// lidPhone is the optional LID map. The fake client does not implement it.
type lidPhone interface {
	PNForLID(ctx context.Context, lid string) (string, error)
}

// pollDecryptor is the optional live poll-vote decryptor.
type pollDecryptor interface {
	DecryptPollVote(ctx context.Context, evt *events.Message) (*waE2E.PollVoteMessage, error)
}

func (rt *Runtime) sink() MessageSink {
	if rt.engine == nil {
		return nil
	}
	return rt.engine.sink
}

func (rt *Runtime) config() Config {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.cfg
}

func (rt *Runtime) ownJID() string {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if rt.client != nil {
		if user := rt.client.UserJID(); user != "" {
			return user
		}
	}
	return rt.jid
}

func (rt *Runtime) pnForLID(ctx context.Context, lid string) (string, error) {
	rt.mu.Lock()
	cli := rt.client
	rt.mu.Unlock()
	looker, ok := cli.(lidPhone)
	if !ok || looker == nil {
		return "", nil
	}
	return looker.PNForLID(ctx, lid)
}

func (rt *Runtime) fillAlt(ctx context.Context, env *normalize.Envelope, lookup func(context.Context, string) (string, error)) {
	if env == nil || env.RemoteJIDAlt != "" || lookup == nil {
		return
	}
	parsed, err := types.ParseJID(env.Key().RemoteJID)
	if err != nil {
		return
	}
	if parsed.Server != types.HiddenUserServer && parsed.Server != types.HostedLIDServer {
		return
	}
	pn, err := lookup(ctx, env.Key().RemoteJID)
	if err != nil {
		slog.Warn("resolve phone for lid chat", "sessionId", rt.id)
		return
	}
	if pn == "" {
		return
	}
	env.RemoteJIDAlt = pn
}

func (rt *Runtime) onMessage(ctx context.Context, evt *events.Message) bool {
	if evt == nil {
		return true
	}
	if rt.skips(evt.Info) {
		return true
	}
	env := normalize.FromLive(evt)
	if normalize.OnlySenderKey(env.Info.GetMessage()) {
		return true // stored, it would take the place of the content, which comes with the same ID
	}
	if evt.UnavailableRequestID != "" && env.Info.GetMessage() == nil {
		return true // the phone does not have the content either, but the sender can still send it again
	}
	rt.fillAlt(ctx, env, rt.pnForLID)
	if handled, ok := rt.applyPollVote(ctx, evt, env); handled {
		return ok
	}
	sink := rt.sink()
	if sink == nil {
		return true
	}
	env.ByGroupAdmin = rt.deletedByAdmin(ctx, evt, env)
	own := rt.ownJID()
	ref, err := sink.StoreMessage(ctx, rt.id, env, appev.SourceLive, own, "")
	if err != nil {
		return rt.ack(err)
	}
	normalized, err := normalize.NormalizeWithThumbnails(rt.id, env, own)
	if err != nil {
		return rt.ack(err)
	}
	body, err := webhookMessage(normalized, ref)
	if err != nil {
		slog.Error("whatsapp event persist", "sessionId", rt.id, "err", err)
		return true
	}
	name := "inbound-message.upsert"
	if env.Key().FromMe {
		name = "outbound-message.upsert"
	}
	rt.forward(name, map[string]any{"message": body})
	rt.forwardDerived(env, own)
	return true
}

// skips reports a message of a chat that is not kept, or one between our own devices.
func (rt *Runtime) skips(info types.MessageInfo) bool {
	return info.Chat.Server == types.NewsletterServer || info.Category == "peer" || info.IsGroup && rt.config().IgnoreGroups
}

// onUndecryptable logs a message that is missing. Nothing is stored for it, so that a copy that comes later is. whatsmeow
// asks for one, except for a message that WhatsApp keeps from linked devices, such as a view-once photo.
func (rt *Runtime) onUndecryptable(evt *events.UndecryptableMessage) {
	if rt.skips(evt.Info) || evt.Info.Chat.Server == types.BroadcastServer ||
		evt.UnavailableType == events.UnavailableTypeViewOnce || evt.UnavailableType == events.UnavailableTypeSenderDrop {
		return
	}
	slog.Warn("could not decrypt a WhatsApp message", "sessionId", rt.id, "messageId", evt.Info.ID,
		"group", evt.Info.IsGroup, "unavailable", evt.IsUnavailable)
}

// adminsAge is how long one list of admins is used, unless the group changes them. An admin can delete many messages in
// a row, and WhatsApp limits how often a client may ask.
const adminsAge = time.Minute

// groupAdmins are the admins of a group, by each JID they have, as WhatsApp listed them at one moment.
type groupAdmins struct {
	at   time.Time
	jids map[types.JID]bool
}

// deletedByAdmin reports whether evt deletes the group message of someone else and its sender is an admin. The sender
// writes whose message it is, so only WhatsApp can tell. Without its answer the message stays.
func (rt *Runtime) deletedByAdmin(ctx context.Context, evt *events.Message, env *normalize.Envelope) bool {
	protocol := normalize.InteractiveContent(env.Info.GetMessage()).GetProtocolMessage()
	if evt.Info.Chat.Server != types.GroupServer || evt.Info.IsFromMe || protocol.GetKey().GetID() == "" || protocol.GetKey().GetFromMe() ||
		protocol.Type == nil || protocol.GetType() != waE2E.ProtocolMessage_REVOKE {
		return false
	}
	admins, err := rt.adminsOf(ctx, evt.Info.Chat.ToNonAD())
	if err != nil {
		slog.Warn("Could not check whether an admin deleted a group message", "sessionId", rt.id, "err", err)
		return false
	}
	return admins[evt.Info.Sender.ToNonAD()] || admins[evt.Info.SenderAlt.ToNonAD()]
}

func (rt *Runtime) adminsOf(ctx context.Context, group types.JID) (map[types.JID]bool, error) {
	rt.mu.Lock()
	api, ok := rt.client.(groupAPI)
	known := rt.admins[group]
	rt.mu.Unlock()
	if clock.Now().Sub(known.at) < adminsAge {
		return known.jids, nil
	}
	if !ok {
		return nil, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	info, err := api.GetGroupInfo(ctx, group)
	if err != nil {
		return nil, fmt.Errorf("get group info: %w", err)
	}
	admins := map[types.JID]bool{}
	for _, member := range info.Participants {
		if !member.IsAdmin && !member.IsSuperAdmin {
			continue
		}
		for _, jid := range []types.JID{member.JID, member.LID, member.PhoneNumber} {
			if !jid.IsEmpty() {
				admins[jid.ToNonAD()] = true
			}
		}
	}
	rt.mu.Lock()
	if rt.admins == nil {
		rt.admins = map[types.JID]groupAdmins{}
	}
	rt.admins[group] = groupAdmins{at: clock.Now(), jids: admins}
	rt.mu.Unlock()
	return admins, nil
}

func (rt *Runtime) applyPollVote(ctx context.Context, evt *events.Message, env *normalize.Envelope) (bool, bool) {
	poll := evt.Message.GetPollUpdateMessage()
	if poll.GetPollCreationMessageKey().GetID() == "" {
		return false, true
	}
	rt.mu.Lock()
	cli := rt.client
	rt.mu.Unlock()
	dec, ok := cli.(pollDecryptor)
	if !ok || dec == nil {
		rt.pollDecryptMiss.Do(func() {
			slog.Error("poll vote decrypt unavailable", "sessionId", rt.id)
		})
		return false, true
	}
	vote, err := dec.DecryptPollVote(ctx, evt)
	if err != nil {
		slog.Debug("poll vote decrypt failed", "sessionId", rt.id)
		return false, true
	}
	sink := rt.sink()
	if sink == nil {
		return true, true
	}
	creation := poll.GetPollCreationMessageKey()
	target := normalize.Key{
		RemoteJID: creation.GetRemoteJID(), ID: creation.GetID(), FromMe: creation.GetFromMe(), Participant: creation.GetParticipant(),
	}
	if target.RemoteJID == "" {
		target.RemoteJID = env.Key().RemoteJID
	}
	ms := poll.GetSenderTimestampMS()
	update := &waWeb.PollUpdate{PollUpdateMessageKey: messageKey(env.Key()), Vote: vote, SenderTimestampMS: &ms}
	own := rt.ownJID()
	if err := sink.UpdateMessage(ctx, rt.id, target, MessageUpdate{PollUpdates: []*waWeb.PollUpdate{update}}, own); err != nil {
		return true, rt.ack(err)
	}
	ref, err := normalize.NormalizeReference(target)
	if err != nil {
		slog.Warn("Dropped webhook item with conflicting identifiers", "sessionId", rt.id)
		return true, true
	}
	rt.forward("messages.update", map[string]any{"messages": []statusUpdate{{
		MessageReference: ref, PollVotes: normalize.NormalizePollVotes([]*waWeb.PollUpdate{update}, own),
	}}})
	return true, true
}

func (rt *Runtime) forwardDerived(env *normalize.Envelope, own string) {
	if env == nil || env.Info == nil {
		return
	}
	content := normalize.InteractiveContent(env.Info.Message)
	if reaction := content.GetReactionMessage(); reaction.GetKey().GetID() != "" {
		rt.forwardReaction(env, reaction, own)
	}
	protocol := content.GetProtocolMessage()
	if protocol.GetKey().GetID() == "" || protocol.Type == nil {
		return
	}
	if *protocol.Type != waE2E.ProtocolMessage_REVOKE && *protocol.Type != waE2E.ProtocolMessage_MESSAGE_EDIT {
		return
	}
	target := normalize.Key{
		RemoteJID: protocol.GetKey().GetRemoteJID(), ID: protocol.GetKey().GetID(),
		FromMe: protocol.GetKey().GetFromMe(), Participant: protocol.GetKey().GetParticipant(),
	}
	if target.RemoteJID == "" {
		target.RemoteJID = env.Key().RemoteJID
	}
	ref, err := normalize.NormalizeReference(target)
	if err != nil {
		slog.Warn("Dropped webhook item with conflicting identifiers", "sessionId", rt.id)
		return
	}
	rt.forward("messages.update", map[string]any{"messages": []normalize.MessageReference{ref}})
}

func (rt *Runtime) forwardReaction(env *normalize.Envelope, reaction *waE2E.ReactionMessage, own string) {
	target := normalize.Key{
		RemoteJID: reaction.GetKey().GetRemoteJID(), ID: reaction.GetKey().GetID(),
		FromMe: reaction.GetKey().GetFromMe(), Participant: reaction.GetKey().GetParticipant(),
	}
	if target.RemoteJID == "" {
		target.RemoteJID = env.Key().RemoteJID
	}
	ref, err := normalize.NormalizeReference(target)
	if err != nil {
		slog.Warn("Dropped webhook item with conflicting identifiers", "sessionId", rt.id)
		return
	}
	// The sender is whoever sent the reaction message. Baileys emits
	// reaction.key = message.key; the proto key names the target instead.
	reactor := env.Key()
	fromMe := reactor.FromMe
	var senderID *string
	switch {
	case fromMe && own != "":
		senderID = &own
	case reactor.Participant != "":
		id := reactor.Participant
		senderID = &id
	case reactor.RemoteJID != "":
		id := reactor.RemoteJID
		senderID = &id
	}
	rt.forward("messages.reaction", map[string]any{"reactions": []reactionItem{{
		MessageReference: ref,
		Sender:           reactionSender{ID: senderID, FromMe: fromMe},
		Emoji:            reaction.GetText(),
		Timestamp:        isoMillis(reaction.GetSenderTimestampMS()),
	}}})
}

func (rt *Runtime) onReceipt(ctx context.Context, evt *events.Receipt) bool {
	if evt == nil {
		return true
	}
	status, name, ok := receiptStatus(evt.Type)
	if !ok {
		return true
	}
	sink := rt.sink()
	if sink == nil {
		return true
	}
	remote := jidString(evt.Chat)
	participant := ""
	if evt.IsGroup {
		participant = jidString(evt.Sender)
	}
	fromMe := !evt.IsFromMe
	var statuses []statusUpdate
	var receipts []receiptItem
	for _, id := range evt.MessageIDs {
		key := normalize.Key{RemoteJID: remote, ID: id, FromMe: fromMe, Participant: participant}
		err := sink.UpdateMessage(ctx, rt.id, key, MessageUpdate{Status: &status}, "")
		if err != nil {
			if transient(err) {
				slog.Error("whatsapp event persist", "sessionId", rt.id, "err", err)
				return false
			}
			if identityConflict(err) {
				slog.Warn("WhatsApp batch processed with identity conflicts", "sessionId", rt.id)
			} else {
				slog.Error("whatsapp event persist", "sessionId", rt.id, "err", err)
			}
			continue
		}
		ref, err := normalize.NormalizeReference(key)
		if err != nil {
			slog.Warn("Dropped webhook item with conflicting identifiers", "sessionId", rt.id)
			continue
		}
		if evt.IsGroup {
			item := receiptItem{MessageReference: ref, RecipientID: strPtr(jidString(evt.Sender))}
			switch name {
			case "delivered":
				item.DeliveredAt = isoTime(evt.Timestamp)
			case "read":
				item.ReadAt = isoTime(evt.Timestamp)
			case "played":
				item.PlayedAt = isoTime(evt.Timestamp)
			}
			receipts = append(receipts, item)
			continue
		}
		statuses = append(statuses, statusUpdate{MessageReference: ref, Status: name})
	}
	if evt.IsGroup && len(receipts) > 0 {
		rt.forward("message-receipt.update", map[string]any{"receipts": receipts})
	}
	if !evt.IsGroup && len(statuses) > 0 {
		rt.forward("messages.update", map[string]any{"messages": statuses})
	}
	return true
}

func receiptStatus(kind types.ReceiptType) (int32, string, bool) {
	switch kind {
	case types.ReceiptTypeDelivered:
		return 3, "delivered", true
	case types.ReceiptTypeRead, types.ReceiptTypeReadSelf:
		return 4, "read", true
	case types.ReceiptTypePlayed:
		return 5, "played", true
	default:
		return 0, "", false
	}
}

func (rt *Runtime) onContact(ctx context.Context, evt *events.Contact) bool {
	if evt == nil {
		return true
	}
	id := jidString(evt.JID)
	if id == "" {
		return true
	}
	item := contactUpsert{ID: id}
	if evt.Action != nil {
		item.Name = evt.Action.GetFullName()
		item.LID = evt.Action.GetLidJID()
		item.PhoneNumber = evt.Action.GetPnJID()
		if sink := rt.sink(); sink != nil {
			result, err := sink.StoreContacts(ctx, rt.id, []ContactChange{{
				ID: id, Name: strPtr(item.Name), LID: item.LID, Phone: item.PhoneNumber,
			}})
			if err != nil {
				return rt.ack(err)
			}
			if result.Conflicts > 0 {
				slog.Warn("WhatsApp batch processed with identity conflicts", "sessionId", rt.id)
			}
		}
	}
	rt.forward("contacts.upsert", []contactUpsert{item})
	return true
}

func (rt *Runtime) onPushName(ctx context.Context, evt *events.PushName) bool {
	if evt == nil {
		return true
	}
	id := jidString(evt.JID)
	if id == "" {
		return true
	}
	if sink := rt.sink(); sink != nil {
		result, err := sink.StoreContacts(ctx, rt.id, []ContactChange{{ID: id, Notify: strPtr(evt.NewPushName)}})
		if err != nil {
			return rt.ack(err)
		}
		if result.Conflicts > 0 {
			slog.Warn("WhatsApp batch processed with identity conflicts", "sessionId", rt.id)
		}
	}
	rt.forward("contacts.update", []contactNotify{{ID: id, Notify: strPtr(evt.NewPushName)}})
	return true
}

func (rt *Runtime) onPicture(ctx context.Context, evt *events.Picture) bool {
	if evt == nil {
		return true
	}
	id := jidString(evt.JID)
	if id == "" {
		return true
	}
	img := "changed"
	if evt.Remove {
		img = "removed"
		if sink := rt.sink(); sink != nil {
			removed := "removed"
			if _, err := sink.StoreContacts(ctx, rt.id, []ContactChange{{ID: id, ImgURL: &removed}}); err != nil {
				return rt.ack(err)
			}
		}
	}
	rt.forward("contacts.update", []contactPicture{{ID: id, ImgURL: img}})
	return true
}

func (rt *Runtime) onClear(ctx context.Context, evt *events.ClearChat) bool {
	if evt == nil {
		return true
	}
	id := jidString(evt.JID)
	if id == "" {
		return true
	}
	if sink := rt.sink(); sink != nil {
		if err := sink.DeleteChatMessages(ctx, rt.id, id); err != nil {
			return rt.ack(err)
		}
	}
	rt.forward("messages.delete", deleteAll{JID: id, All: true})
	return true
}

func (rt *Runtime) onDeleteForMe(ctx context.Context, evt *events.DeleteForMe) bool {
	if evt == nil {
		return true
	}
	remote := jidString(evt.ChatJID)
	if remote == "" || evt.MessageID == "" {
		return true
	}
	key := normalize.Key{RemoteJID: remote, ID: evt.MessageID, FromMe: evt.IsFromMe}
	if evt.ChatJID.Server == types.GroupServer || evt.ChatJID.Server == types.BroadcastServer {
		key.Participant = jidString(evt.SenderJID)
	}
	if sink := rt.sink(); sink != nil {
		if err := sink.UpdateMessage(ctx, rt.id, key, MessageUpdate{Deleted: true}, rt.ownJID()); err != nil {
			return rt.ack(err)
		}
	}
	rt.forward("messages.delete", deleteKeys{Keys: []deleteKey{{
		RemoteJID: remote, FromMe: evt.IsFromMe, ID: evt.MessageID, Participant: key.Participant,
	}}})
	return true
}

func (rt *Runtime) onDeleteChat(evt *events.DeleteChat) bool {
	if evt == nil {
		return true
	}
	id := jidString(evt.JID)
	if id == "" {
		return true
	}
	rt.forward("chats.delete", []string{id})
	return true
}

func (rt *Runtime) onArchive(ctx context.Context, evt *events.Archive) bool {
	if evt == nil {
		return true
	}
	patch := chatPatch{}
	if evt.Action != nil {
		patch.Archived = boolPtr(evt.Action.GetArchived())
	}
	return rt.onSummary(ctx, jidString(evt.JID), patch)
}

func (rt *Runtime) onMute(ctx context.Context, evt *events.Mute) bool {
	if evt == nil {
		return true
	}
	patch := chatPatch{}
	if evt.Action != nil {
		patch.MuteEndTime = int64Ptr(evt.Action.GetMuteEndTimestamp())
	}
	return rt.onSummary(ctx, jidString(evt.JID), patch)
}

func (rt *Runtime) onPin(ctx context.Context, evt *events.Pin) bool {
	if evt == nil {
		return true
	}
	patch := chatPatch{}
	if evt.Action != nil {
		patch.Pinned = boolPtr(evt.Action.GetPinned())
	}
	return rt.onSummary(ctx, jidString(evt.JID), patch)
}

func (rt *Runtime) onMarkRead(ctx context.Context, evt *events.MarkChatAsRead) bool {
	if evt == nil {
		return true
	}
	patch := chatPatch{}
	if evt.Action != nil && evt.Action.GetRead() {
		patch.UnreadCount = intPtr(0)
	}
	return rt.onSummary(ctx, jidString(evt.JID), patch)
}

func (rt *Runtime) onSummary(ctx context.Context, id string, patch chatPatch) bool {
	if id == "" {
		return true
	}
	patch.ID = id
	if sink := rt.sink(); sink != nil {
		result, err := sink.StoreChatSummaries(ctx, rt.id, []ChatSummary{{ID: id}})
		if err != nil {
			return rt.ack(err)
		}
		if result.Conflicts > 0 {
			slog.Warn("WhatsApp batch processed with identity conflicts", "sessionId", rt.id)
		}
	}
	rt.forward("chats.update", []chatPatch{patch})
	return true
}

func (rt *Runtime) ack(err error) bool {
	if err == nil {
		return true
	}
	if identityConflict(err) {
		slog.Warn("WhatsApp batch processed with identity conflicts", "sessionId", rt.id)
		return true
	}
	slog.Error("whatsapp event persist", "sessionId", rt.id, "err", err)
	return !transient(err)
}

func identityConflict(err error) bool {
	var appErr *apperr.Error
	return errors.As(err, &appErr) && appErr.Code == apperr.CodeContactIdentityConflict
}

// transient reports that the same work can succeed later: it was interrupted, or the database was away. pgx reports a
// connection that was cut as io.ErrUnexpectedEOF, without a PostgreSQL error, and every later command on it as
// ErrConnClosed. database/sql, which whatsmeow uses, makes ErrBadConn of that.
func transient(err error) bool {
	for _, passing := range []error{context.Canceled, context.DeadlineExceeded, io.ErrUnexpectedEOF, pgconn.ErrConnClosed, driver.ErrBadConn} {
		if errors.Is(err, passing) {
			return true
		}
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && len(pgErr.Code) >= 2 {
		switch pgErr.Code[:2] {
		case "08", "40", "53", "57":
			return true
		}
		if pgErr.Code == "25006" { // read-only for now, as with a full disk or after a failover
			return true
		}
	}
	var netErr net.Error
	return errors.As(err, &netErr)
}

func jidString(j types.JID) string {
	if j.IsEmpty() {
		return ""
	}
	return j.ToNonAD().String()
}

func messageKey(key normalize.Key) *waCommon.MessageKey {
	out := &waCommon.MessageKey{
		RemoteJID: proto.String(key.RemoteJID),
		ID:        proto.String(key.ID),
		FromMe:    proto.Bool(key.FromMe),
	}
	if key.Participant != "" {
		out.Participant = proto.String(key.Participant)
	}
	return out
}
