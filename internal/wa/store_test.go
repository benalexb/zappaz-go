package wa_test

import (
	"testing"

	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
	"github.com/benalexb/zappaz-go/internal/wa"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"google.golang.org/protobuf/proto"
)

func TestPrivateConversationMatchesPhoneOrLID(t *testing.T) {
	pool := testdb.New(t)
	session := fixtures.Session(t, pool, fixtures.SessionOpts{})
	chats := chat.New(pool)
	const phone = "5511888000001@s.whatsapp.net"
	const lid = "1001@lid"
	first, err := chats.StoreMessage(t.Context(), session.ID, privateText(phone, "m1", "oi", 1700000000), events.SourceLive, "", "")
	if err != nil || first == nil {
		t.Fatal(err, first)
	}
	linked := privateText(lid, "m2", "lá", 1700000001)
	linked.RemoteJIDAlt = phone
	second, err := chats.StoreMessage(t.Context(), session.ID, linked, events.SourceLive, "", "")
	if err != nil || second == nil || second.ConversationID != first.ConversationID {
		t.Fatal(err, second)
	}
	empty, err := chats.StoreChatSummaries(t.Context(), session.ID, []chat.ChatSummary{{ID: "5511888000002@s.whatsapp.net", Name: "Bia"}})
	if err != nil || empty.Processed != 1 {
		t.Fatal(err, empty)
	}
	if _, err := chats.StoreMessage(t.Context(), session.ID, privateText("group@g.us", "g", "g", 1700000002), events.SourceLive, "", ""); err != nil {
		t.Fatal(err)
	}
	store := wa.NewStore(pool)
	for _, jid := range []string{phone, lid, "5511888000001:4@s.whatsapp.net"} {
		id, ok, err := store.PrivateConversation(t.Context(), session.ID, jid)
		if err != nil || !ok || id != first.ConversationID {
			t.Fatalf("%s id %s ok %v err %v", jid, id, ok, err)
		}
	}
	if _, ok, err := store.PrivateConversation(t.Context(), session.ID, "5511888000002@s.whatsapp.net"); err != nil || ok {
		t.Fatal(err, ok)
	}
	if _, ok, err := store.PrivateConversation(t.Context(), session.ID, "group@g.us"); err != nil || ok {
		t.Fatal(err, ok)
	}
}

func privateText(remote, id, text string, unix uint64) *normalize.Envelope {
	return &normalize.Envelope{Info: &waWeb.WebMessageInfo{
		Key:              &waCommon.MessageKey{RemoteJID: proto.String(remote), ID: proto.String(id)},
		Message:          &waE2E.Message{Conversation: proto.String(text)},
		MessageTimestamp: &unix,
		PushName:         proto.String("Ada"),
	}}
}
