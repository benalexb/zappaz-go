package chat

import (
	"errors"
	"testing"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/db"
	"github.com/benalexb/zappaz-go/internal/events"
)

func TestParseLabelQuickAndCreate(t *testing.T) {
	label, err := ParseLabel(map[string]any{"name": " A ", "description": " d ", "color": "#AABBCC"})
	if err != nil || label.Name != "A" || label.Description != "d" || label.Color != "#aabbcc" {
		t.Fatal(label, err)
	}
	_, err = ParseLabel(map[string]any{"name": "", "description": "", "color": "#112233"})
	if !issue(err, "name", "Too small: expected string to have >=1 characters") {
		t.Fatal(err)
	}
	_, err = ParseLabel(map[string]any{"name": "a", "description": "", "color": "red"})
	if !issue(err, "color", "Invalid string: must match pattern /^#[0-9a-fA-F]{6}$/") {
		t.Fatal(err)
	}
	ids, err := ParseLabelIDs(map[string]any{"labelIds": []any{"00000000-0000-4000-8000-000000000001", "00000000-0000-4000-8000-000000000001"}})
	if err == nil || !issue(err, "labelIds", "Duplicate labels") || ids != nil {
		t.Fatal(ids, err)
	}
	_, err = ParseLabelIDs(map[string]any{"labelIds": []any{"nope"}})
	if !issue(err, "labelIds.0", "Invalid UUID") {
		t.Fatal(err)
	}

	quick, err := ParseQuickMessage(map[string]any{"name": " A ", "command": " Oi ", "message": "oi"})
	if err != nil || quick.Name != "A" || quick.Command != "oi" || quick.Message != "oi" {
		t.Fatal(quick, err)
	}
	_, err = ParseQuickMessage(map[string]any{"name": "a", "command": "  ", "message": "oi"})
	var app *apperr.Error
	if !errors.As(err, &app) || len(app.Issues) != 2 || app.Issues[0].Path != "command" || app.Issues[1].Message != quickCommandMessage {
		t.Fatal(err)
	}
	_, err = ParseQuickMessage(map[string]any{"name": "a", "command": "oi", "message": " "})
	if !issue(err, "message", "Enter the message.") {
		t.Fatal(err)
	}

	created, err := ParseCreateConversation(map[string]any{"phoneNumber": "+55 (11) 99999-0000"})
	if err != nil || created.Phone != "5511999990000" {
		t.Fatal(created, err)
	}
	_, err = ParseCreateConversation(map[string]any{"phoneNumber": "123"})
	if !issue(err, "phoneNumber", "Enter the phone number with country code and area code") {
		t.Fatal(err)
	}
	_, err = ParseCreateConversation(map[string]any{"contactId": "00000000-0000-4000-8000-000000000001", "phoneNumber": "5511999990000"})
	if !issue(err, "", "Invalid input") {
		t.Fatal(err)
	}
	_, err = ParseCreateConversation(map[string]any{})
	if !issue(err, "", "Invalid input") {
		t.Fatal(err)
	}
}

func TestLabelsQuickMessagesAndCreate(t *testing.T) {
	store, pool, sessionID := testStore(t)
	stop := events.Default().SubscribeApp(func(events.AppInvalidation) {})
	t.Cleanup(stop)
	changes := collect(t, sessionID)

	first, err := store.SaveLabel(t.Context(), sessionID, LabelInput{Name: "vip", Description: "", Color: "#112233"}, "")
	if err != nil || first.Name != "vip" {
		t.Fatal(first, err)
	}
	_, err = store.SaveLabel(t.Context(), sessionID, LabelInput{Name: "vip", Description: "", Color: "#112233"}, "")
	if err == nil || db.MapError(err).Error() == "" {
		t.Fatal(err)
	}
	mapped := db.MapError(err)
	var app *apperr.Error
	if !errors.As(mapped, &app) || app.Status != 409 || app.Message != "A resource with the same unique fields already exists" {
		t.Fatal(mapped)
	}
	second, err := store.SaveLabel(t.Context(), sessionID, LabelInput{Name: "novo", Description: "d", Color: "#aabbcc"}, "")
	if err != nil {
		t.Fatal(err)
	}
	listed, err := store.ListLabels(t.Context(), sessionID)
	if err != nil || len(listed) != 2 || listed[0].Name != "novo" || listed[1].Name != "vip" {
		t.Fatalf("%+v %v", listed, err)
	}

	quick, err := store.SaveQuickMessage(t.Context(), sessionID, QuickInput{Name: "Oi", Command: "oi", Message: "olá"}, "")
	if err != nil || quick.Command != "oi" {
		t.Fatal(quick, err)
	}
	_, err = store.SaveQuickMessage(t.Context(), sessionID, QuickInput{Name: "Outro", Command: "oi", Message: "x"}, "")
	if !isConflict(err, apperr.CodeQuickCommandTaken, "A quick message with this command already exists in this session") {
		t.Fatal(err)
	}

	conversationID := "01900000-0000-7000-8000-000000000040"
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_conversations (id, session_id, jid, created_at, updated_at)
		VALUES ($1, $2, '551100000040@s.whatsapp.net', now(), now())`, conversationID, sessionID); err != nil {
		t.Fatal(err)
	}
	dto, err := store.SetConversationLabels(t.Context(), sessionID, conversationID, []string{first.ID, second.ID})
	if err != nil || len(dto.LabelIDs) != 2 {
		t.Fatalf("%+v %v", dto, err)
	}
	if _, err := store.SetConversationLabels(t.Context(), sessionID, conversationID, []string{"01900000-0000-7000-8000-000000000099"}); !isNotFound(err, apperr.CodeLabelNotFound, "Label not found in this session") {
		t.Fatal(err)
	}
	if err := store.DeleteLabel(t.Context(), sessionID, first.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteLabel(t.Context(), sessionID, first.ID); !isNotFound(err, apperr.CodeLabelNotFound, "Label not found") {
		t.Fatal(err)
	}
	var revision int
	if err := pool.QueryRow(t.Context(), `SELECT revision FROM wa_conversations WHERE id = $1`, conversationID).Scan(&revision); err != nil {
		t.Fatal(err)
	}
	if revision < 2 {
		t.Fatal(revision)
	}
	if len(changes()) == 0 {
		t.Fatal("no chat publish")
	}

	created, wasNew, err := store.CreateConversation(t.Context(), sessionID, CreateInput{Phone: "5511999990041"})
	if err != nil || !wasNew || created.JID != "5511999990041@s.whatsapp.net" {
		t.Fatalf("%+v %v %v", created, wasNew, err)
	}
	again, wasNew, err := store.CreateConversation(t.Context(), sessionID, CreateInput{Phone: "5511999990041"})
	if err != nil || wasNew || again.ID != created.ID {
		t.Fatalf("%+v %v %v", again, wasNew, err)
	}
	if _, _, err := store.CreateConversation(t.Context(), sessionID, CreateInput{ContactID: "01900000-0000-7000-8000-000000000098"}); !isNotFound(err, apperr.CodeContactNotFound, "Contact not found") {
		t.Fatal(err)
	}
	groupContact := "01900000-0000-7000-8000-000000000097"
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_contacts (id, session_id, jid) VALUES ($1, $2, '120363000000097@g.us')`, groupContact, sessionID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.CreateConversation(t.Context(), sessionID, CreateInput{ContactID: groupContact}); !isNotFound(err, apperr.CodeContactNotFound, "Contact not found") {
		t.Fatal(err)
	}
	if err := store.DeleteQuickMessage(t.Context(), sessionID, quick.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteQuickMessage(t.Context(), sessionID, quick.ID); !isNotFound(err, apperr.CodeQuickMessageNotFound, "Quick message not found") {
		t.Fatal(err)
	}
}

func issue(err error, path, message string) bool {
	var app *apperr.Error
	if !errors.As(err, &app) {
		return false
	}
	for _, item := range app.Issues {
		if item.Path == path && item.Message == message {
			return true
		}
	}
	return false
}
