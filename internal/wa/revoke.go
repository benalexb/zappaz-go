package wa

import (
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

// BuildRevoke builds a delete-for-everyone message from the stored key.
// Participant is omitted when empty so a private revoke stays a bare key, while a group admin can still name someone else's message.
func BuildRevoke(key normalize.Key) *waE2E.Message {
	msgKey := &waCommon.MessageKey{
		RemoteJID: proto.String(key.RemoteJID),
		FromMe:    proto.Bool(key.FromMe),
		ID:        proto.String(key.ID),
	}
	if key.Participant != "" {
		msgKey.Participant = proto.String(key.Participant)
	}
	return &waE2E.Message{
		ProtocolMessage: &waE2E.ProtocolMessage{
			Type: waE2E.ProtocolMessage_REVOKE.Enum(),
			Key:  msgKey,
		},
	}
}

// BuildEditContent is the inner text whatsmeow's Client.BuildEdit wraps.
// BuildEdit needs a live client and stamps time.Now, so this stops at the content.
func BuildEditContent(text string, mentions []string) *waE2E.Message {
	content := &waE2E.ExtendedTextMessage{Text: proto.String(text)}
	if len(mentions) > 0 {
		content.ContextInfo = &waE2E.ContextInfo{MentionedJID: mentions}
	}
	return &waE2E.Message{ExtendedTextMessage: content}
}
