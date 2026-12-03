package wa

import (
	"encoding/json"
	"testing"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waMmsRetry"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"go.mau.fi/whatsmeow/util/gcmutil"
	"go.mau.fi/whatsmeow/util/hkdfutil"
	"google.golang.org/protobuf/proto"
)

func TestMediaRetryForward(t *testing.T) {
	const mediaKey = "0123456789abcdef0123456789abcdef"
	chat := types.NewJID("5511888000001", types.DefaultUserServer)
	sender := types.NewJID("5511888000002", types.GroupServer)
	env := &normalize.Envelope{Info: &waWeb.WebMessageInfo{Message: &waE2E.Message{ImageMessage: &waE2E.ImageMessage{
		MediaKey: []byte(mediaKey),
	}}}}
	cli := newFake(true)
	fwd := &eventForward{}
	sink := &recSink{raw: func(waID, chatJID string) (*normalize.Envelope, error) {
		if waID == "missing" {
			return nil, nil
		}
		if waID == "text" {
			return &normalize.Envelope{Info: &waWeb.WebMessageInfo{Message: &waE2E.Message{Conversation: proto.String("oi")}}}, nil
		}
		if waID == "ambiguous" {
			return nil, apperr.New(409, apperr.CodeAmbiguousMessageID, "AMBIGUOUS_MESSAGE_ID: specify the conversation")
		}
		if waID != "m1" || chatJID != chat.String() {
			t.Fatalf("lookup %s %s", waID, chatJID)
		}
		return env, nil
	}}
	eng := NewWith(Deps{
		Store: &memStore{rows: map[string]Row{
			"s": {ID: "s", UserID: "u", Enabled: true, Status: "close", DisplayName: "n", Config: Config{ClientConnectionName: "ZappaZ"}},
		}},
		Opener: &fakeOpener{cli: cli}, Sink: sink, Forward: fwd,
	})
	t.Cleanup(func() { eng.Stop(t.Context()) })
	if err := eng.Connect(t.Context(), "s"); err != nil {
		t.Fatal(err)
	}
	cipher, iv := retryCipher(t, "m1", []byte(mediaKey), "/v/path")
	if !cli.emit(&events.MediaRetry{
		MessageID: "m1", ChatID: chat, SenderID: sender, FromMe: true, Ciphertext: cipher, IV: iv,
	}) {
		t.Fatal("retry")
	}
	got := mediaPayload(t, fwd)
	if got.Key.ID != "m1" || got.Key.RemoteJID != chat.String() || !got.Key.FromMe || got.Key.Participant != sender.String() {
		t.Fatalf("%+v", got.Key)
	}
	if got.Error != nil || got.Media == nil || got.Media.DirectPath != "/v/path" {
		t.Fatalf("%+v", got)
	}
	if !cli.emit(&events.MediaRetry{MessageID: "missing", ChatID: chat}) {
		t.Fatal("missing")
	}
	got = mediaPayload(t, fwd)
	if got.Media != nil || got.Error == nil || got.Error.Code != 404 || got.Error.Message != "Message not found" {
		t.Fatalf("%+v", got)
	}
	if !cli.emit(&events.MediaRetry{MessageID: "text", ChatID: chat}) {
		t.Fatal("text")
	}
	got = mediaPayload(t, fwd)
	if got.Error == nil || got.Error.Code != 404 || got.Error.Message != "Media is no longer available" {
		t.Fatalf("%+v", got)
	}
	if !cli.emit(&events.MediaRetry{MessageID: "m1", ChatID: chat, Error: &events.MediaRetryError{Code: 2}}) {
		t.Fatal("phone error")
	}
	got = mediaPayload(t, fwd)
	if got.Media != nil || got.Error == nil || got.Error.Code != 404 || got.Error.Message != "Failed to re-upload media (2)" {
		t.Fatalf("%+v", got)
	}
	if !cli.emit(&events.MediaRetry{MessageID: "ambiguous", ChatID: chat}) {
		t.Fatal("ambiguous")
	}
	got = mediaPayload(t, fwd)
	if got.Error == nil || got.Error.Code != 409 || got.Error.Message != "AMBIGUOUS_MESSAGE_ID: specify the conversation" {
		t.Fatalf("%+v", got)
	}
	raw, err := json.Marshal(got)
	if err != nil || !json.Valid(raw) {
		t.Fatal(err, string(raw))
	}
}

func retryCipher(t *testing.T, id string, mediaKey []byte, path string) ([]byte, []byte) {
	t.Helper()
	result := waMmsRetry.MediaRetryNotification_SUCCESS
	plain, err := proto.Marshal(&waMmsRetry.MediaRetryNotification{DirectPath: proto.String(path), Result: result.Enum()})
	if err != nil {
		t.Fatal(err)
	}
	iv := []byte("0123456789ab")
	key := hkdfutil.SHA256(mediaKey, nil, []byte("WhatsApp Media Retry Notification"), 32)
	cipher, err := gcmutil.Encrypt(key, iv, plain, []byte(id))
	if err != nil {
		t.Fatal(err)
	}
	return cipher, iv
}

func mediaPayload(t *testing.T, fwd *eventForward) mediaUpdate {
	t.Helper()
	batch, ok := fwd.take(t, "messages.media-update").([]mediaUpdate)
	if !ok || len(batch) != 1 {
		t.Fatalf("%T", batch)
	}
	return batch[0]
}
