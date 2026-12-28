package normalize

import (
	"testing"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/encoding/protowire"
	"google.golang.org/protobuf/proto"
)

func wrap(kind string, inner *waE2E.Message) *waE2E.Message {
	box := &waE2E.FutureProofMessage{Message: inner}
	switch kind {
	case "ephemeral":
		return &waE2E.Message{EphemeralMessage: box}
	case "viewOnce":
		return &waE2E.Message{ViewOnceMessage: box}
	case "caption":
		return &waE2E.Message{DocumentWithCaptionMessage: box}
	case "viewOnceV2":
		return &waE2E.Message{ViewOnceMessageV2: box}
	case "viewOnceV2Ext":
		return &waE2E.Message{ViewOnceMessageV2Extension: box}
	case "edited":
		return &waE2E.Message{EditedMessage: box}
	case "child":
		return &waE2E.Message{AssociatedChildMessage: box}
	case "groupStatus":
		return &waE2E.Message{GroupStatusMessage: box}
	case "groupStatusV2":
		return &waE2E.Message{GroupStatusMessageV2: box}
	default:
		return inner
	}
}

func TestNormalizeContentUnwrapsInOrderAndStopsAtFive(t *testing.T) {
	if NormalizeContent(nil) != nil {
		t.Fatal("nil")
	}
	plain := &waE2E.Message{Conversation: proto.String("oi")}
	if NormalizeContent(plain).GetConversation() != "oi" {
		t.Fatal("plain")
	}
	both := &waE2E.Message{
		EphemeralMessage: &waE2E.FutureProofMessage{Message: &waE2E.Message{Conversation: proto.String("first")}},
		ViewOnceMessage:  &waE2E.FutureProofMessage{Message: &waE2E.Message{Conversation: proto.String("second")}},
	}
	if NormalizeContent(both).GetConversation() != "first" {
		t.Fatal("order")
	}
	inner := &waE2E.Message{Conversation: proto.String("core")}
	msg := inner
	for _, kind := range []string{"groupStatusV2", "groupStatus", "child", "edited", "viewOnceV2Ext", "viewOnceV2"} {
		msg = wrap(kind, msg)
	}
	got := NormalizeContent(msg)
	if got.GetConversation() != "" || got.GroupStatusMessageV2 == nil {
		t.Fatal("sixth wrapper should remain")
	}
	msg = wrap("caption", inner)
	msg = wrap("viewOnce", msg)
	msg = wrap("ephemeral", msg)
	if NormalizeContent(msg).GetConversation() != "core" {
		t.Fatal("three wrappers")
	}
	empty := wrap("ephemeral", nil)
	if NormalizeContent(empty) != nil {
		t.Fatal("empty inner")
	}
}

func TestOnlySenderKey(t *testing.T) {
	t.Parallel()
	key := &waE2E.SenderKeyDistributionMessage{GroupID: proto.String("1@g.us")}
	newer := &waE2E.Message{SenderKeyDistributionMessage: key}
	newer.ProtoReflect().SetUnknown(protowire.AppendVarint(protowire.AppendTag(nil, 19000, protowire.VarintType), 1))
	for name, c := range map[string]struct {
		msg  *waE2E.Message
		want bool
	}{
		"nothing":               {nil, false},
		"empty":                 {&waE2E.Message{}, false},
		"only context":          {&waE2E.Message{MessageContextInfo: &waE2E.MessageContextInfo{}}, false},
		"key":                   {&waE2E.Message{SenderKeyDistributionMessage: key}, true},
		"key and context":       {&waE2E.Message{SenderKeyDistributionMessage: key, MessageContextInfo: &waE2E.MessageContextInfo{}}, true},
		"fast ratchet key":      {&waE2E.Message{FastRatchetKeySenderKeyDistributionMessage: key}, true},
		"key and text":          {&waE2E.Message{SenderKeyDistributionMessage: key, Conversation: proto.String("oi")}, false},
		"key and unknown field": {newer, false},
	} {
		if got := OnlySenderKey(c.msg); got != c.want {
			t.Errorf("%s: %v", name, got)
		}
	}
}
