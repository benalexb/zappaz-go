package chat

import (
	"context"
	"testing"

	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/wa"
	"go.mau.fi/whatsmeow/types"
)

const (
	shortJID = "541112345678@s.whatsapp.net"
	longJID  = "5491112345678@s.whatsapp.net"
	numberID = "777@lid"
)

// numberFake sends like the engine when WhatsApp knows shortJID by its long form.
type numberFake struct{ *sendFake }

func (f numberFake) Send(ctx context.Context, sessionID string, req wa.SendRequest) (*wa.SendResult, error) {
	env := textEnv(longJID, "wa-"+req.ClientRequestID, req.Content.GetExtendedTextMessage().GetText(), true, 1700000001, "")
	env.RemoteJIDAlt = numberID
	if to := req.To.String(); to != longJID {
		env.OldNumber = to
	}
	ref, err := f.store.StoreMessage(ctx, sessionID, env, events.SourceSend, "", req.ClientRequestID)
	if err != nil {
		return nil, err
	}
	return &wa.SendResult{Env: env, Ref: &wa.StoredRef{ID: ref.ID, ConversationID: ref.ConversationID}}, nil
}

func (f numberFake) reply(t *testing.T, sessionID string) *Ref {
	t.Helper()
	env := textEnv(numberID, "wa-reply", "resposta", false, 1700000002, "")
	env.RemoteJIDAlt = longJID
	ref, err := f.store.StoreMessage(t.Context(), sessionID, env, events.SourceLive, "", "")
	if err != nil || ref == nil {
		t.Fatal(ref, err)
	}
	return ref
}

// The chat of the contact takes the number that WhatsApp knows, so that the answer arrives in the same chat.
func TestSendChangesNumberOfChat(t *testing.T) {
	store, pool, sessionID := testStore(t)
	fake := numberFake{&sendFake{connected: true, store: store}}
	saved, err := store.SaveContact(t.Context(), sessionID, SaveContactInput{PhoneNumber: "541112345678", Name: "Ana"})
	if err != nil {
		t.Fatal(err)
	}
	// The address book of the phone brought the same person, without a chat.
	if _, err := store.StoreContacts(t.Context(), sessionID, []ContactInput{{ID: longJID}}); err != nil {
		t.Fatal(err)
	}
	chat, _, err := store.CreateConversation(t.Context(), sessionID, CreateInput{ContactID: saved.ID})
	if err != nil {
		t.Fatal(err)
	}
	dto, err := store.SendChatText(t.Context(), sessionID, chat.ID, SendTextInput{Text: "oi", ClientRequestID: sendClientID}, fake)
	if err != nil || dto.ConversationID != chat.ID {
		t.Fatal(dto.ConversationID, chat.ID, err)
	}
	if ref := fake.reply(t, sessionID); ref.ConversationID != chat.ID || ref.ContactID != saved.ID {
		t.Fatal(ref, chat.ID, saved.ID)
	}
	var contacts int
	var jid, phone, lid, name, chatJID string
	if err := pool.QueryRow(t.Context(), `
		SELECT c.jid, c.phone_number, c.lid, c.local_name, v.jid, (SELECT count(*) FROM wa_contacts WHERE session_id = $1)
		FROM wa_contacts c JOIN wa_conversations v ON v.contact_id = c.id WHERE c.session_id = $1`, sessionID,
	).Scan(&jid, &phone, &lid, &name, &chatJID, &contacts); err != nil {
		t.Fatal(err)
	}
	if jid != longJID || phone != "5491112345678" || lid != numberID || name != "Ana" || chatJID != longJID || contacts != 1 {
		t.Fatal(jid, phone, lid, name, chatJID, contacts)
	}
}

// The history sync names the new number. It must not bring back a chat that was deleted under the old one, and the
// picture of the account can be asked for now.
func TestNumberChangeKeepsDeletion(t *testing.T) {
	store, pool, sessionID := testStore(t)
	fake := numberFake{&sendFake{connected: true, store: store}}
	old := seedText(t, store, sessionID, shortJID, "old", "apagada", true)
	if _, err := pool.Exec(t.Context(), `UPDATE wa_contacts SET avatar_checked_at = now() WHERE session_id = $1`, sessionID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DeleteConversation(t.Context(), sessionID, old.ConversationID, config.MediaStorage{}); err != nil {
		t.Fatal(err)
	}
	to, _ := types.ParseJID(shortJID)
	if _, err := fake.Send(t.Context(), sessionID, wa.SendRequest{To: to, ClientRequestID: "x"}); err != nil {
		t.Fatal(err)
	}
	var checked bool
	if err := pool.QueryRow(t.Context(), `SELECT avatar_checked_at IS NOT NULL FROM wa_contacts WHERE session_id = $1`, sessionID).Scan(&checked); err != nil || checked {
		t.Fatal(checked, err)
	}
	env := textEnv(numberID, "old", "apagada", true, 1700000000, "")
	env.RemoteJIDAlt = longJID
	if ref, err := store.StoreMessage(t.Context(), sessionID, env, events.SourceHistory, "", ""); err != nil || ref != nil {
		t.Fatal(ref, err)
	}
}

// Two chats are never merged. The message goes to the one that gets the answers.
func TestSendWithChatForEachNumber(t *testing.T) {
	store, _, sessionID := testStore(t)
	fake := numberFake{&sendFake{connected: true, store: store}}
	known := fake.reply(t, sessionID)
	old := seedText(t, store, sessionID, shortJID, "old", "antes", true)
	dto, err := store.SendChatText(t.Context(), sessionID, old.ConversationID, SendTextInput{Text: "oi", ClientRequestID: sendClientID}, fake)
	if err != nil || dto.ConversationID != known.ConversationID {
		t.Fatal(dto.ConversationID, known.ConversationID, err)
	}
	if _, err := store.GetMessage(t.Context(), sessionID, old.ConversationID, old.ID); err != nil {
		t.Fatal(err)
	}
}

// A contact that belongs to another account keeps its number.
func TestSendKeepsNumberOfOtherAccount(t *testing.T) {
	store, pool, sessionID := testStore(t)
	fake := numberFake{&sendFake{connected: true, store: store}}
	env := textEnv(shortJID, "other", "antes", false, 1700000000, "")
	env.RemoteJIDAlt = "888@lid"
	if _, err := store.StoreMessage(t.Context(), sessionID, env, events.SourceLive, "", ""); err != nil {
		t.Fatal(err)
	}
	to, _ := types.ParseJID(shortJID)
	if _, err := fake.Send(t.Context(), sessionID, wa.SendRequest{To: to, ClientRequestID: "x"}); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM wa_contacts WHERE session_id = $1 AND ((jid = $2 AND lid = '888@lid') OR (jid = $3 AND lid = $4))`,
		sessionID, shortJID, longJID, numberID).Scan(&count); err != nil || count != 2 {
		t.Fatal(count, err)
	}
}

// A contact of a former account can still have the new number. Its history stays with it.
func TestSendKeepsHistoryOfFormerAccount(t *testing.T) {
	store, pool, sessionID := testStore(t)
	fake := numberFake{&sendFake{connected: true, store: store}}
	env := textEnv("888@lid", "other", "antes", false, 1700000000, "")
	env.RemoteJIDAlt = longJID
	if _, err := store.StoreMessage(t.Context(), sessionID, env, events.SourceLive, "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SaveContact(t.Context(), sessionID, SaveContactInput{PhoneNumber: "541112345678", Name: "Ana"}); err != nil {
		t.Fatal(err)
	}
	to, _ := types.ParseJID(shortJID)
	if _, err := fake.Send(t.Context(), sessionID, wa.SendRequest{To: to, ClientRequestID: "x"}); !IsIdentityConflict(err) {
		t.Fatal(err)
	}
	var count int
	if err := pool.QueryRow(t.Context(), `SELECT count(*) FROM wa_contacts WHERE session_id = $1 AND ((lid = '888@lid' AND NOT is_saved) OR (phone_number = '541112345678' AND is_saved))`,
		sessionID).Scan(&count); err != nil || count != 2 {
		t.Fatal(count, err)
	}
}
