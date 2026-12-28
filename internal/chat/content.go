package chat

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/pgtext"
	"github.com/benalexb/zappaz-go/internal/wa/jidutil"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"google.golang.org/protobuf/proto"
)

const maxSafeInteger = 9007199254740991

var errUnstorableID = errors.New("a WhatsApp identifier has characters that PostgreSQL cannot store")

// storableKey reports whether PostgreSQL can store the message, the chat and the sender that key names.
func storableKey(key normalize.Key) bool {
	return pgtext.Valid(key.ID) && pgtext.Valid(key.RemoteJID) && pgtext.Valid(key.Participant)
}

// storableHints returns env without the hints that PostgreSQL refuses: the other JID of the chat or the sender, and the
// addressing mode. A history batch has one other JID for all messages of a chat, and they are complete without it.
func storableHints(env *normalize.Envelope) *normalize.Envelope {
	out := *env
	for _, hint := range []*string{&out.RemoteJIDAlt, &out.ParticipantAlt, &out.AddressingMode} {
		if !pgtext.Valid(*hint) {
			*hint = ""
		}
	}
	return &out
}

// namesMessage reports whether key can name a stored message. No message is stored under an ID that PostgreSQL refuses.
func namesMessage(key normalize.Key) bool {
	return key.ID != "" && key.RemoteJID != "" && pgtext.Valid(key.ID) && pgtext.Valid(key.RemoteJID)
}

// normalizeStored is Normalize with the text columns cleaned. marshalContent cleans the document. Neither changes the
// protobuf, which raw_content keeps as WhatsApp sent it: base64 can hold every byte.
func normalizeStored(sessionID string, env *normalize.Envelope, ownJID string) (*normalize.NormalizedMessage, error) {
	out, err := normalize.Normalize(sessionID, env, ownJID)
	if err != nil {
		return nil, err
	}
	out.Text = pgtext.CleanPtr(out.Text)
	out.Sender.Name = pgtext.CleanPtr(out.Sender.Name)
	if out.Media != nil {
		out.Media.MimeType = pgtext.CleanPtr(out.Media.MimeType)
		out.Media.FileName = pgtext.CleanPtr(out.Media.FileName)
	}
	if out.ReplyTo != nil && !pgtext.Valid(out.ReplyTo.ID) {
		out.ReplyTo.ID = "" // it names no stored message, and cleaned it could name another one
	}
	return out, nil
}

// storedContent is Normalize plus the §13.12 columns. Webhook thumbnails stay off this copy.
func storedContent(message *normalize.NormalizedMessage, protoMsg *waE2E.Message, preview *normalize.LinkPreview, fromMe *bool, live bool) (json.RawMessage, error) {
	encoded, err := json.Marshal(message)
	if err != nil {
		return nil, fmt.Errorf("encode stored content: %w", err)
	}
	doc := map[string]any{}
	if err := json.Unmarshal(encoded, &doc); err != nil {
		return nil, fmt.Errorf("encode stored content: %w", err)
	}
	doc["linkPreview"] = previewValue(preview)
	assignLocation(doc, message, protoMsg)
	doc["liveReceived"] = live && !message.FromMe
	if len(message.Reactions) > 0 {
		versions := map[string]any{}
		for _, reaction := range message.Reactions {
			versions[reaction.SenderJID] = stringOrNil(reaction.Timestamp)
		}
		doc["reactionVersions"] = versions
	}
	if message.ReplyTo != nil {
		reply, _ := doc["replyTo"].(map[string]any)
		if reply == nil {
			reply = map[string]any{}
		}
		reply["fromMe"] = stringOrNil(nil)
		if fromMe != nil {
			reply["fromMe"] = *fromMe
		}
		if message.ReplyTo.Media != nil {
			media, _ := reply["media"].(map[string]any)
			if media == nil {
				media = map[string]any{}
			}
			media["thumbnail"] = thumbValue(normalize.ExtractReplyThumbnail(protoMsg))
			reply["media"] = media
		}
		doc["replyTo"] = reply
	}
	if message.GroupInvite != nil {
		invite, _ := doc["groupInvite"].(map[string]any)
		if invite == nil {
			invite = map[string]any{}
		}
		invite["thumbnail"] = thumbValue(normalize.ExtractChatThumbnail(normalize.NormalizeContent(protoMsg).GetGroupInviteMessage().GetJPEGThumbnail()))
		doc["groupInvite"] = invite
	}
	return marshalContent(doc)
}

func assignLocation(doc map[string]any, message *normalize.NormalizedMessage, raw *waE2E.Message) {
	if message == nil || message.Location == nil {
		doc["location"] = nil
		return
	}
	loc, _ := doc["location"].(map[string]any)
	if loc == nil {
		loc = map[string]any{}
	}
	loc["thumbnail"] = thumbValue(normalize.ExtractMessageThumbnail(normalize.InteractiveContent(raw)))
	doc["location"] = loc
}

func previewValue(preview *normalize.LinkPreview) any {
	if preview == nil {
		return nil
	}
	return preview
}

func thumbValue(thumb *normalize.Thumbnail) any {
	if thumb == nil {
		return nil
	}
	return thumb
}

func stringOrNil(value *string) any {
	if value == nil {
		return nil
	}
	return *value
}

func replyFromMe(message *normalize.NormalizedMessage, env *normalize.Envelope, ownJID string) (*bool, error) {
	if message.ReplyTo == nil || message.ReplyTo.SenderID == nil {
		return nil, nil
	}
	sender := jidutil.NormalizedUser(*message.ReplyTo.SenderID)
	if sender == "" {
		return nil, nil
	}
	if ownJID != "" && sender == jidutil.NormalizedUser(ownJID) {
		value := true
		return &value, nil
	}
	ids, err := jidutil.MessageContactIdentifiers(jidutil.MessageKey{
		RemoteJID:      env.Key().RemoteJID,
		RemoteJIDAlt:   env.RemoteJIDAlt,
		AddressingMode: env.AddressingMode,
	})
	if err != nil {
		return nil, err
	}
	for _, id := range ids {
		if id != "" && jidutil.NormalizedUser(id) == sender {
			value := false
			return &value, nil
		}
	}
	return nil, nil
}

func contentObject(raw json.RawMessage) map[string]any {
	doc := map[string]any{}
	if len(raw) == 0 {
		return doc
	}
	if err := json.Unmarshal(raw, &doc); err != nil || doc == nil {
		return map[string]any{}
	}
	return doc
}

func marshalContent(doc map[string]any) (json.RawMessage, error) {
	out, err := json.Marshal(doc)
	if err != nil {
		return nil, fmt.Errorf("encode stored content: %w", err)
	}
	return pgtext.CleanJSON(out), nil
}

func editedContent(message *normalize.NormalizedMessage, protoMsg *waE2E.Message, preview *normalize.LinkPreview, previous map[string]any) (json.RawMessage, error) {
	encoded, err := json.Marshal(message)
	if err != nil {
		return nil, fmt.Errorf("encode edited content: %w", err)
	}
	doc := map[string]any{}
	if err := json.Unmarshal(encoded, &doc); err != nil {
		return nil, fmt.Errorf("encode edited content: %w", err)
	}
	if message.ReplyTo == nil {
		doc["replyTo"] = previous["replyTo"]
	}
	if ad, ok := previous["ad"]; ok && message.Ad == nil {
		doc["ad"] = ad // the edit does not repeat it
	}
	assignLocation(doc, message, protoMsg)
	doc["linkPreview"] = previewValue(preview)
	doc["reactions"] = orEmpty(previous["reactions"], []any{})
	doc["reactionVersions"] = orEmpty(previous["reactionVersions"], map[string]any{})
	doc["liveReceived"] = orEmpty(previous["liveReceived"], false)
	return marshalContent(doc)
}

func orEmpty(value, fallback any) any {
	if value == nil {
		return fallback
	}
	return value
}

func protoKey(key normalize.Key) *waCommon.MessageKey {
	out := &waCommon.MessageKey{FromMe: proto.Bool(key.FromMe)}
	if key.RemoteJID != "" {
		out.RemoteJID = &key.RemoteJID
	}
	if key.ID != "" {
		out.ID = &key.ID
	}
	if key.Participant != "" {
		out.Participant = &key.Participant
	}
	return out
}

func envelopeFor(key normalize.Key, message *waE2E.Message) *normalize.Envelope {
	return &normalize.Envelope{
		Info:           &waWeb.WebMessageInfo{Key: protoKey(key), Message: message},
		RemoteJIDAlt:   key.RemoteJIDAlt,
		ParticipantAlt: key.ParticipantAlt,
		AddressingMode: key.AddressingMode,
	}
}

func liveSource(source events.Source) events.Source {
	if source == "" {
		return events.SourceLive
	}
	return source
}

type mediaColumns struct {
	mime, fileName *string
	size, duration *float64
	width, height  *int32
	voice          bool
}

func mediaOf(content *waE2E.Message, message *normalize.NormalizedMessage) (mediaColumns, bool) {
	if content == nil || message.Media == nil {
		return mediaColumns{}, false
	}
	kind := content.ImageMessage != nil || content.VideoMessage != nil || content.AudioMessage != nil ||
		content.DocumentMessage != nil || content.StickerMessage != nil
	if !kind {
		return mediaColumns{}, false
	}
	cols := mediaColumns{
		mime:     message.Media.MimeType,
		fileName: message.Media.FileName,
		size:     finiteUint(message.Media.Size),
		duration: finiteUint32(message.Media.Duration),
		voice:    message.Media.Voice != nil && *message.Media.Voice,
	}
	width, height := mediaDimensions(content)
	cols.width = dimension(width)
	cols.height = dimension(height)
	return cols, true
}

func mediaDimensions(content *waE2E.Message) (*uint32, *uint32) {
	switch {
	case content.ImageMessage != nil:
		return content.ImageMessage.Width, content.ImageMessage.Height
	case content.VideoMessage != nil:
		return content.VideoMessage.Width, content.VideoMessage.Height
	case content.StickerMessage != nil:
		return content.StickerMessage.Width, content.StickerMessage.Height
	default:
		return nil, nil
	}
}

func finiteUint(value *uint64) *float64 {
	if value == nil || *value > maxSafeInteger {
		return nil
	}
	out := float64(*value)
	return &out
}

func finiteUint32(value *uint32) *float64 {
	if value == nil {
		return nil
	}
	out := float64(*value)
	return &out
}

func dimension(value *uint32) *int32 {
	if value == nil || *value == 0 || *value > 2147483647 {
		return nil
	}
	out := int32(*value)
	return &out
}
