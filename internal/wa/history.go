package wa

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"

	appev "github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/wa/jidutil"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"github.com/google/uuid"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/types/events"
)

// historyProgress matches ChatHistorySync. phase is saving, waiting, complete or error.
type historyProgress struct {
	Phase         string `json:"phase"`
	Messages      int    `json:"messages"`
	Contacts      int    `json:"contacts"`
	Conversations int    `json:"conversations"`
	ErrorID       string `json:"errorId,omitempty"`
}

type historyJob struct {
	work     func(context.Context) error
	complete bool
}

// historySync is the history queue of one login. ctx ends with the login, not with the connection: whatsmeow delivers a
// batch only once, so a reconnect must not drop one that has arrived. The mutex covers the counters.
// Publish runs only after the mutex is released.
type historySync struct {
	rt       *Runtime
	ctx      context.Context
	cancel   context.CancelFunc
	queue    chan historyJob
	mu       sync.Mutex
	pending  int
	failed   bool
	complete bool
	notified bool
	progress *historyProgress
}

var errHistoryPanic = errors.New("history batch panicked")

// ensureHistory returns the queue for an event of the client gen, or nil when the login of that client has ended.
// The caller is an event handler, which counts in pending.
func (rt *Runtime) ensureHistory(gen uint64) *historySync {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if gen < rt.loginGen {
		return nil
	}
	if rt.history == nil {
		ctx, cancel := context.WithCancel(rt.parent)
		h := &historySync{rt: rt, ctx: ctx, cancel: cancel, queue: make(chan historyJob, 4)}
		rt.history = h
		// A logout waits for the batch that is being stored before it clears the data.
		rt.pending.Go(h.loop)
	}
	return rt.history
}

// endLoginLocked drops the waiting history batches and the progress. The next login gets a new queue. Call it where
// the stored device is given up, after gen has moved past the clients that used it.
func (rt *Runtime) endLoginLocked() {
	rt.loginGen = rt.gen
	if rt.history != nil {
		rt.history.cancel()
		rt.history = nil
	}
}

// historyGenLocked is the generation that evt counts as. A history batch from an earlier client of the same login is
// as good as one from the current client.
func (rt *Runtime) historyGenLocked(gen uint64, evt any) uint64 {
	if _, ok := evt.(*events.HistorySync); ok && gen >= rt.loginGen {
		return rt.gen
	}
	return gen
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

func (h *historySync) loop() {
	for {
		select {
		case <-h.ctx.Done():
			return
		case job := <-h.queue:
			h.finish(job.complete, h.work(job))
		}
	}
}

func (h *historySync) work(job historyJob) (err error) {
	defer func() {
		if rec := recover(); rec != nil {
			slog.Error("WhatsApp event processing failed", "sessionId", h.rt.id, "type", "*events.HistorySync", "err", rec)
			err = errHistoryPanic
		}
	}()
	return job.work(h.ctx)
}

// enqueue waits while the queue is full, until the login ends.
func (h *historySync) enqueue(work func(context.Context) error, complete bool) {
	h.mu.Lock()
	if h.progress == nil {
		h.progress = &historyProgress{Phase: "saving"}
	}
	h.progress.Phase = "saving"
	h.pending++
	h.mu.Unlock()
	h.rt.publishState()
	select {
	case <-h.ctx.Done():
		h.abandon()
	case h.queue <- historyJob{work: work, complete: complete}:
	}
}

func (h *historySync) abandon() {
	h.mu.Lock()
	if h.pending > 0 {
		h.pending--
	}
	h.retargetLocked()
	h.mu.Unlock()
	h.rt.publishState()
}

func (h *historySync) finish(complete bool, err error) {
	if err != nil && !errors.Is(err, context.Canceled) {
		slog.Error("history sync batch failed", "sessionId", h.rt.id, "err", err)
		h.markFailed()
	}
	h.mu.Lock()
	if err == nil {
		h.complete = h.complete || complete
	}
	if h.pending > 0 {
		h.pending--
	}
	h.retargetLocked()
	run := h.pending == 0 && h.complete && !h.failed && !h.notified
	if run {
		h.notified = true
	}
	h.mu.Unlock()
	h.rt.publishState()
	if run {
		h.onComplete()
	}
}

func (h *historySync) retargetLocked() {
	if h.progress == nil {
		return
	}
	switch {
	case h.pending > 0:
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

func (h *historySync) failIdentity() {
	slog.Warn("WhatsApp batch processed with identity conflicts", "sessionId", h.rt.id)
	h.markFailed()
}

func (h *historySync) acknowledge(errorID string) {
	h.mu.Lock()
	if !h.failed || h.progress == nil || h.progress.ErrorID != errorID {
		h.mu.Unlock()
		return
	}
	h.failed = false
	h.progress.ErrorID = ""
	if h.pending > 0 {
		h.progress.Phase = "saving"
	} else {
		h.progress = nil
	}
	h.mu.Unlock()
	h.rt.publishState()
}

func (h *historySync) advance(kind string, n int) {
	if n == 0 {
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

func (rt *Runtime) onHistory(gen uint64, evt *events.HistorySync) bool {
	if evt == nil || evt.Data == nil || !rt.config().SyncFullHistory {
		return true
	}
	rt.forward("messaging-history.set", historyForward(evt.Data))
	h := rt.ensureHistory(gen)
	if h == nil {
		return true
	}
	data := evt.Data
	complete := data.SyncType != nil && *data.SyncType == waHistorySync.HistorySync_FULL && data.Progress != nil && *data.Progress == 100
	h.enqueue(func(ctx context.Context) error {
		return rt.importHistory(ctx, h, data)
	}, complete)
	return true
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
	saved, err := sink.StoreContacts(ctx, rt.id, contacts)
	if err != nil {
		return err
	}
	h.advance("contacts", saved.Processed)
	if saved.Conflicts > 0 {
		h.failIdentity()
	}
	chats, err := sink.StoreChatSummaries(ctx, rt.id, historySummaries(data))
	if err != nil {
		return err
	}
	h.advance("conversations", chats.Processed)
	if chats.Conflicts > 0 {
		h.failIdentity()
	}
	own := rt.ownJID()
	for _, conv := range data.GetConversations() {
		for _, item := range conv.GetMessages() {
			env := normalize.FromHistory(item.GetMessage(), conv)
			rt.fillAlt(ctx, env, lookup)
			_, err := sink.StoreMessage(ctx, rt.id, env, appev.SourceHistory, own, "")
			if identityConflict(err) {
				h.failIdentity()
				continue
			}
			if err != nil {
				return err
			}
			h.advance("messages", 1)
		}
	}
	if len(pairs) == 0 {
		return nil
	}
	lids := make([]string, 0, len(pairs))
	for lid := range pairs {
		lids = append(lids, lid)
	}
	return sink.EnrichContactPhones(ctx, rt.id, lookup, lids)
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
