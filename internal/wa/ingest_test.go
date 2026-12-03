package wa

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	appev "github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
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
		if !cli.emit(historyEvent(true, 100)) {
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
		if !cli.emit(historyEvent(true, 100)) {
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
		sink := &memSink{storeErr: context.DeadlineExceeded}
		eng, cli := testIngest(t, Config{SyncFullHistory: true}, sink, nil)
		if !cli.emit(historyEvent(true, 100)) {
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

func historyEvent(full bool, progress uint32) *events.HistorySync {
	kind := waHistorySync.HistorySync_RECENT
	if full {
		kind = waHistorySync.HistorySync_FULL
	}
	ts := uint64(1_700_000_000)
	phone := "5511888000001@s.whatsapp.net"
	return &events.HistorySync{Data: &waHistorySync.HistorySync{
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
	}}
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
	mu       sync.Mutex
	messages []appev.Source
	keys     []normalize.Key
	statuses []int32
	storeErr error
}

func (s *memSink) ClearSessionMessages(context.Context, string) error { return nil }

func (s *memSink) StoreMessage(_ context.Context, _ string, env *normalize.Envelope, source appev.Source, _, _ string) (*StoredRef, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.messages = append(s.messages, source)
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
	if update.Status != nil {
		s.statuses = append(s.statuses, *update.Status)
	}
	return nil
}

func (s *memSink) DeleteChatMessages(context.Context, string, string) error { return nil }

func (s *memSink) StoreContacts(context.Context, string, []ContactChange) (BatchCounts, error) {
	return BatchCounts{}, nil
}

func (s *memSink) StoreChatSummaries(context.Context, string, []ChatSummary) (BatchCounts, error) {
	return BatchCounts{}, nil
}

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
