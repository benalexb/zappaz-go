package chat

import (
	"reflect"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/google/uuid"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

// TestLoadChange checks that a change loads the same data as the HTTP reads.
func TestLoadChange(t *testing.T) {
	store, pool, sessionID := testStore(t)
	env := textEnv(phoneJID, "m1", "", false, 1700000000, "Ada")
	env.Info.Message = &waE2E.Message{ImageMessage: &waE2E.ImageMessage{Mimetype: proto.String("image/jpeg"), Caption: proto.String("look")}}
	ref, err := store.StoreMessage(t.Context(), sessionID, env, events.SourceLive, "", "")
	if err != nil || ref == nil {
		t.Fatal(err, ref)
	}
	full := events.ChatChange{SessionID: sessionID, ConversationID: ref.ConversationID, ContactID: ref.ContactID, MessageID: ref.ID}
	got, err := store.LoadChange(t.Context(), full)
	if err != nil {
		t.Fatal(err)
	}
	conversation, err := store.GetConversation(t.Context(), sessionID, ref.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	message, err := store.GetMessage(t.Context(), sessionID, ref.ConversationID, ref.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, ChangeSnapshot{Conversation: &conversation, Contact: conversation.Contact, Message: &message}) {
		t.Fatalf("snapshot %+v", got)
	}
	if got.Contact == nil || got.Contact.DisplayName != "Ada" || got.Message.Media == nil || got.Conversation.LastMessage == nil {
		t.Fatalf("incomplete snapshot %+v", got)
	}

	// Only the rows that the change names are loaded.
	got, err = store.LoadChange(t.Context(), events.ChatChange{SessionID: sessionID, ContactID: ref.ContactID})
	if err != nil || got.Contact == nil || got.Conversation != nil || got.Message != nil {
		t.Fatalf("contact only %+v %v", got, err)
	}

	// A deleted message keeps its row and loses its media.
	if err := store.UpdateMessage(t.Context(), sessionID, env.Key(), MessageUpdate{Deleted: true}, ""); err != nil {
		t.Fatal(err)
	}
	got, err = store.LoadChange(t.Context(), full)
	if err != nil || got.Message == nil || got.Message.DeletedAt == nil || got.Message.Text != nil || got.Message.Media != nil {
		t.Fatalf("deleted %+v %v", got.Message, err)
	}

	// A conversation without messages is in no list, so a normal change does not send it.
	empty := fixtures.Conversation(t, pool, sessionID)
	got, err = store.LoadChange(t.Context(), events.ChatChange{SessionID: sessionID, ConversationID: empty.ID})
	if err != nil || got.Conversation != nil {
		t.Fatalf("empty %+v %v", got.Conversation, err)
	}

	// Rows of another session, missing rows and groups are absent, not errors.
	other := fixtures.Session(t, pool, fixtures.SessionOpts{})
	foreign := full
	foreign.SessionID = other.ID
	missing := events.ChatChange{SessionID: sessionID, ConversationID: uuid.NewString(), ContactID: uuid.NewString(), MessageID: uuid.NewString()}
	groupRef, err := store.StoreMessage(t.Context(), sessionID, textEnv("120363000000000001@g.us", "g1", "hi", false, 1700000001, ""), events.SourceLive, "", "")
	if err != nil || groupRef == nil {
		t.Fatal(err, groupRef)
	}
	group := events.ChatChange{SessionID: sessionID, ConversationID: groupRef.ConversationID, MessageID: groupRef.ID}
	for name, change := range map[string]events.ChatChange{"foreign": foreign, "missing": missing, "group": group} {
		if got, err := store.LoadChange(t.Context(), change); err != nil || !reflect.DeepEqual(got, ChangeSnapshot{}) {
			t.Errorf("%s: %+v %v", name, got, err)
		}
	}
}

// TestLoadChangeAfterPrune checks that a conversation that keeps messages after the
// retention job still has its last message. Without it, the web app hides the conversation.
func TestLoadChangeAfterPrune(t *testing.T) {
	store, pool, sessionID := testStore(t)
	old, err := store.StoreMessage(t.Context(), sessionID, textEnv(phoneJID, "old", "old", false, 1700000000, ""), events.SourceLive, "", "")
	if err != nil {
		t.Fatal(err)
	}
	kept, err := store.StoreMessage(t.Context(), sessionID, textEnv(phoneJID, "new", "new", false, 1700000001, ""), events.SourceLive, "", "")
	if err != nil {
		t.Fatal(err)
	}
	gone, err := store.StoreMessage(t.Context(), sessionID, textEnv("5511888000002@s.whatsapp.net", "gone", "gone", false, 1700000000, ""), events.SourceLive, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE wa_messages SET created_at = created_at - interval '10 days' WHERE id = ANY($1::text[])`, []string{old.ID, gone.ID}); err != nil {
		t.Fatal(err)
	}
	changes := collect(t, sessionID)
	if _, err := store.PruneMessages(t.Context(), time.Now().Add(-24*time.Hour), sessionID); err != nil {
		t.Fatal(err)
	}
	last := map[string]*MessageDTO{}
	for _, change := range changes() {
		got, err := store.LoadChange(t.Context(), change)
		if err != nil || got.Conversation == nil {
			t.Fatal(err, got)
		}
		last[got.Conversation.ID] = got.Conversation.LastMessage
	}
	if len(last) != 2 || last[kept.ConversationID] == nil || last[kept.ConversationID].ID != kept.ID {
		t.Fatalf("kept %+v", last)
	}
	if message, ok := last[gone.ConversationID]; !ok || message != nil {
		t.Fatalf("emptied %+v", last)
	}
}
