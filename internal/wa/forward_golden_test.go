package wa

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/clock"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/proto/waSyncAction"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

var updateForwardGoldens = flag.Bool("update", false, "rewrite forward goldens")

// forwardCase drives one emitter. file is the exact golden under
// testdata/forward. catalog is the §17.6 golden in internal/webhooks/testdata
// that the payload must share its keys with. optional lists catalog keys this
// emitter may leave out (keys that only some events of the same name carry).
type forwardCase struct {
	name     string
	event    string
	file     string
	catalog  string
	optional []string
	emit     func(t *testing.T, cli *fakeClient)
}

// TestForwardGoldens runs every emitted webhook event through its real engine
// handler and compares the forwarded name and payload with a golden file. The
// payload keys are also checked against the §17.6 catalog goldens, so the
// engine and the documented shapes cannot drift apart.
func TestForwardGoldens(t *testing.T) {
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	clock.Set(t, func() time.Time { return at })
	phone := types.NewJID("5511999999999", types.DefaultUserServer)
	other := types.NewJID("5511888888888", types.DefaultUserServer)
	group := types.NewJID("120363000000000000", types.GroupServer)
	msgOptional := []string{"lid", "status", "pushName", "conversationId"}
	cases := []forwardCase{
		{
			name: "inbound-message.upsert", event: "inbound-message.upsert", file: "inbound-message.upsert.json",
			catalog: "inbound-message.upsert.json", optional: msgOptional,
			emit: func(t *testing.T, cli *fakeClient) {
				mustEmit(t, cli, goldenMessage(phone, "IN1", false, at, &waE2E.Message{Conversation: proto.String("oi")}))
			},
		},
		{
			name: "outbound-message.upsert", event: "outbound-message.upsert", file: "outbound-message.upsert.json",
			catalog: "outbound-message.upsert.json", optional: msgOptional,
			emit: func(t *testing.T, cli *fakeClient) {
				mustEmit(t, cli, goldenMessage(phone, "OUT1", true, at, &waE2E.Message{Conversation: proto.String("tchau")}))
			},
		},
		{
			name: "messages.update/receipt", event: "messages.update", file: "messages.update.receipt.json",
			catalog: "messages.update.json", optional: []string{"pollVotes", "location"},
			emit: func(t *testing.T, cli *fakeClient) {
				mustEmit(t, cli, &events.Receipt{
					MessageSource: types.MessageSource{Chat: phone, Sender: phone},
					MessageIDs:    []types.MessageID{"ABC123"}, Timestamp: at, Type: types.ReceiptTypeRead,
				})
			},
		},
		{
			name: "messages.update/revoke", event: "messages.update", file: "messages.update.revoke.json",
			catalog: "messages.update.json", optional: []string{"status", "pollVotes", "location"},
			emit: func(t *testing.T, cli *fakeClient) {
				revoke := waE2E.ProtocolMessage_REVOKE
				mustEmit(t, cli, goldenMessage(phone, "REV1", false, at, &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
					Type: &revoke,
					Key:  &waCommon.MessageKey{RemoteJID: proto.String(phone.String()), ID: proto.String("ABC123"), FromMe: proto.Bool(false)},
				}}))
			},
		},
		{
			name: "message-receipt.update", event: "message-receipt.update", file: "message-receipt.update.json",
			catalog: "message-receipt.update.json",
			emit: func(t *testing.T, cli *fakeClient) {
				mustEmit(t, cli, &events.Receipt{
					MessageSource: types.MessageSource{Chat: group, Sender: phone, IsGroup: true},
					MessageIDs:    []types.MessageID{"ABC123"}, Timestamp: at, Type: types.ReceiptTypeDelivered,
				})
			},
		},
		{
			name: "messages.reaction", event: "messages.reaction", file: "messages.reaction.json",
			catalog: "messages.reaction.json",
			emit: func(t *testing.T, cli *fakeClient) {
				mustEmit(t, cli, goldenMessage(phone, "REACT1", false, at, &waE2E.Message{ReactionMessage: &waE2E.ReactionMessage{
					Key:               &waCommon.MessageKey{RemoteJID: proto.String(phone.String()), ID: proto.String("ABC123"), FromMe: proto.Bool(true)},
					Text:              proto.String("👍"),
					SenderTimestampMS: proto.Int64(at.UnixMilli()),
				}}))
			},
		},
		{
			// In a group the sender is the reacting participant, not the
			// author of the message reacted to.
			name: "messages.reaction/group", event: "messages.reaction", file: "messages.reaction.group.json",
			catalog: "messages.reaction.json",
			emit: func(t *testing.T, cli *fakeClient) {
				evt := goldenMessage(group, "REACT2", false, at, &waE2E.Message{ReactionMessage: &waE2E.ReactionMessage{
					Key: &waCommon.MessageKey{
						RemoteJID: proto.String(group.String()), ID: proto.String("ABC123"), FromMe: proto.Bool(false),
						Participant: proto.String(phone.String()),
					},
					Text:              proto.String("❤️"),
					SenderTimestampMS: proto.Int64(at.UnixMilli()),
				}})
				evt.Info.Sender = other
				evt.Info.IsGroup = true
				mustEmit(t, cli, evt)
			},
		},
		{
			name: "messages.delete/keys", event: "messages.delete", file: "messages.delete.keys.json",
			catalog: "messages.delete.keys.json",
			emit: func(t *testing.T, cli *fakeClient) {
				mustEmit(t, cli, &events.DeleteForMe{ChatJID: group, SenderJID: other, MessageID: "ABC123", Timestamp: at})
			},
		},
		{
			name: "messages.delete/all", event: "messages.delete", file: "messages.delete.all.json",
			catalog: "messages.delete.all.json",
			emit: func(t *testing.T, cli *fakeClient) {
				mustEmit(t, cli, &events.ClearChat{JID: phone, Timestamp: at})
			},
		},
		{
			// The fake sink knows no message, so this is the 404 branch. The
			// decrypted directPath branch is TestMediaRetryForward.
			name: "messages.media-update", event: "messages.media-update", file: "messages.media-update.json",
			catalog: "messages.media-update.json", optional: []string{"participant"},
			emit: func(t *testing.T, cli *fakeClient) {
				mustEmit(t, cli, &events.MediaRetry{MessageID: "ABC123", ChatID: phone, Timestamp: at})
			},
		},
		{
			name: "messaging-history.set", event: "messaging-history.set", file: "messaging-history.set.json",
			catalog: "messaging-history.set.json",
			emit: func(t *testing.T, cli *fakeClient) {
				data := historyBatch(false, 50)
				data.ChunkOrder = proto.Uint32(1)
				data.Pushnames = []*waHistorySync.Pushname{{ID: proto.String(phone.String()), Pushname: proto.String("Ada")}}
				mustEmit(t, cli, &events.Connected{}) // the download needs a connection
				mustEmit(t, cli, historyEvent("h", data))
			},
		},
		{
			name: "chats.update", event: "chats.update", file: "chats.update.json",
			catalog: "chats.update.json", optional: []string{"muteEndTime", "pinned", "unreadCount"},
			emit: func(t *testing.T, cli *fakeClient) {
				mustEmit(t, cli, &events.Archive{JID: phone, Timestamp: at, Action: &waSyncAction.ArchiveChatAction{Archived: proto.Bool(true)}})
			},
		},
		{
			name: "chats.delete", event: "chats.delete", file: "chats.delete.json",
			catalog: "chats.delete.json",
			emit: func(t *testing.T, cli *fakeClient) {
				mustEmit(t, cli, &events.DeleteChat{JID: phone, Timestamp: at})
			},
		},
		{
			name: "contacts.upsert", event: "contacts.upsert", file: "contacts.upsert.json",
			catalog: "contacts.upsert.json",
			emit: func(t *testing.T, cli *fakeClient) {
				mustEmit(t, cli, &events.Contact{JID: phone, Timestamp: at, Action: &waSyncAction.ContactAction{
					FullName: proto.String("Ada"), LidJID: proto.String("123456789012345@lid"), PnJID: proto.String(phone.String()),
				}})
			},
		},
		{
			name: "contacts.update/notify", event: "contacts.update", file: "contacts.update.notify.json",
			catalog: "contacts.update.notify.json",
			emit: func(t *testing.T, cli *fakeClient) {
				mustEmit(t, cli, &events.PushName{JID: phone, NewPushName: "Ada"})
			},
		},
		{
			name: "contacts.update/img", event: "contacts.update", file: "contacts.update.img.json",
			catalog: "contacts.update.img.json",
			emit: func(t *testing.T, cli *fakeClient) {
				mustEmit(t, cli, &events.Picture{JID: phone, Timestamp: at, Remove: true})
			},
		},
		{
			name: "groups.upsert", event: "groups.upsert", file: "groups.upsert.json",
			catalog: "groups.upsert.json",
			emit: func(t *testing.T, cli *fakeClient) {
				mustEmit(t, cli, &events.JoinedGroup{GroupInfo: types.GroupInfo{
					JID: group, OwnerJID: other, GroupCreated: at, AddressingMode: types.AddressingModePN,
					GroupName:    types.GroupName{Name: "Time", NameSetAt: at},
					Participants: []types.GroupParticipant{{JID: phone, PhoneNumber: phone}},
				}})
			},
		},
		{
			name: "groups.update", event: "groups.update", file: "groups.update.json",
			catalog: "groups.update.json", optional: []string{"restrict"},
			emit: func(t *testing.T, cli *fakeClient) {
				sender := other
				mustEmit(t, cli, &events.GroupInfo{
					JID: group, Sender: &sender, SenderPN: &sender, Timestamp: at,
					Name: &types.GroupName{Name: "Novo", NameSetAt: at, NameSetBy: other, NameSetByPN: other},
				})
			},
		},
		{
			name: "group-participants.update", event: "group-participants.update", file: "group-participants.update.json",
			catalog: "group-participants.update.json",
			emit: func(t *testing.T, cli *fakeClient) {
				sender := other
				mustEmit(t, cli, &events.GroupInfo{JID: group, Sender: &sender, Timestamp: at, Join: []types.JID{phone}})
			},
		},
		{
			name: "presence.update/presence", event: "presence.update", file: "presence.update.json",
			catalog: "presence.update.json",
			emit: func(t *testing.T, cli *fakeClient) {
				mustEmit(t, cli, &events.Presence{From: phone, Unavailable: true, LastSeen: at})
			},
		},
		{
			name: "presence.update/chat", event: "presence.update", file: "presence.update.chat.json",
			catalog: "presence.update.json", optional: []string{"lastSeen"},
			emit: func(t *testing.T, cli *fakeClient) {
				mustEmit(t, cli, &events.ChatPresence{
					MessageSource: types.MessageSource{Chat: phone, Sender: phone},
					State:         types.ChatPresenceComposing,
				})
			},
		},
		{
			name: "call", event: "call", file: "call.json",
			catalog: "call.json",
			emit: func(t *testing.T, cli *fakeClient) {
				mustEmit(t, cli, &events.CallOffer{BasicCallMeta: types.BasicCallMeta{
					From: phone, Timestamp: at, CallCreator: phone, CallID: "CALL1",
				}})
			},
		},
		{
			name: "blocklist.set", event: "blocklist.set", file: "blocklist.set.json",
			catalog: "blocklist.set.json",
			emit: func(t *testing.T, cli *fakeClient) {
				mustEmit(t, cli, &events.Blocklist{Changes: []events.BlocklistChange{{JID: phone, Action: events.BlocklistChangeActionBlock}}})
			},
		},
		{
			name: "blocklist.update", event: "blocklist.update", file: "blocklist.update.json",
			catalog: "blocklist.update.json",
			emit: func(t *testing.T, cli *fakeClient) {
				mustEmit(t, cli, &events.Blocklist{
					Action:  events.BlocklistActionModify,
					Changes: []events.BlocklistChange{{JID: phone, Action: events.BlocklistChangeActionBlock}},
				})
			},
		},
		{
			name: "labels.edit", event: "labels.edit", file: "labels.edit.json",
			catalog: "labels.edit.json",
			emit: func(t *testing.T, cli *fakeClient) {
				mustEmit(t, cli, &events.LabelEdit{LabelID: "1", Timestamp: at, Action: &waSyncAction.LabelEditAction{
					Name: proto.String("Vendas"), Color: proto.Int32(1), Deleted: proto.Bool(false),
				}})
			},
		},
		{
			name: "labels.association", event: "labels.association", file: "labels.association.json",
			catalog: "labels.association.json",
			emit: func(t *testing.T, cli *fakeClient) {
				mustEmit(t, cli, &events.LabelAssociationChat{
					JID: phone, LabelID: "1", Timestamp: at, Action: &waSyncAction.LabelAssociationAction{Labeled: proto.Bool(true)},
				})
			},
		},
		{
			name: "connection.update", event: "connection.update", file: "connection.update.json",
			catalog: "connection.update.json", optional: []string{"isNewLogin"},
			emit: func(t *testing.T, cli *fakeClient) {
				mustEmit(t, cli, &events.Disconnected{})
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fwd := &eventForward{}
			_, cli := testIngest(t, Config{SyncFullHistory: true}, &memSink{}, fwd)
			// Connect forwards connection.update "connecting". Drop it so
			// each case sees only what its own event emitted.
			fwd.drain()
			tc.emit(t, cli)
			checkForward(t, tc, fwd.waitTake(t, tc.event))
		})
	}
}

// TestForwardGoldenSend covers messages.send, which Engine.Send emits rather
// than a whatsmeow event.
func TestForwardGoldenSend(t *testing.T) {
	cli := &sendClient{id: "ABC123"}
	cli.user = "5511888888888@s.whatsapp.net"
	cli.at = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	fwd := &sendForward{}
	eng := sendEngine(t, "open", cli, &sendSink{}, nil, fwd)
	if _, err := eng.Send(t.Context(), "s", SendRequest{
		To: phoneJID("5511999999999"), Content: textMessage("oi"), Type: "text",
	}); err != nil {
		t.Fatal(err)
	}
	if len(fwd.events) != 1 {
		t.Fatal(fwd.events)
	}
	checkForward(t, forwardCase{
		name: "messages.send", event: fwd.events[0].event, file: "messages.send.json",
		catalog: "messages.send.json", optional: []string{"lid", "pushName"},
	}, fwd.events[0].payload)
	if fwd.events[0].event != "messages.send" {
		t.Fatal(fwd.events[0].event)
	}
}

// TestForwardGoldensCoverEveryEmittedEvent keeps the table honest: every
// event name that the engine emits has a golden case.
func TestForwardGoldensCoverEveryEmittedEvent(t *testing.T) {
	entries, err := os.ReadDir(filepath.Join("testdata", "forward"))
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, entry := range entries {
		var doc struct {
			Event string `json:"event"`
		}
		raw, err := os.ReadFile(filepath.Join("testdata", "forward", entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(raw, &doc); err != nil {
			t.Fatal(entry.Name(), err)
		}
		seen[doc.Event] = true
	}
	never := []string{"chats.upsert", "chats.phoneNumberShare", "group.join-request"}
	for _, name := range []string{
		"call", "blocklist.set", "blocklist.update", "chats.delete", "chats.update", "connection.update",
		"contacts.update", "contacts.upsert", "group-participants.update", "groups.update", "groups.upsert",
		"labels.association", "labels.edit", "message-receipt.update", "messages.delete", "messages.media-update",
		"messages.reaction", "messages.send", "messages.update", "messaging-history.set", "presence.update",
		"inbound-message.upsert", "outbound-message.upsert",
	} {
		if !seen[name] {
			t.Errorf("no golden for %s", name)
		}
	}
	for _, name := range never {
		if seen[name] {
			t.Errorf("%s is never emitted (§17.6)", name)
		}
	}
	if len(seen) != 23 {
		t.Fatalf("%d events have goldens", len(seen))
	}
}

func checkForward(t *testing.T, tc forwardCase, payload any) {
	t.Helper()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := json.Marshal(struct {
		Event   string          `json:"event"`
		Payload json.RawMessage `json:"payload"`
	}{tc.event, raw})
	if err != nil {
		t.Fatal(err)
	}
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, doc, "", "  "); err != nil {
		t.Fatal(err)
	}
	pretty.WriteByte('\n')
	path := filepath.Join("testdata", "forward", tc.file)
	if *updateForwardGoldens {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, pretty.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
	} else {
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(want, pretty.Bytes()) {
			t.Fatalf("%s\n got %s\nwant %s", tc.file, pretty.Bytes(), want)
		}
	}
	catalog, err := os.ReadFile(filepath.Join("..", "webhooks", "testdata", tc.catalog))
	if err != nil {
		t.Fatal(err)
	}
	var got, want any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(catalog, &want); err != nil {
		t.Fatal(err)
	}
	if diffs := shapeDiff("payload", got, want, tc.optional); len(diffs) > 0 {
		t.Fatalf("%s does not match the §17.6 catalog:\n%s", tc.name, strings.Join(diffs, "\n"))
	}
}

// shapeDiff compares JSON shapes: the same keys at every level and the same
// kind of value. A null on either side matches any kind, because a nullable
// field is null in one example and set in the other.
func shapeDiff(path string, got, want any, optional []string) []string {
	if got == nil || want == nil {
		return nil
	}
	switch w := want.(type) {
	case map[string]any:
		g, ok := got.(map[string]any)
		if !ok {
			return []string{path + ": want object"}
		}
		var out []string
		for key, value := range w {
			sub, present := g[key]
			if !present {
				if !slices.Contains(optional, key) {
					out = append(out, path+"."+key+": missing")
				}
				continue
			}
			out = append(out, shapeDiff(path+"."+key, sub, value, optional)...)
		}
		for key := range g {
			if _, present := w[key]; !present && !slices.Contains(optional, key) {
				out = append(out, path+"."+key+": not in the catalog")
			}
		}
		slices.Sort(out)
		return out
	case []any:
		g, ok := got.([]any)
		if !ok {
			return []string{path + ": want array"}
		}
		if len(w) == 0 || len(g) == 0 {
			return nil
		}
		return shapeDiff(path+"[0]", g[0], w[0], optional)
	case string:
		if _, ok := got.(string); !ok {
			return []string{path + ": want string"}
		}
	case float64:
		if _, ok := got.(float64); !ok {
			return []string{path + ": want number"}
		}
	case bool:
		if _, ok := got.(bool); !ok {
			return []string{path + ": want boolean"}
		}
	}
	return nil
}

// goldenMessage sets RawMessage as whatsmeow does, because FromLive reads it.
func goldenMessage(jid types.JID, id string, fromMe bool, at time.Time, msg *waE2E.Message) *events.Message {
	return &events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{Chat: jid, Sender: jid, IsFromMe: fromMe},
			ID:            id,
			Timestamp:     at,
		},
		Message:    msg,
		RawMessage: msg,
	}
}

func mustEmit(t *testing.T, cli *fakeClient, evt any) {
	t.Helper()
	if !cli.emit(evt) {
		t.Fatalf("%T was not acked", evt)
	}
}

func (f *eventForward) drain() {
	f.mu.Lock()
	f.items = nil
	f.mu.Unlock()
}

// waitTake waits for event, since some handlers forward from a goroutine.
func (f *eventForward) waitTake(t *testing.T, event string) any {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		f.mu.Lock()
		for i, item := range f.items {
			if item.event == event {
				f.items = append(f.items[:i], f.items[i+1:]...)
				f.mu.Unlock()
				return item.body
			}
		}
		f.mu.Unlock()
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("%s was not forwarded", event)
	return nil
}
