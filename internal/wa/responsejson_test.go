package wa

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"github.com/google/go-cmp/cmp"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"google.golang.org/protobuf/proto"
)

func TestSendResponseJSONText(t *testing.T) {
	// SERVER_ACK is set so copying Info.Status would not yield PENDING.
	status := waWeb.WebMessageInfo_SERVER_ACK
	env := &normalize.Envelope{Info: &waWeb.WebMessageInfo{
		Key: &waCommon.MessageKey{
			RemoteJID: proto.String("5511999999999@s.whatsapp.net"),
			FromMe:    proto.Bool(true),
			ID:        proto.String("3EB0TEXT1"),
		},
		Message: &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
			Text: proto.String("Olá"),
		}},
		MessageTimestamp: proto.Uint64(1764633600),
		Status:           &status,
	}}
	got := mustSendResponse(t, env)
	want := map[string]any{}
	if err := json.Unmarshal([]byte(textResponseJSON), &want); err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("text: %s", diff)
	}
	if _, ok := got["participant"]; ok {
		t.Fatal("participant present")
	}
	key := got["key"].(map[string]any)
	if _, ok := key["participant"]; ok {
		t.Fatal("key participant present")
	}
}

func TestSendResponseJSONGroup(t *testing.T) {
	env := &normalize.Envelope{Info: &waWeb.WebMessageInfo{
		Key: &waCommon.MessageKey{
			RemoteJID:   proto.String("120363000@g.us"),
			FromMe:      proto.Bool(true),
			ID:          proto.String("3EB0GROUP"),
			Participant: proto.String("5511777777777@s.whatsapp.net"),
		},
		Participant:      proto.String("5511888888888@s.whatsapp.net"),
		MessageTimestamp: proto.Uint64(1764633601),
		Message:          &waE2E.Message{Conversation: proto.String("grupo")},
	}}
	got := mustSendResponse(t, env)
	if got["participant"] != "5511888888888@s.whatsapp.net" {
		t.Fatalf("participant %v", got["participant"])
	}
	if got["messageTimestamp"] != "1764633601" || got["status"] != "PENDING" {
		t.Fatalf("meta %v %v", got["messageTimestamp"], got["status"])
	}
	key := got["key"].(map[string]any)
	if key["remoteJid"] != "120363000@g.us" || key["fromMe"] != true || key["id"] != "3EB0GROUP" {
		t.Fatalf("key %v", key)
	}
	if key["participant"] != "5511777777777@s.whatsapp.net" {
		t.Fatalf("key participant %v", key["participant"])
	}
	message := got["message"].(map[string]any)
	if message["conversation"] != "grupo" {
		t.Fatalf("message %v", message)
	}
}

func TestSendResponseJSONImageNames(t *testing.T) {
	thumb := []byte{0xff, 0xd8, 0xff, 0xd9}
	sum := []byte{0x01, 0x02, 0x03, 0x04}
	env := &normalize.Envelope{Info: &waWeb.WebMessageInfo{
		Key: &waCommon.MessageKey{
			RemoteJID: proto.String("5511999999999@s.whatsapp.net"),
			FromMe:    proto.Bool(true),
			ID:        proto.String("3EB0IMG"),
		},
		MessageTimestamp: proto.Uint64(1764633602),
		Message: &waE2E.Message{ImageMessage: &waE2E.ImageMessage{
			URL:               proto.String("https://example.invalid/a.jpg"),
			JPEGThumbnail:     thumb,
			FileSHA256:        sum,
			FileLength:        proto.Uint64(9007199254740993),
			MediaKeyTimestamp: proto.Int64(1764633600123),
			Width:             proto.Uint32(32),
			ContextInfo: &waE2E.ContextInfo{
				StanzaID:     proto.String("q1"),
				RemoteJID:    proto.String("120363000@g.us"),
				MentionedJID: []string{"5511222222222@s.whatsapp.net"},
			},
		}},
	}}
	got := mustSendResponse(t, env)
	message := got["message"].(map[string]any)
	image, ok := message["imageMessage"].(map[string]any)
	if !ok {
		t.Fatalf("image %T", message["imageMessage"])
	}
	want := map[string]any{
		"url":               "https://example.invalid/a.jpg",
		"jpegThumbnail":     base64.StdEncoding.EncodeToString(thumb),
		"fileSha256":        base64.StdEncoding.EncodeToString(sum),
		"fileLength":        "9007199254740993",
		"mediaKeyTimestamp": "1764633600123",
		"width":             float64(32),
		"contextInfo": map[string]any{
			"stanzaId":     "q1",
			"remoteJid":    "120363000@g.us",
			"mentionedJid": []any{"5511222222222@s.whatsapp.net"},
		},
	}
	if diff := cmp.Diff(want, image); diff != "" {
		t.Fatalf("image: %s", diff)
	}
}

func TestSendResponseJSONNilMessage(t *testing.T) {
	withKey := &normalize.Envelope{Info: &waWeb.WebMessageInfo{
		Key: &waCommon.MessageKey{
			RemoteJID: proto.String("5511999999999@s.whatsapp.net"),
			FromMe:    proto.Bool(true),
			ID:        proto.String("3EB0NIL"),
		},
		MessageTimestamp: proto.Uint64(42),
	}}
	got := mustSendResponse(t, withKey)
	want := map[string]any{
		"key": map[string]any{
			"remoteJid": "5511999999999@s.whatsapp.net",
			"fromMe":    true,
			"id":        "3EB0NIL",
		},
		"message":          map[string]any{},
		"messageTimestamp": "42",
		"status":           "PENDING",
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("nil message: %s", diff)
	}

	empty := map[string]any{
		"key":              map[string]any{"remoteJid": "", "fromMe": false, "id": ""},
		"message":          map[string]any{},
		"messageTimestamp": "0",
		"status":           "PENDING",
	}
	envs := []*normalize.Envelope{nil, {}, {Info: &waWeb.WebMessageInfo{}}}
	for _, env := range envs {
		got = mustSendResponse(t, env)
		if diff := cmp.Diff(empty, got); diff != "" {
			t.Fatalf("empty: %s", diff)
		}
	}
}

func TestSendResponseJSONInvalidUTF8(t *testing.T) {
	env := &normalize.Envelope{Info: &waWeb.WebMessageInfo{
		Message: &waE2E.Message{Conversation: proto.String(string([]byte{0xff}))},
	}}
	got, err := SendResponseJSON(env)
	if err == nil || got != nil {
		t.Fatal("expected marshal error")
	}
	if !strings.Contains(err.Error(), "marshal response message") {
		t.Fatalf("wrap: %v", err)
	}
}

func mustSendResponse(t *testing.T, env *normalize.Envelope) map[string]any {
	t.Helper()
	got, err := SendResponseJSON(env)
	if err != nil {
		t.Fatalf("SendResponseJSON: %v", err)
	}
	return got
}

// textResponseJSON is the text fixture shape. encoding/json object order is not significant.
const textResponseJSON = `{"key":{"remoteJid":"5511999999999@s.whatsapp.net","fromMe":true,"id":"3EB0TEXT1"},"message":{"extendedTextMessage":{"text":"Olá"}},"messageTimestamp":"1764633600","status":"PENDING"}`
