package wa

import (
	"testing"

	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

func TestBuildRevoke(t *testing.T) {
	own := BuildRevoke(normalize.Key{RemoteJID: "5511888000001@s.whatsapp.net", ID: "abc", FromMe: true})
	if !proto.Equal(own, &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
		Type: waE2E.ProtocolMessage_REVOKE.Enum(),
		Key: &waCommon.MessageKey{
			RemoteJID: proto.String("5511888000001@s.whatsapp.net"),
			FromMe:    proto.Bool(true),
			ID:        proto.String("abc"),
		},
	}}) {
		t.Fatalf("%v", own)
	}
	if own.GetProtocolMessage().GetKey().Participant != nil {
		t.Fatal("empty participant was set")
	}
	other := BuildRevoke(normalize.Key{
		RemoteJID: "120363000000001@g.us", ID: "abc", FromMe: false, Participant: "5511888000002@s.whatsapp.net",
	})
	if !proto.Equal(other, &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
		Type: waE2E.ProtocolMessage_REVOKE.Enum(),
		Key: &waCommon.MessageKey{
			RemoteJID:   proto.String("120363000000001@g.us"),
			FromMe:      proto.Bool(false),
			ID:          proto.String("abc"),
			Participant: proto.String("5511888000002@s.whatsapp.net"),
		},
	}}) {
		t.Fatalf("%v", other)
	}
}

func TestBuildEditContent(t *testing.T) {
	got := BuildEditContent("olá", nil)
	want := &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("olá")}}
	if !proto.Equal(got, want) || got.EditedMessage != nil || got.ProtocolMessage != nil {
		t.Fatalf("%v", got)
	}
	want.ExtendedTextMessage.ContextInfo = &waE2E.ContextInfo{MentionedJID: []string{"5511888000002@s.whatsapp.net"}}
	if got := BuildEditContent("olá", []string{"5511888000002@s.whatsapp.net"}); !proto.Equal(got, want) {
		t.Fatalf("%v", got)
	}
}
