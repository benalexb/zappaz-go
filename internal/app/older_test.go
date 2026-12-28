package app

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/benalexb/zappaz-go/internal/wa"
	"github.com/google/go-cmp/cmp"
	"github.com/google/uuid"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

const (
	adaLID     = "123456789012345@lid"
	olderGroup = "120363000000000001@g.us"
	olderStart = 1_700_000_000
)

// olderClient is a batchClient whose phone has the messages msgs, oldest first, of the chat jid. It gives size of them
// at a time, the newest first, and answers only for jid.
type olderClient struct {
	*batchClient
	t     *testing.T
	jid   string
	msgs  []*waHistorySync.HistorySyncMsg
	size  int
	phone atomic.Value // the phone number that whatsmeow knows
	asked []string
}

// PNForLID returns the phone number that whatsmeow knows.
func (c *olderClient) PNForLID(context.Context, string) (string, error) {
	phone, _ := c.phone.Load().(string)
	return phone, nil
}

func (c *olderClient) NewRequestID() string { return "R" + uuid.NewString() }

func (c *olderClient) RequestHistory(_ context.Context, id string, before *types.MessageInfo, _ int) error {
	c.asked = append(c.asked, strings.Join([]string{before.Chat.String(), before.ID, before.Timestamp.UTC().Format("15:04:05")}, " "))
	if before.Chat.String() != c.jid {
		c.t.Errorf("asked for %s", before.Chat)
	}
	end := slices.IndexFunc(c.msgs, func(m *waHistorySync.HistorySyncMsg) bool { return m.GetMessage().GetKey().GetID() == before.ID })
	if end < 0 {
		c.t.Errorf("the phone does not have %s", before.ID)
		return nil
	}
	start := max(0, end-c.size)
	conv := &waHistorySync.Conversation{ID: &c.jid, Messages: slices.Clone(c.msgs[start:end])}
	slices.Reverse(conv.Messages)
	conv.EndOfHistoryTransferType = waHistorySync.Conversation_COMPLETE_ON_DEMAND_SYNC_BUT_MORE_MSG_REMAIN_ON_PRIMARY.Enum()
	if start == 0 {
		conv.EndOfHistoryTransferType = waHistorySync.Conversation_COMPLETE_AND_NO_MORE_MESSAGE_REMAIN_ON_PRIMARY.Enum()
	}
	raw, err := proto.Marshal(&waHistorySync.HistorySync{
		SyncType: waHistorySync.HistorySync_ON_DEMAND.Enum(), Conversations: []*waHistorySync.Conversation{conv},
	})
	if err != nil {
		return err
	}
	own := types.NewJID("5511999990000", types.DefaultUserServer)
	if !c.emit(&events.Message{
		Info: types.MessageInfo{MessageSource: types.MessageSource{Chat: own, Sender: own, IsFromMe: true}, ID: "N" + id, Category: "peer"},
		Message: &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
			Type: waE2E.ProtocolMessage_HISTORY_SYNC_NOTIFICATION.Enum(),
			HistorySyncNotification: &waE2E.HistorySyncNotification{
				SyncType: waE2E.HistorySyncType_ON_DEMAND.Enum(), PeerDataRequestSessionID: &id, InitialHistBootstrapInlinePayload: raw,
			},
		}},
	}) {
		c.t.Error("the batch was not accepted")
	}
	return nil
}

func fullHistory(convs ...*waHistorySync.Conversation) *waHistorySync.HistorySync {
	return &waHistorySync.HistorySync{SyncType: waHistorySync.HistorySync_FULL.Enum(), Progress: proto.Uint32(100), Conversations: convs}
}

// olderChat is a phone and an engine after the import of data.
type olderChat struct {
	*olderClient
	engine *wa.Engine
	store  *chat.Store
	query  func(sql string) []string
}

func startOlder(t *testing.T, cli *olderClient, data *waHistorySync.HistorySync) *olderChat {
	t.Helper()
	cli.t = t
	_, engine, pool := storingEngineOf(t, func(base *batchClient) wa.Client {
		cli.batchClient = base
		return cli
	})
	if state := cli.importBatch(t, engine, data); state != "complete" {
		t.Fatalf("import %s", state)
	}
	return &olderChat{cli, engine, chat.New(pool), func(sql string) []string { return list(t, pool, sql) }}
}

// fetch asks n times for the older messages of the only conversation.
func (c *olderChat) fetch(n int) []chat.OlderDTO {
	c.t.Helper()
	got := make([]chat.OlderDTO, n)
	for i := range got {
		dto, err := c.store.FetchOlderMessages(c.t.Context(), c.session, c.query(`SELECT id FROM wa_conversations`)[0], c.engine)
		if err != nil {
			c.t.Fatal(err)
		}
		got[i] = dto
	}
	return got
}

func (c *olderChat) stored() []string {
	return c.query(`SELECT message_id FROM wa_messages ORDER BY order_at, message_id`)
}

func olderText(jid, id string, at int64) *waHistorySync.HistorySyncMsg {
	msg := &waWeb.WebMessageInfo{
		Key:              &waCommon.MessageKey{RemoteJID: &jid, ID: &id, FromMe: proto.Bool(false)},
		Message:          &waE2E.Message{Conversation: proto.String("oi")},
		MessageTimestamp: proto.Uint64(uint64(at)), //nolint:gosec // G115: a test time.
	}
	if strings.HasSuffix(jid, "@g.us") {
		msg.Key.Participant = proto.String(adaJID)
	}
	return &waHistorySync.HistorySyncMsg{Message: msg}
}

// Older messages come from the phone in steps, also while the session does not sync its history, and leave the progress
// of the history sync alone.
func TestOlderMessages(t *testing.T) {
	for name, full := range map[string]bool{"with history sync": true, "without history sync": false} {
		t.Run(name, func(t *testing.T) {
			first := chatHistory(10)
			msgs := first.Conversations[0].Messages
			first.Conversations[0].Messages = msgs[5:]
			c := startOlder(t, &olderClient{jid: adaJID, msgs: msgs, size: 3}, first)
			before := c.engine.SyncState(c.session)
			c.engine.Reconfigure(c.session, wa.Config{SyncFullHistory: full}, "")

			if diff := cmp.Diff([]chat.OlderDTO{{Imported: 3, HasMore: true}, {Imported: 2}, {}}, c.fetch(3)); diff != "" {
				t.Error(diff)
			}
			if diff := cmp.Diff([]string{adaJID + " m5 22:13:25", adaJID + " m2 22:13:22", adaJID + " m0 22:13:20"}, c.asked); diff != "" {
				t.Error(diff)
			}
			if ids := c.stored(); !slices.Equal(ids, historyIDs(10)) {
				t.Errorf("stored %v", ids)
			}
			if unread := c.query(`SELECT unread_count::text FROM wa_conversations`); !slices.Equal(unread, []string{"0"}) {
				t.Errorf("unread %v", unread)
			}
			c.query(`DELETE FROM wa_messages RETURNING id`)
			if got := c.fetch(1); got[0] != (chat.OlderDTO{}) || len(c.asked) != 3 {
				t.Errorf("without messages: %+v, asked %v", got, c.asked)
			}
			if after := c.engine.SyncState(c.session); full && (after.Status != before.Status || string(after.Progress) != string(before.Progress)) {
				t.Errorf("progress %s, was %s", after.Progress, before.Progress)
			}
		})
	}
}

// A private chat is asked for by its phone number, however the session knows it.
func TestOlderMessagesOfLIDChat(t *testing.T) {
	msgs := make([]*waHistorySync.HistorySyncMsg, 5)
	for i, id := range historyIDs(5) {
		msgs[i] = olderText(adaJID, id, olderStart+int64(i))
	}
	for name, conv := range map[string]*waHistorySync.Conversation{
		"live message":              nil,
		"phone only in whatsmeow":   {ID: proto.String(adaLID), Messages: []*waHistorySync.HistorySyncMsg{olderText(adaLID, "m4", olderStart+4)}},
		"chat by phone, key by LID": {ID: proto.String(adaJID), LidJID: proto.String(adaLID), Messages: []*waHistorySync.HistorySyncMsg{olderText(adaLID, "m4", olderStart+4)}},
		"chat by LID":               {ID: proto.String(adaLID), PnJID: proto.String(adaJID), Messages: []*waHistorySync.HistorySyncMsg{olderText(adaLID, "m4", olderStart+4)}},
	} {
		t.Run(name, func(t *testing.T) {
			first := fullHistory()
			if conv != nil {
				first = fullHistory(conv)
			}
			c := startOlder(t, &olderClient{jid: adaJID, msgs: msgs, size: 50}, first)
			if name == "phone only in whatsmeow" {
				if phones := c.query(`SELECT coalesce(max(phone_number), '') FROM wa_contacts`); phones[0] != "" {
					t.Fatal("the contact has a phone number", phones)
				}
				c.phone.Store(adaJID)
			}
			if conv == nil {
				ada, _ := types.ParseJID(adaJID)
				hidden, _ := types.ParseJID(adaLID)
				content := &waE2E.Message{Conversation: proto.String("oi")}
				c.emit(&events.Message{Info: types.MessageInfo{
					MessageSource: types.MessageSource{Chat: hidden, Sender: hidden, SenderAlt: ada, AddressingMode: types.AddressingModeLID},
					ID:            "m4", PushName: "Ada", Timestamp: time.Unix(olderStart+4, 0),
				}, Message: content, RawMessage: content})
			}
			if got := c.fetch(1); got[0] != (chat.OlderDTO{Imported: 4}) {
				t.Errorf("%+v", got)
			}
			if n := c.query(`SELECT count(DISTINCT conversation_id) || ' ' || count(*) FROM wa_messages`); n[0] != "1 5" {
				t.Errorf("conversations and messages: %v", n)
			}
		})
	}
}

// The phone counts notices that are not stored. A request goes on past them, and so does the next one.
func TestOlderMessagesPastNotices(t *testing.T) {
	var msgs []*waHistorySync.HistorySyncMsg
	add := func(kind string, n int) {
		for i := range n {
			msg := olderText(olderGroup, fmt.Sprintf("%s%d", kind, i), olderStart+int64(len(msgs)))
			if kind == "join" {
				msg.Message.Message = nil
				msg.Message.MessageStubType = waWeb.WebMessageInfo_GROUP_PARTICIPANT_INVITE.Enum()
				msg.Message.MessageStubParameters = []string{adaJID}
			}
			msgs = append(msgs, msg)
		}
	}
	add("a", 3)
	add("join", 9)
	add("b", 2)
	c := startOlder(t, &olderClient{jid: olderGroup, msgs: msgs, size: 3},
		fullHistory(&waHistorySync.Conversation{ID: proto.String(olderGroup), Messages: msgs[12:]}))
	if got := c.fetch(1); got[0] != (chat.OlderDTO{Imported: 3}) {
		t.Errorf("%+v", got)
	}
	if ids := c.stored(); !slices.Equal(ids, []string{"a0", "a1", "a2", "b0", "b1"}) || len(c.asked) != 4 {
		t.Errorf("stored %v after %v", ids, c.asked)
	}
}

// Messages of the same second as the oldest one count, and a deleted message is not the one to start from.
func TestOlderMessagesStart(t *testing.T) {
	msgs := make([]*waHistorySync.HistorySyncMsg, 6)
	for i, id := range historyIDs(6) {
		msgs[i] = olderText(adaJID, id, olderStart)
	}
	msgs[3].Message.MessageTimestamp = proto.Uint64(olderStart - 1) // the oldest stored one
	c := startOlder(t, &olderClient{jid: adaJID, msgs: msgs, size: 50},
		fullHistory(&waHistorySync.Conversation{ID: proto.String(adaJID), Messages: msgs[3:]}))
	c.query(`UPDATE wa_messages SET deleted_at = now() WHERE message_id = 'm3' RETURNING id`)
	c.query(`UPDATE wa_messages SET order_at = order_at + interval '1 second' WHERE message_id = 'm5' RETURNING id`)
	if got := c.fetch(1); got[0] != (chat.OlderDTO{Imported: 3}) || !strings.Contains(c.asked[0], " m4 ") {
		t.Errorf("%+v, asked %v", got, c.asked)
	}
}

// Messages from before the deletion of a chat are not stored again, so the phone is not asked for more of them.
func TestOlderMessagesOfDeletedChat(t *testing.T) {
	msgs := make([]*waHistorySync.HistorySyncMsg, 10)
	for i, id := range historyIDs(10) {
		msgs[i] = olderText(adaJID, id, olderStart+int64(i))
	}
	c := startOlder(t, &olderClient{jid: adaJID, msgs: msgs, size: 2},
		fullHistory(&waHistorySync.Conversation{ID: proto.String(adaJID), Messages: msgs[9:]}))
	c.query(fmt.Sprintf(`INSERT INTO wa_conversation_deletions (conversation_id, session_id, jid, deleted_at, history_before, storages)
		SELECT gen_random_uuid(), session_id, jid, now(), to_timestamp(%d), '{}' FROM wa_conversations RETURNING conversation_id::text`, olderStart+8))
	if got := c.fetch(1); got[0] != (chat.OlderDTO{}) || len(c.asked) != 1 {
		t.Errorf("%+v, asked %v", got, c.asked)
	}
}

// One call sends a limited number of requests, and the next one goes on.
func TestOlderMessagesRounds(t *testing.T) {
	msgs := []*waHistorySync.HistorySyncMsg{olderText(olderGroup, "a", olderStart)}
	for i := range 12 {
		msg := olderText(olderGroup, fmt.Sprintf("join%d", i), olderStart+int64(len(msgs)))
		msg.Message.Message, msg.Message.MessageStubType = nil, waWeb.WebMessageInfo_GROUP_PARTICIPANT_INVITE.Enum()
		msg.Message.MessageStubParameters = []string{adaJID}
		msgs = append(msgs, msg)
	}
	msgs = append(msgs, olderText(olderGroup, "b", olderStart+20))
	c := startOlder(t, &olderClient{jid: olderGroup, msgs: msgs, size: 1},
		fullHistory(&waHistorySync.Conversation{ID: proto.String(olderGroup), Messages: msgs[13:]}))
	if diff := cmp.Diff([]chat.OlderDTO{{HasMore: true}, {Imported: 1}}, c.fetch(2)); diff != "" || len(c.asked) != 13 {
		t.Errorf("%s, asked %d times", diff, len(c.asked))
	}
}
