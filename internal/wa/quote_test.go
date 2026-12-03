package wa

import (
	"testing"

	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"google.golang.org/protobuf/proto"
)

func TestQuoteParticipantsAndGroupRemote(t *testing.T) {
	own := "5511888888888:14@s.whatsapp.net"
	quoted := &waE2E.Message{Conversation: proto.String("orig")}
	to := "120363000@g.us"

	fromMe := quoteEnv(true, to, "m1", "999@s.whatsapp.net", "888@s.whatsapp.net", quoted)
	out := textOut("5511999999999@s.whatsapp.net")
	got, ok := Quote(out, fromMe, to, own)
	if !ok || got != out {
		t.Fatal(ok)
	}
	ci := mustContext(t, out)
	if ci.GetParticipant() != "5511888888888@s.whatsapp.net" || ci.GetStanzaID() != "m1" || ci.RemoteJID != nil {
		t.Fatalf("%+v", ci)
	}
	if !proto.Equal(ci.QuotedMessage, &waE2E.Message{Conversation: proto.String("orig")}) {
		t.Fatalf("%v", ci.QuotedMessage)
	}
	if len(ci.MentionedJID) != 1 || ci.MentionedJID[0] != "5511999999999@s.whatsapp.net" {
		t.Fatal(ci.MentionedJID)
	}

	other := quoteEnv(false, "5511777777777@s.whatsapp.net", "m2", "222:3@lid", "5511999999999:3@c.us", quoted)
	out = textOut()
	if _, ok = Quote(out, other, "5511777777777@s.whatsapp.net", own); !ok {
		t.Fatal("expected quote")
	}
	ci = mustContext(t, out)
	if ci.GetParticipant() != "5511999999999@s.whatsapp.net" || ci.RemoteJID != nil {
		t.Fatalf("info participant wins, remote matches dest: %+v", ci)
	}

	keyOnly := quoteEnv(false, "333@s.whatsapp.net", "m3", "999:1@lid", "", quoted)
	out = textOut()
	if _, ok = Quote(out, keyOnly, "120363000@g.us", own); !ok {
		t.Fatal("expected quote")
	}
	ci = mustContext(t, out)
	if ci.GetParticipant() != "999@lid" || ci.GetRemoteJID() != "333@s.whatsapp.net" {
		t.Fatalf("%+v", ci)
	}

	remoteOnly := quoteEnv(false, "555@c.us", "m4", "", "", quoted)
	out = textOut()
	if _, ok = Quote(out, remoteOnly, "120363000@g.us", own); !ok {
		t.Fatal("expected quote")
	}
	ci = mustContext(t, out)
	if ci.GetParticipant() != "555@s.whatsapp.net" || ci.GetRemoteJID() != "555@c.us" {
		t.Fatalf("%+v", ci)
	}
}

func TestQuoteStripsContextKeepsWrappedContent(t *testing.T) {
	innerImage := &waE2E.Message{ImageMessage: &waE2E.ImageMessage{
		Caption:     proto.String("pic"),
		ContextInfo: &waE2E.ContextInfo{StanzaID: proto.String("old"), MentionedJID: []string{"1@s.whatsapp.net"}},
	}}
	out := textOut("9@s.whatsapp.net")
	_, ok := Quote(out, quoteEnv(false, "120363000@g.us", "img", "4@s.whatsapp.net", "", &waE2E.Message{
		EphemeralMessage: &waE2E.FutureProofMessage{Message: innerImage},
	}), "5511@s.whatsapp.net", "5511000000000@s.whatsapp.net")
	if !ok {
		t.Fatal("expected quote")
	}
	want := &waE2E.Message{ImageMessage: &waE2E.ImageMessage{Caption: proto.String("pic")}}
	ci := mustContext(t, out)
	if !proto.Equal(ci.QuotedMessage, want) {
		t.Fatalf("%v", ci.QuotedMessage)
	}
	if innerImage.GetImageMessage().GetContextInfo().GetStanzaID() != "old" {
		t.Fatal("stored message was mutated")
	}
	if len(ci.MentionedJID) != 1 || ci.MentionedJID[0] != "9@s.whatsapp.net" {
		t.Fatal(ci.MentionedJID)
	}

	innerText := &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
		Text:        proto.String("secret"),
		ContextInfo: &waE2E.ContextInfo{StanzaID: proto.String("gone")},
	}}
	out = &waE2E.Message{ImageMessage: &waE2E.ImageMessage{
		Caption:     proto.String("see"),
		ContextInfo: &waE2E.ContextInfo{MentionedJID: []string{"7@s.whatsapp.net"}},
	}}
	_, ok = Quote(out, quoteEnv(true, "120363000@g.us", "once", "", "", &waE2E.Message{
		ViewOnceMessage: &waE2E.FutureProofMessage{Message: innerText},
	}), "120363000@g.us", "5511000000000:2@s.whatsapp.net")
	if !ok {
		t.Fatal("expected quote")
	}
	img := out.GetImageMessage().GetContextInfo()
	if img.GetParticipant() != "5511000000000@s.whatsapp.net" || img.RemoteJID != nil {
		t.Fatalf("%+v", img)
	}
	if len(img.MentionedJID) != 1 || img.MentionedJID[0] != "7@s.whatsapp.net" {
		t.Fatal(img.MentionedJID)
	}
	wantText := &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("secret")}}
	if !proto.Equal(img.QuotedMessage, wantText) {
		t.Fatalf("%v", img.QuotedMessage)
	}
	if innerText.GetExtendedTextMessage().GetContextInfo() == nil {
		t.Fatal("stored view-once body was mutated")
	}
}

func TestQuoteMissingContentLeavesMessage(t *testing.T) {
	to, own := "5511@s.whatsapp.net", "5522@s.whatsapp.net"
	out := textOut("3@s.whatsapp.net")
	before, err := proto.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	for _, raw := range []*waE2E.Message{
		nil,
		{},
		{MessageContextInfo: &waE2E.MessageContextInfo{}},
		{SenderKeyDistributionMessage: &waE2E.SenderKeyDistributionMessage{}},
	} {
		got, ok := Quote(out, quoteEnv(false, to, "id", "", "", raw), to, own)
		if ok || got != out {
			t.Fatal(ok)
		}
	}
	if _, ok := Quote(out, nil, to, own); ok {
		t.Fatal("nil envelope")
	}
	if _, ok := Quote(out, &normalize.Envelope{}, to, own); ok {
		t.Fatal("nil info")
	}
	if _, ok := Quote(nil, quoteEnv(false, to, "id", "", "", &waE2E.Message{Conversation: proto.String("x")}), to, own); ok {
		t.Fatal("nil outgoing")
	}
	plain := &waE2E.Message{Conversation: proto.String("hi")}
	if _, ok := Quote(plain, quoteEnv(false, to, "id", "", "", &waE2E.Message{Conversation: proto.String("q")}), to, own); ok {
		t.Fatal("conversation has no contextInfo")
	}
	if plain.GetConversation() != "hi" {
		t.Fatal(plain)
	}
	after, err := proto.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) {
		t.Fatal("outgoing message changed")
	}
}

func TestQuoteUsesLowestContentField(t *testing.T) {
	raw := &waE2E.Message{
		Conversation:                 proto.String("low"),
		ImageMessage:                 &waE2E.ImageMessage{Caption: proto.String("high")},
		SenderKeyDistributionMessage: &waE2E.SenderKeyDistributionMessage{},
		MessageContextInfo:           &waE2E.MessageContextInfo{},
	}
	out := textOut()
	_, ok := Quote(out, quoteEnv(false, "1@s.whatsapp.net", "id", "", "", raw), "1@s.whatsapp.net", "2@s.whatsapp.net")
	if !ok {
		t.Fatal("expected quote")
	}
	want := &waE2E.Message{Conversation: proto.String("low")}
	if !proto.Equal(mustContext(t, out).QuotedMessage, want) {
		t.Fatalf("%v", mustContext(t, out).QuotedMessage)
	}
}

func textOut(mentions ...string) *waE2E.Message {
	var ci *waE2E.ContextInfo
	if len(mentions) > 0 {
		ci = &waE2E.ContextInfo{MentionedJID: mentions}
	}
	return &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("hi"), ContextInfo: ci}}
}

func quoteEnv(fromMe bool, remote, id, keyParticipant, infoParticipant string, msg *waE2E.Message) *normalize.Envelope {
	key := &waCommon.MessageKey{RemoteJID: proto.String(remote), ID: proto.String(id), FromMe: proto.Bool(fromMe)}
	if keyParticipant != "" {
		key.Participant = proto.String(keyParticipant)
	}
	info := &waWeb.WebMessageInfo{Key: key, Message: msg}
	if infoParticipant != "" {
		info.Participant = proto.String(infoParticipant)
	}
	return &normalize.Envelope{Info: info}
}

func mustContext(t *testing.T, msg *waE2E.Message) *waE2E.ContextInfo {
	t.Helper()
	ci := msg.GetExtendedTextMessage().GetContextInfo()
	if ci == nil {
		t.Fatal("missing context")
	}
	return ci
}
