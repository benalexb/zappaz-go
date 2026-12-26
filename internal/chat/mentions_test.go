package chat

import (
	"slices"
	"testing"

	"github.com/benalexb/zappaz-go/internal/events"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

func TestStoredMentionsOfEveryKind(t *testing.T) {
	jids := []string{"5511977776666@s.whatsapp.net", "123456789@lid"}
	ctx := &waE2E.ContextInfo{MentionedJID: jids}
	store, _, sessionID := testStore(t)
	for kind, message := range map[string]*waE2E.Message{
		"text":     {ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("oi"), ContextInfo: ctx}},
		"image":    {ImageMessage: &waE2E.ImageMessage{Caption: proto.String("oi"), ContextInfo: ctx}},
		"video":    {VideoMessage: &waE2E.VideoMessage{Caption: proto.String("oi"), ContextInfo: ctx}},
		"audio":    {AudioMessage: &waE2E.AudioMessage{ContextInfo: ctx}},
		"document": {DocumentMessage: &waE2E.DocumentMessage{FileName: proto.String("a.pdf"), ContextInfo: ctx}},
		"contact":  {ContactMessage: &waE2E.ContactMessage{DisplayName: proto.String("Ana"), ContextInfo: ctx}},
		"location": {LocationMessage: &waE2E.LocationMessage{DegreesLatitude: proto.Float64(1), ContextInfo: ctx}},
	} {
		env := textEnv(phoneJID, "at-"+kind, "", true, 1700000000, "")
		env.Info.Message = message
		ref, err := store.StoreMessage(t.Context(), sessionID, env, events.SourceSend, "", "")
		if err != nil || ref == nil {
			t.Fatal(kind, ref, err)
		}
		got, err := store.GetAPIMessage(t.Context(), sessionID, "at-"+kind, APIMessageFilters{JID: phoneJID})
		if err != nil || got.ID != ref.ID || !slices.Equal(got.Mentions, jids) {
			t.Errorf("%s: mentions %v, %v", kind, got.Mentions, err)
		}
	}
}
