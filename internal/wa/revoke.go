package wa

import (
	"time"

	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

// targetKey names a stored message. Participant is omitted when empty, so a private one stays a bare key.
func targetKey(key normalize.Key) *waCommon.MessageKey {
	msgKey := &waCommon.MessageKey{
		RemoteJID: proto.String(key.RemoteJID),
		FromMe:    proto.Bool(key.FromMe),
		ID:        proto.String(key.ID),
	}
	if key.Participant != "" {
		msgKey.Participant = proto.String(key.Participant)
	}
	return msgKey
}

// BuildRevoke builds a delete-for-everyone message from the stored key.
// With a participant, a group admin can name someone else's message.
func BuildRevoke(key normalize.Key) *waE2E.Message {
	return &waE2E.Message{
		ProtocolMessage: &waE2E.ProtocolMessage{
			Type: waE2E.ProtocolMessage_REVOKE.Enum(),
			Key:  targetKey(key),
		},
	}
}

// BuildReaction builds a reaction to the message that key names.
func BuildReaction(key normalize.Key, emoji string, at time.Time) *waE2E.Message {
	return &waE2E.Message{ReactionMessage: &waE2E.ReactionMessage{
		Key:               targetKey(key),
		Text:              proto.String(emoji),
		SenderTimestampMS: proto.Int64(at.UnixMilli()),
	}}
}

// BuildEditContent is the inner text whatsmeow's Client.BuildEdit wraps.
// BuildEdit needs a live client and stamps time.Now, so this stops at the content.
func BuildEditContent(text string, mentions []string) *waE2E.Message {
	return &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
		Text:        proto.String(text),
		ContextInfo: MentionContext(mentions),
	}}
}
