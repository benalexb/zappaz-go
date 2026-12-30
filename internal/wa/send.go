package wa

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/outbound"
	"github.com/benalexb/zappaz-go/internal/wa/jidutil"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

const (
	// sendExtra keeps the detached send alive after the typing delay so the row can still be stored.
	sendExtra = 120 * time.Second
	// sendGrace is what a send has left, besides the typing delay, when the server stops. With the longest delay of 10 s
	// it still fits in the 20 s of the shutdown.
	sendGrace = 5 * time.Second
	// typingLead is the pause after presence subscribe and before the composing indicator.
	typingLead = 500 * time.Millisecond
)

// MessageType is wa_send_message_history.type.
// Values: text, image, video, audio, document, location, contact.
type MessageType string

// SendRequest is one outbound message. Content has no quote yet.
type SendRequest struct {
	To              types.JID
	Content         *waE2E.Message
	Type            MessageType
	QuotedID        string
	DelayMS         int
	Presence        types.ChatPresenceMedia
	AutoLinkPreview bool
	ClientRequestID string
}

// SendResult is the envelope that was sent. Ref is nil when the row was not stored.
type SendResult struct {
	Env *normalize.Envelope
	Ref *StoredRef
}

// messageSender is the live whatsmeow send surface. It stays off Client so test fakes that only connect do not sleep.
type messageSender interface {
	SendMessage(ctx context.Context, to types.JID, message *waE2E.Message) (whatsmeow.SendResponse, error)
	SendChatPresence(ctx context.Context, to types.JID, state types.ChatPresence, media types.ChatPresenceMedia) error
}

// editBuilder wraps whatsmeow Client.BuildEdit. The method needs the concrete client.
type editBuilder interface {
	BuildEdit(chat types.JID, id types.MessageID, newContent *waE2E.Message) *waE2E.Message
}

// pnToLID is the phone half of the LID map. Lookup errors are ignored.
type pnToLID interface {
	LIDForPN(ctx context.Context, pn string) (string, error)
}

// sendRecorder writes wa_send_message_history. Stores that do not implement it skip the insert.
type sendRecorder interface {
	RecordSend(ctx context.Context, sessionID, recipientJID, kind string) error
}

// previewFn is the SSRF link preview. Tests replace it so a send never fetches a URL.
var previewFn = outbound.LinkPreview

type sendSlot struct {
	rt     *Runtime
	cli    Client
	sender messageSender
	gen    uint64
	userID string
	run    context.Context
}

// Connected reports a runtime whose socket is open.
func (e *Engine) Connected(sessionID string) bool { return e.IsConnected(sessionID) }

// Send delivers one message, then stores it, forwards messages.send, and counts it.
// Edits and revokes do not use this path.
func (e *Engine) Send(ctx context.Context, sessionID string, req SendRequest) (*SendResult, error) {
	slot, err := e.sendSlot(sessionID)
	if err != nil {
		return nil, err
	}
	if runtimeDone(slot) {
		return nil, disconnected(context.Cause(slot.run))
	}
	ctx, cancel := e.boundSendContext(ctx, slot.run, req.DelayMS)
	defer cancel()
	given := req.To
	req.To = slot.rt.learnedNumber(ctx, given)
	if err := slot.typing(ctx, req); err != nil {
		return nil, e.sendFailure(slot, sessionID, req, err, false)
	}
	msg := req.Content
	if req.AutoLinkPreview {
		applyAutoPreview(ctx, msg)
	}
	own := slot.rt.ownJID()
	msg, err = e.attachQuote(ctx, sessionID, msg, req.QuotedID, req.To.String(), own)
	if err != nil {
		return nil, err
	}
	to := req.To
	resp, err := slot.sender.SendMessage(ctx, to, msg)
	if errors.Is(err, whatsmeow.ErrRecipientNotOnWhatsApp) {
		if to, err = knownNumber(ctx, slot.sender, req.To, err); err != nil {
			return nil, e.sendFailure(slot, sessionID, req, err, false)
		}
		// The chat, and so the quoted message, can be stored under the other number.
		if msg, err = e.attachQuote(ctx, sessionID, msg, req.QuotedID, to.String(), own); err != nil {
			return nil, err
		}
		resp, err = slot.sender.SendMessage(ctx, to, msg)
	}
	if err != nil {
		return nil, e.sendFailure(slot, sessionID, req, err, mayHaveArrived(resp, err))
	}
	env := sentEnvelope(to.String(), msg, resp.ID, resp.Timestamp, true, sendParticipant(to, own))
	if to != given {
		env.OldNumber = given.String()
	}
	slot.rt.fillSendAlt(ctx, env)
	ref := e.storeSent(ctx, sessionID, env, own, req.ClientRequestID)
	e.forwardSend(sessionID, env, ref, own)
	e.recordSend(ctx, sessionID, slot.userID, to.String(), string(req.Type))
	return &SendResult{Env: env, Ref: ref}, nil
}

// EditText sends a text edit and returns the inner extended-text body, including its link preview.
// An edit carries the whole new message, so a mention that is not in mentions is gone.
// The protocol wrapper is not stored. A disconnected session is a plain error so chat can map it to 502.
func (e *Engine) EditText(ctx context.Context, sessionID string, key normalize.Key, text string, mentions []string) (*waE2E.Message, error) {
	slot, err := e.sendSlot(sessionID)
	if err != nil {
		return nil, errors.New("session disconnected")
	}
	builder, ok := slot.sender.(editBuilder)
	if !ok {
		return nil, errors.New("session disconnected")
	}
	ctx, cancel := e.boundSendContext(ctx, slot.run, 0)
	defer cancel()
	msg := BuildEditContent(text, mentions)
	applyAutoPreview(ctx, msg)
	chat, err := types.ParseJID(key.RemoteJID)
	if err != nil {
		return nil, fmt.Errorf("parse edit chat: %w", err)
	}
	wrapper := builder.BuildEdit(chat, key.ID, msg)
	if wrapper == nil {
		return nil, errors.New("session disconnected")
	}
	if _, err := slot.sender.SendMessage(ctx, chat, wrapper); err != nil {
		return nil, fmt.Errorf("send edit: %w", err)
	}
	return msg, nil
}

// Revoke sends a delete-for-everyone and returns that revoke envelope. It does not store the revoke.
func (e *Engine) Revoke(ctx context.Context, sessionID string, key normalize.Key) (*normalize.Envelope, error) {
	slot, err := e.sendSlot(sessionID)
	if err != nil {
		return nil, errors.New("session disconnected")
	}
	ctx, cancel := e.boundSendContext(ctx, slot.run, 0)
	defer cancel()
	chat, err := types.ParseJID(key.RemoteJID)
	if err != nil {
		return nil, fmt.Errorf("parse revoke chat: %w", err)
	}
	msg := BuildRevoke(key)
	resp, err := slot.sender.SendMessage(ctx, chat, msg)
	if err != nil {
		return nil, fmt.Errorf("send revoke: %w", err)
	}
	return sentEnvelope(key.RemoteJID, msg, resp.ID, resp.Timestamp, key.FromMe, ""), nil
}

// React sends a reaction to the message that key names, and returns when WhatsApp took it. An empty emoji removes the
// one that was sent before. It does not store the reaction. The webhooks get it like one from the phone.
func (e *Engine) React(ctx context.Context, sessionID string, key normalize.Key, emoji string) (time.Time, error) {
	slot, err := e.sendSlot(sessionID)
	if err != nil {
		return time.Time{}, errors.New("session disconnected")
	}
	ctx, cancel := e.boundSendContext(ctx, slot.run, 0)
	defer cancel()
	chat, err := types.ParseJID(key.RemoteJID)
	if err != nil {
		return time.Time{}, fmt.Errorf("parse reaction chat: %w", err)
	}
	if groups, ok := slot.cli.(groupAPI); ok && chat.Server == types.GroupServer {
		// There WhatsApp takes only encrypted reactions, so the others would not see this one.
		info, err := groups.GetGroupInfo(ctx, chat)
		if err != nil {
			return time.Time{}, fmt.Errorf("get reaction group: %w", err)
		}
		if info.IsDefaultSubGroup {
			return time.Time{}, apperr.Conflict("Zappaz cannot react in the announcement group of a community")
		}
	}
	msg := BuildReaction(key, emoji, clock.Now())
	resp, err := slot.sender.SendMessage(ctx, chat, msg)
	if err != nil {
		return time.Time{}, fmt.Errorf("send reaction: %w", err)
	}
	own := slot.rt.ownJID()
	env := sentEnvelope(key.RemoteJID, msg, resp.ID, resp.Timestamp, true, sendParticipant(chat, own))
	slot.rt.forwardReaction(env, msg.GetReactionMessage(), own)
	return resp.Timestamp, nil
}

func (e *Engine) sendSlot(sessionID string) (sendSlot, error) {
	rt := e.runtime(sessionID)
	if rt == nil {
		return sendSlot{}, disconnected(nil)
	}
	rt.mu.Lock()
	slot := sendSlot{rt: rt, cli: rt.client, gen: rt.gen, userID: rt.userID, run: rt.bg}
	open := rt.status == "open"
	rt.mu.Unlock()
	sender, ok := slot.cli.(messageSender)
	if !open || slot.cli == nil || !ok {
		return sendSlot{}, disconnected(nil)
	}
	slot.sender = sender
	return slot, nil
}

const msgUnconfirmed = "The message was sent, but WhatsApp did not confirm it. It may have arrived, so do not send it again without checking"

// sendFailure maps a failed send. A 4xx says that nothing was sent, and the web app then lets the person send again.
// So a message that may have arrived is a 500, also when the session is gone by now.
func (e *Engine) sendFailure(slot sendSlot, sessionID string, req SendRequest, err error, arrived bool) error {
	if err == nil {
		return nil
	}
	if missing := notOnWhatsApp(err); missing != nil {
		return missing
	}
	if !arrived && (slot.rt.stale(slot.gen) || runtimeDone(slot) || errors.Is(err, whatsmeow.ErrNotConnected) || errors.Is(err, whatsmeow.ErrNotLoggedIn) || errors.Is(err, whatsmeow.ErrClientIsNil)) {
		return disconnected(err)
	}
	slog.Error("send whatsapp message", "sessionId", sessionID, "type", string(req.Type), "err", err)
	text := "Internal server error"
	if arrived {
		// An agent repeats a call that just failed, unless it reads this.
		text = msgUnconfirmed
	}
	app := apperr.New(http.StatusInternalServerError, apperr.CodeInternalServerError, text)
	app.Cause = err
	return app
}

// mayHaveArrived reports whether WhatsApp can have the message although the send failed. whatsmeow measures Send when it
// writes the message, and Retry when it writes it again after a new connection. ErrNotConnected without a retry means
// that there was no connection to write to.
func mayHaveArrived(resp whatsmeow.SendResponse, err error) bool {
	timings := resp.DebugTimings
	return timings.Retry > 0 || timings.Send > 0 && !errors.Is(err, whatsmeow.ErrNotConnected)
}

// notOnWhatsApp returns the error for a phone number that has no WhatsApp account, or nil for any other failure.
// whatsmeow looks the number up before it sends anything, so nothing was sent.
// The cause names the number, so it must not be logged.
func notOnWhatsApp(err error) error {
	if !errors.Is(err, whatsmeow.ErrRecipientNotOnWhatsApp) {
		return nil
	}
	app := apperr.New(http.StatusBadRequest, apperr.CodeRecipientNotOnWhatsApp, "The recipient is not on WhatsApp")
	app.Cause = err
	return app
}

func disconnected(cause error) error {
	err := apperr.New(http.StatusConflict, apperr.CodeSessionNotConnected, "Session is disconnected")
	err.Cause = cause
	return err
}

func runtimeDone(slot sendSlot) bool {
	return slot.run != nil && slot.run.Err() != nil
}

// boundSendContext detaches from the caller so a dropped HTTP request still stores a message, an edit or a deletion that
// was sent. Logout and engine stop cancel it through the runtime context. The engine stops only after the HTTP server,
// which waits for the open handlers, so a send without an answer from WhatsApp must end soon after serving does.
func (e *Engine) boundSendContext(ctx, run context.Context, delayMS int) (context.Context, context.CancelFunc) {
	delay := time.Duration(delayMS) * time.Millisecond
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), delay+sendExtra)
	stopServing := context.AfterFunc(e.serving, func() { time.AfterFunc(delay+sendGrace, cancel) })
	if run == nil {
		return ctx, func() { stopServing(); cancel() }
	}
	if run.Err() != nil {
		cancel()
	}
	stopRun := context.AfterFunc(run, cancel)
	return ctx, func() { stopServing(); stopRun(); cancel() }
}

func (slot sendSlot) typing(ctx context.Context, req SendRequest) error {
	if req.DelayMS <= 0 {
		return nil
	}
	if err := slot.cli.SubscribePresence(ctx, req.To.String()); err != nil {
		slog.Debug("subscribe presence", "sessionId", slot.rt.id, "err", err)
	}
	if err := wait(ctx, slot.run, typingLead); err != nil {
		return err
	}
	if err := slot.sender.SendChatPresence(ctx, req.To, types.ChatPresenceComposing, req.Presence); err != nil {
		slog.Debug("chat presence", "sessionId", slot.rt.id, "err", err)
	}
	if err := wait(ctx, slot.run, time.Duration(req.DelayMS)*time.Millisecond); err != nil {
		return err
	}
	if err := slot.sender.SendChatPresence(ctx, req.To, types.ChatPresencePaused, types.ChatPresenceMediaText); err != nil {
		slog.Debug("chat presence", "sessionId", slot.rt.id, "err", err)
	}
	return nil
}

func wait(ctx, run context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	if run == nil {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return nil
		}
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-run.Done():
		return context.Canceled
	case <-timer.C:
		return nil
	}
}

func applyAutoPreview(ctx context.Context, msg *waE2E.Message) {
	text := msg.GetExtendedTextMessage()
	if text == nil || text.GetText() == "" || previewFn == nil {
		return
	}
	preview := previewFn(ctx, text.GetText())
	if preview == nil {
		return
	}
	text.MatchedText = proto.String(preview.MatchedText)
	text.Title = proto.String(preview.Title)
	if preview.Description != nil {
		text.Description = proto.String(*preview.Description)
	}
	text.PreviewType = waE2E.ExtendedTextMessage_NONE.Enum()
}

func (e *Engine) attachQuote(ctx context.Context, sessionID string, msg *waE2E.Message, quotedID, to, own string) (*waE2E.Message, error) {
	if quotedID == "" || msg == nil || e.sink == nil {
		return msg, nil
	}
	found, err := e.sink.FindRawMessage(ctx, sessionID, quotedID, to)
	if err != nil {
		if ambiguousMessage(err) {
			return nil, err
		}
		slog.Warn("Error retrieving message from the database", "sessionId", sessionID, "err", err)
		return msg, nil
	}
	if found == nil {
		return msg, nil
	}
	quoted, _ := Quote(msg, found, to, own)
	return quoted, nil
}

func ambiguousMessage(err error) bool {
	var app *apperr.Error
	return errors.As(err, &app) && app.Code == apperr.CodeAmbiguousMessageID
}

func sendParticipant(to types.JID, own string) string {
	if own == "" {
		return ""
	}
	if to.Server == types.GroupServer || jidutil.IsStatusBroadcast(to.ToNonAD().String()) {
		return own
	}
	return ""
}

func sentEnvelope(remote string, msg *waE2E.Message, id string, at time.Time, fromMe bool, participant string) *normalize.Envelope {
	info := &waWeb.WebMessageInfo{
		Key: &waCommon.MessageKey{
			RemoteJID: proto.String(remote),
			FromMe:    proto.Bool(fromMe),
			ID:        proto.String(id),
		},
		Message: msg,
		Status:  waWeb.WebMessageInfo_PENDING.Enum(),
	}
	if unix := at.Unix(); unix >= 0 {
		stamp := uint64(unix)
		info.MessageTimestamp = &stamp
	}
	if participant != "" {
		info.Participant = proto.String(participant)
	}
	return &normalize.Envelope{Info: info}
}

func (rt *Runtime) fillSendAlt(ctx context.Context, env *normalize.Envelope) {
	rt.fillAlt(ctx, env, rt.pnForLID)
	if env == nil || env.RemoteJIDAlt != "" {
		return
	}
	remote := env.Key().RemoteJID
	parsed, err := types.ParseJID(remote)
	if err != nil {
		return
	}
	if parsed.Server != types.DefaultUserServer && parsed.Server != types.LegacyUserServer {
		return
	}
	lid, err := rt.lidForPN(ctx, remote)
	if err != nil || lid == "" {
		return
	}
	env.RemoteJIDAlt = lid
}

func (rt *Runtime) lidForPN(ctx context.Context, pn string) (string, error) {
	rt.mu.Lock()
	cli := rt.client
	rt.mu.Unlock()
	looker, ok := cli.(pnToLID)
	if !ok || looker == nil {
		return "", nil
	}
	return looker.LIDForPN(ctx, pn)
}

func (e *Engine) storeSent(ctx context.Context, sessionID string, env *normalize.Envelope, own, clientRequestID string) *StoredRef {
	if e.sink == nil {
		return nil
	}
	ref, err := e.sink.StoreMessage(ctx, sessionID, env, events.SourceSend, own, clientRequestID)
	if err == nil {
		return ref
	}
	if identityConflict(err) {
		slog.Warn("Sent message was not stored because of an identity conflict", "sessionId", sessionID)
		return nil
	}
	slog.Error("Sent message could not be stored", "sessionId", sessionID, "err", err)
	return nil
}

func (e *Engine) forwardSend(sessionID string, env *normalize.Envelope, ref *StoredRef, own string) {
	if e.forward == nil {
		return
	}
	normalized, err := normalize.NormalizeWithThumbnails(sessionID, env, own)
	if err != nil {
		slog.Error("messages.send webhook", "sessionId", sessionID, "err", err)
		return
	}
	body, err := webhookMessage(normalized, ref)
	if err != nil {
		slog.Error("messages.send webhook", "sessionId", sessionID, "err", err)
		return
	}
	e.forward.Forward(sessionID, "messages.send", map[string]any{"message": body})
}

func (e *Engine) recordSend(ctx context.Context, sessionID, userID, recipient, kind string) {
	rec, ok := recorderOf(e.store)
	if !ok {
		slog.Warn("Error registering message.send event, sessionId: " + sessionID)
		return
	}
	if err := rec.RecordSend(ctx, sessionID, recipient, kind); err != nil {
		slog.Warn("Error registering message.send event, sessionId: "+sessionID, "err", err)
		return
	}
	events.PublishApp(ctx, events.AppInvalidation{
		Resource: events.ResourceUsage, SessionID: sessionID, OwnerID: userID,
	})
}

// Uploader is the open session's media upload client. Nil means the socket cannot upload.
func (e *Engine) Uploader(sessionID string) MediaUploader {
	rt := e.runtime(sessionID)
	if rt == nil {
		return nil
	}
	rt.mu.Lock()
	cli := rt.client
	open := rt.status == "open"
	rt.mu.Unlock()
	if !open || cli == nil {
		return nil
	}
	up, ok := cli.(MediaUploader)
	if !ok {
		return nil
	}
	return up
}

func recorderOf(store Store) (sendRecorder, bool) {
	if store == nil {
		return nil, false
	}
	rec, ok := store.(sendRecorder)
	if !ok || rec == nil {
		return nil, false
	}
	return rec, true
}
