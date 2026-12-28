package wa

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

// askingClient calls ask for each request to the phone.
type askingClient struct {
	*fakeClient
	ask func(id string, before *types.MessageInfo, count int) error
	ids *atomic.Int32
}

func asking(cli *fakeClient, ask func(id string, before *types.MessageInfo, count int) error) askingClient {
	return askingClient{cli, ask, new(atomic.Int32)}
}

// NewRequestID returns R1, then R2 and so on.
func (c askingClient) NewRequestID() string { return fmt.Sprintf("R%d", c.ids.Add(1)) }

func (c askingClient) RequestHistory(_ context.Context, id string, before *types.MessageInfo, count int) error {
	return c.ask(id, before, count)
}

// demand is the answer to the request id. An empty id is one that the phone left out.
func demand(batchID, id string, end *waHistorySync.Conversation_EndOfHistoryTransferType) *events.Message {
	data := historyData(batchID, false)
	data.SyncType = waHistorySync.HistorySync_ON_DEMAND.Enum()
	data.Conversations[0].EndOfHistoryTransferType = end
	evt := historyEvent(batchID, data)
	notif := evt.Message.ProtocolMessage.HistorySyncNotification
	notif.SyncType = waE2E.HistorySyncType_ON_DEMAND.Enum()
	if id != "" {
		notif.PeerDataRequestSessionID = proto.String(id)
	}
	return evt
}

func TestOlderMessages(t *testing.T) {
	t.Parallel()
	const chat = "5511888000001@s.whatsapp.net"
	isPhone := func(err error) bool {
		return isCode(err, http.StatusGatewayTimeout, apperr.CodePhoneNotResponding, "The phone did not answer. Open WhatsApp on the phone and try again.")
	}
	isDown := func(err error) bool {
		return isCode(err, http.StatusConflict, apperr.CodeSessionNotConnected, "Session is disconnected")
	}
	ok := func(err error) bool { return err == nil }
	cases := map[string]struct {
		chat  string
		ask   func(h *historyCase) error
		more  bool
		check func(error) bool
		wait  time.Duration
	}{
		"answer": {more: true, check: ok, ask: func(h *historyCase) error {
			h.cli.emit(demand("a1", "R1", waHistorySync.Conversation_COMPLETE_ON_DEMAND_SYNC_BUT_MORE_MSG_REMAIN_ON_PRIMARY.Enum()))
			return nil
		}},
		"answer without a type": {more: true, check: ok, ask: func(h *historyCase) error {
			h.cli.emit(demand("a1", "R1", nil))
			return nil
		}},
		"the last messages": {check: ok, ask: func(h *historyCase) error {
			h.cli.emit(demand("a1", "R1", waHistorySync.Conversation_COMPLETE_AND_NO_MORE_MESSAGE_REMAIN_ON_PRIMARY.Enum()))
			return nil
		}},
		"no access to the rest": {check: ok, ask: func(h *historyCase) error {
			h.cli.emit(demand("a1", "R1", waHistorySync.Conversation_COMPLETE_ON_DEMAND_SYNC_WITH_MORE_MSG_ON_PRIMARY_BUT_NO_ACCESS.Enum()))
			return nil
		}},
		"answer without the request": {more: true, check: ok, ask: func(h *historyCase) error {
			h.cli.emit(demand("a1", "", nil))
			return nil
		}},
		"answer for another chat": {chat: "5511888000009@s.whatsapp.net", check: isPhone, wait: OlderWait, ask: func(h *historyCase) error {
			h.cli.emit(demand("a1", "R0", nil))
			return nil
		}},
		"other batch of the same chat": {check: isPhone, wait: OlderWait, ask: func(h *historyCase) error {
			h.cli.emit(batch("a1", false))
			return nil
		}},
		"no answer": {check: isPhone, wait: OlderWait, ask: func(*historyCase) error { return nil }},
		"logout": {check: isDown, ask: func(h *historyCase) error {
			h.cli.emit(&events.LoggedOut{Reason: events.ConnectFailureLoggedOut})
			return nil
		}},
		"lost socket": {check: isDown, ask: func(*historyCase) error { return whatsmeow.ErrNotConnected }},
		"lost connection during the wait": {check: isDown, wait: OlderWait, ask: func(h *historyCase) error {
			h.cli.emit(&events.Disconnected{})
			return nil
		}},
		"answer without the request for another chat": {chat: "5511888000009@s.whatsapp.net", check: isPhone, wait: OlderWait, ask: func(h *historyCase) error {
			h.cli.emit(demand("a1", "", nil))
			return nil
		}},
		"a download that fails for now": {wait: historyDelay, check: func(err error) bool { return err != nil && strings.Contains(err.Error(), "503") }, ask: func(h *historyCase) error {
			h.cli.onDownload(func(context.Context, string) error { return errors.New("503") })
			h.cli.emit(demand("a1", "R1", nil))
			return nil
		}},
		"late answer to an old request": {check: isPhone, wait: OlderWait, ask: func(h *historyCase) error {
			h.cli.emit(demand("a1", "R0", nil))
			return nil
		}},
		"failing batch of the login ahead": {more: true, check: ok, ask: func(h *historyCase) error {
			h.cli.onDownload(func(_ context.Context, id string) error {
				if id == "big" {
					return errors.New("503")
				}
				return nil
			})
			h.cli.emit(batch("big", false))
			h.cli.emit(demand("a1", "R1", nil))
			return nil
		}},
		"lost connection": {check: isDown, ask: func(h *historyCase) error {
			h.cli.emit(&events.Disconnected{})
			return errStore
		}},
		"refused request": {check: func(err error) bool { return errors.Is(err, errStore) }, ask: func(*historyCase) error { return errStore }},
		"lost batch": {check: func(err error) bool { return errors.Is(err, errHistoryPath) }, ask: func(h *historyCase) error {
			evt := demand("a1", "R1", nil)
			notif := evt.Message.ProtocolMessage.HistorySyncNotification
			notif.InitialHistBootstrapInlinePayload, notif.DirectPath = nil, nil
			h.cli.emit(evt)
			return nil
		}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				h := newHistory(t)
				t.Cleanup(func() { h.eng.Stop(context.Background()) })
				at := time.Unix(1_700_000_000, 0)
				if tc.chat == "" {
					tc.chat = chat
				}
				h.open(t, h.cli, asking(h.cli, func(_ string, before *types.MessageInfo, count int) error {
					if before.Chat.String() != tc.chat || before.ID != "m9" || !before.IsFromMe || !before.Timestamp.Equal(at) || count != 50 {
						t.Errorf("asked for %d before %+v", count, before)
					}
					return tc.ask(h)
				}))
				start := time.Now()
				more, err := h.eng.OlderMessages(t.Context(), "s", normalize.Key{RemoteJID: tc.chat, ID: "m9", FromMe: true}, at, time.Time{})
				if more != tc.more || !tc.check(err) || time.Since(start) != tc.wait {
					t.Errorf("more %v, err %v after %s", more, err, time.Since(start))
				}
			})
		})
	}
}

// An answer that comes too late is still imported, and does not show as a history sync.
func TestOlderMessagesLateAnswer(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newHistory(t)
		t.Cleanup(func() { h.eng.Stop(context.Background()) })
		h.connect(t, h.cli)
		h.sink.failOn = "a2"
		h.cli.emit(demand("a1", "R1", nil))
		h.cli.emit(demand("a2", "R2", nil))
		synctest.Wait()
		if log := h.sink.events(); len(log) != 1 || log[0] != "store a1" || len(h.store.waiting()) != 0 {
			t.Errorf("log %v, waiting %v", log, h.store.waiting())
		}
		if state := h.eng.SyncState("s"); state.Status != "idle" || state.Progress != nil {
			t.Errorf("state %s %s", state.Status, state.Progress)
		}
	})
}

func TestOlderMessagesDisconnected(t *testing.T) {
	t.Parallel()
	for _, status := range []string{"open", "connecting"} {
		eng := sendEngine(t, status, newFake(true), nil, nil, nil)
		if _, err := eng.OlderMessages(t.Context(), "s", normalize.Key{RemoteJID: "5511888000001@s.whatsapp.net", ID: "m"}, time.Now(), time.Time{}); !isCode(err, http.StatusConflict, apperr.CodeSessionNotConnected, "Session is disconnected") {
			t.Errorf("%s: %v", status, err)
		}
	}
}

const olderPN, olderLID = "5511888000001@s.whatsapp.net", "123456789012345@lid"

var olderAt = time.Unix(1_800_000_000, 0)

// Without an answer for the phone number, the phone is asked for the LID, and the next time for the LID at once.
func TestOlderMessagesOtherIdentifier(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newHistory(t)
		t.Cleanup(func() { h.eng.Stop(context.Background()) })
		var asked []string
		h.open(t, h.cli, asking(h.cli, func(id string, before *types.MessageInfo, _ int) error {
			asked = append(asked, before.Chat.String()+" "+before.ID)
			if before.Chat.Server == types.HiddenUserServer {
				h.cli.emit(demand("a-"+id, id, nil))
			}
			return nil
		}))
		key := normalize.Key{RemoteJID: olderLID, RemoteJIDAlt: olderPN, ID: "m9"}
		for _, wait := range []time.Duration{olderTry, 0, 0} {
			start := time.Now()
			more, err := h.eng.OlderMessages(t.Context(), "s", key, olderAt, time.Time{})
			if !more || err != nil || time.Since(start) != wait {
				t.Errorf("more %v, err %v after %s", more, err, time.Since(start))
			}
		}
		// Nothing older is stored, so each request goes on from the oldest message that the phone sent.
		want := []string{olderPN + " m9", olderLID + " m9", olderLID + " a-R2", olderLID + " a-R3"}
		if !slices.Equal(asked, want) {
			t.Errorf("asked %v, want %v", asked, want)
		}
	})
}

// Two callers share one request, and it goes on without the caller that gives up.
func TestOlderMessagesShared(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newHistory(t)
		t.Cleanup(func() { h.eng.Stop(context.Background()) })
		asked := 0
		h.open(t, h.cli, asking(h.cli, func(string, *types.MessageInfo, int) error {
			asked++
			time.AfterFunc(5*time.Second, func() { h.cli.emit(demand("a1", "R1", nil)) })
			return nil
		}))
		key := normalize.Key{RemoteJID: olderPN, ID: "m9"}
		gone, cancel := context.WithCancel(t.Context())
		time.AfterFunc(time.Second, cancel)
		left := make(chan error, 1)
		go func() {
			_, err := h.eng.OlderMessages(gone, "s", key, olderAt, time.Time{})
			left <- err
		}()
		synctest.Wait()
		more, err := h.eng.OlderMessages(t.Context(), "s", key, olderAt, time.Time{})
		if !more || err != nil || asked != 1 {
			t.Errorf("more %v, err %v, asked %d times", more, err, asked)
		}
		if err := <-left; !errors.Is(err, context.Canceled) {
			t.Error(err)
		}
	})
}

// A session that has just been paired can ask before the first batch.
func TestOlderMessagesAfterPairing(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		h := newHistory(t)
		t.Cleanup(func() { h.eng.Stop(context.Background()) })
		row := h.store.rows["s"]
		row.DeviceJID = ""
		h.store.rows["s"] = row
		cli := newFake(false)
		h.opener.queue(asking(cli, func(id string, _ *types.MessageInfo, _ int) error {
			cli.emit(demand("a1", id, nil))
			return nil
		}))
		if err := h.eng.Connect(t.Context(), "s"); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		cli.emit(&events.PairSuccess{ID: types.NewADJID("5511999990000", 0, 1)})
		cli.emit(&events.Connected{})
		synctest.Wait()
		if more, err := h.eng.OlderMessages(t.Context(), "s", normalize.Key{RemoteJID: olderPN, ID: "m9"}, olderAt, time.Time{}); !more || err != nil {
			t.Errorf("more %v, err %v", more, err)
		}
	})
}

// An answer without messages is not the end while the chat has another identifier.
func TestOlderMessagesEmptyAnswer(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		lidAnswers bool
		more       bool
		wait       time.Duration
	}{"the LID has messages": {true, true, 0}, "the LID gets no answer": {false, false, olderTry}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			synctest.Test(t, func(t *testing.T) {
				h := newHistory(t)
				t.Cleanup(func() { h.eng.Stop(context.Background()) })
				h.open(t, h.cli, asking(h.cli, func(id string, before *types.MessageInfo, _ int) error {
					evt := demand("a-"+id, id, nil)
					if before.Chat.Server == types.HiddenUserServer {
						if tc.lidAnswers {
							h.cli.emit(evt)
						}
						return nil
					}
					raw, err := proto.Marshal(&waHistorySync.HistorySync{
						SyncType:      waHistorySync.HistorySync_ON_DEMAND.Enum(),
						Conversations: []*waHistorySync.Conversation{{ID: proto.String(olderPN)}},
					})
					evt.Message.ProtocolMessage.HistorySyncNotification.InitialHistBootstrapInlinePayload = raw
					h.cli.emit(evt)
					return err
				}))
				start := time.Now()
				more, err := h.eng.OlderMessages(t.Context(), "s", normalize.Key{RemoteJID: olderLID, RemoteJIDAlt: olderPN, ID: "m9"}, olderAt, time.Time{})
				if more != tc.more || err != nil || time.Since(start) != tc.wait {
					t.Errorf("more %v, err %v after %s", more, err, time.Since(start))
				}
			})
		})
	}
}
