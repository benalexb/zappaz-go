package wa

import (
	"fmt"
	"testing"
	"time"

	"go.mau.fi/libsignal/groups"
	"go.mau.fi/libsignal/protocol"
	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

// The first group message of a device brings the key for the group and the text in two parts. whatsmeow sends an event for
// each, with the same message ID, so the part with the key must not become the message (#105).
func TestGroupMessageWithSenderKey(t *testing.T) {
	const group = "120363000000000001@g.us"
	c := newTalk(t)
	c.begin(t)
	name := protocol.NewSenderKeyName(group, adaLID.SignalAddress())
	builder := groups.NewGroupSessionBuilder(c.ada.Store, store.SignalProtobufSerializer)
	distribution, err := builder.Create(t.Context(), name)
	if err != nil {
		t.Fatal(err)
	}
	key := func(m *waE2E.Message) *waE2E.Message {
		m.SenderKeyDistributionMessage = &waE2E.SenderKeyDistributionMessage{
			GroupID: proto.String(group), AxolotlSenderKeyDistributionMessage: distribution.Serialize(),
		}
		return m
	}
	inGroup := func(s string) waBinary.Node {
		encrypted, err := groups.NewGroupCipher(builder, name, c.ada.Store).Encrypt(t.Context(), append(plaintextOf(t, text(s)), 1))
		if err != nil {
			t.Fatal(err)
		}
		return waBinary.Node{Tag: "enc", Attrs: waBinary.Attrs{"v": "2", "type": "skmsg"}, Content: encrypted.SignedSerialize()}
	}
	direct := func(m *waE2E.Message) waBinary.Node { return encrypt(t, c.ada, ownDeviceLID, nil, m) }
	broken := inGroup("lost")
	broken.Content = append([]byte{}, broken.Content.([]byte)...)
	broken.Content.([]byte)[len(broken.Content.([]byte))-1] ^= 1 // the signature

	sink, fwd := &memSink{}, &nameForward{}
	_, cli := testIngest(t, Config{}, sink, fwd)
	seen := map[string]int{}
	c.us.AddEventHandler(func(evt any) {
		switch evt := evt.(type) {
		case *events.Message:
			seen[evt.Info.ID]++
			cli.emit(evt)
		case *events.UndecryptableMessage:
			cli.emit(evt)
		}
	})
	deliver := func(id string, content ...waBinary.Node) {
		internals(c.us).HandleEncryptedMessage(t.Context(), &waBinary.Node{Tag: "message", Content: content, Attrs: waBinary.Attrs{
			"id": id, "from": types.NewJID("120363000000000001", types.GroupServer), "participant": ada, "participant_lid": adaLID,
			"t": fmt.Sprint(time.Now().Unix()), "type": "text",
		}})
	}
	deliver("G1", direct(key(&waE2E.Message{})), inGroup("one"))
	deliver("G2", inGroup("two"))
	// The text does not arrive at first. After our retry receipt, the phone sends it with the key in one part.
	deliver("G3", direct(key(&waE2E.Message{})), broken)
	if n := len(sink.stored()); n != 2 {
		t.Fatalf("%d messages before the retry", n)
	}
	deliver("G3", direct(key(text("three"))))

	if seen["G1"] != 2 {
		t.Fatalf("whatsmeow sent %d events for a message with a key; it may not need this care any more", seen["G1"])
	}
	got := ""
	for _, env := range sink.stored() {
		got += env.Key().ID + " " + env.Info.GetMessage().GetConversation() + ","
	}
	if got != "G1 one,G2 two,G3 three," {
		t.Fatalf("stored %q", got)
	}
	if names := fwd.names(); len(names) != 3 {
		t.Fatalf("webhooks %v", names)
	}
}
