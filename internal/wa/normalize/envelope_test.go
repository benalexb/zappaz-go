package normalize

import (
	"encoding/json"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

func TestEncodeRawRoundTripKeepsBinary(t *testing.T) {
	env := &Envelope{
		Info: &waWeb.WebMessageInfo{
			Key: &waCommon.MessageKey{
				RemoteJID: proto.String("5511999999999@s.whatsapp.net"),
				FromMe:    proto.Bool(false),
				ID:        proto.String("ABC"),
			},
			Message:         &waE2E.Message{Conversation: proto.String("oi")},
			FutureproofData: []byte{0, 255, 10},
		},
		RemoteJIDAlt:   "123@lid",
		AddressingMode: "pn",
	}
	raw, err := EncodeRaw(env)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if doc["v"] != float64(1) {
		t.Fatalf("v %v", doc["v"])
	}
	key := doc["key"].(map[string]any)
	if _, ok := key["participant"]; ok {
		t.Fatal("empty participant stored")
	}
	if key["fromMe"] != false {
		t.Fatalf("fromMe %v", key["fromMe"])
	}
	got, err := DecodeRaw(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got.Key().ID != "ABC" || got.Key().RemoteJIDAlt != "123@lid" || got.Key().AddressingMode != "pn" || got.Key().FromMe {
		t.Fatalf("key %+v", got.Key())
	}
	if got.Info.GetMessage().GetConversation() != "oi" {
		t.Fatal(got.Info.GetMessage())
	}
	if string(got.Info.FutureproofData) != string([]byte{0, 255, 10}) {
		t.Fatalf("bytes %v", got.Info.FutureproofData)
	}
}

func TestEncodeRawTombstoneOmitsProto(t *testing.T) {
	env := &Envelope{Info: &waWeb.WebMessageInfo{Key: &waCommon.MessageKey{
		RemoteJID: proto.String("5511999999999@s.whatsapp.net"),
		ID:        proto.String("ABC"),
		FromMe:    proto.Bool(true),
	}}}
	raw, err := EncodeRaw(env)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if _, ok := doc["proto"]; ok {
		t.Fatal("tombstone stored proto")
	}
	got, err := DecodeRaw(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got.Info == nil || got.Info.Message != nil || !got.Key().FromMe || got.Key().ID != "ABC" {
		t.Fatalf("decoded %+v", got.Key())
	}
}

func TestEncodeRawNilIsEmptyObject(t *testing.T) {
	raw, err := EncodeRaw(nil)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "{}" {
		t.Fatal(string(raw))
	}
	got, err := DecodeRaw(raw)
	if err != nil {
		t.Fatal(err)
	}
	if got.Info != nil || got.Key() != (Key{}) {
		t.Fatalf("%+v", got)
	}
	if _, err := DecodeRaw(json.RawMessage("{")); err == nil {
		t.Fatal("bad json accepted")
	}
	if _, err := DecodeRaw(json.RawMessage(`{"v":1,"proto":"!!!"}`)); err == nil {
		t.Fatal("bad proto accepted")
	}
}

func TestFromLiveMapsKeyAndUnwrapsDeviceSent(t *testing.T) {
	when := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	inner := &waE2E.Message{Conversation: proto.String("oi")}
	evt := &events.Message{
		Info: types.MessageInfo{
			MessageSource: types.MessageSource{
				Chat:           types.JID{User: "5511999999999", Server: types.DefaultUserServer, Device: 4},
				Sender:         types.JID{User: "5511888888888", Server: types.DefaultUserServer},
				IsFromMe:       false,
				SenderAlt:      types.JID{User: "999", Server: types.HiddenUserServer, Device: 2},
				AddressingMode: types.AddressingModePN,
			},
			ID:        "MID",
			PushName:  "Ana",
			Timestamp: when,
		},
		RawMessage: &waE2E.Message{DeviceSentMessage: &waE2E.DeviceSentMessage{Message: inner}},
		Message:    inner,
	}
	env := FromLive(evt)
	if env.Info.GetMessage().GetConversation() != "oi" {
		t.Fatal("device sent wrapper kept")
	}
	if env.Key().RemoteJID != "5511999999999@s.whatsapp.net" {
		t.Fatal(env.Key().RemoteJID)
	}
	if env.Key().RemoteJIDAlt != "999@lid" || env.Key().Participant != "" || env.Key().AddressingMode != "pn" {
		t.Fatalf("%+v", env.Key())
	}
	if env.Info.GetPushName() != "Ana" || env.Info.GetMessageTimestamp() != uint64(when.Unix()) {
		t.Fatalf("meta %s %d", env.Info.GetPushName(), env.Info.GetMessageTimestamp())
	}

	evt.Info.IsFromMe = true
	evt.Info.SenderAlt = types.JID{}
	evt.Info.RecipientAlt = types.JID{User: "777", Server: types.HiddenUserServer}
	evt.Info.PushName = ""
	env = FromLive(evt)
	if env.Key().RemoteJIDAlt != "777@lid" || env.Info.PushName != nil {
		t.Fatalf("from me alt %s push %v", env.Key().RemoteJIDAlt, env.Info.PushName)
	}

	evt.Info.IsGroup = true
	evt.Info.IsFromMe = false
	evt.Info.Sender = types.JID{User: "5511888888888", Server: types.DefaultUserServer, Device: 3}
	evt.Info.SenderAlt = types.JID{User: "42", Server: types.HiddenUserServer}
	env = FromLive(evt)
	if env.Key().Participant != "5511888888888@s.whatsapp.net" || env.Key().ParticipantAlt != "42@lid" || env.Key().RemoteJIDAlt != "" {
		t.Fatalf("group %+v", env.Key())
	}
}

func TestFromLivePrefersSourceWebMessage(t *testing.T) {
	source := &waWeb.WebMessageInfo{
		Key:     &waCommon.MessageKey{ID: proto.String("SRC")},
		Message: &waE2E.Message{Conversation: proto.String("stored")},
	}
	evt := &events.Message{
		Info: types.MessageInfo{MessageSource: types.MessageSource{
			Chat:      types.JID{User: "1", Server: types.DefaultUserServer},
			SenderAlt: types.JID{User: "9", Server: types.HiddenUserServer},
		}},
		SourceWebMsg: source,
		RawMessage:   &waE2E.Message{Conversation: proto.String("raw")},
	}
	env := FromLive(evt)
	if env.Info != source || env.Info.GetMessage().GetConversation() != "stored" || env.RemoteJIDAlt != "9@lid" {
		t.Fatalf("%+v", env)
	}
	if FromLive(nil) != nil {
		t.Fatal("nil event")
	}
}

func TestKeyDropsTheDeviceOfAResentGroupMessage(t *testing.T) {
	env := FromLive(&events.Message{
		Info: types.MessageInfo{MessageSource: types.MessageSource{
			Chat:    types.JID{User: "1", Server: types.GroupServer},
			IsGroup: true,
		}},
		SourceWebMsg: &waWeb.WebMessageInfo{Key: &waCommon.MessageKey{
			RemoteJID:   proto.String("1@g.us"),
			ID:          proto.String("SRC"),
			Participant: proto.String("1001:7@lid"),
		}},
	})
	if got := env.Key().Participant; got != "1001@lid" {
		t.Fatalf("participant %q", got)
	}
}

func TestFromHistoryPicksAltByChatServer(t *testing.T) {
	conv := &waHistorySync.Conversation{PnJID: proto.String("5511@s.whatsapp.net"), LidJID: proto.String("5@lid")}
	lid := FromHistory(&waWeb.WebMessageInfo{Key: &waCommon.MessageKey{RemoteJID: proto.String("5@lid")}}, conv)
	if lid.RemoteJIDAlt != "5511@s.whatsapp.net" {
		t.Fatal(lid.RemoteJIDAlt)
	}
	phone := FromHistory(&waWeb.WebMessageInfo{Key: &waCommon.MessageKey{RemoteJID: proto.String("5511@s.whatsapp.net")}}, conv)
	if phone.RemoteJIDAlt != "5@lid" {
		t.Fatal(phone.RemoteJIDAlt)
	}
	group := FromHistory(&waWeb.WebMessageInfo{Key: &waCommon.MessageKey{RemoteJID: proto.String("1@g.us")}}, conv)
	if group.RemoteJIDAlt != "" {
		t.Fatal(group.RemoteJIDAlt)
	}
}
