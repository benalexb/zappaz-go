package wa_test

import (
	"fmt"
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

func TestHistoryBatchStore(t *testing.T) {
	pool := testdb.New(t)
	store := wa.NewStore(pool)
	session, other := fixtures.Session(t, pool, fixtures.SessionOpts{}), fixtures.Session(t, pool, fixtures.SessionOpts{})
	add := func(sessionID, device, message, data string) {
		t.Helper()
		if err := store.AddHistoryBatch(t.Context(), sessionID, device, message, []byte(data), false); err != nil {
			t.Fatal(err)
		}
	}
	next := func(sessionID, device string) *wa.HistoryBatch {
		t.Helper()
		batch, err := store.NextHistoryBatch(t.Context(), sessionID, device, false)
		if err != nil {
			t.Fatal(err)
		}
		return batch
	}
	persist := func(device *string) {
		t.Helper()
		if err := store.Persist(t.Context(), session.ID, wa.Persisted{DeviceJID: device}); err != nil {
			t.Fatal(err)
		}
	}
	if batch := next(session.ID, "d1"); batch != nil {
		t.Fatalf("an empty queue returned %+v", batch)
	}
	const n = 50
	for i := range n {
		add(session.ID, "d1", fmt.Sprintf("m%d", i), fmt.Sprintf("b%d", i))
	}
	add(other.ID, "d1", "m0", "other")
	for i := range n {
		batch := next(session.ID, "d1")
		if batch == nil || string(batch.Notification) != fmt.Sprintf("b%d", i) {
			t.Fatalf("batch %d: %+v", i, batch)
		}
		for want := 1; want <= 2; want++ {
			if got, err := store.StartHistoryBatch(t.Context(), batch.ID); err != nil || got != want {
				t.Fatalf("attempt %d, %v", got, err)
			}
		}
		add(session.ID, "d1", fmt.Sprintf("m%d", i), "again") // while it waits
		if err := store.FinishHistoryBatch(t.Context(), batch.ID); err != nil {
			t.Fatal(err)
		}
		add(session.ID, "d1", fmt.Sprintf("m%d", i), "again") // after it is done
	}
	if batch := next(session.ID, "d1"); batch != nil {
		t.Fatalf("a finished batch came back: %+v", batch)
	}

	// The batches end with the login that they were announced to.
	device, second := "d1", "d2"
	add(session.ID, device, "left", "left")
	persist(&device)
	if next(session.ID, device) == nil {
		t.Error("a status change deleted the batch")
	}
	persist(nil)
	if batch := next(session.ID, device); batch != nil {
		t.Errorf("a login that ended without a new one left %+v", batch)
	}
	add(session.ID, device, "late", "late")
	if batch := next(session.ID, second); batch != nil {
		t.Errorf("the next login got a batch of the old one: %+v", batch)
	}
	persist(&second)
	if batch := next(session.ID, device); batch != nil {
		t.Errorf("a batch of the ended login is left: %+v", batch)
	}
	if next(other.ID, device) == nil {
		t.Error("the batch of another session is gone")
	}
	add(session.ID, second, "m0", "new login")
	if batch := next(session.ID, second); batch == nil || string(batch.Notification) != "new login" {
		t.Errorf("the next login got %+v", batch)
	}
	if _, err := pool.Exec(t.Context(), `DELETE FROM wa_sessions WHERE id = $1`, session.ID); err != nil {
		t.Fatal(err)
	}
	if batch := next(session.ID, second); batch != nil {
		t.Errorf("a deleted session left %+v", batch)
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
