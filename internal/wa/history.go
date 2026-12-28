package wa

import (
	"compress/flate"
	"compress/zlib"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	appev "github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/wa/jidutil"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"github.com/google/uuid"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

// historyProgress matches ChatHistorySync. phase is saving, waiting, complete or error.
type historyProgress struct {
	Phase         string `json:"phase"`
	Messages      int    `json:"messages"`
	Contacts      int    `json:"contacts"`
	Conversations int    `json:"conversations"`
	ErrorID       string `json:"errorId,omitempty"`
}

const (
	// historyAttempts limits how often one batch is tried. A start that the server did not survive counts too, or a
	// batch that crashes the process would do it again after every restart.
	historyAttempts = 8
	// historyDelay is the wait after the first failed attempt. It doubles each time, up to historyMaxDelay, so the
	// attempts cover about ten minutes. A failure of the database waits for historyDelay and is not limited.
	historyDelay    = 5 * time.Second
	historyMaxDelay = 5 * time.Minute
	// historyDownloadTimeout ends a download that hangs. The HTTP client for media has no limit of its own.
	historyDownloadTimeout = 10 * time.Minute
	// askedAttempts and askedDownloadTimeout are the limits for the messages that somebody asked for. They can be asked
	// for again, and the next ones wait behind them.
	askedAttempts        = 2
	askedDownloadTimeout = 20 * time.Second
	historyDeleteTimeout = 30 * time.Second
	// historyAddTimeout limits the attempts to store a notification. It is shorter than the wait of Engine.Stop.
	historyAddTimeout = 5 * time.Second
	historyAddDelay   = 500 * time.Millisecond
)

// historyDownloader fetches the batch that a history notification names, and deletes it from WhatsApp's media server.
type historyDownloader interface {
	DownloadHistorySync(ctx context.Context, notif *waE2E.HistorySyncNotification) (*waHistorySync.HistorySync, error)
	DeleteHistorySync(ctx context.Context, notif *waE2E.HistorySyncNotification) error
}

// historySync imports the history batches of one login. Each queue has a worker that takes one after another. The
// batches wait in the store, because WhatsApp does not send one again once it is acknowledged. ctx ends with the login,
// not with the connection, so a reconnect does not interrupt anything. The mutex covers the fields below it.
// Publish runs only after the mutex is released.
type historySync struct {
	rt       *Runtime
	device   string // the login: the device that the batches are stored for
	ctx      context.Context
	cancel   context.CancelFunc
	login    *historyQueue // what WhatsApp sends after a login
	asked    *historyQueue // what somebody asked for, see OlderMessages
	mu       sync.Mutex
	busy     bool // a batch is waiting or being imported
	failed   bool
	complete bool
	notified bool
	progress *historyProgress
	older    map[string]*olderRequest // the running requests to the phone, by chat and message
	resume   map[string]olderPoint    // where the next request of a chat goes on
}

// historyQueue is one queue of batches with its worker.
type historyQueue struct {
	onDemand  bool
	attempts  int           // how often one batch is tried
	timeout   time.Duration // for one download
	wake      chan struct{} // holds one value after a batch was stored or the configuration changed
	announced string        // the batch whose webhook event was sent. Only the worker uses it
}

func newHistoryQueue(onDemand bool) *historyQueue {
	q := &historyQueue{onDemand: onDemand, attempts: historyAttempts, timeout: historyDownloadTimeout, wake: make(chan struct{}, 1)}
	if onDemand {
		q.attempts, q.timeout = askedAttempts, askedDownloadTimeout
	}
	return q
}

// check makes the worker look at the queue.
func (q *historyQueue) check() {
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

var (
	errHistoryPanic    = errors.New("history batch panicked")
	errHistoryAttempts = errors.New("history batch did not finish in any attempt")
	errHistoryPath     = errors.New("history notification has no valid download path")
)

// passingError is a failure that another attempt can fix.
type passingError struct{ error }

func (e passingError) Unwrap() error { return e.error }

// lostItems says that a batch was imported except for n contacts, chats or messages. Each of them failed for a reason
// that another attempt cannot fix.
type lostItems struct {
	n     int
	first error
}

func (e *lostItems) Error() string {
	return fmt.Sprintf("%d items were not stored, the first one: %v", e.n, e.first)
}

func (e *lostItems) Unwrap() error { return e.first }

// skip counts an item that failed for good. It returns the error that the batch has to stop for.
func (e *lostItems) skip(err error) error {
	if err == nil || transient(err) {
		return err
	}
	if e.n == 0 {
		e.first = err
	}
	e.n++
	return nil
}

// historyNotification returns the history notification in an event, or nil. As in whatsmeow, only our own account can
// send one.
func historyNotification(evt any) *waE2E.HistorySyncNotification {
	msg, ok := evt.(*events.Message)
	if !ok || msg == nil || !msg.Info.IsFromMe {
		return nil
	}
	return msg.Message.GetProtocolMessage().GetHistorySyncNotification()
}

// ensureHistory returns the import for an event of the client gen, or nil when the login of that client has ended.
// The caller is an event handler, which counts in pending.
func (rt *Runtime) ensureHistory(gen uint64) *historySync {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if gen < rt.loginGen {
		return nil
	}
	return rt.historyLocked()
}

// historyLocked starts the import of the current login unless it runs. The caller makes sure that nobody waits for
// pending yet.
func (rt *Runtime) historyLocked() *historySync {
	if rt.history == nil {
		ctx, cancel := context.WithCancel(rt.parent)
		h := &historySync{rt: rt, device: rt.deviceJID, ctx: ctx, cancel: cancel, login: newHistoryQueue(false), asked: newHistoryQueue(true)}
		rt.history = h
		// A logout waits for the batches that are being stored before it clears the data.
		rt.pending.Go(func() { h.loop(h.login) })
		rt.pending.Go(func() { h.loop(h.asked) })
	}
	return rt.history
}

// endLoginLocked ends the import and drops the progress. The next login gets a new one. Call it where the stored
// device is given up, after gen has moved past the clients that used it. The write that clears the device in the row
// deletes the stored batches.
func (rt *Runtime) endLoginLocked() {
	rt.loginGen = rt.gen
	if rt.history != nil {
		rt.history.cancel()
		rt.history = nil
	}
}

func (rt *Runtime) syncSnapshot() (string, json.RawMessage) {
	rt.mu.Lock()
	h := rt.history
	rt.mu.Unlock()
	if h == nil {
		return "idle", nil
	}
	return h.snapshot()
}

// onHistoryNotification stores the notification. False means that WhatsApp has to send it again, which is not certain:
// see add.
func (rt *Runtime) onHistoryNotification(gen uint64, messageID string, notif *waE2E.HistorySyncNotification) bool {
	h := rt.ensureHistory(gen)
	if h == nil {
		return true
	}
	raw, err := proto.Marshal(notif)
	if err == nil {
		err = h.add(messageID, raw, onDemand(notif))
	}
	if err != nil {
		slog.Error("store history notification", "sessionId", rt.id, "err", err)
		return false
	}
	if onDemand(notif) {
		h.asked.check()
	} else {
		h.added()
	}
	return true
}

// add stores a notification. whatsmeow has already sent a receipt for the message, so WhatsApp may not send it again:
// neither a new client nor a stop cuts the write off, and a database that is away for a moment gets a few more tries.
func (h *historySync) add(messageID string, raw []byte, onDemand bool) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(h.ctx), historyAddTimeout)
	defer cancel()
	for {
		err := h.rt.engine.store.AddHistoryBatch(ctx, h.rt.id, h.device, messageID, raw, onDemand)
		if err == nil || !transient(err) || ctx.Err() != nil || h.ctx.Err() != nil {
			return err
		}
		h.pause(historyAddDelay)
	}
}

func (h *historySync) added() {
	full := h.rt.config().SyncFullHistory
	h.mu.Lock()
	if full {
		h.savingLocked()
	}
	h.login.check()
	h.mu.Unlock()
	if full {
		h.rt.publishState()
	}
}

func (h *historySync) savingLocked() {
	h.busy = true
	if h.progress == nil {
		h.progress = &historyProgress{}
	}
	h.progress.Phase = "saving"
}

func (h *historySync) loop(q *historyQueue) {
	for h.ctx.Err() == nil {
		batch, err := h.rt.engine.store.NextHistoryBatch(h.ctx, h.rt.id, h.device, q.onDemand)
		switch {
		case err != nil:
			h.storeFailed(err)
		case batch != nil:
			h.process(q, batch)
		default:
			if !q.onDemand {
				h.settle()
			}
			select {
			case <-h.ctx.Done():
			case <-q.wake:
			}
		}
	}
}

// storeFailed waits before the worker goes on. The batch is still stored, so it is not lost.
func (h *historySync) storeFailed(err error) {
	if h.ctx.Err() != nil {
		return
	}
	slog.Error("history sync queue failed", "sessionId", h.rt.id, "err", err)
	h.pause(historyDelay)
}

func (h *historySync) pause(d time.Duration) {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-h.ctx.Done():
	case <-timer.C:
	}
}

// settle shows that no batch is waiting, unless one was stored since the worker looked.
func (h *historySync) settle() {
	full := h.rt.config().SyncFullHistory
	h.mu.Lock()
	if len(h.login.wake) > 0 {
		h.mu.Unlock()
		return
	}
	h.busy = false
	shown := h.progress != nil
	if !full && !h.failed {
		h.progress = nil // full sync was turned off, so there is no import to wait for
	}
	h.retargetLocked()
	run := h.complete && !h.failed && !h.notified
	if run {
		h.notified = true
	}
	h.mu.Unlock()
	if shown {
		h.rt.publishState()
	}
	if run {
		h.onComplete()
	}
}

// process makes one attempt at a batch. A batch that is not finished comes back from the store. That is harmless after
// it was imported: the chat store ignores a message that it has. The messages that somebody asked for do not change the
// progress of the sync after a login.
func (h *historySync) process(q *historyQueue, batch *HistoryBatch) {
	// The query for the media servers needs an open connection.
	cli, err := h.rt.awaitOpen(h.ctx)
	if err != nil {
		return
	}
	attempts, err := h.rt.engine.store.StartHistoryBatch(h.ctx, batch.ID)
	if err != nil {
		h.storeFailed(err)
		return
	}
	notif := &waE2E.HistorySyncNotification{}
	decodeErr := proto.Unmarshal(batch.Notification, notif)
	full := h.rt.config().SyncFullHistory && !q.onDemand
	if full {
		h.mu.Lock()
		h.savingLocked()
		h.mu.Unlock()
		h.rt.publishState()
	}
	var data *waHistorySync.HistorySync
	clean := func() error { return nil }
	err = errHistoryAttempts
	if decodeErr != nil {
		err = fmt.Errorf("decode history notification: %w", decodeErr)
	} else if attempts <= q.attempts {
		err = h.guard(func() (err error) {
			data, clean, err = h.run(cli, q, batch.ID, notif, attempts == q.attempts)
			return err
		})
	}
	if h.ctx.Err() != nil {
		return // the server stops, and the batch stays for the next start; or the login ended, and it goes
	}
	if passing := (passingError{}); errors.As(err, &passing) && attempts < q.attempts {
		slog.Warn("history sync batch failed; trying again", "sessionId", h.rt.id, "attempt", attempts, "err", err)
		h.pause(min(historyDelay<<(attempts-1), historyMaxDelay))
		return
	}
	if err := h.rt.engine.store.FinishHistoryBatch(h.ctx, batch.ID); err != nil {
		h.storeFailed(err)
		return
	}
	if err != nil {
		slog.Error("history sync batch failed", "sessionId", h.rt.id, "err", err)
		if full {
			h.markFailed()
		}
		if lost := (*lostItems)(nil); !errors.As(err, &lost) {
			if q.onDemand {
				h.answerOlder(notif.GetPeerDataRequestSessionID(), nil, err)
			}
			return
		}
	}
	if q.onDemand {
		h.answerOlder(notif.GetPeerDataRequestSessionID(), data, nil)
	} else {
		h.mu.Lock()
		h.complete = h.complete || data.GetSyncType() == waHistorySync.HistorySync_FULL && data.GetProgress() == 100
		h.mu.Unlock()
		h.rt.publishState()
	}
	if err := h.guard(clean); err != nil && h.ctx.Err() == nil {
		slog.Warn("delete history batch from the media server", "sessionId", h.rt.id, "err", err)
	}
}

// guard keeps a panic in one batch away from the other sessions.
func (h *historySync) guard(work func() error) (err error) {
	defer func() {
		if rec := recover(); rec != nil {
			slog.Error("history sync batch panicked", "sessionId", h.rt.id, "err", rec)
			err = errHistoryPanic
		}
	}()
	return work()
}

// run downloads and imports one batch. data is the batch, or nil when it was not imported because full sync is off.
// clean deletes the batch from the media server. With a lostItems error the batch is imported, and data and clean are
// set. The last attempt also imports a batch when whatsmeow could not store its part of it.
func (h *historySync) run(cli Client, q *historyQueue, id string, notif *waE2E.HistorySyncNotification, last bool) (data *waHistorySync.HistorySync, clean func() error, err error) {
	down, ok := cli.(historyDownloader)
	if !ok {
		return nil, nil, errors.New("client cannot download history")
	}
	if notif.InitialHistBootstrapInlinePayload == nil && !validDirectPath(notif.GetDirectPath()) {
		return nil, nil, errHistoryPath
	}
	ctx, cancel := context.WithTimeout(h.ctx, q.timeout)
	data, err = down.DownloadHistorySync(ctx, notif)
	cancel()
	if last && err != nil && data != nil {
		slog.Error("history sync batch goes on without whatsmeow's part", "sessionId", h.rt.id, "err", err)
		err = nil
	}
	if err != nil {
		err = fmt.Errorf("download history batch: %w", err)
		if !finalDownload(err) {
			err = passingError{err}
		}
		return nil, nil, err
	}
	clean = func() error {
		ctx, cancel := context.WithTimeout(h.ctx, historyDeleteTimeout)
		defer cancel()
		return down.DeleteHistorySync(ctx, notif)
	}
	if !q.onDemand && !h.rt.config().SyncFullHistory {
		return nil, clean, nil // whatsmeow has stored what it needs from the batch
	}
	if q.announced != id {
		q.announced = id
		h.rt.forward("messaging-history.set", historyForward(data))
	}
	progress := h
	if q.onDemand {
		progress = nil
	}
	err = h.rt.importHistory(h.ctx, progress, data)
	if transient(err) {
		return nil, nil, passingError{err}
	}
	return data, clean, err
}

// finalDownload reports that another attempt cannot download the batch: it is gone or damaged. Everything else counts as
// passing, because a batch that is given up is lost, and the number of attempts is limited.
func finalDownload(err error) bool {
	var status whatsmeow.DownloadHTTPError
	if errors.As(err, &status) {
		return status.StatusCode >= 400 && status.StatusCode < 500 &&
			status.StatusCode != http.StatusRequestTimeout && status.StatusCode != http.StatusTooManyRequests
	}
	var corrupt flate.CorruptInputError
	if errors.As(err, &corrupt) {
		return true
	}
	for _, final := range []error{
		whatsmeow.ErrInvalidMediaHMAC, whatsmeow.ErrInvalidMediaEncSHA256, whatsmeow.ErrInvalidMediaSHA256,
		whatsmeow.ErrInvalidUnencryptedMediaSHA256, whatsmeow.ErrTooShortFile,
		zlib.ErrHeader, zlib.ErrDictionary, zlib.ErrChecksum, proto.Error,
	} {
		if errors.Is(err, final) {
			return true
		}
	}
	return false
}

// awaitOpen waits until the session is connected and returns the client, which can be a newer one than before.
func (rt *Runtime) awaitOpen(ctx context.Context) (Client, error) {
	for {
		rt.mu.Lock()
		cli, open, changed := rt.client, rt.status == "open", rt.notify
		rt.mu.Unlock()
		if open && cli != nil {
			return cli, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-changed:
		}
	}
}

func (h *historySync) retargetLocked() {
	if h.progress == nil {
		return
	}
	switch {
	case h.busy:
		h.progress.Phase = "saving"
	case h.failed:
		h.progress.Phase = "error"
	case h.complete:
		h.progress.Phase = "complete"
	default:
		h.progress.Phase = "waiting"
	}
}

func (h *historySync) markFailed() {
	h.mu.Lock()
	h.failed = true
	if h.progress == nil {
		h.progress = &historyProgress{}
	}
	h.progress.Phase = "error"
	h.progress.ErrorID = uuid.NewString()
	h.mu.Unlock()
	h.rt.publishState()
}

func (rt *Runtime) failIdentity(h *historySync) {
	slog.Warn("WhatsApp batch processed with identity conflicts", "sessionId", rt.id)
	if h != nil {
		h.markFailed()
	}
}

func (h *historySync) acknowledge(errorID string) {
	h.mu.Lock()
	if !h.failed || h.progress == nil || h.progress.ErrorID != errorID {
		h.mu.Unlock()
		return
	}
	h.failed = false
	h.progress.ErrorID = ""
	if h.busy {
		h.progress.Phase = "saving"
	} else {
		h.progress = nil
	}
	h.mu.Unlock()
	h.rt.publishState()
}

func (h *historySync) advance(kind string, n int) {
	if h == nil || n == 0 {
		return
	}
	h.mu.Lock()
	if h.progress == nil {
		h.mu.Unlock()
		return
	}
	switch kind {
	case "messages":
		h.progress.Messages += n
	case "contacts":
		h.progress.Contacts += n
	case "conversations":
		h.progress.Conversations += n
	}
	publish := kind != "messages" || h.progress.Messages%50 == 0
	h.mu.Unlock()
	if publish {
		h.rt.publishState()
	}
}

func (h *historySync) snapshot() (string, json.RawMessage) {
	h.mu.Lock()
	defer h.mu.Unlock()
	status := "idle"
	if h.failed {
		status = "error"
	} else if h.progress != nil && h.progress.Phase != "complete" {
		status = "syncing"
	}
	if h.progress == nil {
		return status, nil
	}
	raw, err := json.Marshal(h.progress)
	if err != nil {
		return status, nil
	}
	return status, raw
}

func (h *historySync) onComplete() {
	sink := h.rt.sink()
	if sink == nil {
		return
	}
	err := sink.EnrichContactPhones(h.ctx, h.rt.id, h.rt.pnForLID, nil)
	if err != nil {
		slog.Error("Post-sync contact enrichment failed", "sessionId", h.rt.id, "err", err)
	}
}

func historyForward(data *waHistorySync.HistorySync) historySet {
	messages := 0
	for _, conv := range data.GetConversations() {
		messages += len(conv.GetMessages())
	}
	return historySet{
		SyncType:      syncTypeName(data),
		Progress:      data.Progress,
		ChunkOrder:    data.ChunkOrder,
		Conversations: len(data.GetConversations()),
		Contacts:      len(data.GetPushnames()) + len(data.GetPhoneNumberToLidMappings()),
		Messages:      messages,
	}
}

func syncTypeName(data *waHistorySync.HistorySync) string {
	if data == nil || data.SyncType == nil {
		return ""
	}
	name, ok := waHistorySync.HistorySync_HistorySyncType_name[int32(*data.SyncType)]
	if !ok {
		return ""
	}
	return name
}

// importHistory stores a batch. h shows the progress, and is nil for a batch without one. Its error is a transient one, which stops the import, or lostItems.
func (rt *Runtime) importHistory(ctx context.Context, h *historySync, data *waHistorySync.HistorySync) error {
	sink := rt.sink()
	if sink == nil || data == nil {
		return nil
	}
	pairs := map[string]string{}
	for _, pair := range data.GetPhoneNumberToLidMappings() {
		rememberPair(rt.id, pairs, []string{pair.GetPnJID(), pair.GetLidJID()})
	}
	for _, conv := range data.GetConversations() {
		rememberPair(rt.id, pairs, []string{conv.GetID(), conv.GetPnJID(), conv.GetLidJID()})
		for _, item := range conv.GetMessages() {
			rememberMessage(rt.id, pairs, normalize.FromHistory(item.GetMessage(), conv))
		}
	}
	lookup := func(ctx context.Context, lid string) (string, error) {
		if pn, ok := pairs[jidutil.NormalizedUser(lid)]; ok {
			return pn, nil
		}
		return rt.pnForLID(ctx, lid)
	}
	contacts := appendPairContacts(historyContacts(data), pairs)
	for i := range contacts {
		if contacts[i].Phone != "" || contacts[i].LID == "" {
			continue
		}
		pn, err := lookup(ctx, contacts[i].LID)
		if err != nil {
			slog.Warn("resolve phone for lid chat", "sessionId", rt.id)
			continue
		}
		contacts[i].Phone = pn
	}
	lost := &lostItems{}
	// One contact or chat at a time, because the sink leaves the rest of a list out when one fails.
	var saved, chats BatchCounts
	for _, contact := range contacts {
		counts, err := sink.StoreContacts(ctx, rt.id, []ContactChange{contact})
		if err := lost.skip(err); err != nil {
			return err
		}
		saved.add(counts)
	}
	h.advance("contacts", saved.Processed)
	if saved.Conflicts > 0 {
		rt.failIdentity(h)
	}
	for _, summary := range historySummaries(data) {
		counts, err := sink.StoreChatSummaries(ctx, rt.id, []ChatSummary{summary})
		if err := lost.skip(err); err != nil {
			return err
		}
		chats.add(counts)
	}
	h.advance("conversations", chats.Processed)
	if chats.Conflicts > 0 {
		rt.failIdentity(h)
	}
	own := rt.ownJID()
	for _, conv := range data.GetConversations() {
		for _, item := range conv.GetMessages() {
			env := normalize.FromHistory(item.GetMessage(), conv)
			rt.fillAlt(ctx, env, lookup)
			_, err := sink.StoreMessage(ctx, rt.id, env, appev.SourceHistory, own, "")
			if identityConflict(err) {
				rt.failIdentity(h)
				continue
			}
			if err != nil {
				if err := lost.skip(err); err != nil {
					return err
				}
				continue
			}
			h.advance("messages", 1)
		}
	}
	if len(pairs) > 0 {
		lids := make([]string, 0, len(pairs))
		for lid := range pairs {
			lids = append(lids, lid)
		}
		if err := lost.skip(sink.EnrichContactPhones(ctx, rt.id, lookup, lids)); err != nil {
			return err
		}
	}
	if lost.n > 0 {
		return lost
	}
	return nil
}

func historyContacts(data *waHistorySync.HistorySync) []ContactChange {
	var out []ContactChange
	for _, conv := range data.GetConversations() {
		id := conv.GetID()
		if !jidutil.IsPrivate(jidutil.NormalizedUser(id)) {
			continue
		}
		out = append(out, ContactChange{ID: id, Name: strPtr(historyName(conv)), LID: conv.GetLidJID(), Phone: conv.GetPnJID()})
	}
	for _, push := range data.GetPushnames() {
		out = append(out, ContactChange{ID: push.GetID(), Notify: strPtr(push.GetPushname())})
	}
	return out
}

func historySummaries(data *waHistorySync.HistorySync) []ChatSummary {
	convs := data.GetConversations()
	out := make([]ChatSummary, 0, len(convs))
	for _, conv := range convs {
		out = append(out, ChatSummary{ID: conv.GetID(), Name: historyName(conv)})
	}
	return out
}

func historyName(conv *waHistorySync.Conversation) string {
	if conv.GetDisplayName() != "" {
		return conv.GetDisplayName()
	}
	if conv.GetName() != "" {
		return conv.GetName()
	}
	return conv.GetUsername()
}

func rememberPair(sessionID string, pairs map[string]string, jids []string) {
	phone, lid, err := jidutil.ContactIdentifiers(jids...)
	if err != nil {
		slog.Error("Invalid history identity mapping", "sessionId", sessionID, "err", err)
		return
	}
	if phone == "" || lid == "" {
		return
	}
	pn := phone + "@s.whatsapp.net"
	if prev, ok := pairs[lid]; ok {
		if _, _, err := jidutil.ContactIdentifiers(prev, pn); err != nil {
			slog.Error("Invalid history identity mapping", "sessionId", sessionID, "err", err)
			return
		}
	}
	pairs[lid] = pn
}

func rememberMessage(sessionID string, pairs map[string]string, env *normalize.Envelope) {
	if env == nil {
		return
	}
	key := env.Key()
	ids, err := jidutil.MessageContactIdentifiers(jidutil.MessageKey{
		RemoteJID: key.RemoteJID, RemoteJIDAlt: key.RemoteJIDAlt, AddressingMode: key.AddressingMode,
	})
	if err != nil {
		slog.Error("Invalid history message identity", "sessionId", sessionID, "err", err)
		return
	}
	rememberPair(sessionID, pairs, ids)
}

// Pair contacts are appended after the conversation and push-name rows.
func appendPairContacts(contacts []ContactChange, pairs map[string]string) []ContactChange {
	for lid, pn := range pairs {
		contacts = append(contacts, ContactChange{ID: lid, Phone: pn})
	}
	return contacts
}
