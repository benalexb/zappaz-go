package app

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/httpapi"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
	"github.com/benalexb/zappaz-go/internal/wa"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"github.com/benalexb/zappaz-go/internal/waapi"
	"github.com/google/go-cmp/cmp"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"google.golang.org/protobuf/proto"
)

func TestMCPActionSendMessage(t *testing.T) {
	sender := &mcpSender{result: &wa.SendResult{Env: mcpSendEnv("3EB0TEXT")}}
	signs := 0
	b := &mcpBackend{messages: waapi.Handler{
		Sender: sender,
		Signatures: func(_ context.Context, sessionID string) (chat.SignatureConfig, error) {
			signs++
			if sessionID != "sess" {
				t.Fatalf("session %s", sessionID)
			}
			return chat.SignatureConfig{Enabled: true, Name: "Ana"}, nil
		},
		Limits: mcpMediaLimits(),
	}}
	got, err := b.SendMessage(context.Background(), "sess", "text", map[string]any{
		"number": "5511999999999", "message": "olá",
	})
	if err != nil {
		t.Fatal(err)
	}
	if signs != 1 || !sender.called || sender.sessionID != "sess" {
		t.Fatalf("signs %d called %v session %s", signs, sender.called, sender.sessionID)
	}
	text := sender.req.Content.GetExtendedTextMessage().GetText()
	if text != "*Ana:*\nolá" {
		t.Fatalf("signed %q", text)
	}
	body, ok := got.(map[string]any)
	if !ok || body["status"] != "PENDING" {
		t.Fatalf("%#v", got)
	}
	key, _ := body["key"].(map[string]any)
	message, _ := body["message"].(map[string]any)
	if key["id"] != "3EB0TEXT" || message["conversation"] != "grupo" {
		t.Fatalf("%v", body)
	}
	if _, wrapped := body["ok"]; wrapped {
		t.Fatal("rest wrapper")
	}

	sender.called = false
	_, err = b.SendMessage(context.Background(), "sess", "sticker", map[string]any{})
	requireMCP(t, err, 400, apperr.CodeBadRequest, "Invalid request data")
	if signs != 1 || sender.called {
		t.Fatal("unknown kind looked up a signature or sent")
	}

	sender.result = nil
	_, err = b.SendMessage(context.Background(), "sess", "text", map[string]any{
		"number": "5511999999999", "message": "olá",
	})
	requireMCP(t, err, 500, apperr.CodeInternalServerError, "Internal server error")
	if !sender.called {
		t.Fatal("nil result skipped the sender")
	}

	sender.err = apperr.New(400, apperr.CodeSessionNotConnected, "Session not connected")
	_, err = b.SendMessage(context.Background(), "sess", "text", map[string]any{
		"number": "5511999999999", "message": "olá",
	})
	requireMCP(t, err, 400, apperr.CodeSessionNotConnected, "Session not connected")

	b.messages.Signatures = func(context.Context, string) (chat.SignatureConfig, error) {
		return chat.SignatureConfig{}, errors.New("session signature: down")
	}
	_, err = b.SendMessage(context.Background(), "sess", "text", map[string]any{
		"number": "5511999999999", "message": "olá",
	})
	requireMCP(t, err, 500, apperr.CodeInternalServerError, "Internal server error")

	b.messages.Signatures = nil
	_, err = b.SendMessage(context.Background(), "sess", "text", map[string]any{
		"number": "5511999999999", "message": "olá",
	})
	requireMCP(t, err, 500, apperr.CodeInternalServerError, "Internal server error")

	b.messages.Signatures = func(context.Context, string) (chat.SignatureConfig, error) {
		return chat.SignatureConfig{Enabled: true, Name: "  "}, nil
	}
	sender.called = false
	sender.err = nil
	_, err = b.SendMessage(context.Background(), "sess", "text", map[string]any{
		"number": "5511999999999", "message": "olá",
	})
	requireMCP(t, err, 400, apperr.CodeSignatureNameRequired, "Enter a name to sign the message")
	if sender.called {
		t.Fatal("blank signature sent")
	}
}

func TestMCPActionSendContactAndLocation(t *testing.T) {
	sender := &mcpSender{result: &wa.SendResult{Env: mcpSendEnv("3EB0CARD")}}
	b := mcpSendBackend(sender)
	_, err := b.SendMessage(context.Background(), "sess", "contact", map[string]any{
		"number": "5511999999999",
		"contact": map[string]any{
			"firstName": "Ana", "lastName": "Souza", "phoneNumber": "551188887777",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if sender.req.Content.GetContactMessage() == nil || string(sender.req.Type) != "contact" {
		t.Fatalf("%v", sender.req.Content)
	}

	sender.called = false
	_, err = b.SendMessage(context.Background(), "sess", "contact", map[string]any{
		"number":  "5511999999999",
		"contact": map[string]any{"firstName": "Ana", "lastName": "Souza", "phoneNumber": "abc"},
	})
	requireMCP(t, err, 400, apperr.CodeBadRequest, "Contact must have a phone-number WhatsApp JID")
	if sender.called {
		t.Fatal("bad contact sent")
	}

	sender.called = false
	sender.result = &wa.SendResult{Env: mcpSendEnv("3EB0PIN")}
	_, err = b.SendMessage(context.Background(), "sess", "location", map[string]any{
		"number": "5511999999999",
		"location": map[string]any{
			"degreesLatitude": json.Number("-23.5"), "degreesLongitude": json.Number("-46.6"),
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	pin := sender.req.Content.GetLocationMessage()
	if pin == nil || pin.GetDegreesLatitude() != -23.5 || pin.GetDegreesLongitude() != -46.6 || string(sender.req.Type) != "location" {
		t.Fatalf("%v", pin)
	}

	sender.called = false
	_, err = b.SendMessage(context.Background(), "sess", "location", map[string]any{
		"number": "5511999999999", "location": map[string]any{},
	})
	requireMCP(t, err, 400, apperr.CodeBadRequest, "At least one of address or coordinates is required")
	if sender.called {
		t.Fatal("empty location sent")
	}
}

func TestMCPActionSendMedia(t *testing.T) {
	sender := &mcpSender{}
	uploads := 0
	b := mcpSendBackend(sender)
	b.messages.PrepareUpload = func(sessionID string) wa.MediaUploader {
		uploads++
		if sessionID != "sess" {
			t.Fatalf("session %s", sessionID)
		}
		return nil
	}
	body := map[string]any{"number": "5511999999999", "source": "YQ=="}
	for _, kind := range []string{"image", "video", "audio", "document"} {
		sender.called = false
		_, err := b.SendMessage(context.Background(), "sess", kind, body)
		requireMCP(t, err, 500, apperr.CodeInternalServerError, "Internal server error")
		if sender.called {
			t.Fatalf("%s sent without an uploader", kind)
		}
	}
	if uploads != 4 {
		t.Fatalf("uploads %d", uploads)
	}

	b.messages.PrepareUpload = nil
	uploads = 0
	_, err := b.SendMessage(context.Background(), "sess", "image", body)
	requireMCP(t, err, 500, apperr.CodeInternalServerError, "Internal server error")
	if uploads != 0 || sender.called {
		t.Fatal("nil PrepareUpload ran")
	}

	_, err = b.SendMessage(context.Background(), "sess", "image", map[string]any{"number": "5511999999999"})
	requireMCP(t, err, 400, apperr.CodeValidationError, "Invalid request data")
}

func TestMCPActionSendMentions(t *testing.T) {
	// The media decoder reads its size limit from the configuration, which does not load without these.
	t.Setenv("DATABASE_URL", "postgres://unused")
	t.Setenv("CLIENT_SECRET", strings.Repeat("s", 32))
	sender := &mcpSender{result: &wa.SendResult{Env: mcpSendEnv("3EB0AT")}}
	b := mcpSendBackend(sender)
	b.messages.PrepareUpload = func(string) wa.MediaUploader { return mcpUpload{} }
	media := map[string]any{"source": "JVBERi0xLjQK"} // "%PDF-1.4", a type that is recognized
	for kind, body := range map[string]map[string]any{
		"text": {"message": "oi @551188887777"}, "image": media, "video": media, "audio": media, "document": media,
		"contact":  {"contact": map[string]any{"firstName": "Ana", "lastName": "Souza", "phoneNumber": "5511999999999"}},
		"location": {"location": map[string]any{"degreesLatitude": json.Number("-23.5"), "degreesLongitude": json.Number("-46.6")}},
	} {
		data := maps.Clone(body)
		data["number"] = "120363000000000000@g.us"
		data["mentions"] = []any{"5511977776666@s.whatsapp.net", "123456789@lid"}
		if _, err := b.SendMessage(t.Context(), "sess", kind, data); err != nil {
			t.Fatal(kind, err)
		}
		got := normalize.MessageContext(sender.req.Content).GetMentionedJID()
		if string(sender.req.Type) != kind || !slices.Equal(got, []string{"5511977776666@s.whatsapp.net", "123456789@lid"}) {
			t.Errorf("%s: sent %s with %v", kind, sender.req.Type, got)
		}
	}
}

func TestMCPActionDeleteMessage(t *testing.T) {
	env := mcpSendEnv("3EB0DEL")
	store := &mcpStore{deleted: chat.APIDeleteResult{Deleted: &chat.APIDeletedMessage{
		MessageID: "3EB0DEL", Envelope: env,
	}}}
	sender := &mcpSender{}
	b := &mcpBackend{messages: waapi.Handler{Sender: sender, Store: store}}
	got, err := b.DeleteMessage(context.Background(), "sess", "3EB0DEL")
	if err != nil {
		t.Fatal(err)
	}
	body, ok := got.(map[string]any)
	if !ok || body["status"] != "PENDING" {
		t.Fatalf("%#v", got)
	}
	key, _ := body["key"].(map[string]any)
	if key["id"] != "3EB0DEL" {
		t.Fatalf("%v", body)
	}
	if _, ok := got.(map[string]any)["deleted"]; ok {
		t.Fatal("wrapped deleted")
	}

	store.deleted = chat.APIDeleteResult{Deleted: &chat.APIDeletedMessage{MessageID: "plain"}}
	got, err = b.DeleteMessage(context.Background(), "sess", "plain")
	if err != nil {
		t.Fatal(err)
	}
	idBody, ok := got.(map[string]any)
	if !ok || len(idBody) != 1 || idBody["messageId"] != "plain" {
		t.Fatalf("%#v", got)
	}

	// A nil result without an error would reach the caller as {"status":"success"}.
	store.deleted = chat.APIDeleteResult{}
	_, err = b.DeleteMessage(context.Background(), "sess", "missing")
	requireMCP(t, err, 500, apperr.CodeInternalServerError, "Internal server error")

	b.messages.Store = nil
	_, err = b.DeleteMessage(context.Background(), "sess", "missing")
	requireMCP(t, err, 500, apperr.CodeInternalServerError, "Internal server error")
}

// The real store decides why a deletion is not confirmed, so this test does not fake it.
func TestMCPActionDeleteMessageUnconfirmed(t *testing.T) {
	pool := testdb.New(t)
	sess := fixtures.Session(t, pool, fixtures.SessionOpts{})
	store := chat.New(pool)
	seed := func(jid, id string) {
		t.Helper()
		env := mcpSendEnv(id)
		env.Info.Key.RemoteJID = proto.String(jid)
		if _, err := store.StoreMessage(t.Context(), sess.ID, env, events.SourceLive, "", ""); err != nil {
			t.Fatal(err)
		}
	}
	seed("5511888000401@s.whatsapp.net", "3EB0ONE")
	seed("5511888000401@s.whatsapp.net", "3EB0DUP")
	seed("5511888000402@s.whatsapp.net", "3EB0DUP")
	seed("5511888000403@s.whatsapp.net", "3EB0CLEARED")
	if err := store.DeleteChatMessages(t.Context(), sess.ID, "5511888000403@s.whatsapp.net"); err != nil {
		t.Fatal(err)
	}
	sender := &mcpSender{}
	b := &mcpBackend{messages: waapi.Handler{Sender: sender, Store: store}}

	_, err := b.DeleteMessage(t.Context(), sess.ID, "3EB0NONE")
	requireMCP(t, err, 404, apperr.CodeMessageNotFound, "Message not found")

	_, err = b.DeleteMessage(t.Context(), sess.ID, "3EB0CLEARED")
	requireMCP(t, err, 404, apperr.CodeMessageNotFound, "Message not found")

	_, err = b.DeleteMessage(t.Context(), sess.ID, "3EB0DUP")
	requireMCP(t, err, 409, apperr.CodeAmbiguousMessageID, "AMBIGUOUS_MESSAGE_ID: specify the conversation")

	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = b.DeleteMessage(canceled, sess.ID, "3EB0ONE"); !errors.Is(err, context.Canceled) {
		t.Fatalf("lookup failure: %v", err)
	}
	if sender.revokes != 0 {
		t.Fatalf("%d revokes sent", sender.revokes)
	}

	sender.revokeErr = errors.New("session disconnected")
	_, err = b.DeleteMessage(t.Context(), sess.ID, "3EB0ONE")
	requireMCP(t, err, 502, apperr.CodeInternalServerError, "WhatsApp deletion could not be confirmed")
	if !errors.Is(err, sender.revokeErr) {
		t.Fatalf("cause lost: %v", err)
	}

	sender.revokeErr = nil
	if got, err := b.DeleteMessage(t.Context(), sess.ID, "3EB0ONE"); err != nil || got == nil {
		t.Fatalf("retry: %v %v", got, err)
	}
}

func TestMCPActionEditMessage(t *testing.T) {
	text := "novo"
	store := &mcpStore{
		raw: &chat.RawMessage{ID: "rec", ConversationID: "conv", MessageID: "wa-1"},
		dto: chat.MessageDTO{ID: "rec", MessageID: "wa-1", Text: &text},
	}
	b := &mcpBackend{messages: waapi.Handler{Sender: &mcpSender{}, Store: store}}
	got, err := b.EditMessage(context.Background(), "sess", "wa-1", map[string]any{"text": "novo", "mentions": []any{"5511988887777"}})
	if err != nil {
		t.Fatal(err)
	}
	dto, ok := got.(chat.MessageDTO)
	want := chat.MessageEdit{Text: "novo", Mentions: []string{"5511988887777@s.whatsapp.net"}}
	if diff := cmp.Diff(want, store.edited); !ok || dto.ID != "rec" || dto.Text == nil || *dto.Text != "novo" || diff != "" {
		t.Fatalf("%#v %s", got, diff)
	}

	store.raw = nil
	_, err = b.EditMessage(context.Background(), "sess", "wa-1", map[string]any{"text": "novo"})
	requireMCP(t, err, 404, apperr.CodeMessageNotFound, "Message not found")

	_, err = b.EditMessage(context.Background(), "sess", "wa-1", map[string]any{})
	requireMCP(t, err, 400, apperr.CodeValidationError, "Invalid request data")
}

func TestMCPActionListGroups(t *testing.T) {
	phone := "5511"
	actions := &mcpActions{groups: []httpapi.GroupDTO{{
		ID: "g1", Subject: "a<b&c", Participants: []httpapi.GroupParticipant{{ID: "p<1", PhoneNumber: &phone}},
	}}}
	b := &mcpBackend{actions: actions}
	got, err := b.ListGroups(context.Background(), "sess")
	if err != nil {
		t.Fatal(err)
	}
	raw, ok := got.(json.RawMessage)
	if !ok {
		t.Fatalf("%T", got)
	}
	text := string(raw)
	if strings.Contains(text, `\u003c`) || strings.Contains(text, `\u0026`) || !strings.Contains(text, "a<b&c") || !strings.Contains(text, `"participants"`) {
		t.Fatalf("%s", text)
	}
	if actions.call.name != "list" || actions.call.sessionID != "sess" {
		t.Fatalf("%+v", actions.call)
	}

	actions.groups = nil
	got, err = b.ListGroups(context.Background(), "sess")
	if err != nil {
		t.Fatal(err)
	}
	raw, ok = got.(json.RawMessage)
	if !ok || string(raw) != "[]" {
		t.Fatalf("%#v", got)
	}

	actions.err = apperr.New(400, apperr.CodeSessionNotConnected, "Session not connected")
	_, err = b.ListGroups(context.Background(), "sess")
	requireMCP(t, err, 400, apperr.CodeSessionNotConnected, "Session not connected")
}

func TestMCPActionGroupParticipants(t *testing.T) {
	member := httpapi.GroupParticipant{ID: "user"}
	actions := &mcpActions{groups: []httpapi.GroupDTO{
		{ID: "other", Participants: []httpapi.GroupParticipant{{ID: "nope"}}},
		{ID: "g1", Participants: []httpapi.GroupParticipant{member}},
	}}
	b := &mcpBackend{actions: actions}
	got, err := b.GroupParticipants(context.Background(), "sess", "g1")
	if err != nil {
		t.Fatal(err)
	}
	rows, ok := got.([]httpapi.GroupParticipant)
	if !ok || len(rows) != 1 || rows[0].ID != "user" {
		t.Fatalf("%#v", got)
	}

	actions.groups[1].Participants = nil
	got, err = b.GroupParticipants(context.Background(), "sess", "g1")
	if err != nil {
		t.Fatal(err)
	}
	rows, ok = got.([]httpapi.GroupParticipant)
	if !ok || rows == nil || len(rows) != 0 {
		t.Fatalf("%#v", got)
	}

	_, err = b.GroupParticipants(context.Background(), "sess", "missing")
	requireMCP(t, err, 404, apperr.CodeNotFound, "Group not found")

	actions.err = errors.New("list failed")
	_, err = b.GroupParticipants(context.Background(), "sess", "g1")
	if err == nil || err.Error() != "list failed" {
		t.Fatal(err)
	}
}

func TestMCPActionCreateGroup(t *testing.T) {
	actions := &mcpActions{group: httpapi.GroupDTO{ID: "g1", Subject: "Sala"}}
	b := &mcpBackend{actions: actions}
	got, err := b.CreateGroup(context.Background(), "sess", map[string]any{
		"subject": "Sala", "description": "oi", "participants": []any{"5511", "5522"},
	})
	if err != nil {
		t.Fatal(err)
	}
	group, ok := got.(httpapi.GroupDTO)
	if !ok || group.ID != "g1" {
		t.Fatalf("%#v", got)
	}
	in := actions.call.create
	if in.Subject != "Sala" || in.Description == nil || *in.Description != "oi" || len(in.Participants) != 2 || in.Participants[0] != "5511" || in.Participants[1] != "5522" {
		t.Fatalf("%+v", in)
	}

	_, err = b.CreateGroup(context.Background(), "sess", map[string]any{"subject": "Sala"})
	if err != nil {
		t.Fatal(err)
	}
	if actions.call.create.Description != nil || actions.call.create.Participants == nil || len(actions.call.create.Participants) != 0 {
		t.Fatalf("%+v", actions.call.create)
	}

	_, err = b.CreateGroup(context.Background(), "sess", map[string]any{"subject": 1})
	requireMCP(t, err, 400, apperr.CodeBadRequest, "Invalid request data")

	_, err = b.CreateGroup(context.Background(), "sess", map[string]any{"subject": "Sala", "participants": "5511"})
	requireMCP(t, err, 400, apperr.CodeBadRequest, "Invalid request data")

	actions.err = apperr.BadRequest("Failed to create group")
	_, err = b.CreateGroup(context.Background(), "sess", map[string]any{"subject": "Sala"})
	requireMCP(t, err, 400, apperr.CodeBadRequest, "Failed to create group")
}

func TestMCPActionUpdateGroup(t *testing.T) {
	actions := &mcpActions{}
	b := &mcpBackend{actions: actions}
	got, err := b.UpdateGroup(context.Background(), "sess", "g1", map[string]any{
		"onlyAdminsCanPost": false, "description": "",
	})
	if err != nil || got != nil {
		t.Fatalf("%v %v", got, err)
	}
	in := actions.call.update
	if actions.call.groupID != "g1" || in.Subject != nil || in.OnlyAdminsCanEditInfo != nil {
		t.Fatalf("%+v", actions.call)
	}
	if in.Description == nil || *in.Description != "" || in.OnlyAdminsCanPost == nil || *in.OnlyAdminsCanPost {
		t.Fatalf("%+v", in)
	}

	_, err = b.UpdateGroup(context.Background(), "sess", "g1", map[string]any{"onlyAdminsCanPost": "yes"})
	requireMCP(t, err, 400, apperr.CodeBadRequest, "Invalid request data")

	actions.err = apperr.NotFound("Group not found")
	_, err = b.UpdateGroup(context.Background(), "sess", "g1", map[string]any{"subject": "Novo"})
	requireMCP(t, err, 404, apperr.CodeNotFound, "Group not found")
}

func TestMCPActionChangeParticipants(t *testing.T) {
	actions := &mcpActions{parts: []httpapi.ParticipantResult{{Status: "200", JID: "1@s.whatsapp.net"}}}
	b := &mcpBackend{actions: actions}
	got, err := b.ChangeParticipants(context.Background(), "sess", "g1", "remove", []string{"5511"})
	if err != nil {
		t.Fatal(err)
	}
	rows, ok := got.([]httpapi.ParticipantResult)
	if !ok || len(rows) != 1 || rows[0].Status != "200" || rows[0].JID != "1@s.whatsapp.net" {
		t.Fatalf("%#v", got)
	}
	if actions.call.action != "remove" || actions.call.groupID != "g1" || len(actions.call.participants) != 1 || actions.call.participants[0] != "5511" {
		t.Fatalf("%+v", actions.call)
	}

	actions.parts = nil
	got, err = b.ChangeParticipants(context.Background(), "sess", "g1", "add", nil)
	if err != nil {
		t.Fatal(err)
	}
	rows, ok = got.([]httpapi.ParticipantResult)
	if !ok || rows == nil || len(rows) != 0 {
		t.Fatalf("%#v", got)
	}

	actions.err = apperr.BadRequest("Invalid JID")
	_, err = b.ChangeParticipants(context.Background(), "sess", "g1", "promote", []string{"x"})
	requireMCP(t, err, 400, apperr.CodeBadRequest, "Invalid JID")
}

func TestMCPActionSendGroupInvite(t *testing.T) {
	actions := &mcpActions{invite: json.RawMessage(`{"text":"a<b"}`)}
	b := &mcpBackend{actions: actions}
	got, err := b.SendGroupInvite(context.Background(), "sess", "g1", map[string]any{"number": "5511"})
	if err != nil {
		t.Fatal(err)
	}
	body, ok := got.(map[string]any)
	if !ok || body["text"] != "a<b" || actions.call.invite.Number != "5511" || actions.call.invite.Message != nil || actions.call.groupID != "g1" {
		t.Fatalf("%#v %+v", got, actions.call)
	}

	note := "vem"
	actions.invite = json.RawMessage(`["nope"]`)
	got, err = b.SendGroupInvite(context.Background(), "sess", "g1", map[string]any{"number": "5511", "message": note})
	if err != nil {
		t.Fatal(err)
	}
	raw, ok := got.(json.RawMessage)
	if !ok || string(raw) != `["nope"]` || actions.call.invite.Message == nil || *actions.call.invite.Message != "vem" {
		t.Fatalf("%#v %+v", got, actions.call.invite)
	}

	actions.invite = json.RawMessage(`{`)
	got, err = b.SendGroupInvite(context.Background(), "sess", "g1", map[string]any{"number": "5511"})
	if err != nil {
		t.Fatal(err)
	}
	raw, ok = got.(json.RawMessage)
	if !ok || string(raw) != `{` {
		t.Fatalf("%#v", got)
	}

	_, err = b.SendGroupInvite(context.Background(), "sess", "g1", map[string]any{})
	requireMCP(t, err, 400, apperr.CodeBadRequest, "Invalid request data")

	actions.err = apperr.BadRequest("Failed to send group invite")
	_, err = b.SendGroupInvite(context.Background(), "sess", "g1", map[string]any{"number": "5511"})
	requireMCP(t, err, 400, apperr.CodeBadRequest, "Failed to send group invite")
}

func TestMCPActionDisplayPicture(t *testing.T) {
	actions := &mcpActions{picture: httpapi.DisplayPicture{URL: "https://cdn.example/a.jpg", Base64: "YQ=="}}
	b := &mcpBackend{actions: actions, messages: waapi.Handler{Limits: mcpMediaLimits()}}
	got, err := b.GetDisplayPicture(context.Background(), "sess", "me")
	if err != nil {
		t.Fatal(err)
	}
	picture, ok := got.(httpapi.DisplayPicture)
	if !ok || picture.URL != "https://cdn.example/a.jpg" || picture.Base64 != "YQ==" || actions.call.identifier != "me" {
		t.Fatalf("%#v %+v", got, actions.call)
	}

	for _, call := range []func(map[string]any) (any, error){
		func(data map[string]any) (any, error) {
			return b.UpdateDisplayPicture(context.Background(), "sess", data)
		},
		func(data map[string]any) (any, error) {
			return b.UpdateGroupPicture(context.Background(), "sess", data)
		},
	} {
		got, err = call(map[string]any{"identifier": "g1", "source": "YQ=="})
		if err != nil || got != nil {
			t.Fatalf("%v %v", got, err)
		}
		if actions.call.identifier != "g1" || actions.call.source != "YQ==" || actions.call.name != "picture" {
			t.Fatalf("%+v", actions.call)
		}
	}

	actions.call = mcpActionCall{}
	for source, issue := range map[any]string{
		nil:                      "Invalid input: expected string, received null",
		"not a url":              "Expected base64 media or a permitted HTTP/HTTPS URL",
		"http://10.0.0.1/a.jpg":  "Expected base64 media or a permitted HTTP/HTTPS URL",
		strings.Repeat("A", 2e6): "Too big: expected string to have <=1001024 characters",
	} {
		_, err = b.UpdateDisplayPicture(context.Background(), "sess", map[string]any{"identifier": "g1", "source": source})
		requireMCP(t, err, 400, apperr.CodeValidationError, "Invalid request data")
		var app *apperr.Error
		if !errors.As(err, &app) || app.Issues[0].Path != "source" || app.Issues[0].Message != issue || actions.call.name != "" {
			t.Fatalf("%+v %+v", app, actions.call)
		}
	}
	// As in zappaz-lite, the group tool leaves the source to the download.
	if _, err = b.UpdateGroupPicture(context.Background(), "sess", map[string]any{"identifier": "g1", "source": "not a url"}); err != nil || actions.call.source != "not a url" {
		t.Fatalf("%v %+v", err, actions.call)
	}
	_, err = b.UpdateGroupPicture(context.Background(), "sess", map[string]any{"identifier": "g1"})
	requireMCP(t, err, 400, apperr.CodeBadRequest, "Invalid request data")

	actions.err = apperr.NotFound("Display picture not found")
	_, err = b.GetDisplayPicture(context.Background(), "sess", "me")
	requireMCP(t, err, 404, apperr.CodeNotFound, "Display picture not found")
}

func TestMCPActionProfileAndContacts(t *testing.T) {
	actions := &mcpActions{}
	b := &mcpBackend{actions: actions}
	got, err := b.UpdateProfileStatus(context.Background(), "sess", "oi <a>")
	if err != nil || got != nil || actions.call.status != "oi <a>" || actions.call.name != "status" {
		t.Fatalf("%v %v %+v", got, err, actions.call)
	}
	got, err = b.UpdateProfileName(context.Background(), "sess", "Ana")
	if err != nil || got != nil || actions.call.nameField != "Ana" || actions.call.name != "name" {
		t.Fatalf("%v %v %+v", got, err, actions.call)
	}
	got, err = b.BlockContact(context.Background(), "sess", "5511")
	if err != nil || got != nil || actions.call.jid != "5511" || actions.call.name != "block" {
		t.Fatalf("%v %v %+v", got, err, actions.call)
	}
	got, err = b.UnblockContact(context.Background(), "sess", "5522")
	if err != nil || got != nil || actions.call.jid != "5522" || actions.call.name != "unblock" {
		t.Fatalf("%v %v %+v", got, err, actions.call)
	}

	actions.on = true
	on, err := b.IsOnWhatsApp(context.Background(), "sess", "5511")
	if err != nil {
		t.Fatal(err)
	}
	flags, ok := on.(map[string]bool)
	if !ok || len(flags) != 1 || !flags["isOnWhatsApp"] {
		t.Fatalf("%#v", on)
	}
	actions.on = false
	on, err = b.IsOnWhatsApp(context.Background(), "sess", "5511")
	if err != nil {
		t.Fatal(err)
	}
	flags, ok = on.(map[string]bool)
	if !ok || flags["isOnWhatsApp"] {
		t.Fatalf("%#v", on)
	}

	actions.about = []httpapi.AboutEntry{{ID: "5511", Status: httpapi.AboutStatus{Status: "recado"}}}
	got, err = b.GetAbout(context.Background(), "sess", "5511")
	if err != nil {
		t.Fatal(err)
	}
	rows, ok := got.([]httpapi.AboutEntry)
	if !ok || len(rows) != 1 || rows[0].ID != "5511" || rows[0].Status.Status != "recado" || rows[0].Status.SetAt != nil {
		t.Fatalf("%#v", got)
	}
	actions.about = nil
	got, err = b.GetAbout(context.Background(), "sess", "5511")
	if err != nil {
		t.Fatal(err)
	}
	rows, ok = got.([]httpapi.AboutEntry)
	if !ok || rows == nil || len(rows) != 0 {
		t.Fatalf("%#v", got)
	}

	actions.err = apperr.NotFound("Unable to determine status of contact: 5511")
	_, err = b.UpdateProfileStatus(context.Background(), "sess", "oi")
	requireMCP(t, err, 404, apperr.CodeNotFound, "Unable to determine status of contact: 5511")
	_, err = b.IsOnWhatsApp(context.Background(), "sess", "5511")
	requireMCP(t, err, 404, apperr.CodeNotFound, "Unable to determine status of contact: 5511")
	_, err = b.GetAbout(context.Background(), "sess", "5511")
	requireMCP(t, err, 404, apperr.CodeNotFound, "Unable to determine status of contact: 5511")
	_, err = b.BlockContact(context.Background(), "sess", "5511")
	requireMCP(t, err, 404, apperr.CodeNotFound, "Unable to determine status of contact: 5511")
}

func mcpSendBackend(sender *mcpSender) *mcpBackend {
	return &mcpBackend{messages: waapi.Handler{
		Sender: sender,
		Signatures: func(context.Context, string) (chat.SignatureConfig, error) {
			return chat.SignatureConfig{}, nil
		},
		Limits: mcpMediaLimits(),
	}}
}

func mcpMediaLimits() waapi.MediaLimits {
	return waapi.MediaLimits{MaxBase64Chars: 1_000_000, MaxFileBytes: 1 << 20, MaxMB: 16}
}

func mcpSendEnv(id string) *normalize.Envelope {
	return &normalize.Envelope{Info: &waWeb.WebMessageInfo{
		Key: &waCommon.MessageKey{
			RemoteJID: proto.String("5511999999999@s.whatsapp.net"),
			FromMe:    proto.Bool(true),
			ID:        proto.String(id),
		},
		Message:          &waE2E.Message{Conversation: proto.String("grupo")},
		MessageTimestamp: proto.Uint64(10),
	}}
}

func requireMCP(t *testing.T, err error, status int, code apperr.Code, message string) {
	t.Helper()
	var app *apperr.Error
	if !errors.As(err, &app) || app.Status != status || app.Code != code || app.Message != message {
		t.Fatalf("%v", err)
	}
}

type mcpSender struct {
	req       wa.SendRequest
	sessionID string
	called    bool
	err       error
	result    *wa.SendResult
	revokeErr error
	revokes   int
	reactions []string
	reactErr  error
}

func (s *mcpSender) Send(_ context.Context, sessionID string, req wa.SendRequest) (*wa.SendResult, error) {
	s.called = true
	s.sessionID = sessionID
	s.req = req
	if s.err != nil {
		return nil, s.err
	}
	return s.result, nil
}

func (s *mcpSender) Connected(string) bool { return true }

type mcpUpload struct{}

func (mcpUpload) Upload(context.Context, []byte, whatsmeow.MediaType) (whatsmeow.UploadResponse, error) {
	return whatsmeow.UploadResponse{}, nil
}

func (s *mcpSender) EditText(context.Context, string, normalize.Key, string, []string) (*waE2E.Message, error) {
	return &waE2E.Message{}, nil
}

func (s *mcpSender) Revoke(context.Context, string, normalize.Key) (*normalize.Envelope, error) {
	s.revokes++
	return nil, s.revokeErr
}

func (s *mcpSender) React(_ context.Context, _ string, key normalize.Key, emoji string) (time.Time, error) {
	s.reactions = append(s.reactions, key.ID+" "+emoji)
	return time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC), s.reactErr
}

type mcpStore struct {
	raw     *chat.RawMessage
	dto     chat.MessageDTO
	edited  chat.MessageEdit
	deleted chat.APIDeleteResult
}

func (s *mcpStore) FindRawMessage(context.Context, string, string, string) (*chat.RawMessage, error) {
	return s.raw, nil
}

func (s *mcpStore) ReactToMessage(context.Context, string, string, string, string, chat.MessageEditor) (chat.MessageDTO, error) {
	return s.dto, nil
}

func (s *mcpStore) EditMessage(_ context.Context, _, _, _ string, edit chat.MessageEdit, editor chat.MessageEditor) (chat.MessageDTO, error) {
	if editor == nil {
		return chat.MessageDTO{}, errors.New("nil editor")
	}
	s.edited = edit
	return s.dto, nil
}

func (s *mcpStore) DeleteMessageForEveryone(context.Context, string, string, chat.MessageEditor) chat.APIDeleteResult {
	return s.deleted
}

type mcpActionCall struct {
	name         string
	sessionID    string
	groupID      string
	action       string
	identifier   string
	source       string
	status       string
	nameField    string
	jid          string
	participants []string
	create       httpapi.CreateGroupInput
	update       httpapi.UpdateGroupInput
	invite       httpapi.GroupInviteInput
}

type mcpActions struct {
	call    mcpActionCall
	groups  []httpapi.GroupDTO
	group   httpapi.GroupDTO
	parts   []httpapi.ParticipantResult
	invite  json.RawMessage
	picture httpapi.DisplayPicture
	about   []httpapi.AboutEntry
	on      bool
	err     error
}

var _ httpapi.WhatsAppActions = (*mcpActions)(nil)

func (f *mcpActions) GetDisplayPicture(_ context.Context, sessionID, identifier string) (httpapi.DisplayPicture, error) {
	f.call = mcpActionCall{name: "get-picture", sessionID: sessionID, identifier: identifier}
	if f.err != nil {
		return httpapi.DisplayPicture{}, f.err
	}
	return f.picture, nil
}

func (f *mcpActions) UpdateDisplayPicture(_ context.Context, sessionID, identifier, source string) error {
	f.call = mcpActionCall{name: "picture", sessionID: sessionID, identifier: identifier, source: source}
	return f.err
}

func (f *mcpActions) UpdateProfileStatus(_ context.Context, sessionID, status string) error {
	f.call = mcpActionCall{name: "status", sessionID: sessionID, status: status}
	return f.err
}

func (f *mcpActions) UpdateProfileName(_ context.Context, sessionID, name string) error {
	f.call = mcpActionCall{name: "name", sessionID: sessionID, nameField: name}
	return f.err
}

func (f *mcpActions) IsOnWhatsApp(_ context.Context, sessionID, jid string) (bool, error) {
	f.call = mcpActionCall{name: "on", sessionID: sessionID, jid: jid}
	if f.err != nil {
		return false, f.err
	}
	return f.on, nil
}

func (f *mcpActions) GetAbout(_ context.Context, sessionID, jid string) ([]httpapi.AboutEntry, error) {
	f.call = mcpActionCall{name: "about", sessionID: sessionID, jid: jid}
	if f.err != nil {
		return nil, f.err
	}
	return f.about, nil
}

func (f *mcpActions) BlockContact(_ context.Context, sessionID, jid string) error {
	f.call = mcpActionCall{name: "block", sessionID: sessionID, jid: jid}
	return f.err
}

func (f *mcpActions) UnblockContact(_ context.Context, sessionID, jid string) error {
	f.call = mcpActionCall{name: "unblock", sessionID: sessionID, jid: jid}
	return f.err
}

func (f *mcpActions) ListGroups(_ context.Context, sessionID string) ([]httpapi.GroupDTO, error) {
	f.call.name = "list"
	f.call.sessionID = sessionID
	if f.err != nil {
		return nil, f.err
	}
	return f.groups, nil
}

func (f *mcpActions) CreateGroup(_ context.Context, sessionID string, in httpapi.CreateGroupInput) (httpapi.GroupDTO, error) {
	f.call = mcpActionCall{name: "create", sessionID: sessionID, create: in}
	if f.err != nil {
		return httpapi.GroupDTO{}, f.err
	}
	return f.group, nil
}

func (f *mcpActions) UpdateGroup(_ context.Context, sessionID, jid string, in httpapi.UpdateGroupInput) error {
	f.call = mcpActionCall{name: "update", sessionID: sessionID, groupID: jid, update: in}
	return f.err
}

func (f *mcpActions) SendGroupInvite(_ context.Context, sessionID, jid string, in httpapi.GroupInviteInput) (json.RawMessage, error) {
	f.call = mcpActionCall{name: "invite", sessionID: sessionID, groupID: jid, invite: in}
	if f.err != nil {
		return nil, f.err
	}
	return f.invite, nil
}

func (f *mcpActions) UpdateGroupParticipants(_ context.Context, sessionID, jid, action string, participants []string) ([]httpapi.ParticipantResult, error) {
	f.call = mcpActionCall{name: "participants", sessionID: sessionID, groupID: jid, action: action, participants: participants}
	if f.err != nil {
		return nil, f.err
	}
	return f.parts, nil
}

func (f *mcpActions) GroupInviteCode(context.Context, string, string) (string, error) {
	return "", f.err
}

func (f *mcpActions) RevokeGroupInviteCode(context.Context, string, string) (string, error) {
	return "", f.err
}

func (f *mcpActions) LeaveGroup(context.Context, string, string) error { return f.err }

func (f *mcpActions) GetPrivacy(context.Context, string) (httpapi.PrivacySettings, error) {
	return nil, f.err
}

func (f *mcpActions) UpdateLastSeenPrivacy(context.Context, string, string) error { return f.err }

func (f *mcpActions) UpdateOnlinePrivacy(context.Context, string, string) error { return f.err }

func (f *mcpActions) UpdateProfilePicturePrivacy(context.Context, string, string) error {
	return f.err
}

func (f *mcpActions) UpdateStatusPrivacy(context.Context, string, string) error { return f.err }

func (f *mcpActions) UpdateReadReceiptsPrivacy(context.Context, string, string) error {
	return f.err
}

func (f *mcpActions) UpdateGroupsAddPrivacy(context.Context, string, string) error {
	return f.err
}

func (f *mcpActions) UpdateDefaultDisappearingMode(context.Context, string, string) error {
	return f.err
}
