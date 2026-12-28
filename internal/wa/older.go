package wa

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/wa/jidutil"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
)

const (
	// olderCount is how many messages one request asks for. whatsmeow recommends 50.
	olderCount = 50
	// OlderWait is how long a call of OlderMessages waits for the phone, like mediaRetryWait.
	OlderWait = 30 * time.Second
	// olderTry is how long the phone has to answer for the first form of the chat's identifier.
	olderTry = 10 * time.Second
)

// historyRequester asks the phone for the messages before one. The answer is a history batch of type ON_DEMAND that
// names the request id.
type historyRequester interface {
	NewRequestID() string
	RequestHistory(ctx context.Context, id string, before *types.MessageInfo, count int) error
}

// olderRequest is one running request. Every caller that asks for the same waits for it.
type olderRequest struct {
	chats  []string          // the identifiers of the chat
	sent   map[string]string // the identifier that each message to the phone named, by message ID
	answer chan olderAnswer  // holds one value

	done chan struct{} // closed when the fields below are set
	more bool
	err  error
}

type olderAnswer struct {
	chat   string // the identifier that the phone answered for, or empty
	more   bool
	oldest *waWeb.WebMessageInfo
	err    error
}

// olderPoint is where the last request of a chat ended. The phone can send only messages that are not stored, such as
// notices in a group. The oldest stored message, anchor, is then the same as before, and the next request goes on from
// key and at. chat is the identifier that the phone answers for.
type olderPoint struct {
	anchor string
	key    normalize.Key
	at     time.Time
	chat   string
}

// OlderMessages asks the phone for the messages of a chat before the stored one with this key and time, and returns when
// they are imported. more is false when the phone has nothing older. When it is true, the next call goes on where this
// one ended, also when nothing was stored. The request runs on when ctx ends, and an answer that comes later is still
// imported. Messages up to since are not wanted, so more is false there.
func (e *Engine) OlderMessages(ctx context.Context, sessionID string, before normalize.Key, at, since time.Time) (more bool, err error) {
	rt := e.runtime(sessionID)
	if rt == nil {
		return false, disconnected(nil)
	}
	rt.mu.Lock()
	cli, open, h := rt.client, rt.status == "open", rt.history
	rt.mu.Unlock()
	asker, ok := cli.(historyRequester)
	if !open || !ok || h == nil {
		return false, disconnected(nil)
	}
	req := h.shareOlder(asker, before, at, since)
	select {
	case <-req.done:
		return req.more, req.err
	case <-e.serving.Done():
		return false, disconnected(e.serving.Err())
	case <-ctx.Done():
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return false, rt.phoneSilent(ctx.Err())
		}
		return false, fmt.Errorf("wait for older messages: %w", ctx.Err())
	}
}

// shareOlder returns the running request for the messages before this one, or starts it.
func (h *historySync) shareOlder(asker historyRequester, before normalize.Key, at, since time.Time) *olderRequest {
	id := before.RemoteJID + " " + before.ID
	h.mu.Lock()
	defer h.mu.Unlock()
	if req := h.older[id]; req != nil {
		return req
	}
	req := &olderRequest{sent: map[string]string{}, answer: make(chan olderAnswer, 1), done: make(chan struct{})}
	if h.older == nil {
		h.older, h.resume = map[string]*olderRequest{}, map[string]olderPoint{}
	}
	h.older[id] = req
	go func() {
		ctx, cancel := context.WithTimeout(h.ctx, OlderWait)
		defer cancel()
		more, err := h.askOlder(ctx, asker, req, before, at, since)
		h.mu.Lock()
		delete(h.older, id)
		h.mu.Unlock()
		req.more, req.err = more, err
		close(req.done)
	}()
	return req
}

// askOlder sends the request and waits for the import of the answer. A private chat has two identifiers. The phone is
// reported to answer only for the phone number, and then sometimes without messages (mautrix/whatsapp#969). So that one
// is first, and the other one follows when it brings nothing.
func (h *historySync) askOlder(ctx context.Context, asker historyRequester, req *olderRequest, before normalize.Key, at, since time.Time) (bool, error) {
	from := olderPoint{anchor: before.ID, key: before, at: at}
	chats := h.rt.chatIdentifiers(ctx, before)
	h.mu.Lock()
	if last, ok := h.resume[before.RemoteJID]; ok {
		if last.anchor == before.ID {
			from = last
		}
		if i := slices.Index(chats, last.chat); i > 0 {
			chats[0], chats[i] = chats[i], chats[0]
		}
	}
	req.chats = chats
	h.mu.Unlock()
	var empty *olderAnswer
	for i, chat := range chats {
		var next <-chan time.Time
		if i < len(chats)-1 || empty != nil {
			timer := time.NewTimer(olderTry)
			defer timer.Stop()
			next = timer.C
		}
		key := from.key
		key.RemoteJID = chat
		info, err := retryInfo(key)
		if err != nil {
			return false, err
		}
		info.Timestamp = from.at
		id := asker.NewRequestID()
		// Register first: the phone can answer before RequestHistory returns.
		h.mu.Lock()
		req.sent[id] = chat
		h.mu.Unlock()
		if err := asker.RequestHistory(ctx, id, info, olderCount); err != nil {
			return false, h.requestFailed(ctx, err)
		}
		select {
		case got := <-req.answer:
			if got.err == nil && got.more && got.oldest == nil && i < len(chats)-1 {
				empty = &got
				continue
			}
			return h.olderDone(before, from, since, got)
		case <-next:
		case <-ctx.Done():
			return false, h.requestFailed(ctx, ctx.Err())
		}
	}
	if empty != nil {
		return h.olderDone(before, from, since, *empty)
	}
	return false, h.requestFailed(ctx, ctx.Err())
}

func (h *historySync) requestFailed(ctx context.Context, err error) error {
	switch {
	case h.ctx.Err() != nil, errors.Is(err, whatsmeow.ErrNotConnected), errors.Is(err, whatsmeow.ErrNotLoggedIn):
		return disconnected(err)
	case ctx.Err() != nil:
		return h.rt.phoneSilent(err)
	case !h.rt.isOpen():
		return disconnected(err)
	default:
		return fmt.Errorf("request older messages: %w", err)
	}
}

// olderDone remembers where the next request goes on.
func (h *historySync) olderDone(before normalize.Key, from olderPoint, since time.Time, got olderAnswer) (bool, error) {
	if got.err != nil {
		return false, fmt.Errorf("import older messages: %w", got.err)
	}
	key := (&normalize.Envelope{Info: got.oldest}).Key()
	at := time.Unix(int64(got.oldest.GetMessageTimestamp()), 0) //nolint:gosec // G115: seconds since 1970.
	// Without an older message to go on from, the next request would bring the same.
	more := got.more && key.ID != "" && key.ID != from.key.ID && !at.After(from.at) && at.After(since)
	if more {
		from.key, from.at = key, at
	}
	if got.chat != "" {
		from.chat = got.chat
	}
	h.mu.Lock()
	h.resume[before.RemoteJID] = from
	h.mu.Unlock()
	return more, nil
}

// chatIdentifiers returns the identifiers of the chat of a message, the phone number first. When whatsmeow knows a phone
// number that the contact does not have, the contact gets it, or an answer for the number would make a second chat.
func (rt *Runtime) chatIdentifiers(ctx context.Context, key normalize.Key) []string {
	chat := jidutil.NormalizedUser(key.RemoteJID)
	phone, lid, err := jidutil.ContactIdentifiers(key.RemoteJID, key.RemoteJIDAlt)
	if err != nil || !jidutil.IsPrivate(chat) {
		return []string{chat}
	}
	if phone == "" {
		pn, err := rt.pnForLID(ctx, lid)
		if err != nil {
			slog.Warn("resolve phone for lid chat", "sessionId", rt.id, "err", err)
		}
		if phone, _, err = jidutil.ContactIdentifiers(pn); err != nil || phone == "" {
			return []string{chat}
		}
		if sink := rt.sink(); sink != nil {
			lookup := func(context.Context, string) (string, error) { return pn, nil }
			if err := sink.EnrichContactPhones(ctx, rt.id, lookup, []string{lid}); err != nil {
				slog.Warn("store phone for lid chat", "sessionId", rt.id, "err", err)
			}
		}
	}
	chats := []string{phone + "@" + types.DefaultUserServer}
	if lid != "" {
		chats = append(chats, lid)
	}
	return chats
}

func (rt *Runtime) isOpen() bool {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	return rt.status == "open"
}

// phoneSilent is the error for a wait that has ended. Without a connection, that was not the phone.
func (rt *Runtime) phoneSilent(cause error) error {
	if !rt.isOpen() {
		return disconnected(cause)
	}
	err := apperr.New(http.StatusGatewayTimeout, apperr.CodePhoneNotResponding, "The phone did not answer. Open WhatsApp on the phone and try again.")
	err.Cause = cause
	return err
}

// onDemand reports a batch that OlderMessages asked for. WhatsApp sends it only to the device that asked.
func onDemand(notif *waE2E.HistorySyncNotification) bool {
	return notif.GetSyncType() == waE2E.HistorySyncType_ON_DEMAND
}

// answerOlder ends the request that a batch answers: the one that it names or, when it names none, the ones for the same
// chat. A batch that names an old request answers no other. data is nil when the batch was not imported.
func (h *historySync) answerOlder(id string, data *waHistorySync.HistorySync, err error) {
	convs := data.GetConversations()
	answer := olderAnswer{err: err, more: len(convs) > 0 && !slices.ContainsFunc(convs, historyEnded), oldest: oldestMessage(convs)}
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, req := range h.older {
		answer.chat = req.sent[id]
		if answer.chat == "" && (id != "" || !slices.ContainsFunc(convs, req.isFor)) {
			continue
		}
		select {
		case req.answer <- answer:
		default:
		}
	}
}

// oldestMessage returns the oldest message of a batch, also when it is of a kind that is not stored. In one second, that
// is the last one, because the phone sends the newest one first.
func oldestMessage(convs []*waHistorySync.Conversation) *waWeb.WebMessageInfo {
	var oldest *waWeb.WebMessageInfo
	for _, conv := range convs {
		for _, item := range conv.GetMessages() {
			msg := item.GetMessage()
			if msg.GetKey().GetID() != "" && msg.GetMessageTimestamp() != 0 && (oldest == nil || msg.GetMessageTimestamp() <= oldest.GetMessageTimestamp()) {
				oldest = msg
			}
		}
	}
	return oldest
}

func (r *olderRequest) isFor(conv *waHistorySync.Conversation) bool {
	for _, jid := range []string{conv.GetID(), conv.GetPnJID(), conv.GetLidJID()} {
		if jid != "" && slices.Contains(r.chats, jidutil.NormalizedUser(jid)) {
			return true
		}
	}
	return false
}

// historyEnded reports that the phone gives nothing older than the messages in conv.
func historyEnded(conv *waHistorySync.Conversation) bool {
	if conv.EndOfHistoryTransferType == nil {
		return false
	}
	switch conv.GetEndOfHistoryTransferType() {
	case waHistorySync.Conversation_COMPLETE_AND_NO_MORE_MESSAGE_REMAIN_ON_PRIMARY,
		waHistorySync.Conversation_COMPLETE_ON_DEMAND_SYNC_WITH_MORE_MSG_ON_PRIMARY_BUT_NO_ACCESS:
		return true
	default:
		return false
	}
}
