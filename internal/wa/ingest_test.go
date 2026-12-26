package wa

import (
	"bytes"
	"context"
	"database/sql/driver"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	appev "github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"github.com/jackc/pgx/v5/pgconn"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

func TestIngest(t *testing.T) {
	phone := types.NewJID("5511888000001", types.DefaultUserServer)

	t.Run("live message", func(t *testing.T) {
		sink := &memSink{}
		fwd := &nameForward{}
		_, cli := testIngest(t, Config{}, sink, fwd)
		if !cli.emit(textEvent(phone, "m1", "oi", false)) {
			t.Fatal("live message was not acked")
		}
		if !cli.emit(textEvent(phone, "m2", "oi", true)) {
			t.Fatal("outbound message was not acked")
		}
		got := sink.sources()
		if len(got) != 2 || got[0] != appev.SourceLive || got[1] != appev.SourceLive {
			t.Fatalf("sources %v", got)
		}
		if !fwd.has("inbound-message.upsert") || !fwd.has("outbound-message.upsert") {
			t.Fatalf("events %v", fwd.names())
		}
	})

	t.Run("skips newsletter peer and ignored groups", func(t *testing.T) {
		sink := &memSink{}
		_, cli := testIngest(t, Config{IgnoreGroups: true}, sink, nil)
		news := textEvent(types.NewJID("120", types.NewsletterServer), "n", "x", false)
		peer := textEvent(phone, "p", "x", false)
		peer.Info.Category = "peer"
		group := textEvent(types.NewJID("120363", types.GroupServer), "g", "x", false)
		group.Info.IsGroup = true
		if !cli.emit(news) || !cli.emit(peer) || !cli.emit(group) {
			t.Fatal("skip returned false")
		}
		if len(sink.sources()) != 0 {
			t.Fatalf("stored %v", sink.sources())
		}
	})

	t.Run("identity conflict is not forwarded", func(t *testing.T) {
		sink := &memSink{storeErr: apperr.New(409, apperr.CodeContactIdentityConflict, "Conflicting WhatsApp contact identifiers; existing history was preserved")}
		fwd := &nameForward{}
		_, cli := testIngest(t, Config{}, sink, fwd)
		if !cli.emit(textEvent(phone, "m1", "oi", false)) {
			t.Fatal("conflict must ack")
		}
		if fwd.has("inbound-message.upsert") {
			t.Fatal("conflict was forwarded")
		}
	})

	t.Run("transient store error is replayed", func(t *testing.T) {
		sink := &memSink{storeErr: context.DeadlineExceeded}
		_, cli := testIngest(t, Config{}, sink, nil)
		if cli.emit(textEvent(phone, "m1", "oi", false)) {
			t.Fatal("transient error was acked")
		}
	})

	t.Run("history flag off stores nothing", func(t *testing.T) {
		sink := &memSink{}
		fwd := &nameForward{}
		eng, cli := testIngest(t, Config{}, sink, fwd)
		if !cli.emit(historyEvent("h", historyBatch(true, 100))) {
			t.Fatal("history must ack")
		}
		if len(sink.sources()) != 0 || fwd.has("messaging-history.set") {
			t.Fatalf("stored %v events %v", sink.sources(), fwd.names())
		}
		if status, progress := eng.SyncState("s").Status, eng.SyncState("s").Progress; status != "idle" || len(progress) != 0 {
			t.Fatalf("status %s progress %s", status, progress)
		}
	})

	t.Run("history imports and completes", func(t *testing.T) {
		sink := &memSink{}
		eng, cli := testIngest(t, Config{SyncFullHistory: true}, sink, nil)
		cli.emit(&events.Connected{})
		if !cli.emit(historyEvent("h", historyBatch(true, 100))) {
			t.Fatal("history must ack")
		}
		state := waitPhase(t, eng, "complete")
		if state.Status != "idle" {
			t.Fatalf("status %s", state.Status)
		}
		got := sink.sources()
		if len(got) != 1 || got[0] != appev.SourceHistory {
			t.Fatalf("sources %v", got)
		}
		if !strings.Contains(string(state.Progress), `"messages":1`) {
			t.Fatalf("progress %s", state.Progress)
		}
	})

	t.Run("history failure can be acknowledged", func(t *testing.T) {
		sink := &memSink{storeErr: errStore}
		eng, cli := testIngest(t, Config{SyncFullHistory: true}, sink, nil)
		cli.emit(&events.Connected{})
		if !cli.emit(historyEvent("h", historyBatch(true, 100))) {
			t.Fatal("history must ack")
		}
		state := waitPhase(t, eng, "error")
		if state.Status != "error" {
			t.Fatalf("status %s", state.Status)
		}
		var body struct {
			ErrorID string `json:"errorId"`
		}
		if err := json.Unmarshal(state.Progress, &body); err != nil || body.ErrorID == "" {
			t.Fatal(err, body.ErrorID)
		}
		eng.AcknowledgeHistorySyncError("s", "other")
		if eng.SyncState("s").Status != "error" {
			t.Fatal("wrong id cleared the failure")
		}
		eng.AcknowledgeHistorySyncError("s", body.ErrorID)
		waitCleared(t, eng)
	})

	t.Run("read receipt updates the message", func(t *testing.T) {
		sink := &memSink{}
		fwd := &nameForward{}
		_, cli := testIngest(t, Config{}, sink, fwd)
		if !cli.emit(&events.Receipt{
			MessageSource: types.MessageSource{Chat: phone, Sender: phone},
			MessageIDs:    []types.MessageID{"m1"},
			Timestamp:     time.Unix(1_700_000_000, 0),
			Type:          types.ReceiptTypeRead,
		}) {
			t.Fatal("receipt was not acked")
		}
		if !cli.emit(&events.Receipt{MessageSource: types.MessageSource{Chat: phone, Sender: phone}, MessageIDs: []types.MessageID{"m2"}, Type: types.ReceiptTypeSender}) {
			t.Fatal("ignored receipt was not acked")
		}
		keys, statuses := sink.receipts()
		if len(keys) != 1 || !keys[0].FromMe || keys[0].ID != "m1" || statuses[0] != 4 {
			t.Fatalf("keys %+v statuses %v", keys, statuses)
		}
		if !fwd.has("messages.update") || fwd.has("message-receipt.update") {
			t.Fatalf("events %v", fwd.names())
		}
	})
}

func TestPollVote(t *testing.T) {
	phone := types.NewJID("5511888000001", types.DefaultUserServer)
	option := []byte("yes")
	vote := &waE2E.PollVoteMessage{SelectedOptions: [][]byte{option}}
	ms := int64(1_700_000_000_123)
	creation := &waCommon.MessageKey{
		RemoteJID: proto.String(phone.String()), ID: proto.String("poll1"), FromMe: proto.Bool(true),
	}

	t.Run("success", func(t *testing.T) {
		sink := &memSink{}
		fwd := &payloadForward{}
		cli := testPoll(t, &pollFake{vote: vote}, sink, fwd)
		if !cli.emit(pollVoteEvent(phone, "vote1", false, false, phone, creation, ms)) {
			t.Fatal("vote was not acked")
		}
		if len(sink.sources()) != 0 {
			t.Fatalf("stored %v", sink.sources())
		}
		calls := sink.pollCalls()
		if len(calls) != 1 {
			t.Fatalf("updates %d", len(calls))
		}
		wantKey := normalize.Key{RemoteJID: phone.String(), ID: "poll1", FromMe: true}
		if calls[0].key != wantKey {
			t.Fatalf("target %+v", calls[0].key)
		}
		if len(calls[0].update.PollUpdates) != 1 {
			t.Fatalf("poll updates %d", len(calls[0].update.PollUpdates))
		}
		wantUpdate := &waWeb.PollUpdate{
			PollUpdateMessageKey: &waCommon.MessageKey{
				RemoteJID: proto.String(phone.String()), ID: proto.String("vote1"), FromMe: proto.Bool(false),
			},
			Vote: vote, SenderTimestampMS: proto.Int64(ms),
		}
		if !proto.Equal(calls[0].update.PollUpdates[0], wantUpdate) {
			t.Fatalf("update %v", calls[0].update.PollUpdates[0])
		}
		if fwd.count("messages.update") != 1 || fwd.count("inbound-message.upsert") != 0 {
			t.Fatalf("events %v", fwd.names())
		}
		got := fwd.oneUpdate(t)
		if got.ID == nil || *got.ID != "poll1" {
			t.Fatalf("reference %+v", got.MessageReference)
		}
		if len(got.PollVotes) != 1 {
			t.Fatalf("votes %+v", got.PollVotes)
		}
		stamp := time.UnixMilli(ms).UTC().Format("2006-01-02T15:04:05.000Z")
		gotVote := got.PollVotes[0]
		if gotVote.VoterID != phone.String() || gotVote.FromMe || gotVote.Timestamp == nil || *gotVote.Timestamp != stamp {
			t.Fatalf("vote %+v", gotVote)
		}
		if len(gotVote.SelectedOptions) != 1 || gotVote.SelectedOptions[0] != base64.StdEncoding.EncodeToString(option) {
			t.Fatalf("options %v", gotVote.SelectedOptions)
		}
	})

	t.Run("decrypt error", func(t *testing.T) {
		buf := captureLogAt(t, slog.LevelDebug)
		sink := &memSink{}
		fwd := &payloadForward{}
		dec := &pollFake{err: errors.New("missing poll secret")}
		evt := pollVoteEvent(phone, "vote1", false, false, phone, creation, ms)
		cli := testPoll(t, dec, sink, fwd)
		if !cli.emit(evt) {
			t.Fatal("decrypt error was not acked")
		}
		if dec.calls != 1 {
			t.Fatalf("decrypt calls %d", dec.calls)
		}
		assertUnknownVote(t, sink, fwd, evt)
		log := buf.String()
		if !strings.Contains(log, "level=DEBUG") || !strings.Contains(log, "poll vote decrypt failed") {
			t.Fatalf("log %s", log)
		}
		if strings.Contains(log, "poll vote decrypt unavailable") || strings.Contains(log, "level=ERROR") {
			t.Fatalf("log %s", log)
		}
	})

	t.Run("empty creation key", func(t *testing.T) {
		sink := &memSink{}
		fwd := &payloadForward{}
		empty := &waCommon.MessageKey{RemoteJID: proto.String(phone.String()), ID: proto.String("")}
		dec := &pollFake{vote: vote}
		evt := pollVoteEvent(phone, "vote1", false, false, phone, empty, ms)
		cli := testPoll(t, dec, sink, fwd)
		if !cli.emit(evt) {
			t.Fatal("empty key was not acked")
		}
		if dec.calls != 0 {
			t.Fatalf("decrypt calls %d", dec.calls)
		}
		assertUnknownVote(t, sink, fwd, evt)
	})

	t.Run("transient update", func(t *testing.T) {
		sink := &memSink{updateErr: context.DeadlineExceeded}
		fwd := &payloadForward{}
		cli := testPoll(t, &pollFake{vote: vote}, sink, fwd)
		if cli.emit(pollVoteEvent(phone, "vote1", false, false, phone, creation, ms)) {
			t.Fatal("transient error was acked")
		}
		if len(sink.sources()) != 0 || len(sink.pollCalls()) != 1 {
			t.Fatalf("stored %v updates %d", sink.sources(), len(sink.pollCalls()))
		}
		if fwd.count("messages.update") != 0 {
			t.Fatalf("events %v", fwd.names())
		}
	})

	t.Run("group vote", func(t *testing.T) {
		group := types.NewJID("120363000000000001", types.GroupServer)
		creator := types.NewJID("5511888000002", types.DefaultUserServer)
		voter := types.NewJID("5511999990001", types.DefaultUserServer)
		key := &waCommon.MessageKey{
			RemoteJID: proto.String(group.String()), ID: proto.String("poll1"), FromMe: proto.Bool(false),
			Participant: proto.String(creator.String()),
		}
		sink := &memSink{}
		fwd := &payloadForward{}
		cli := testPoll(t, &pollFake{vote: vote}, sink, fwd)
		if !cli.emit(pollVoteEvent(group, "vote1", false, true, voter, key, ms)) {
			t.Fatal("group vote was not acked")
		}
		calls := sink.pollCalls()
		if len(calls) != 1 || len(calls[0].update.PollUpdates) != 1 || len(sink.sources()) != 0 {
			t.Fatalf("updates %d stored %v", len(calls), sink.sources())
		}
		wantKey := normalize.Key{RemoteJID: group.String(), ID: "poll1", Participant: creator.String()}
		if calls[0].key != wantKey {
			t.Fatalf("target %+v", calls[0].key)
		}
		gotKey := calls[0].update.PollUpdates[0].GetPollUpdateMessageKey()
		if gotKey.GetParticipant() != voter.String() {
			t.Fatalf("vote participant %s", gotKey.GetParticipant())
		}
		if fwd.count("inbound-message.upsert") != 0 {
			t.Fatalf("events %v", fwd.names())
		}
		got := fwd.oneUpdate(t)
		if len(got.PollVotes) != 1 || got.PollVotes[0].VoterID != voter.String() {
			t.Fatalf("votes %+v", got.PollVotes)
		}
		if got.ChatID == nil || *got.ChatID != group.String() || got.ID == nil || *got.ID != "poll1" {
			t.Fatalf("reference %+v", got.MessageReference)
		}
	})

	t.Run("missing decryptor", func(t *testing.T) {
		buf := captureLog(t)
		sink := &memSink{}
		fwd := &payloadForward{}
		_, cli := testIngest(t, Config{}, sink, fwd)
		evt := pollVoteEvent(phone, "vote1", false, false, phone, creation, ms)
		first := cli.emit(evt)
		second := cli.emit(evt)
		if !first || !second {
			t.Fatal("missing decryptor was not acked")
		}
		if len(sink.sources()) != 2 || len(sink.pollCalls()) != 0 {
			t.Fatalf("stored %v updates %d", sink.sources(), len(sink.pollCalls()))
		}
		for _, env := range sink.stored() {
			assertStoredRaw(t, env, evt)
		}
		log := buf.String()
		if strings.Count(log, "poll vote decrypt unavailable") != 1 || !strings.Contains(log, "level=ERROR") {
			t.Fatalf("log %s", log)
		}
	})
}

func testIngest(t *testing.T, cfg Config, sink MessageSink, fwd Forwarder) (*Engine, *fakeClient) {
	t.Helper()
	cli := newFake(true)
	if fwd == nil {
		fwd = &recForward{}
	}
	eng := NewWith(Deps{
		Store: &memStore{rows: map[string]Row{
			"s": {ID: "s", UserID: "u", Enabled: true, Status: "close", DisplayName: "n", Config: cfg},
		}},
		Opener:  &fakeOpener{cli: cli},
		Sink:    sink,
		Forward: fwd,
	})
	t.Cleanup(func() { eng.Stop(context.Background()) })
	if err := eng.Connect(context.Background(), "s"); err != nil {
		t.Fatal(err)
	}
	return eng, cli
}

func textEvent(jid types.JID, id, text string, fromMe bool) *events.Message {
	return &events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{Chat: jid, Sender: jid, IsFromMe: fromMe},
			ID:            id,
			Timestamp:     time.Unix(1_700_000_000, 0),
		},
		Message: &waE2E.Message{Conversation: proto.String(text)},
	}
}

// historyEvent is the notification of a history batch as whatsmeow delivers it. The fake client reads the batch from it.
func historyEvent(id string, data *waHistorySync.HistorySync) *events.Message {
	raw, err := proto.Marshal(data)
	if err != nil {
		panic(err)
	}
	own := types.NewJID("5511888000001", types.DefaultUserServer)
	return &events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{Chat: own, Sender: own, IsFromMe: true}, ID: "N-" + id, Category: "peer",
		},
		Message: &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
			Type: waE2E.ProtocolMessage_HISTORY_SYNC_NOTIFICATION.Enum(),
			HistorySyncNotification: &waE2E.HistorySyncNotification{
				DirectPath: proto.String("/" + id), InitialHistBootstrapInlinePayload: raw,
			},
		}},
	}
}

func historyBatch(full bool, progress uint32) *waHistorySync.HistorySync {
	kind := waHistorySync.HistorySync_RECENT
	if full {
		kind = waHistorySync.HistorySync_FULL
	}
	ts := uint64(1_700_000_000)
	phone := "5511888000001@s.whatsapp.net"
	return &waHistorySync.HistorySync{
		SyncType: &kind,
		Progress: &progress,
		Conversations: []*waHistorySync.Conversation{{
			ID:          proto.String(phone),
			DisplayName: proto.String("Ada"),
			Messages: []*waHistorySync.HistorySyncMsg{{
				Message: &waWeb.WebMessageInfo{
					Key:              &waCommon.MessageKey{RemoteJID: proto.String(phone), ID: proto.String("h1"), FromMe: proto.Bool(false)},
					Message:          &waE2E.Message{Conversation: proto.String("oi")},
					MessageTimestamp: &ts,
				},
			}},
		}},
	}
}

func waitPhase(t *testing.T, eng *Engine, phase string) SyncState {
	t.Helper()
	needle := `"phase":"` + phase + `"`
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		state := eng.SyncState("s")
		if strings.Contains(string(state.Progress), needle) {
			return state
		}
		time.Sleep(5 * time.Millisecond)
	}
	state := eng.SyncState("s")
	t.Fatalf("phase %s status %s progress %s", phase, state.Status, state.Progress)
	return SyncState{}
}

func waitCleared(t *testing.T, eng *Engine) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		state := eng.SyncState("s")
		if state.Status == "idle" && len(state.Progress) == 0 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	state := eng.SyncState("s")
	t.Fatalf("status %s progress %s", state.Status, state.Progress)
}

type memSink struct {
	mu        sync.Mutex
	messages  []appev.Source
	envelopes []*normalize.Envelope
	keys      []normalize.Key
	statuses  []int32
	polls     []pollApply
	storeErr  error
	updateErr error
}

type pollApply struct {
	key    normalize.Key
	update MessageUpdate
}

func (s *memSink) ClearSessionMessages(context.Context, string) error { return nil }

func (s *memSink) StoreMessage(_ context.Context, _ string, env *normalize.Envelope, source appev.Source, _, _ string) (*StoredRef, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.messages = append(s.messages, source)
	s.envelopes = append(s.envelopes, env)
	if s.storeErr != nil {
		return nil, s.storeErr
	}
	id := ""
	if env != nil {
		id = env.Key().ID
	}
	return &StoredRef{ID: "row", ConversationID: "conv", MessageID: id}, nil
}

func (s *memSink) UpdateMessage(_ context.Context, _ string, key normalize.Key, update MessageUpdate, _ string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.keys = append(s.keys, key)
	s.polls = append(s.polls, pollApply{key: key, update: update})
	if update.Status != nil {
		s.statuses = append(s.statuses, *update.Status)
	}
	return s.updateErr
}

func (s *memSink) DeleteChatMessages(context.Context, string, string) error { return nil }

func (s *memSink) StoreContacts(context.Context, string, []ContactChange) (BatchCounts, error) {
	return BatchCounts{}, nil
}

func (s *memSink) StoreChatSummaries(context.Context, string, []ChatSummary) (BatchCounts, error) {
	return BatchCounts{}, nil
}

func (s *memSink) StoreGroupNames(context.Context, string, []GroupName) error { return nil }

func (s *memSink) EnrichContactPhones(context.Context, string, func(context.Context, string) (string, error), []string) error {
	return nil
}

func (s *memSink) FindRawMessage(context.Context, string, string, string) (*normalize.Envelope, error) {
	return nil, nil
}

func (s *memSink) sources() []appev.Source {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]appev.Source, len(s.messages))
	copy(out, s.messages)
	return out
}

func (s *memSink) pollCalls() []pollApply {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]pollApply, len(s.polls))
	copy(out, s.polls)
	return out
}

func (s *memSink) stored() []*normalize.Envelope {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*normalize.Envelope, len(s.envelopes))
	copy(out, s.envelopes)
	return out
}

func (s *memSink) receipts() ([]normalize.Key, []int32) {
	s.mu.Lock()
	defer s.mu.Unlock()
	keys := make([]normalize.Key, len(s.keys))
	copy(keys, s.keys)
	statuses := make([]int32, len(s.statuses))
	copy(statuses, s.statuses)
	return keys, statuses
}

type nameForward struct {
	mu    sync.Mutex
	items []string
}

func (f *nameForward) Forward(_, event string, _ any) {
	f.mu.Lock()
	f.items = append(f.items, event)
	f.mu.Unlock()
}

func (f *nameForward) has(name string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, item := range f.items {
		if item == name {
			return true
		}
	}
	return false
}

func (f *nameForward) names() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, len(f.items))
	copy(out, f.items)
	return out
}

func testPoll(t *testing.T, dec *pollFake, sink *memSink, fwd *payloadForward) *fakeClient {
	t.Helper()
	if dec.fakeClient == nil {
		dec.fakeClient = newFake(true)
	}
	eng := NewWith(Deps{
		Store: &memStore{rows: map[string]Row{
			"s": {ID: "s", UserID: "u", Enabled: true, Status: "close", DisplayName: "n"},
		}},
		Opener:  &fakeOpener{cli: dec},
		Sink:    sink,
		Forward: fwd,
	})
	t.Cleanup(func() { eng.Stop(context.Background()) })
	if err := eng.Connect(context.Background(), "s"); err != nil {
		t.Fatal(err)
	}
	return dec.fakeClient
}

// rawVoteStamp is only on RawMessage. FromLive stores that field, so a handler that stored Message fails the test.
const rawVoteStamp int64 = 7

func pollVoteEvent(chat types.JID, id string, fromMe, group bool, sender types.JID, creation *waCommon.MessageKey, ms int64) *events.Message {
	msg := &waE2E.Message{PollUpdateMessage: &waE2E.PollUpdateMessage{
		PollCreationMessageKey: creation,
		SenderTimestampMS:      proto.Int64(ms),
	}}
	raw := proto.Clone(msg).(*waE2E.Message)
	raw.PollUpdateMessage.SenderTimestampMS = proto.Int64(rawVoteStamp)
	return &events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{Chat: chat, Sender: sender, IsFromMe: fromMe, IsGroup: group},
			ID:            id,
			Timestamp:     time.Unix(1_700_000_000, 0),
		},
		Message:    msg,
		RawMessage: raw,
	}
}

func assertUnknownVote(t *testing.T, sink *memSink, fwd *payloadForward, evt *events.Message) {
	t.Helper()
	envs := sink.stored()
	if len(envs) != 1 || len(sink.pollCalls()) != 0 {
		t.Fatalf("stored %d updates %d", len(envs), len(sink.pollCalls()))
	}
	assertStoredRaw(t, envs[0], evt)
	if fwd.count("inbound-message.upsert") != 1 || fwd.count("messages.update") != 0 {
		t.Fatalf("events %v", fwd.names())
	}
}

func assertStoredRaw(t *testing.T, env *normalize.Envelope, evt *events.Message) {
	t.Helper()
	msg := env.Info.GetMessage()
	if proto.Equal(evt.RawMessage, evt.Message) || !proto.Equal(msg, evt.RawMessage) {
		t.Fatal("stored envelope is not the raw message")
	}
	if got := normalize.ContentFields("s", "vote1", msg); got.Type != "unknown" {
		t.Fatalf("type %s", got.Type)
	}
}

type pollFake struct {
	*fakeClient
	vote  *waE2E.PollVoteMessage
	err   error
	calls int
}

func (p *pollFake) DecryptPollVote(context.Context, *events.Message) (*waE2E.PollVoteMessage, error) {
	p.calls++
	return p.vote, p.err
}

type payloadForward struct {
	mu       sync.Mutex
	events   []string
	payloads []any
}

func (f *payloadForward) Forward(_, event string, payload any) {
	f.mu.Lock()
	f.events = append(f.events, event)
	f.payloads = append(f.payloads, payload)
	f.mu.Unlock()
}

func (f *payloadForward) count(name string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, item := range f.events {
		if item == name {
			n++
		}
	}
	return n
}

func (f *payloadForward) names() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]string, len(f.events))
	copy(out, f.events)
	return out
}

func (f *payloadForward) oneUpdate(t *testing.T) statusUpdate {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	var found []statusUpdate
	for i, name := range f.events {
		if name != "messages.update" {
			continue
		}
		body, ok := f.payloads[i].(map[string]any)
		if !ok {
			t.Fatalf("payload %T", f.payloads[i])
		}
		msgs, ok := body["messages"].([]statusUpdate)
		if !ok {
			t.Fatalf("messages %T", body["messages"])
		}
		found = append(found, msgs...)
	}
	if len(found) != 1 {
		t.Fatalf("updates %d", len(found))
	}
	return found[0]
}

func captureLogAt(t *testing.T, level slog.Level) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: level})))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

// A message is acknowledged after an error that is not transient, and a history batch is given up. So each way in which
// pgx reports a database that is away has to count.
func TestTransient(t *testing.T) {
	for name, tt := range map[string]struct {
		err  error
		want bool
	}{
		"none":                   {nil, false},
		"interrupted":            {fmt.Errorf("begin transaction: %w", context.Canceled), true},
		"server shuts down":      {fmt.Errorf("insert message: %w", &pgconn.PgError{Code: "57P01"}), true},
		"read-only for now":      {fmt.Errorf("insert message: %w", &pgconn.PgError{Code: "25006"}), true},
		"connection cut":         {fmt.Errorf("insert message: %w", io.ErrUnexpectedEOF), true},
		"command after the cut":  {fmt.Errorf("commit: %w", pgconn.ErrConnClosed), true},
		"same in database/sql":   {fmt.Errorf("insert secret: %w", driver.ErrBadConn), true},
		"connection refused":     {fmt.Errorf("begin transaction: %w", &net.OpError{Op: "dial", Err: errors.New("refused")}), true},
		"text that is not UTF-8": {fmt.Errorf("insert message: %w", &pgconn.PgError{Code: "22021"}), false},
		"any other error":        {errors.New("unexpected EOF"), false},
	} {
		t.Run(name, func(t *testing.T) {
			if got := transient(tt.err); got != tt.want {
				t.Errorf("transient(%v) = %v", tt.err, got)
			}
		})
	}
}

func TestGroupDeletionByAdmin(t *testing.T) {
	group := types.NewJID("120363", types.GroupServer)
	ana, bia := types.NewJID("1001", types.HiddenUserServer), types.NewJID("1002", types.HiddenUserServer)
	biaPhone := types.NewJID("5511888000002", types.DefaultUserServer)
	members := &types.GroupInfo{JID: group, Participants: []types.GroupParticipant{
		{JID: ana, LID: ana}, {JID: bia, LID: bia, PhoneNumber: biaPhone, IsAdmin: true},
	}}
	for name, test := range map[string]struct {
		sender types.JID
		own    bool
		info   *types.GroupInfo
		err    error
		admin  bool
		asked  bool
	}{
		"admin":                    {sender: bia, info: members, admin: true, asked: true},
		"admin's other device":     {sender: types.JID{User: "1002", Server: types.HiddenUserServer, Device: 4}, info: members, admin: true, asked: true},
		"admin's phone number":     {sender: biaPhone, info: members, admin: true, asked: true},
		"other member":             {sender: ana, info: members, asked: true},
		"the member's own":         {sender: bia, own: true, info: members},
		"WhatsApp does not answer": {sender: bia, err: errors.New("iq"), asked: true},
	} {
		t.Run(name, func(t *testing.T) {
			cli := &groupCmdClient{info: test.info, infoErr: test.err}
			sink := &memSink{}
			eng := groupEngine(t, "open", cli, true)
			eng.sink = sink
			evt := &events.Message{
				Info: types.MessageInfo{MessageSource: types.MessageSource{Chat: group, Sender: test.sender, IsGroup: true}, ID: "revoke", Timestamp: time.Unix(1_700_000_000, 0)},
				RawMessage: &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
					Type: waE2E.ProtocolMessage_REVOKE.Enum(), Key: &waCommon.MessageKey{ID: proto.String("m1"), FromMe: proto.Bool(test.own)},
				}},
			}
			if !eng.runtime("s").onMessage(t.Context(), evt) || len(sink.envelopes) != 1 {
				t.Fatal("the deletion did not reach the store")
			}
			if got := sink.envelopes[0].ByGroupAdmin; got != test.admin || (len(cli.calls) == 1) != test.asked {
				t.Fatalf("admin %v, calls %v", got, cli.calls)
			}
			// The next deletion uses the same list. After a failure it asks again.
			asked := len(cli.calls)
			if test.err != nil {
				asked++
			}
			if !eng.runtime("s").onMessage(t.Context(), evt) || sink.envelopes[1].ByGroupAdmin != test.admin || len(cli.calls) != asked {
				t.Fatalf("second deletion: admin %v, calls %v", sink.envelopes[1].ByGroupAdmin, cli.calls)
			}
			if !test.asked || test.err != nil {
				return
			}
			// The group makes the sender an admin, or takes it away.
			changed := &events.GroupInfo{JID: group, Promote: []types.JID{test.sender}}
			info := *test.info
			info.Participants = []types.GroupParticipant{{JID: test.sender.ToNonAD(), IsAdmin: !test.admin}}
			cli.info = &info
			if !eng.runtime("s").onGroupInfo(t.Context(), changed) || !eng.runtime("s").onMessage(t.Context(), evt) || sink.envelopes[2].ByGroupAdmin == test.admin {
				t.Fatalf("the old admins were used after a change: %v", cli.calls)
			}
		})
	}
}
