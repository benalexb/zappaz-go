package waapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/benalexb/zappaz-go/internal/outbound"
	"github.com/benalexb/zappaz-go/internal/wa"
	"github.com/benalexb/zappaz-go/internal/wa/jidutil"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

// MediaLimits is the schema ceiling the HTTP layer copies from config.
// MaxBase64Chars is that budget. Do not derive it from MaxFileBytes.
// MaxMB is the number printed in 413 messages by the media decoder.
// AllowUpload lets source be media.UploadSource and an id. Only MCP sets it, with a decoder that knows the uploads.
type MediaLimits struct {
	MaxBase64Chars int64
	MaxFileBytes   int64
	MaxMB          int
	AllowUpload    bool
}

// DecodeFunc loads a media source without this package fetching it.
// The production function is outbound.DecodeMediaSource.
type DecodeFunc func(ctx context.Context, source, fileName string) ([]byte, string, error)

// GeocodeFunc resolves an address. The production function is outbound.Geocode.
type GeocodeFunc func(ctx context.Context, address string) (float64, float64, error)

// Sender is the WhatsApp engine send path.
type Sender interface {
	Send(ctx context.Context, sessionID string, req wa.SendRequest) (*wa.SendResult, error)
}

var (
	_ Sender             = (*wa.Engine)(nil)
	_ chat.MessageEditor = (*wa.Engine)(nil)
)

// MessageStore is the chat lookup edit and delete use. *chat.Store implements it.
type MessageStore interface {
	FindRawMessage(ctx context.Context, sessionID, waID, chatJID string) (*chat.RawMessage, error)
	EditMessage(ctx context.Context, sessionID, conversationID, recordID string, edit chat.MessageEdit, editor chat.MessageEditor) (chat.MessageDTO, error)
	ReactToMessage(ctx context.Context, sessionID, conversationID, recordID, emoji string, editor chat.MessageEditor) (chat.MessageDTO, error)
	DeleteMessageForEveryone(ctx context.Context, sessionID, messageID string, editor chat.MessageEditor) chat.APIDeleteResult
}

// SendText signs the text and sends an extendedTextMessage. linkPreview defaults to true.
// sign is the session default. limits is unused: text has no media ceiling.
func SendText(ctx context.Context, sessionID string, body map[string]any, sender Sender, sign chat.SignatureConfig, limits MediaLimits) (*wa.SendResult, error) {
	in, err := parseText(body)
	if err != nil {
		return nil, err
	}
	to, err := resolveJID(in.Number)
	if err != nil {
		return nil, err
	}
	mentions, err := chat.ResolveMentions(in.Mentions)
	if err != nil {
		return nil, err
	}
	signed, err := chat.SignText(in.Message, sign, in.Sign, in.Name)
	if err != nil {
		return nil, err
	}
	content := &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
		Text:        proto.String(signed),
		ContextInfo: wa.MentionContext(mentions),
	}}
	return deliver(ctx, sessionID, sender, to, content, "text", in.Quoted, in.Delay, types.ChatPresenceMediaText, in.LinkPreview)
}

// SendImage sends an image. sign is unused: media is not signed. decode and up may be nil.
// A nil decode uses outbound.DecodeMediaSource. A nil uploader is a 500.
func SendImage(ctx context.Context, sessionID string, body map[string]any, sender Sender, sign chat.SignatureConfig, limits MediaLimits, decode DecodeFunc, up wa.MediaUploader) (*wa.SendResult, error) {
	in, err := parseImage(body, limits)
	if err != nil {
		return nil, err
	}
	return sendMedia(ctx, sessionID, sender, in, "image", decode, up)
}

// SendVideo sends a video. gifPlayback defaults to false.
func SendVideo(ctx context.Context, sessionID string, body map[string]any, sender Sender, sign chat.SignatureConfig, limits MediaLimits, decode DecodeFunc, up wa.MediaUploader) (*wa.SendResult, error) {
	in, err := parseVideo(body, limits)
	if err != nil {
		return nil, err
	}
	return sendMedia(ctx, sessionID, sender, in, "video", decode, up)
}

// SendAudio sends audio. The caption is validated and ignored. asVoiceNote sets PTT.
func SendAudio(ctx context.Context, sessionID string, body map[string]any, sender Sender, sign chat.SignatureConfig, limits MediaLimits, decode DecodeFunc, up wa.MediaUploader) (*wa.SendResult, error) {
	in, err := parseAudio(body, limits)
	if err != nil {
		return nil, err
	}
	in.Caption = ""
	return sendMedia(ctx, sessionID, sender, in, "audio", decode, up)
}

// SendDocument sends a document. The displayed name is wa.FileName.
func SendDocument(ctx context.Context, sessionID string, body map[string]any, sender Sender, sign chat.SignatureConfig, limits MediaLimits, decode DecodeFunc, up wa.MediaUploader) (*wa.SendResult, error) {
	in, err := parseImage(body, limits)
	if err != nil {
		return nil, err
	}
	return sendMedia(ctx, sessionID, sender, in, "document", decode, up)
}

// SendContact sends one contact card built by wa.BuildVCard. sign and limits are unused.
func SendContact(ctx context.Context, sessionID string, body map[string]any, sender Sender, sign chat.SignatureConfig, limits MediaLimits) (*wa.SendResult, error) {
	in, err := parseContact(body)
	if err != nil {
		return nil, err
	}
	to, err := resolveJID(in.Number)
	if err != nil {
		return nil, err
	}
	mentions, err := chat.ResolveMentions(in.Mentions)
	if err != nil {
		return nil, err
	}
	vcard, display, err := wa.BuildVCard(wa.VCardContact{
		FirstName:    in.Contact.FirstName,
		LastName:     in.Contact.LastName,
		PhoneNumber:  in.Contact.PhoneNumber,
		DisplayName:  in.Contact.DisplayName,
		Organization: in.Contact.Organization,
		URL:          in.Contact.URL,
		Email:        in.Contact.Email,
	})
	if err != nil {
		return nil, asRequestError(err)
	}
	content := &waE2E.Message{ContactMessage: &waE2E.ContactMessage{
		DisplayName: proto.String(display),
		Vcard:       proto.String(vcard),
		ContextInfo: wa.MentionContext(mentions),
	}}
	return deliver(ctx, sessionID, sender, to, content, "contact", "", in.Delay, types.ChatPresenceMediaText, false)
}

// SendLocation sends a pin. Falsy coordinates with an empty address are 400.
// A geocode error still sends, without coordinates. geo nil uses outbound.Geocode.
// sign and limits are unused.
func SendLocation(ctx context.Context, sessionID string, body map[string]any, sender Sender, sign chat.SignatureConfig, limits MediaLimits, geo GeocodeFunc) (*wa.SendResult, error) {
	in, err := parseLocation(body)
	if err != nil {
		return nil, err
	}
	to, err := resolveJID(in.Number)
	if err != nil {
		return nil, err
	}
	mentions, err := chat.ResolveMentions(in.Mentions)
	if err != nil {
		return nil, err
	}
	lat, lon := in.Latitude, in.Longitude
	if !coordsReal(lat, lon) {
		if in.Address == "" {
			return nil, apperr.BadRequest("At least one of address or coordinates is required")
		}
		if geo == nil {
			geo = outbound.Geocode
		}
		gotLat, gotLon, geoErr := geo(ctx, in.Address)
		// ErrNoResult and every other lookup failure send the pin with no coordinates.
		// The address stays out of the log: the error text can contain it.
		if geoErr != nil {
			slog.Warn("Error fetching location from address")
			lat, lon = nil, nil
		} else {
			lat = &gotLat
			lon = &gotLon
		}
	}
	pin := locationMessage(lat, lon, in)
	pin.ContextInfo = wa.MentionContext(mentions)
	content := &waE2E.Message{LocationMessage: pin}
	return deliver(ctx, sessionID, sender, to, content, "location", "", in.Delay, types.ChatPresenceMediaText, false)
}

// EditMessage edits by WhatsApp id. None is 404. Two matches is the store's 409.
func EditMessage(ctx context.Context, sessionID, messageID string, body map[string]any, sender Sender, store MessageStore) (chat.MessageDTO, error) {
	edit, err := chat.ParseEditMessage(body)
	if err != nil {
		return chat.MessageDTO{}, err
	}
	if store == nil {
		return chat.MessageDTO{}, internalErr(errors.New("message store is not configured"))
	}
	editor, err := asEditor(sender)
	if err != nil {
		return chat.MessageDTO{}, err
	}
	raw, err := store.FindRawMessage(ctx, sessionID, messageID, "")
	if err != nil {
		return chat.MessageDTO{}, err
	}
	if raw == nil {
		return chat.MessageDTO{}, apperr.New(http.StatusNotFound, apperr.CodeMessageNotFound, "Message not found")
	}
	return store.EditMessage(ctx, sessionID, raw.ConversationID, raw.ID, edit, editor)
}

// ReactToMessage reacts by WhatsApp id. None is 404. Two matches is the store's 409.
func ReactToMessage(ctx context.Context, sessionID, messageID string, body map[string]any, sender Sender, store MessageStore) (chat.MessageDTO, error) {
	emoji, err := chat.ParseReaction(body)
	if err != nil {
		return chat.MessageDTO{}, err
	}
	if store == nil {
		return chat.MessageDTO{}, internalErr(errors.New("message store is not configured"))
	}
	editor, err := asEditor(sender)
	if err != nil {
		return chat.MessageDTO{}, err
	}
	raw, err := store.FindRawMessage(ctx, sessionID, messageID, "")
	if err != nil {
		return chat.MessageDTO{}, err
	}
	if raw == nil {
		return chat.MessageDTO{}, apperr.New(http.StatusNotFound, apperr.CodeMessageNotFound, "Message not found")
	}
	return store.ReactToMessage(ctx, sessionID, raw.ConversationID, raw.ID, emoji, editor)
}

// DeleteMessage revokes by WhatsApp id. The store turns a miss into a nil Deleted with the reason in Err.
// The error result is only for a handler without a store or an editor.
func DeleteMessage(ctx context.Context, sessionID, messageID string, sender Sender, store MessageStore) (chat.APIDeleteResult, error) {
	if store == nil {
		return chat.APIDeleteResult{}, internalErr(errors.New("message store is not configured"))
	}
	editor, err := asEditor(sender)
	if err != nil {
		return chat.APIDeleteResult{}, err
	}
	return store.DeleteMessageForEveryone(ctx, sessionID, messageID, editor), nil
}

func sendMedia(ctx context.Context, sessionID string, sender Sender, in mediaInput, kind string, decode DecodeFunc, up wa.MediaUploader) (*wa.SendResult, error) {
	to, err := resolveJID(in.Number)
	if err != nil {
		return nil, err
	}
	mentions, err := chat.ResolveMentions(in.Mentions)
	if err != nil {
		return nil, err
	}
	if decode == nil {
		decode = outbound.DecodeMediaSource
	}
	if up == nil {
		return nil, internalErr(errors.New("media uploader is not configured"))
	}
	data, mimeType, err := decode(ctx, in.Source, in.FileName)
	if err != nil {
		return nil, asRequestError(err)
	}
	media := wa.MediaInput{Kind: kind, Data: data, Mimetype: mimeType, Caption: in.Caption, Mentions: mentions, GifPlayback: in.GIF, PTT: in.Voice}
	if kind == "document" {
		media.FileName = wa.FileName(in.FileName, mimeType)
	}
	content, err := wa.BuildMedia(ctx, up, media)
	if err != nil {
		return nil, asRequestError(err)
	}
	presence := types.ChatPresenceMediaText
	if kind == "audio" {
		presence = types.ChatPresenceMediaAudio
	}
	return deliver(ctx, sessionID, sender, to, content, kind, "", in.Delay, presence, false)
}

func deliver(ctx context.Context, sessionID string, sender Sender, to types.JID, content *waE2E.Message, kind, quoted string, delay int, presence types.ChatPresenceMedia, preview bool) (*wa.SendResult, error) {
	if sender == nil {
		return nil, internalErr(errors.New("sender is not configured"))
	}
	result, err := sender.Send(ctx, sessionID, wa.SendRequest{
		To:              to,
		Content:         content,
		Type:            wa.MessageType(kind),
		QuotedID:        quoted,
		DelayMS:         delay,
		Presence:        presence,
		AutoLinkPreview: preview,
	})
	if err != nil {
		return nil, asRequestError(err)
	}
	return result, nil
}

func locationMessage(lat, lon *float64, in locationInput) *waE2E.LocationMessage {
	msg := &waE2E.LocationMessage{}
	if lat != nil {
		msg.DegreesLatitude = proto.Float64(*lat)
	}
	if lon != nil {
		msg.DegreesLongitude = proto.Float64(*lon)
	}
	if in.Name != "" {
		msg.Name = proto.String(in.Name)
	}
	if in.Address != "" {
		msg.Address = proto.String(in.Address)
	}
	if in.URL != "" {
		msg.URL = proto.String(in.URL)
	}
	if in.Comment != "" {
		msg.Comment = proto.String(in.Comment)
	}
	return msg
}

func coordsReal(lat, lon *float64) bool {
	if lat != nil && *lat != 0 {
		return true
	}
	return lon != nil && *lon != 0
}

func resolveJID(number string) (types.JID, error) {
	parsed, err := types.ParseJID(jidutil.CreateJID(number))
	if err != nil {
		return types.JID{}, apperr.BadRequest("Invalid JID")
	}
	return parsed, nil
}

func asEditor(sender Sender) (chat.MessageEditor, error) {
	editor, ok := sender.(chat.MessageEditor)
	if !ok || editor == nil {
		return nil, internalErr(errors.New("message editor is not configured"))
	}
	return editor, nil
}

func asRequestError(err error) error {
	if err == nil {
		return nil
	}
	var app *apperr.Error
	if errors.As(err, &app) {
		return err
	}
	if clientInput(err) {
		return apperr.BadRequest(err.Error())
	}
	return internalErr(err)
}

func clientInput(err error) bool {
	switch err.Error() {
	case "Invalid JID",
		"At least one of address or coordinates is required",
		"Invalid media source, must be a URL or base64 string",
		"Could not determine mimetype from the provided source",
		"Could not fetch file from URL",
		"Contact must have a phone-number WhatsApp JID",
		"Contact URL must not contain line breaks",
		"Expected base64 media or a permitted HTTP/HTTPS URL":
		return true
	default:
		return false
	}
}

func internalErr(err error) error {
	out := apperr.New(http.StatusInternalServerError, apperr.CodeInternalServerError, "Internal server error")
	out.Cause = err
	return out
}

// deletedJSON is null when WhatsApp did not confirm the revoke.
// A confirmed revoke is the Baileys JSON of Deleted.Envelope.
// A row without that envelope still reports the message id.
func deletedJSON(msg *chat.APIDeletedMessage) (any, error) {
	if msg == nil {
		return nil, nil
	}
	if msg.Envelope != nil {
		return wa.SendResponseJSON(msg.Envelope)
	}
	return map[string]any{"messageId": msg.MessageID}, nil
}
