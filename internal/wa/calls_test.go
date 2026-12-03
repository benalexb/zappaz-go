package wa

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/clock"
	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

func TestCallOfferRejectsAndLaterEventsReuseTheOffer(t *testing.T) {
	cli := newFake(true)
	fwd := &callForward{}
	eng := callEngine(t, cli, fwd)
	if err := eng.Connect(t.Context(), "s"); err != nil {
		t.Fatal(err)
	}
	eng.Reconfigure("s", Config{RejectCalls: true, MessageOnCall: "ocupado", ClientConnectionName: "ZappaZ"}, "")
	when := time.Date(2026, 1, 2, 3, 4, 5, 600000000, time.UTC)
	from := types.NewJID("5511888000001", types.DefaultUserServer)
	from.Device = 4
	if !cli.emit(&events.CallOffer{
		BasicCallMeta: types.BasicCallMeta{From: from, CallID: "c1", Timestamp: when},
		Data:          &waBinary.Node{Tag: "offer", Content: []waBinary.Node{{Tag: "video"}}},
	}) {
		t.Fatal("offer not handled")
	}
	got := fwd.last(t)
	if got.ID != "c1" || got.Status != "offer" || !got.IsVideo || got.IsGroup || got.Offline || got.GroupJID != nil {
		t.Fatalf("%+v", got)
	}
	if got.From != "5511888000001@s.whatsapp.net" || got.ChatID != got.From || got.Date != "2026-01-02T03:04:05.600Z" {
		t.Fatalf("%+v", got)
	}
	if cli.rejectedFrom != got.From || cli.rejectedID != "c1" {
		t.Fatalf("reject %s %s", cli.rejectedFrom, cli.rejectedID)
	}
	raw, err := json.Marshal(got)
	if err != nil || !json.Valid(raw) || !strings.Contains(string(raw), `"groupJid":null`) || !strings.Contains(string(raw), `"offline":false`) {
		t.Fatal(err, string(raw))
	}
	if !cli.emit(&events.CallTerminate{BasicCallMeta: types.BasicCallMeta{From: from, CallID: "c1", Timestamp: when}, Reason: "timeout"}) {
		t.Fatal("terminate")
	}
	got = fwd.last(t)
	if got.Status != "timeout" || !got.IsVideo {
		t.Fatalf("%+v", got)
	}
	if !cli.emit(&events.CallTerminate{BasicCallMeta: types.BasicCallMeta{From: from, CallID: "c1", Timestamp: when}, Reason: "hangup"}) {
		t.Fatal("hangup")
	}
	if fwd.last(t).Status != "terminate" {
		t.Fatal(fwd.last(t).Status)
	}
	group := types.NewJID("120363000000001", types.GroupServer)
	if !cli.emit(&events.CallOfferNotice{
		BasicCallMeta: types.BasicCallMeta{From: group, CallCreator: from, CallID: "g1", GroupJID: group, Timestamp: when},
		Media:         "video", Type: "group",
	}) {
		t.Fatal("notice")
	}
	got = fwd.last(t)
	if got.Status != "offer" || !got.IsVideo || !got.IsGroup || got.GroupJID == nil || *got.GroupJID != group.String() {
		t.Fatalf("%+v", got)
	}
	if got.From != "5511888000001@s.whatsapp.net" || got.ChatID != group.String() {
		t.Fatalf("%+v", got)
	}
	cli.clearReject()
	if !cli.emit(&events.CallAccept{BasicCallMeta: types.BasicCallMeta{From: group, CallID: "g1", Timestamp: when}}) {
		t.Fatal("accept")
	}
	got = fwd.last(t)
	if got.Status != "accept" || !got.IsVideo || !got.IsGroup || cli.rejectedID != "" {
		t.Fatalf("%+v reject %s", got, cli.rejectedID)
	}
	if !cli.emit(&events.CallReject{BasicCallMeta: types.BasicCallMeta{From: from, CallID: "c1", Timestamp: when}}) {
		t.Fatal("reject event")
	}
	if fwd.last(t).Status != "reject" || cli.rejectedID != "" {
		t.Fatal(fwd.last(t).Status, cli.rejectedID)
	}
}

func TestCallReplyIsNotSent(t *testing.T) {
	cli := newFake(true)
	fwd := &callForward{}
	eng := callEngine(t, cli, fwd)
	if err := eng.Connect(t.Context(), "s"); err != nil {
		t.Fatal(err)
	}
	eng.Reconfigure("s", Config{MessageOnCall: "ocupado", ClientConnectionName: "ZappaZ"}, "")
	from := types.NewJID("5511888000001", types.DefaultUserServer)
	if !cli.emit(&events.CallOffer{BasicCallMeta: types.BasicCallMeta{From: from, CallID: "c1", Timestamp: time.Unix(1700000000, 0)}}) {
		t.Fatal("offer")
	}
	if fwd.last(t).Status != "offer" || cli.rejectedID != "" {
		t.Fatal(fwd.last(t), cli.rejectedID)
	}
}

func TestCallCacheExpires(t *testing.T) {
	rt := &Runtime{calls: map[string]callOffer{
		"old": {video: true, at: clock.Now().Add(-10 * time.Minute)},
		"new": {at: clock.Now()},
	}}
	rt.mu.Lock()
	rt.sweepCallsLocked()
	rt.mu.Unlock()
	if _, ok := rt.calls["old"]; ok {
		t.Fatal("old offer stayed")
	}
	if _, ok := rt.calls["new"]; !ok {
		t.Fatal("new offer dropped")
	}
}

func callEngine(t *testing.T, cli *fakeClient, fwd Forwarder) *Engine {
	t.Helper()
	eng := NewWith(Deps{
		Store: &memStore{rows: map[string]Row{
			"s": {ID: "s", UserID: "u", Enabled: true, Status: "close", DisplayName: "n", Config: Config{ClientConnectionName: "ZappaZ"}},
		}},
		Opener:  &fakeOpener{cli: cli},
		Sink:    &recSink{},
		Forward: fwd,
	})
	t.Cleanup(func() { eng.Stop(t.Context()) })
	return eng
}

func (f *fakeClient) clearReject() {
	f.mu.Lock()
	f.rejectedFrom = ""
	f.rejectedID = ""
	f.mu.Unlock()
}

type callForward struct {
	mu    sync.Mutex
	items []callEvent
}

func (f *callForward) Forward(_ string, event string, payload any) {
	if event != "call" {
		return
	}
	batch, ok := payload.([]callEvent)
	if !ok || len(batch) != 1 {
		return
	}
	f.mu.Lock()
	f.items = append(f.items, batch[0])
	f.mu.Unlock()
}

func (f *callForward) last(t *testing.T) callEvent {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.items) == 0 {
		t.Fatal("no call event")
	}
	return f.items[len(f.items)-1]
}
