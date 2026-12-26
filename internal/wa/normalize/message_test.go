package normalize

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"math"
	"testing"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/google/go-cmp/cmp"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"google.golang.org/protobuf/proto"
)

func TestNormalizeGroupTextAndReply(t *testing.T) {
	got, err := Normalize("s", groupEnv(&waE2E.Message{Conversation: proto.String("Hello")}, statusPtr(waWeb.WebMessageInfo_ERROR)), "")
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(groupBase("text", proto.String("Hello"), "error"), got); diff != "" {
		t.Fatal(diff)
	}
	quoted := groupEnv(&waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
		Text: proto.String("Hi"),
		ContextInfo: &waE2E.ContextInfo{
			StanzaID:     proto.String("quoted"),
			Participant:  proto.String("bob@lid"),
			MentionedJID: []string{"bob@lid"},
			QuotedMessage: &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
				Text: proto.String("quoted text"),
				ContextInfo: &waE2E.ContextInfo{
					StanzaID:     proto.String("inner"),
					MentionedJID: []string{"nested@lid"},
				},
			}},
		},
	}}, nil)
	got, err = Normalize("s", quoted, "")
	if err != nil {
		t.Fatal(err)
	}
	want := groupBase("text", proto.String("Hi"), "")
	want.ReplyTo = &ReplyTo{ID: "quoted", SenderID: proto.String("bob@lid"), Content: Content{Type: "text", Text: proto.String("quoted text")}}
	want.Mentions = []string{"bob@lid"}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatal(diff)
	}
}

func TestNormalizeQuotedDocumentHasNoDownloadPath(t *testing.T) {
	env := groupEnv(&waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
		Text: proto.String("reply"),
		ContextInfo: &waE2E.ContextInfo{
			StanzaID: proto.String("quoted"),
			QuotedMessage: &waE2E.Message{EphemeralMessage: &waE2E.FutureProofMessage{Message: &waE2E.Message{
				DocumentMessage: &waE2E.DocumentMessage{
					Mimetype:   proto.String("application/pdf"),
					FileName:   proto.String("report.pdf"),
					FileLength: proto.Uint64(123),
					Caption:    proto.String("quoted caption"),
					MediaKey:   []byte{1},
					URL:        proto.String("https://private.invalid"),
				},
			}}},
		},
	}}, nil)
	got, err := Normalize("s", env, "")
	if err != nil {
		t.Fatal(err)
	}
	if got.ReplyTo == nil || got.ReplyTo.Type != "document" || deref(got.ReplyTo.Text) != "quoted caption" {
		t.Fatalf("%+v", got.ReplyTo)
	}
	if got.ReplyTo.Media == nil || got.ReplyTo.Media.DownloadPath != nil || deref(got.ReplyTo.Media.FileName) != "report.pdf" || got.ReplyTo.Media.Size == nil || *got.ReplyTo.Media.Size != 123 {
		t.Fatalf("%+v", got.ReplyTo.Media)
	}
}

func TestNormalizeMediaLocationAndContact(t *testing.T) {
	image, err := Normalize("session", groupEnv(&waE2E.Message{ImageMessage: &waE2E.ImageMessage{
		Mimetype:   proto.String("image/jpeg"),
		Caption:    proto.String("foto"),
		FileLength: proto.Uint64(9),
	}}, nil), "")
	if err != nil {
		t.Fatal(err)
	}
	if image.Type != "image" || deref(image.Text) != "foto" || deref(image.Media.DownloadPath) != "/api/v1/session/session/message/message%2F1/media/base64" {
		t.Fatalf("%+v", image.Media)
	}
	voice, err := Normalize("s", groupEnv(&waE2E.Message{AudioMessage: &waE2E.AudioMessage{
		Mimetype: proto.String("audio/ogg"),
		PTT:      proto.Bool(true),
		Seconds:  proto.Uint32(4),
	}}, nil), "")
	if err != nil || voice.Type != "audio" || voice.Media.Voice == nil || !*voice.Media.Voice || voice.Media.Duration == nil || *voice.Media.Duration != 4 {
		t.Fatalf("%+v", voice.Media)
	}
	place, err := Normalize("s", groupEnv(&waE2E.Message{LocationMessage: &waE2E.LocationMessage{
		URL: proto.String("www.google.com"), Name: proto.String("Google"), Address: proto.String("Av."),
	}}, statusPtr(waWeb.WebMessageInfo_PENDING)), "")
	if err != nil || place.Type != "location" || place.Status != "pending" || place.Location.Latitude != nil || deref(place.Location.URL) != "www.google.com" {
		t.Fatalf("%+v", place.Location)
	}
	// JSON has no such numbers, so the message could not be stored with them.
	odd, err := Normalize("s", groupEnv(&waE2E.Message{LocationMessage: &waE2E.LocationMessage{
		DegreesLatitude: proto.Float64(math.NaN()), DegreesLongitude: proto.Float64(math.Inf(-1)), Name: proto.String("Google"),
	}}, nil), "")
	if err != nil || odd.Location == nil || odd.Location.Latitude != nil || odd.Location.Longitude != nil || deref(odd.Location.Name) != "Google" {
		t.Fatalf("%+v, %v", odd, err)
	}
	live, err := Normalize("s", groupEnv(&waE2E.Message{LiveLocationMessage: &waE2E.LiveLocationMessage{DegreesLatitude: proto.Float64(0)}}, nil), "")
	if err != nil || live.Location.Latitude == nil || *live.Location.Latitude != 0 || live.Location.Name != nil || live.Location.Ended {
		t.Fatalf("%+v", live.Location)
	}
	contact, err := Normalize("s", groupEnv(&waE2E.Message{ContactMessage: &waE2E.ContactMessage{Vcard: proto.String(sentVCard)}}, nil), "")
	if err != nil || contact.Type != "contact" || deref(contact.Contacts[0].Name) != "Contato de teste Zappaz" {
		t.Fatal(contact.Contacts)
	}
}

func TestNormalizePollVotesKeepFirstSeenOrder(t *testing.T) {
	hash := sha256.Sum256([]byte("Sim"))
	encoded := base64.StdEncoding.EncodeToString(hash[:])
	env := groupEnv(&waE2E.Message{PollCreationMessageV3: &waE2E.PollCreationMessage{
		Name: proto.String("Pergunta"),
		Options: []*waE2E.PollCreationMessage_Option{
			{OptionName: proto.String("Sim")},
			{OptionName: proto.String("")},
		},
		SelectableOptionsCount: proto.Uint32(1),
	}}, nil)
	env.Info.PollUpdates = []*waWeb.PollUpdate{
		{PollUpdateMessageKey: &waCommon.MessageKey{RemoteJID: proto.String("a@lid"), FromMe: proto.Bool(false)}, Vote: &waE2E.PollVoteMessage{SelectedOptions: [][]byte{hash[:]}}, SenderTimestampMS: proto.Int64(2000)},
		{PollUpdateMessageKey: &waCommon.MessageKey{FromMe: proto.Bool(true)}, Vote: &waE2E.PollVoteMessage{}, SenderTimestampMS: proto.Int64(1000)},
		{PollUpdateMessageKey: &waCommon.MessageKey{RemoteJID: proto.String("a@lid")}, Vote: &waE2E.PollVoteMessage{}, SenderTimestampMS: proto.Int64(1500)},
	}
	got, err := Normalize("s", env, "me@s.whatsapp.net")
	if err != nil {
		t.Fatal(err)
	}
	if got.Type != "poll" || got.Poll.Options[0].Hash != encoded || got.Poll.Options[0].Votes != 1 || got.Poll.Options[1].Votes != 0 {
		t.Fatalf("%+v", got.Poll.Options)
	}
	if len(got.Poll.Votes) != 2 || got.Poll.Votes[0].VoterID != "a@lid" || len(got.Poll.Votes[0].SelectedOptions) != 1 || got.Poll.Votes[1].VoterID != "me@s.whatsapp.net" {
		t.Fatalf("%+v", got.Poll.Votes)
	}
}

func TestNormalizeInteractiveAndStubs(t *testing.T) {
	list, err := Normalize("s", groupEnv(&waE2E.Message{ListMessage: &waE2E.ListMessage{
		Title: proto.String("Menu"), Description: proto.String("Escolha"),
		Sections: []*waE2E.ListMessage_Section{{Title: proto.String("A"), Rows: []*waE2E.ListMessage_Row{{RowID: proto.String("1"), Title: proto.String("Um")}}}},
	}}, nil), "")
	if err != nil || list.Type != "text" || list.Interactive == nil || list.Interactive.List == nil || list.Interactive.List.Sections[0].Rows[0].Title != "Um" {
		t.Fatalf("%+v", list.Interactive)
	}
	native, err := Normalize("s", groupEnv(&waE2E.Message{InteractiveMessage: &waE2E.InteractiveMessage{
		Body: &waE2E.InteractiveMessage_Body{Text: proto.String("Pague")},
		InteractiveMessage: &waE2E.InteractiveMessage_NativeFlowMessage_{NativeFlowMessage: &waE2E.InteractiveMessage_NativeFlowMessage{Buttons: []*waE2E.InteractiveMessage_NativeFlowMessage_NativeFlowButton{
			{Name: proto.String("cta_url"), ButtonParamsJSON: proto.String(`{"display_text":"Abrir","url":"https://example.com/a"}`)},
			{Name: proto.String("quick_reply"), ButtonParamsJSON: proto.String(`{"display_text":"Ok","id":"ok"}`)},
			{Name: proto.String("cta_url"), ButtonParamsJSON: proto.String(`{`)},
			{Name: proto.String("review_and_pay"), ButtonParamsJSON: proto.String(`{"reference_id":" ref ","currency":"BRL","total_amount":{"value":10,"offset":100},"order":{"items":[{"name":" Item ","quantity":2}]},"payment_settings":[{"type":"pix_dynamic_code","pix_dynamic_code":{"code":" pix "}}]}`)},
			{Name: proto.String("review_and_pay"), ButtonParamsJSON: proto.String(`{}`)},
		}}},
	}}, nil), "")
	if err != nil || native.Interactive == nil || native.Interactive.Payment == nil || native.Interactive.Payment.ReferenceID != "ref" || native.Interactive.Payment.PixCode != "pix" || native.Interactive.Payment.Items[0].Name != "Item" {
		t.Fatalf("%+v", native.Interactive)
	}
	if len(native.Interactive.Buttons) != 4 || native.Interactive.Buttons[0].Kind != "url" || deref(native.Interactive.Buttons[0].URL) != "https://example.com/a" || native.Interactive.Buttons[1].Kind != "reply" || native.Interactive.Buttons[2].Kind != "unsupported" || native.Interactive.Buttons[3].Kind != "unsupported" {
		t.Fatalf("%+v", native.Interactive.Buttons)
	}
	missing, err := Normalize("s", groupEnv(nil, nil), "")
	if err != nil || missing.Type != "unavailable" || missing.Unavailable.Reason != "missing_content" || deref(missing.Text) != "Message content unavailable" {
		t.Fatalf("%+v %s", missing.Unavailable, deref(missing.Text))
	}
	closed := groupEnv(nil, nil)
	closed.Info.FinalLiveLocation = &waE2E.LiveLocationMessage{DegreesLongitude: proto.Float64(1)}
	got, err := Normalize("s", closed, "")
	if err != nil || got.Type != "location" || got.Text != nil || !got.Location.Ended || got.Location.Longitude == nil {
		t.Fatal(got.Text, got.Location)
	}
	off := groupEnv(nil, nil)
	off.Info.MessageStubType = stubPtr(waWeb.WebMessageInfo_DISAPPEARING_MODE)
	off.Info.MessageStubParameters = []string{"0"}
	got, err = Normalize("s", off, "")
	if err != nil || deref(got.Text) != "Disappearing messages turned off" || got.System.Duration == nil || *got.System.Duration != 0 {
		t.Fatal(deref(got.Text))
	}
	changed := groupEnv(nil, nil)
	changed.Info.MessageStubType = stubPtr(waWeb.WebMessageInfo_DISAPPEARING_MODE)
	changed.Info.MessageStubParameters = []string{"86400"}
	got, err = Normalize("s", changed, "")
	if err != nil || deref(got.Text) != "Disappearing messages setting changed" || *got.System.Duration != 86400 {
		t.Fatal(deref(got.Text), got.System)
	}
	blocked := groupEnv(nil, nil)
	blocked.Info.MessageStubType = stubPtr(waWeb.WebMessageInfo_BLOCK_CONTACT)
	blocked.Info.MessageStubParameters = []string{"true"}
	got, err = Normalize("s", blocked, "")
	if err != nil || deref(got.Text) != "Contact blocked" || got.System.Blocked == nil || !*got.System.Blocked {
		t.Fatal(deref(got.Text))
	}
	blocked.Info.MessageStubParameters = []string{"false"}
	got, err = Normalize("s", blocked, "")
	if err != nil || deref(got.Text) != "Contact unblocked" || got.System.Blocked == nil || *got.System.Blocked {
		t.Fatal(deref(got.Text))
	}
	blocked.Info.MessageStubParameters = nil
	got, err = Normalize("s", blocked, "")
	if err != nil || deref(got.Text) != "Block setting changed" || got.System.Blocked != nil {
		t.Fatal(deref(got.Text))
	}
}

// A label that WhatsApp did not send stays null, so it never looks like one the sender wrote.
func TestNormalizeInteractiveLabels(t *testing.T) {
	hydrated := func(buttons ...*waE2E.HydratedTemplateButton) *waE2E.Message {
		return &waE2E.Message{TemplateMessage: &waE2E.TemplateMessage{HydratedTemplate: &waE2E.TemplateMessage_HydratedFourRowTemplate{
			HydratedContentText: proto.String("Oi"), HydratedButtons: buttons,
		}}}
	}
	urlButton := func(text *string, link string) *waE2E.HydratedTemplateButton {
		return &waE2E.HydratedTemplateButton{HydratedButton: &waE2E.HydratedTemplateButton_UrlButton{
			UrlButton: &waE2E.HydratedTemplateButton_HydratedURLButton{DisplayText: text, URL: &link},
		}}
	}
	call := func(text *string) *waE2E.HydratedTemplateButton {
		return &waE2E.HydratedTemplateButton{HydratedButton: &waE2E.HydratedTemplateButton_CallButton{
			CallButton: &waE2E.HydratedTemplateButton_HydratedCallButton{DisplayText: text},
		}}
	}
	quick := func(text *string) *waE2E.HydratedTemplateButton {
		return &waE2E.HydratedTemplateButton{HydratedButton: &waE2E.HydratedTemplateButton_QuickReplyButton{
			QuickReplyButton: &waE2E.HydratedTemplateButton_HydratedQuickReplyButton{DisplayText: text},
		}}
	}
	legacy := &waE2E.Message{ButtonsMessage: &waE2E.ButtonsMessage{ContentText: proto.String("Oi"), Buttons: []*waE2E.ButtonsMessage_Button{
		{}, {ButtonText: &waE2E.ButtonsMessage_Button_ButtonText{}},
		{ButtonText: &waE2E.ButtonsMessage_Button_ButtonText{DisplayText: proto.String("Sim")}},
	}}}
	link := "https://example.com/"
	for _, tc := range []struct {
		name    string
		message *waE2E.Message
		want    []InteractiveButton
	}{
		{"without labels", hydrated(urlButton(nil, link), urlButton(nil, "x"), call(nil), quick(nil)), []InteractiveButton{
			{Kind: "url", URL: &link}, {Kind: "unsupported"}, {Kind: "unsupported"}, {Kind: "reply"},
		}},
		{"with labels", hydrated(urlButton(proto.String("Abrir link"), "x"), call(proto.String("Ligar")), quick(proto.String("Sim"))), []InteractiveButton{
			{Kind: "unsupported", Text: proto.String("Abrir link")}, {Kind: "unsupported", Text: proto.String("Ligar")}, {Kind: "reply", Text: proto.String("Sim")},
		}},
		{"legacy", legacy, []InteractiveButton{{Kind: "unsupported"}, {Kind: "reply"}, {Kind: "reply", Text: proto.String("Sim")}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, _ := NormalizeInteractive(tc.message)
			if diff := cmp.Diff(tc.want, got.Buttons); diff != "" {
				t.Fatal(diff)
			}
		})
	}
	list, _ := NormalizeInteractive(&waE2E.Message{ListMessage: &waE2E.ListMessage{Title: proto.String("Menu"), ButtonText: proto.String("Ver opções")}})
	if deref(list.List.ButtonText) != "Ver opções" {
		t.Fatal(list.List.ButtonText)
	}
}

func TestNormalizeIdentityAndRevoke(t *testing.T) {
	ts := uint64(1700000000)
	env := &Envelope{
		Info: &waWeb.WebMessageInfo{
			Key:     &waCommon.MessageKey{RemoteJID: proto.String("123456789012345@lid"), ID: proto.String("m"), FromMe: proto.Bool(false)},
			Message: &waE2E.Message{Conversation: proto.String("oi")}, MessageTimestamp: &ts,
		},
		RemoteJIDAlt:   "5511900000000@s.whatsapp.net",
		AddressingMode: "lid",
	}
	got, err := Normalize("s", env, "")
	if err != nil || deref(got.RemoteJID) != "5511900000000@s.whatsapp.net" || deref(got.LID) != "123456789012345@lid" || deref(got.Sender.ID) != "123456789012345@lid" {
		t.Fatalf("%+v %v", got.MessageReference, err)
	}
	env.AddressingMode = "pn"
	_, err = Normalize("s", env, "")
	var app *apperr.Error
	if !errors.As(err, &app) || app.Code != apperr.CodeContactIdentityConflict {
		t.Fatal(err)
	}
	revoked := groupEnv(nil, nil)
	revoked.Info.MessageStubType = stubPtr(waWeb.WebMessageInfo_REVOKE)
	revoked.Info.MessageStubParameters = []string{"old-id"}
	key, ok := RevokedMessageKey(revoked.Info)
	if !ok || key.ID != "old-id" || key.RemoteJID != "group@g.us" {
		t.Fatalf("%+v", key)
	}
	if !IsIgnoredChatMessage(&waWeb.WebMessageInfo{MessageStubType: stubPtr(waWeb.WebMessageInfo_CHAT_PSA)}) {
		t.Fatal("psa")
	}
	for stub, ignored := range map[waWeb.WebMessageInfo_StubType]bool{
		waWeb.WebMessageInfo_GROUP_CREATE: true, waWeb.WebMessageInfo_COMMUNITY_CREATE: true, waWeb.WebMessageInfo_SUGGESTED_SUBGROUP_ANNOUNCE: true,
		waWeb.WebMessageInfo_CALL_MISSED_GROUP_VOICE: false, waWeb.WebMessageInfo_DISAPPEARING_MODE: false,
	} {
		if IsIgnoredChatMessage(&waWeb.WebMessageInfo{MessageStubType: &stub}) != ignored {
			t.Fatalf("%s ignored: %v", stub, !ignored)
		}
	}
	if IsIgnoredChatMessage(revoked.Info) {
		t.Fatal("revoke is stored by the chat store")
	}
}

func TestNormalizeRemainingContentKinds(t *testing.T) {
	album, err := Normalize("s", groupEnv(&waE2E.Message{AlbumMessage: &waE2E.AlbumMessage{}}, nil), "")
	if err != nil || album.Type != "album" || deref(album.Text) != "Media album" || album.Album.ExpectedImageCount != 0 {
		t.Fatal(album.Type, deref(album.Text))
	}
	invite, err := Normalize("s", groupEnv(&waE2E.Message{GroupInviteMessage: &waE2E.GroupInviteMessage{InviteCode: proto.String("bad code")}}, nil), "")
	if err != nil || invite.Type != "group_invite" || invite.GroupInvite.URL != nil || invite.GroupInvite.Name != nil || invite.Text != nil {
		t.Fatal(invite.GroupInvite)
	}
	valid := groupEnv(&waE2E.Message{GroupInviteMessage: &waE2E.GroupInviteMessage{InviteCode: proto.String("Ab_1"), GroupName: proto.String("Time"), Caption: proto.String("Convite para grupo")}}, nil)
	got, err := Normalize("s", valid, "")
	if err != nil || deref(got.GroupInvite.URL) != "https://chat.whatsapp.com/Ab_1" || deref(got.GroupInvite.Name) != "Time" || deref(got.Text) != "Convite para grupo" {
		t.Fatal(got.GroupInvite)
	}
	kind := waE2E.PlaceholderMessage_MASK_LINKED_DEVICES
	linked, err := Normalize("s", groupEnv(&waE2E.Message{PlaceholderMessage: &waE2E.PlaceholderMessage{Type: &kind}}, nil), "")
	if err != nil || linked.Type != "unavailable" || linked.Unavailable.Reason != "linked_device" || deref(linked.Text) != "Message unavailable on this linked device" {
		t.Fatal(linked.Type)
	}
	index := uint32(0)
	reply, err := Normalize("s", groupEnv(&waE2E.Message{TemplateButtonReplyMessage: &waE2E.TemplateButtonReplyMessage{
		SelectedID: proto.String("btn"), SelectedDisplayText: proto.String("Sim"), SelectedIndex: &index,
	}}, nil), "")
	if err != nil || reply.TemplateReply == nil || reply.TemplateReply.SelectedIndex == nil || *reply.TemplateReply.SelectedIndex != 0 || deref(reply.Text) != "Sim" {
		t.Fatal(reply.TemplateReply)
	}
	reaction, err := Normalize("s", groupEnv(&waE2E.Message{ReactionMessage: &waE2E.ReactionMessage{
		Key: &waCommon.MessageKey{ID: proto.String("target")}, Text: proto.String("👍"),
	}}, nil), "")
	if err != nil || reaction.Type != "reaction" || deref(reaction.Reaction.MessageID) != "target" || reaction.Reaction.Emoji != "👍" {
		t.Fatal(reaction.Reaction)
	}
	sticker, err := Normalize("s", groupEnv(&waE2E.Message{StickerMessage: &waE2E.StickerMessage{Mimetype: proto.String("image/webp")}}, nil), "")
	if err != nil || sticker.Type != "sticker" || sticker.Text != nil || deref(sticker.Media.MimeType) != "image/webp" {
		t.Fatal(sticker.Type, sticker.Text)
	}
	choice, err := Normalize("s", groupEnv(&waE2E.Message{ButtonsResponseMessage: &waE2E.ButtonsResponseMessage{
		Response:         &waE2E.ButtonsResponseMessage_SelectedDisplayText{SelectedDisplayText: "Azul"},
		SelectedButtonID: proto.String("blue"),
	}}, nil), "")
	if err != nil || choice.Selection == nil || choice.Selection.Kind != "button" || deref(choice.Selection.ID) != "blue" || deref(choice.Text) != "Azul" {
		t.Fatal(choice.Selection, deref(choice.Text))
	}
}

func groupEnv(message *waE2E.Message, status *waWeb.WebMessageInfo_Status) *Envelope {
	ts := uint64(1700000000)
	return &Envelope{Info: &waWeb.WebMessageInfo{
		Key: &waCommon.MessageKey{
			RemoteJID:   proto.String("group@g.us"),
			ID:          proto.String("message/1"),
			Participant: proto.String("alice@lid"),
			FromMe:      proto.Bool(false),
		},
		PushName:         proto.String("Alice"),
		MessageTimestamp: &ts,
		Message:          message,
		Status:           status,
	}}
}

func groupBase(kind string, text *string, status string) *NormalizedMessage {
	id := "message/1"
	chat := "group@g.us"
	sender := "alice@lid"
	name := "Alice"
	stamp := "2023-11-14T22:13:20.000Z"
	return &NormalizedMessage{
		MessageReference: MessageReference{ID: &id, ChatID: &chat, FromMe: false},
		IsGroup:          true,
		Sender:           Sender{ID: &sender, Name: &name},
		Timestamp:        &stamp,
		Status:           status,
		Content:          Content{Type: kind, Text: text},
	}
}

func statusPtr(status waWeb.WebMessageInfo_Status) *waWeb.WebMessageInfo_Status {
	return &status
}

func stubPtr(stub waWeb.WebMessageInfo_StubType) *waWeb.WebMessageInfo_StubType {
	return &stub
}

// A person who writes from the phone and from WhatsApp Web is one sender, one reaction and one vote.
func TestDevicesOfOnePerson(t *testing.T) {
	key := &waCommon.MessageKey{RemoteJID: proto.String("120363@g.us"), Participant: proto.String("1001:7@lid")}
	env := groupEnv(&waE2E.Message{PollCreationMessageV3: &waE2E.PollCreationMessage{Name: proto.String("Pergunta")}}, nil)
	env.Info.Reactions = []*waWeb.Reaction{{Key: key, Text: proto.String("👍")}}
	env.Info.PollUpdates = []*waWeb.PollUpdate{{PollUpdateMessageKey: key, Vote: &waE2E.PollVoteMessage{}}}
	got, err := Normalize("s", env, "")
	if err != nil || got.Reactions[0].SenderJID != "1001@lid" || got.Poll.Votes[0].VoterID != "1001@lid" {
		t.Fatalf("%+v %v", got, err)
	}
}

// A history batch can hold any number as the status, and protobuf keeps the ones that it does not know.
func TestUnknownStatus(t *testing.T) {
	for _, status := range []waWeb.WebMessageInfo_Status{-1, 99} {
		out, err := Normalize("s", groupEnv(&waE2E.Message{Conversation: proto.String("hi")}, &status), "")
		if err != nil || out.Status != "" {
			t.Errorf("%d: %+v, %v", status, out, err)
		}
	}
}
