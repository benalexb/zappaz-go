package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"strings"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/jsutil"
	"github.com/benalexb/zappaz-go/internal/media"
	"github.com/benalexb/zappaz-go/internal/validate"
	"github.com/benalexb/zappaz-go/internal/wa"
	"github.com/gabriel-vasile/mimetype"
	"github.com/jackc/pgx/v5"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

const sniffBytes = 3072

const (
	sendUncertain   = "Send result is uncertain; do not retry automatically"
	sendUnconfirmed = "Sent message could not be confirmed in storage"
	voiceNotAudio   = "voice is only valid for audio"
	textBlank       = "Text cannot be blank"
)

// Composer sends one chat message. Tests fake it, so this path does not open a socket.
// Connected is the live socket. Enabled stays in the database.
type Composer interface {
	Connected(sessionID string) bool
	Send(ctx context.Context, sessionID string, req wa.SendRequest) (*wa.SendResult, error)
	BuildMedia(ctx context.Context, sessionID string, in wa.MediaInput) (*waE2E.Message, error)
}

// SendTextInput is one strict text send after validation.
type SendTextInput struct {
	Text            string
	SignMessage     *bool
	SignatureName   *string
	Mentions        []string
	ReplyID         string
	ClientRequestID string
}

// SendMediaInput is one strict media send after validation. FileName is still the raw part name.
type SendMediaInput struct {
	File            []byte
	FileName        string
	Kind            string
	Caption         string
	Mentions        []string
	Voice           bool
	ReplyID         string
	ClientRequestID string
}

// ParseSendText reads SendTextSchema. Unknown keys are rejected.
func ParseSendText(data map[string]any) (SendTextInput, error) {
	if data == nil {
		data = map[string]any{}
	}
	sign, err := optionalBool(data, "signMessage")
	name, nameErr := optionalSignature(data)
	err = joinErr(err, nameErr)
	text, textErr := sendTextValue(data)
	err = joinErr(err, textErr)
	mentions, mentionsErr := optionalMentions(data)
	err = joinErr(err, mentionsErr)
	reply, replyErr := nullishUUID(data, "replyToMessageRecordId")
	err = joinErr(err, replyErr)
	clientID, idErr := requiredUUID(data, "clientRequestId")
	err = joinErr(err, idErr)
	err = joinErr(err, strictKeys(data, "signMessage", "signatureName", "text", "mentions", "replyToMessageRecordId", "clientRequestId"))
	if err != nil {
		return SendTextInput{}, err
	}
	return SendTextInput{
		Text: text, SignMessage: sign, SignatureName: name, Mentions: mentions, ReplyID: reply, ClientRequestID: clientID,
	}, nil
}

// ParseSendMedia reads SendMediaSchema. hasFile is the file part, which is not a string field.
// mentions has each value of that field, which a form repeats.
func ParseSendMedia(fields map[string]string, mentions []string, fileName string, data []byte, hasFile bool) (SendMediaInput, error) {
	parsed := make(map[string]any, len(fields))
	for key, value := range fields {
		parsed[key] = value
	}
	if len(mentions) > 0 {
		items := make([]any, len(mentions))
		for i, mention := range mentions {
			items[i] = mention
		}
		parsed["mentions"] = items
	}
	var err error
	if !hasFile {
		err = joinErr(err, validation([]apperr.Issue{{
			Path: "file", Code: "invalid_type", Message: "Invalid input: expected file, received undefined",
		}}))
	}
	kind, kindErr := mediaKind(parsed)
	err = joinErr(err, kindErr)
	caption, capErr := mediaCaption(parsed)
	err = joinErr(err, capErr)
	mentioned, mentionsErr := optionalMentions(parsed)
	err = joinErr(err, mentionsErr)
	voice, voiceErr := mediaVoice(parsed)
	err = joinErr(err, voiceErr)
	reply, replyErr := optionalUUID(parsed, "replyToMessageRecordId")
	err = joinErr(err, replyErr)
	clientID, idErr := requiredUUID(parsed, "clientRequestId")
	err = joinErr(err, idErr)
	if voiceErr == nil && voice && kind != "audio" {
		err = joinErr(err, validation([]apperr.Issue{{Path: "", Code: "custom", Message: voiceNotAudio}}))
	}
	err = joinErr(err, strictKeys(parsed, "file", "kind", "caption", "mentions", "voice", "replyToMessageRecordId", "clientRequestId"))
	if err != nil {
		return SendMediaInput{}, err
	}
	return SendMediaInput{
		File: data, FileName: fileName, Kind: kind, Caption: caption, Mentions: mentioned, Voice: voice,
		ReplyID: reply, ClientRequestID: clientID,
	}, nil
}

// SendChatText signs the text and sends it to a listed chat.
func (s *Store) SendChatText(ctx context.Context, sessionID, conversationID string, in SendTextInput, composer Composer) (MessageDTO, error) {
	mentions, err := ResolveMentions(in.Mentions)
	if err != nil {
		return MessageDTO{}, err
	}
	jid, quoted, err := s.sendContext(ctx, sessionID, conversationID, in.ReplyID, composer)
	if err != nil {
		return MessageDTO{}, err
	}
	cfg, err := s.signatureConfig(ctx, sessionID)
	if err != nil {
		return MessageDTO{}, err
	}
	signed, err := SignText(in.Text, cfg, in.SignMessage, in.SignatureName)
	if err != nil {
		return MessageDTO{}, err
	}
	content := &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
		Text:        proto.String(signed),
		ContextInfo: wa.MentionContext(mentions),
	}}
	return s.dispatch(ctx, sessionID, jid, quoted, content, "text", true, in.ClientRequestID, composer)
}

// SendChatMedia checks the upload, builds the WhatsApp message, and sends it.
// maxFile is the byte cap. maxMB is the number in the oversize message.
func (s *Store) SendChatMedia(ctx context.Context, sessionID, conversationID string, in SendMediaInput, composer Composer, maxFile int64, maxMB int) (MessageDTO, error) {
	if in.Voice && in.Kind != "audio" {
		return MessageDTO{}, validation([]apperr.Issue{{Path: "", Code: "custom", Message: voiceNotAudio}})
	}
	mentions, err := ResolveMentions(in.Mentions)
	if err != nil {
		return MessageDTO{}, err
	}
	if int64(len(in.File)) > maxFile {
		return MessageDTO{}, apperr.New(http.StatusRequestEntityTooLarge, apperr.CodePayloadTooLarge, fmt.Sprintf("File exceeds %d MiB", maxMB))
	}
	if len(in.File) == 0 {
		return MessageDTO{}, apperr.New(http.StatusUnsupportedMediaType, apperr.CodeUnsupportedMediaType, "File is empty")
	}
	mimeType := sniffMIME(in.File)
	browserAudio := in.Voice && in.Kind == "audio" && (mimeType == "video/webm" || mimeType == "video/mp4")
	if in.Kind != "document" && !strings.HasPrefix(mimeType, in.Kind+"/") && !browserAudio {
		return MessageDTO{}, apperr.New(http.StatusUnsupportedMediaType, apperr.CodeUnsupportedMediaType, "File bytes do not match media kind")
	}
	data := in.File
	if in.Voice {
		encoded, err := media.EncodeVoice(ctx, data, maxFile)
		if err != nil {
			return MessageDTO{}, err
		}
		data = encoded
		mimeType = "audio/mpeg"
	}
	jid, quoted, err := s.sendContext(ctx, sessionID, conversationID, in.ReplyID, composer)
	if err != nil {
		return MessageDTO{}, err
	}
	content, err := composer.BuildMedia(ctx, sessionID, mediaInput(in, mentions, data, mimeType))
	if err != nil {
		return MessageDTO{}, passSend(err, "build chat media")
	}
	return s.dispatch(ctx, sessionID, jid, quoted, content, in.Kind, false, in.ClientRequestID, composer)
}

func (s *Store) dispatch(ctx context.Context, sessionID, jid, quoted string, content *waE2E.Message, kind string, preview bool, clientID string, composer Composer) (MessageDTO, error) {
	to, err := parseChatJID(jid)
	if err != nil {
		return MessageDTO{}, err
	}
	result, err := composer.Send(ctx, sessionID, wa.SendRequest{
		To: to, Content: content, Type: wa.MessageType(kind), QuotedID: quoted,
		DelayMS: 0, Presence: types.ChatPresenceMediaText, AutoLinkPreview: preview, ClientRequestID: clientID,
	})
	if err != nil {
		return MessageDTO{}, passSend(err, "send chat message")
	}
	return s.confirmSent(ctx, sessionID, result)
}

// confirmSent reads the message from the chat that has it. That is another one than the caller's when the number of the
// recipient has two forms, each with a chat.
func (s *Store) confirmSent(ctx context.Context, sessionID string, result *wa.SendResult) (MessageDTO, error) {
	if result == nil || result.Env == nil || result.Env.Key().ID == "" {
		return MessageDTO{}, apperr.New(http.StatusInternalServerError, apperr.CodeInternalServerError, sendUncertain)
	}
	if result.Ref == nil || result.Ref.ID == "" {
		return MessageDTO{}, apperr.New(http.StatusInternalServerError, apperr.CodeInternalServerError, sendUnconfirmed)
	}
	dto, err := s.GetMessage(ctx, sessionID, result.Ref.ConversationID, result.Ref.ID)
	if err == nil {
		return dto, nil
	}
	var app *apperr.Error
	if errors.As(err, &app) && app.Status == http.StatusNotFound {
		missed := apperr.New(http.StatusInternalServerError, apperr.CodeInternalServerError, sendUnconfirmed)
		missed.Cause = err
		return MessageDTO{}, missed
	}
	return MessageDTO{}, err
}

func (s *Store) sendContext(ctx context.Context, sessionID, conversationID, replyID string, composer Composer) (string, string, error) {
	if !zodUUID.MatchString(conversationID) {
		return "", "", invalidID("conversationId")
	}
	jid, err := s.listedChatJID(ctx, sessionID, conversationID)
	if err != nil {
		return "", "", err
	}
	if err = s.requireLive(ctx, sessionID, composer); err != nil {
		return "", "", err
	}
	quoted, err := s.quotedWAID(ctx, sessionID, conversationID, replyID)
	if err != nil {
		return "", "", err
	}
	return jid, quoted, nil
}

func (s *Store) requireLive(ctx context.Context, sessionID string, composer Composer) error {
	_, enabled, err := s.sessionEnabled(ctx, sessionID)
	if err != nil {
		return err
	}
	if !enabled {
		return apperr.New(http.StatusConflict, apperr.CodeSessionNotEnabled, "Session is disabled")
	}
	if composer == nil || !composer.Connected(sessionID) {
		return apperr.New(http.StatusConflict, apperr.CodeSessionNotConnected, "Session is disconnected")
	}
	return nil
}

func (s *Store) quotedWAID(ctx context.Context, sessionID, conversationID, recordID string) (string, error) {
	if recordID == "" {
		return "", nil
	}
	if !zodUUID.MatchString(recordID) {
		return "", invalidID("replyToMessageRecordId")
	}
	var waID string
	err := s.pool.QueryRow(ctx, `
		SELECT message_id FROM wa_messages
		WHERE session_id = $1 AND conversation_id = $2 AND id = $3 AND deleted_at IS NULL`,
		sessionID, conversationID, recordID).Scan(&waID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", apperr.New(http.StatusNotFound, apperr.CodeMessageNotFound, "Quoted message not found")
	}
	if err != nil {
		return "", fmt.Errorf("quoted message: %w", err)
	}
	return waID, nil
}

// signatureConfig reads wa_configs for the session. A session without a config row signs nothing.
// SessionSignature is the saved signature default for one session.
func (s *Store) SessionSignature(ctx context.Context, sessionID string) (SignatureConfig, error) {
	return s.signatureConfig(ctx, sessionID)
}

func (s *Store) signatureConfig(ctx context.Context, sessionID string) (SignatureConfig, error) {
	var enabled bool
	var name string
	err := s.pool.QueryRow(ctx, `
		SELECT COALESCE(c.signature_enabled, false), COALESCE(c.signature_name, '')
		FROM wa_sessions s
		LEFT JOIN wa_configs c ON c.session_id = s.id
		WHERE s.id = $1`, sessionID).Scan(&enabled, &name)
	if err != nil {
		return SignatureConfig{}, fmt.Errorf("session signature: %w", err)
	}
	return SignatureConfig{Enabled: enabled, Name: name}, nil
}

func parseChatJID(jid string) (types.JID, error) {
	parsed, err := types.ParseJID(jid)
	if err != nil {
		return types.JID{}, fmt.Errorf("parse conversation jid: %w", err)
	}
	if parsed.Server == "" || parsed.User == "" {
		return types.JID{}, errors.New("conversation jid is incomplete")
	}
	return parsed, nil
}

func mediaInput(in SendMediaInput, mentions []string, data []byte, mimeType string) wa.MediaInput {
	out := wa.MediaInput{Kind: in.Kind, Data: data, Mimetype: mimeType, Mentions: mentions}
	if in.Kind == "audio" {
		// Browsers record webm/mp4. The MP3 is a normal audio message, not a voice note.
		out.PTT = false
		return out
	}
	if in.Kind == "document" {
		out.FileName = mediaFileName(in.FileName)
	}
	out.Caption = in.Caption
	return out
}

func mediaFileName(name string) string {
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	name = jsutil.TruncateUTF16(name, 200)
	if name == "" {
		return "file"
	}
	return name
}

func sniffMIME(data []byte) string {
	head := data
	if len(head) > sniffBytes {
		head = head[:sniffBytes]
	}
	detected := mimetype.Detect(head)
	if detected == nil || detected.String() == "" {
		return "application/octet-stream"
	}
	mediaType, _, err := mime.ParseMediaType(detected.String())
	if err != nil || mediaType == "" {
		return "application/octet-stream"
	}
	return strings.ToLower(mediaType)
}

func passSend(err error, context string) error {
	var app *apperr.Error
	if errors.As(err, &app) {
		return err
	}
	return fmt.Errorf("%s: %w", context, err)
}

func optionalBool(data map[string]any, key string) (*bool, error) {
	v := validate.New(data)
	value, ok := v.Bool(key).Optional().Value()
	if err := v.Err(); err != nil {
		return nil, err
	}
	if !ok {
		return nil, nil
	}
	copied := value
	return &copied, nil
}

func optionalSignature(data map[string]any) (*string, error) {
	raw, exists := data["signatureName"]
	if !exists {
		return nil, nil
	}
	v := validate.New(data)
	_, _ = v.String("signatureName").Optional().Value()
	if err := v.Err(); err != nil {
		return nil, err
	}
	text, _ := raw.(string)
	name, err := ValidateSignatureName(text)
	if err != nil {
		return nil, err
	}
	return &name, nil
}

func sendTextValue(data map[string]any) (string, error) {
	v := validate.New(data)
	text, _ := v.String("text").Required().Min(1).Max(4096).Value()
	err := v.Err()
	raw, exists := data["text"]
	if !exists {
		return "", err
	}
	s, ok := raw.(string)
	if !ok {
		return "", err
	}
	if jsutil.Trim(s) == "" {
		err = appendIssue(err, apperr.Issue{Path: "text", Code: "custom", Message: textBlank})
	}
	if err != nil {
		return "", err
	}
	return text, nil
}

func mediaKind(data map[string]any) (string, error) {
	v := validate.New(data)
	kind, _ := v.String("kind").Required().Enum("image", "video", "audio", "document").Value()
	return kind, v.Err()
}

func optionalMentions(data map[string]any) ([]string, error) {
	v := validate.New(data)
	return TakeMentions(v), v.Err()
}

func mediaCaption(data map[string]any) (string, error) {
	v := validate.New(data)
	caption, _ := v.String("caption").Optional().Max(4096).Value()
	return caption, v.Err()
}

func mediaVoice(data map[string]any) (bool, error) {
	if _, exists := data["voice"]; !exists {
		return false, nil
	}
	v := validate.New(data)
	value, _ := v.String("voice").Optional().Enum("true", "false").Value()
	if err := v.Err(); err != nil {
		return false, err
	}
	return value == "true", nil
}

func nullishUUID(data map[string]any, key string) (string, error) {
	raw, exists := data[key]
	if !exists || raw == nil {
		return "", nil
	}
	return optionalUUID(data, key)
}

func requiredUUID(data map[string]any, key string) (string, error) {
	if _, exists := data[key]; !exists {
		return "", validation([]apperr.Issue{{
			Path: key, Code: "invalid_type", Message: "Invalid input: expected string, received undefined",
		}})
	}
	return optionalUUID(data, key)
}

func optionalUUID(data map[string]any, key string) (string, error) {
	raw, exists := data[key]
	if !exists {
		return "", nil
	}
	if raw == nil {
		return "", validation([]apperr.Issue{{
			Path: key, Code: "invalid_type", Message: "Invalid input: expected string, received null",
		}})
	}
	text, ok := raw.(string)
	if !ok {
		return "", validation([]apperr.Issue{{
			Path: key, Code: "invalid_type", Message: "Invalid input: expected string, received " + jsonType(raw),
		}})
	}
	if !zodUUID.MatchString(text) {
		return "", validation([]apperr.Issue{{Path: key, Code: "invalid_format", Message: "Invalid UUID"}})
	}
	return text, nil
}

func strictKeys(data map[string]any, allowed ...string) error {
	v := validate.New(data)
	v.Strict(allowed...)
	return v.Err()
}

func joinErr(dst, src error) error {
	if src == nil {
		return dst
	}
	var app *apperr.Error
	if !errors.As(src, &app) {
		return src
	}
	for _, issue := range app.Issues {
		dst = appendIssue(dst, issue)
	}
	return dst
}

func jsonType(raw any) string {
	switch raw.(type) {
	case string:
		return "string"
	case bool:
		return "boolean"
	case float64, json.Number, int, int64:
		return "number"
	case []any:
		return "array"
	default:
		return "object"
	}
}
