package normalize

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/jpeg"
	"net/url"
	"strings"

	"github.com/benalexb/zappaz-go/internal/jsutil"
	"github.com/benalexb/zappaz-go/internal/limits"
	"go.mau.fi/whatsmeow/proto/waE2E"
)

const (
	maxThumbnailBytes = 262144
	maxThumbnailPixel = 16777216
)

// LinkPreview is metadata WhatsApp attached to a link. Nothing is fetched.
type LinkPreview struct {
	URL         string     `json:"url"`
	Title       *string    `json:"title"`
	Description *string    `json:"description"`
	Thumbnail   *Thumbnail `json:"thumbnail"`
}

// ExtractChatThumbnail validates a JPEG preview. Any failure, including a full
// media semaphore, returns nil so ingestion continues.
func ExtractChatThumbnail(raw []byte) (thumb *Thumbnail) {
	defer func() {
		if recover() != nil {
			thumb = nil
		}
	}()
	if len(raw) == 0 || len(raw) > maxThumbnailBytes {
		return nil
	}
	release, ok := limits.TryMedia()
	if !ok {
		return nil
	}
	defer release()
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || format != "jpeg" || cfg.Width < 1 || cfg.Height < 1 {
		return nil
	}
	if int64(cfg.Width)*int64(cfg.Height) > maxThumbnailPixel {
		return nil
	}
	if _, err := jpeg.Decode(bytes.NewReader(raw)); err != nil {
		return nil
	}
	return &Thumbnail{
		MimeType: "image/jpeg",
		Base64:   base64.StdEncoding.EncodeToString(raw),
		Width:    cfg.Width,
		Height:   cfg.Height,
	}
}

// ExtractMessageThumbnail reads the first media thumbnail. A sticker has none.
func ExtractMessageThumbnail(m *waE2E.Message) *Thumbnail {
	if m == nil {
		return nil
	}
	switch {
	case m.ImageMessage != nil:
		return ExtractChatThumbnail(m.ImageMessage.GetJPEGThumbnail())
	case m.VideoMessage != nil:
		return ExtractChatThumbnail(m.VideoMessage.GetJPEGThumbnail())
	case m.DocumentMessage != nil:
		return ExtractChatThumbnail(m.DocumentMessage.GetJPEGThumbnail())
	case m.StickerMessage != nil:
		return nil
	case m.LocationMessage != nil:
		return ExtractChatThumbnail(m.LocationMessage.GetJPEGThumbnail())
	case m.LiveLocationMessage != nil:
		return ExtractChatThumbnail(m.LiveLocationMessage.GetJPEGThumbnail())
	default:
		return nil
	}
}

// ExtractReplyThumbnail reads the quoted message's thumbnail.
func ExtractReplyThumbnail(m *waE2E.Message) *Thumbnail {
	var quoted *waE2E.Message
	if ctx := MessageContext(m); ctx != nil {
		quoted = ctx.GetQuotedMessage()
	}
	return ExtractMessageThumbnail(InteractiveContent(NormalizeContent(quoted)))
}

// ExtractLinkPreview reads the extended-text preview WhatsApp already attached.
func ExtractLinkPreview(m *waE2E.Message) *LinkPreview {
	text := NormalizeContent(m).GetExtendedTextMessage()
	matched := jsutil.Trim(text.GetMatchedText())
	if matched == "" || !strings.Contains(text.GetText(), matched) {
		return nil
	}
	href, ok := previewHref(matched)
	if !ok {
		return nil
	}
	preview := &LinkPreview{
		URL:         href,
		Title:       trimmed(text.GetTitle(), 512),
		Description: trimmed(text.GetDescription(), 2048),
		Thumbnail:   ExtractChatThumbnail(text.GetJPEGThumbnail()),
	}
	if preview.Title == nil && preview.Description == nil && preview.Thumbnail == nil {
		return nil
	}
	return preview
}

// NormalizeWithThumbnails is Normalize plus the webhook JPEG previews.
func NormalizeWithThumbnails(sessionID string, env *Envelope, ownJID string) (*NormalizedMessage, error) {
	msg, err := Normalize(sessionID, env, ownJID)
	if err != nil || msg == nil {
		return msg, err
	}
	var raw *waE2E.Message
	if env != nil && env.Info != nil {
		raw = env.Info.Message
	}
	content := NormalizeContent(raw)
	if msg.Media != nil {
		if thumb := ExtractMessageThumbnail(InteractiveContent(content)); thumb != nil {
			msg.Media.Thumbnail = thumb
		}
	}
	if msg.ReplyTo != nil && msg.ReplyTo.Media != nil {
		if thumb := ExtractReplyThumbnail(content); thumb != nil {
			msg.ReplyTo.Media.Thumbnail = thumb
		}
	}
	if msg.GroupInvite != nil {
		msg.GroupInvite.Thumbnail = ExtractChatThumbnail(content.GetGroupInviteMessage().GetJPEGThumbnail())
	}
	return msg, nil
}

func trimmed(value string, limit int) *string {
	value = jsutil.Trim(value)
	if value == "" {
		return nil
	}
	value = jsutil.TruncateUTF16(value, limit)
	if value == "" {
		return nil
	}
	return &value
}

func previewHref(raw string) (string, bool) {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || parsed.User != nil {
		return "", false
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return "", false
	}
	parsed.Scheme = strings.ToLower(parsed.Scheme)
	parsed.Host = strings.ToLower(parsed.Host)
	if parsed.Path == "" {
		parsed.Path = "/"
	}
	return parsed.String(), true
}
