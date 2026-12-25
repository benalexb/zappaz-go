package chat

import (
	"errors"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
)

func TestGetConversationAndMessage(t *testing.T) {
	store, pool, sessionID := testStore(t)
	conversationID := "01900000-0000-7000-8000-000000000030"
	contactID := "01900000-0000-7000-8000-000000000031"
	messageID := "01900000-0000-7000-8000-000000000032"
	labelID := "01900000-0000-7000-8000-000000000033"
	emptyID := "01900000-0000-7000-8000-000000000034"
	groupID := "01900000-0000-7000-8000-000000000035"
	at := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_contacts (id, session_id, jid, local_name, avatar_url)
		VALUES ($1, $2, '551100000030@s.whatsapp.net', 'Ana', 'https://cdn.example/a.jpg')`, contactID, sessionID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_conversations (id, session_id, contact_id, jid, last_message_id, last_activity_at, unread_count, created_at, updated_at)
		VALUES ($1, $2, $3, '551100000030@s.whatsapp.net', $4, $5, 2, $5, $5)`, conversationID, sessionID, contactID, messageID, at); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_messages (id, session_id, conversation_id, message_id, text, type, order_at, raw_content)
		VALUES ($1, $2, $3, 'wa-30', 'oi', 'text', $4, '{}'::jsonb)`, messageID, sessionID, conversationID, at); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_message_media (id, session_id, conversation_id, message_id, kind, mime_type)
		VALUES ($1, $2, $3, $4, 'image', 'image/jpeg')`, "01900000-0000-7000-8000-000000000036", sessionID, conversationID, messageID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_conversation_labels (id, session_id, name, description, color)
		VALUES ($1, $2, 'vip', '', '#112233')`, labelID, sessionID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_conversation_label_links (session_id, conversation_id, label_id)
		VALUES ($1, $2, $3)`, sessionID, conversationID, labelID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_conversations (id, session_id, jid, is_group, created_at, updated_at)
		VALUES ($1, $2, '551100000034@s.whatsapp.net', false, now(), now()),
		       ($3, $2, '120363000000035@g.us', true, now(), now())`, emptyID, sessionID, groupID); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_messages (id, session_id, conversation_id, message_id, text, order_at, raw_content)
		VALUES ($1, $2, $3, 'wa-group', 'grupo', now(), '{}'::jsonb)`, "01900000-0000-7000-8000-000000000037", sessionID, groupID); err != nil {
		t.Fatal(err)
	}

	got, err := store.GetConversation(t.Context(), sessionID, conversationID)
	if err != nil {
		t.Fatal(err)
	}
	if got.DisplayName != "Ana" || got.UnreadCount != 2 || len(got.LabelIDs) != 1 || got.LabelIDs[0] != labelID || got.Contact == nil || got.AvatarURL == nil || *got.AvatarURL != "https://cdn.example/a.jpg" {
		t.Fatalf("conversation %+v", got)
	}
	if got.LastMessage == nil || got.LastMessage.Text == nil || *got.LastMessage.Text != "oi" || got.LastMessage.Media == nil || got.LastMessage.Media.Kind != "image" {
		t.Fatalf("last %+v", got.LastMessage)
	}
	empty, err := store.GetConversation(t.Context(), sessionID, emptyID)
	if err != nil || empty.DisplayName != "551100000034@s.whatsapp.net" || empty.LastMessage != nil || len(empty.LabelIDs) != 0 {
		t.Fatalf("empty %+v %v", empty, err)
	}
	if _, err := store.GetConversation(t.Context(), sessionID, groupID); !isNotFound(err, apperr.CodeConversationNotFound, "Conversation not found") {
		t.Fatal(err)
	}
	if _, err := store.GetConversation(t.Context(), sessionID, "nope"); !isInvalidID(err) {
		t.Fatal(err)
	}
	other := fixtures.Session(t, pool, fixtures.SessionOpts{})
	if _, err := store.GetConversation(t.Context(), other.ID, conversationID); !isNotFound(err, apperr.CodeConversationNotFound, "Conversation not found") {
		t.Fatal(err)
	}

	message, err := store.GetMessage(t.Context(), sessionID, conversationID, messageID)
	if err != nil || message.Text == nil || *message.Text != "oi" || message.Media == nil {
		t.Fatalf("message %+v %v", message, err)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE wa_messages SET deleted_at = $2 WHERE id = $1`, messageID, at); err != nil {
		t.Fatal(err)
	}
	deleted, err := store.GetMessage(t.Context(), sessionID, conversationID, messageID)
	if err != nil || deleted.Text != nil || deleted.DeletedAt == nil || deleted.Media != nil {
		t.Fatalf("deleted %+v %v", deleted, err)
	}
	if _, err := store.GetMessage(t.Context(), sessionID, groupID, "01900000-0000-7000-8000-000000000037"); !isNotFound(err, apperr.CodeMessageNotFound, "Message not found") {
		t.Fatal(err)
	}
	if _, err := store.GetMessage(t.Context(), sessionID, conversationID, "01900000-0000-7000-8000-000000000099"); !isNotFound(err, apperr.CodeMessageNotFound, "Message not found") {
		t.Fatal(err)
	}
	_, err = store.GetMessage(t.Context(), sessionID, "nope", "also")
	var app *apperr.Error
	if !errors.As(err, &app) || len(app.Issues) != 2 || app.Issues[0].Path != "conversationId" || app.Issues[1].Path != "messageRecordId" {
		t.Fatal(err)
	}
}
