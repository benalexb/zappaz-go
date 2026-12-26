package chat

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/wa"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

const sendClientID = "01900000-0000-7000-8000-0000000000d1"

func TestParseSendText(t *testing.T) {
	id := sendClientID
	_, err := ParseSendText(map[string]any{"text": "   ", "clientRequestId": id})
	requireIssues(t, err, []apperr.Issue{{Path: "text", Code: "custom", Message: "Text cannot be blank"}})
	_, err = ParseSendText(map[string]any{"text": "", "clientRequestId": id})
	requireIssues(t, err, []apperr.Issue{
		{Path: "text", Code: "too_small", Message: "Too small: expected string to have >=1 characters"},
		{Path: "text", Code: "custom", Message: "Text cannot be blank"},
	})
	_, err = ParseSendText(map[string]any{"text": "oi"})
	requireIssues(t, err, []apperr.Issue{{
		Path: "clientRequestId", Code: "invalid_type", Message: "Invalid input: expected string, received undefined",
	}})
	_, err = ParseSendText(map[string]any{"text": "oi", "clientRequestId": "nope"})
	requireIssues(t, err, []apperr.Issue{{Path: "clientRequestId", Code: "invalid_format", Message: "Invalid UUID"}})
	_, err = ParseSendText(map[string]any{"text": "oi", "clientRequestId": id, "replyToMessageRecordId": "nope"})
	requireIssues(t, err, []apperr.Issue{{Path: "replyToMessageRecordId", Code: "invalid_format", Message: "Invalid UUID"}})
	_, err = ParseSendText(map[string]any{"text": "oi", "clientRequestId": id, "extra": true})
	requireIssues(t, err, []apperr.Issue{{Path: "", Code: "unrecognized_keys", Message: `Unrecognized key: "extra"`}})
	got, err := ParseSendText(map[string]any{"text": " oi ", "clientRequestId": id, "replyToMessageRecordId": nil})
	if err != nil || got.Text != " oi " || got.ReplyID != "" || got.SignMessage != nil || got.SignatureName != nil || got.ClientRequestID != id {
		t.Fatal(err, got)
	}
}

func TestParseSendMedia(t *testing.T) {
	id := sendClientID
	_, err := ParseSendMedia(map[string]string{
		"kind": "image", "voice": "true", "clientRequestId": id,
	}, nil, "a.png", []byte{1}, true)
	requireIssues(t, err, []apperr.Issue{{Path: "", Code: "custom", Message: "voice is only valid for audio"}})
	_, err = ParseSendMedia(map[string]string{"kind": "image", "clientRequestId": id, "extra": "1"}, nil, "a.png", []byte{1}, true)
	requireIssues(t, err, []apperr.Issue{{Path: "", Code: "unrecognized_keys", Message: `Unrecognized key: "extra"`}})
	_, err = ParseSendMedia(map[string]string{"kind": "image", "clientRequestId": "nope"}, nil, "a.png", []byte{1}, true)
	requireIssues(t, err, []apperr.Issue{{Path: "clientRequestId", Code: "invalid_format", Message: "Invalid UUID"}})
	_, err = ParseSendMedia(map[string]string{"kind": "image"}, nil, "", nil, false)
	requireIssues(t, err, []apperr.Issue{
		{Path: "file", Code: "invalid_type", Message: "Invalid input: expected file, received undefined"},
		{Path: "clientRequestId", Code: "invalid_type", Message: "Invalid input: expected string, received undefined"},
	})
}

func TestSendText(t *testing.T) {
	store, pool, sessionID := testStore(t)
	fake := &sendFake{connected: true, store: store}
	in := SendTextInput{Text: "oi", ClientRequestID: sendClientID}
	missing := "01900000-0000-7000-8000-000000000099"
	if _, err := store.SendChatText(t.Context(), sessionID, missing, in, fake); !isNotFound(err, apperr.CodeConversationNotFound, "Conversation not found") {
		t.Fatal(err)
	}
	listID := "01900000-0000-7000-8000-0000000000b1"
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_conversations (id, session_id, jid, is_group, created_at, updated_at)
		VALUES ($1, $2, '1700000099@broadcast', true, now(), now())`, listID, sessionID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SendChatText(t.Context(), sessionID, listID, in, fake); !isNotFound(err, apperr.CodeConversationNotFound, "Conversation not found") {
		t.Fatal(err)
	}
	base := seedText(t, store, sessionID, "5511888000401@s.whatsapp.net", "base-wa", "oi", true)
	if _, err := pool.Exec(t.Context(), `UPDATE wa_sessions SET enabled = false WHERE id = $1`, sessionID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SendChatText(t.Context(), sessionID, base.ConversationID, in, fake); !isCode(err, 409, apperr.CodeSessionNotEnabled, "Session is disabled") {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE wa_sessions SET enabled = true WHERE id = $1`, sessionID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SendChatText(t.Context(), sessionID, base.ConversationID, in, nil); !isCode(err, 409, apperr.CodeSessionNotConnected, "Session is disconnected") {
		t.Fatal(err)
	}
	offline := &sendFake{store: store}
	if _, err := store.SendChatText(t.Context(), sessionID, base.ConversationID, in, offline); !isCode(err, 409, apperr.CodeSessionNotConnected, "Session is disconnected") || len(offline.reqs) != 0 {
		t.Fatal(err, offline.reqs)
	}
	in.ReplyID = "01900000-0000-7000-8000-0000000000b2"
	if _, err := store.SendChatText(t.Context(), sessionID, base.ConversationID, in, fake); !isNotFound(err, apperr.CodeMessageNotFound, "Quoted message not found") {
		t.Fatal(err)
	}
	gone := seedText(t, store, sessionID, "5511888000402@s.whatsapp.net", "gone-wa", "x", true)
	if _, err := pool.Exec(t.Context(), `UPDATE wa_messages SET deleted_at = '2026-01-02T00:00:00Z' WHERE id = $1`, gone.ID); err != nil {
		t.Fatal(err)
	}
	in.ReplyID = gone.ID
	if _, err := store.SendChatText(t.Context(), sessionID, gone.ConversationID, in, fake); !isNotFound(err, apperr.CodeMessageNotFound, "Quoted message not found") {
		t.Fatal(err)
	}
	if len(fake.reqs) != 0 {
		t.Fatal(fake.reqs)
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_configs (session_id, signature_enabled, signature_name)
		VALUES ($1, true, 'Ana')`, sessionID); err != nil {
		t.Fatal(err)
	}
	in.ReplyID = base.ID
	dto, err := store.SendChatText(t.Context(), sessionID, base.ConversationID, in, fake)
	if err != nil || dto.Text == nil || *dto.Text != "*Ana:*\noi" || dto.ClientRequestID == nil || *dto.ClientRequestID != sendClientID {
		t.Fatal(err, dto.Text, dto.ClientRequestID)
	}
	if len(fake.reqs) != 1 {
		t.Fatal(len(fake.reqs))
	}
	req := fake.reqs[0]
	if !req.AutoLinkPreview || req.DelayMS != 0 || req.Presence != types.ChatPresenceMediaText || req.ClientRequestID != sendClientID {
		t.Fatalf("%+v", req)
	}
	if fmt.Sprint(req.Type) != "text" || req.QuotedID != "base-wa" || req.To.String() != "5511888000401@s.whatsapp.net" {
		t.Fatalf("%+v", req)
	}
	if req.Content.GetExtendedTextMessage().GetText() != "*Ana:*\noi" {
		t.Fatal(req.Content)
	}
	fake.mode = "empty-id"
	if _, err = store.SendChatText(t.Context(), sessionID, base.ConversationID, in, fake); !isCode(err, 500, apperr.CodeInternalServerError, "Send result is uncertain; do not retry automatically") {
		t.Fatal(err)
	}
	fake.mode = "nil-result"
	if _, err = store.SendChatText(t.Context(), sessionID, base.ConversationID, in, fake); !isCode(err, 500, apperr.CodeInternalServerError, "Send result is uncertain; do not retry automatically") {
		t.Fatal(err)
	}
	fake.mode = "nil-ref"
	if _, err = store.SendChatText(t.Context(), sessionID, base.ConversationID, in, fake); !isCode(err, 500, apperr.CodeInternalServerError, "Sent message could not be confirmed in storage") {
		t.Fatal(err)
	}
}

func TestSendMedia(t *testing.T) {
	store, _, sessionID := testStore(t)
	fake := &sendFake{connected: true, store: store}
	id := sendClientID
	missing := "01900000-0000-7000-8000-000000000099"
	_, err := store.SendChatMedia(t.Context(), sessionID, missing, SendMediaInput{Kind: "image", ClientRequestID: id}, fake, 8, 8)
	if !isCode(err, 415, apperr.CodeUnsupportedMediaType, "File is empty") {
		t.Fatal(err)
	}
	_, err = store.SendChatMedia(t.Context(), sessionID, missing, SendMediaInput{Kind: "image", File: []byte("abcdef"), ClientRequestID: id}, fake, 4, 3)
	if !isCode(err, 413, apperr.CodePayloadTooLarge, "File exceeds 3 MiB") {
		t.Fatal(err)
	}
	_, err = store.SendChatMedia(t.Context(), sessionID, missing, SendMediaInput{Kind: "image", File: []byte("not-image"), ClientRequestID: id}, fake, 100, 8)
	if !isCode(err, 415, apperr.CodeUnsupportedMediaType, "File bytes do not match media kind") {
		t.Fatal(err)
	}
	_, err = store.SendChatMedia(t.Context(), sessionID, missing, SendMediaInput{Kind: "image", Voice: true, File: []byte{1}, ClientRequestID: id}, fake, 100, 8)
	requireIssues(t, err, []apperr.Issue{{Path: "", Code: "custom", Message: "voice is only valid for audio"}})
	if len(fake.reqs) != 0 || len(fake.media) != 0 {
		t.Fatal(fake.reqs, fake.media)
	}
	base := seedText(t, store, sessionID, "5511888000501@s.whatsapp.net", "media-wa", "oi", true)
	img := SendMediaInput{
		Kind: "image", File: png1x1, FileName: "a.png", Caption: "ola", ClientRequestID: id, ReplyID: base.ID,
	}
	dto, err := store.SendChatMedia(t.Context(), sessionID, base.ConversationID, img, fake, 8<<20, 8)
	if err != nil || dto.ID == "" || dto.ClientRequestID == nil || *dto.ClientRequestID != id {
		t.Fatal(err, dto.ID, dto.ClientRequestID)
	}
	if len(fake.media) != 1 || fake.media[0].Kind != "image" || fake.media[0].Caption != "ola" || fake.media[0].PTT || !strings.HasPrefix(fake.media[0].Mimetype, "image/") {
		t.Fatalf("%+v", fake.media)
	}
	if len(fake.reqs) != 1 || fake.reqs[0].AutoLinkPreview || fake.reqs[0].DelayMS != 0 || fmt.Sprint(fake.reqs[0].Type) != "image" || fake.reqs[0].QuotedID != "media-wa" || fake.reqs[0].Presence != types.ChatPresenceMediaText {
		t.Fatalf("%+v", fake.reqs)
	}
	long := strings.Repeat("a", 201)
	doc := SendMediaInput{Kind: "document", File: []byte("hello"), FileName: `docs\` + long, ClientRequestID: id}
	if _, err = store.SendChatMedia(t.Context(), sessionID, base.ConversationID, doc, fake, 8<<20, 8); err != nil {
		t.Fatal(err)
	}
	if len(fake.media) != 2 || fake.media[1].FileName != strings.Repeat("a", 200) || fake.media[1].Kind != "document" || fake.media[1].PTT {
		t.Fatalf("%+v", fake.media[1])
	}
	named := SendMediaInput{Kind: "document", File: []byte("hello"), FileName: `a/b\report.pdf`, ClientRequestID: id}
	if _, err = store.SendChatMedia(t.Context(), sessionID, base.ConversationID, named, fake, 8<<20, 8); err != nil {
		t.Fatal(err)
	}
	if fake.media[2].FileName != "report.pdf" || fake.reqs[2].AutoLinkPreview {
		t.Fatalf("%+v %+v", fake.media[2], fake.reqs[2])
	}
}

func TestSendVoice(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not installed")
	}
	webm := voiceWebm(t)
	store, _, sessionID := testStore(t)
	base := seedText(t, store, sessionID, "5511888000601@s.whatsapp.net", "voice-wa", "oi", true)
	fake := &sendFake{connected: true, store: store}
	dto, err := store.SendChatMedia(t.Context(), sessionID, base.ConversationID, SendMediaInput{
		Kind: "audio", Voice: true, File: webm, FileName: "note.webm", ClientRequestID: sendClientID,
	}, fake, 8<<20, 8)
	if err != nil || dto.ID == "" {
		t.Fatal(err, dto.ID)
	}
	if len(fake.media) != 1 || fake.media[0].Kind != "audio" || fake.media[0].Mimetype != "audio/mpeg" || fake.media[0].PTT || len(fake.media[0].Data) == 0 || bytes.Equal(fake.media[0].Data, webm) {
		t.Fatalf("%s %s ptt %v len %d", fake.media[0].Kind, fake.media[0].Mimetype, fake.media[0].PTT, len(fake.media[0].Data))
	}
	if len(fake.reqs) != 1 || fake.reqs[0].AutoLinkPreview || fmt.Sprint(fake.reqs[0].Type) != "audio" {
		t.Fatal(fake.reqs)
	}
}

type sendFake struct {
	connected bool
	store     *Store
	mode      string
	n         int
	reqs      []wa.SendRequest
	media     []wa.MediaInput
}

func (f *sendFake) Connected(string) bool { return f != nil && f.connected }

func (f *sendFake) BuildMedia(_ context.Context, _ string, in wa.MediaInput) (*waE2E.Message, error) {
	f.media = append(f.media, in)
	return &waE2E.Message{Conversation: proto.String("media")}, nil
}

func (f *sendFake) Send(ctx context.Context, sessionID string, req wa.SendRequest) (*wa.SendResult, error) {
	f.reqs = append(f.reqs, req)
	if f.mode == "nil-result" {
		return nil, nil
	}
	f.n++
	id := fmt.Sprintf("wa-out-%d", f.n)
	if f.mode == "empty-id" {
		id = ""
	}
	text := "sent"
	if req.Content != nil {
		if got := req.Content.GetExtendedTextMessage().GetText(); got != "" {
			text = got
		}
	}
	unix := uint64(1700000000)
	env := &normalize.Envelope{Info: &waWeb.WebMessageInfo{
		Key:              &waCommon.MessageKey{RemoteJID: proto.String(req.To.String()), ID: proto.String(id), FromMe: proto.Bool(true)},
		Message:          &waE2E.Message{Conversation: proto.String(text)},
		MessageTimestamp: &unix,
	}}
	if f.mode == "empty-id" || f.mode == "nil-ref" {
		return &wa.SendResult{Env: env}, nil
	}
	ref, err := f.store.StoreMessage(ctx, sessionID, env, events.SourceLive, "", req.ClientRequestID)
	if err != nil {
		return nil, err
	}
	if ref == nil {
		return &wa.SendResult{Env: env}, nil
	}
	return &wa.SendResult{Env: env, Ref: &wa.StoredRef{
		ID: ref.ID, ConversationID: ref.ConversationID, MessageID: ref.MessageID, ContactID: ref.ContactID,
	}}, nil
}

func voiceWebm(t *testing.T) []byte {
	t.Helper()
	path := filepath.Join(t.TempDir(), "note.webm")
	cmd := exec.Command("ffmpeg", "-hide_banner", "-loglevel", "error", "-y",
		"-f", "lavfi", "-i", "sine=frequency=440:duration=0.2",
		"-c:a", "libopus", path)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fixture: %v\n%s", err, out)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) == 0 {
		t.Fatal("empty fixture")
	}
	return data
}

// 1x1 PNG. Sniff must report an image type.
var png1x1 = []byte{
	0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0x00, 0x00, 0x00, 0x0d, 0x49, 0x48, 0x44, 0x52,
	0x00, 0x00, 0x00, 0x01, 0x00, 0x00, 0x00, 0x01, 0x08, 0x02, 0x00, 0x00, 0x00, 0x90, 0x77, 0x53,
	0xde, 0x00, 0x00, 0x00, 0x0c, 0x49, 0x44, 0x41, 0x54, 0x08, 0xd7, 0x63, 0xf8, 0xcf, 0xc0, 0x00,
	0x00, 0x00, 0x03, 0x00, 0x01, 0x00, 0x05, 0xfe, 0xd4, 0xef, 0x00, 0x00, 0x00, 0x00, 0x49, 0x45,
	0x4e, 0x44, 0xae, 0x42, 0x60, 0x82,
}

// TestSendVoiceChromeRecording sends bytes that Chrome's MediaRecorder wrote
// (HeadlessChrome 158, audio/webm;codecs=opus, fake microphone, 1.5 s). Such
// a stream has no duration in its header, which the ffmpeg fixture above
// cannot reproduce. The MP3 must still come out about as long as the input.
func TestSendVoiceChromeRecording(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg is not installed")
	}
	webm, err := os.ReadFile(filepath.Join("testdata", "voice", "chrome-158-opus.webm"))
	if err != nil {
		t.Fatal(err)
	}
	store, _, sessionID := testStore(t)
	base := seedText(t, store, sessionID, "5511888000602@s.whatsapp.net", "voice-chrome", "oi", true)
	fake := &sendFake{connected: true, store: store}
	dto, err := store.SendChatMedia(t.Context(), sessionID, base.ConversationID, SendMediaInput{
		Kind: "audio", Voice: true, File: webm, FileName: "gravacao.webm", ClientRequestID: sendClientID,
	}, fake, 8<<20, 8)
	if err != nil || dto.ID == "" {
		t.Fatal(err, dto.ID)
	}
	if len(fake.media) != 1 || fake.media[0].Mimetype != "audio/mpeg" || fake.media[0].PTT {
		t.Fatalf("%+v", fake.media)
	}
	mp3 := filepath.Join(t.TempDir(), "out.mp3")
	if err := os.WriteFile(mp3, fake.media[0].Data, 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("ffprobe", "-v", "error", "-show_entries", "format=duration,format_name",
		"-of", "default=noprint_wrappers=1", mp3).CombinedOutput()
	if err != nil {
		t.Fatalf("%v %s", err, out)
	}
	var seconds float64
	var format string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		if value, ok := strings.CutPrefix(line, "duration="); ok {
			seconds, err = strconv.ParseFloat(value, 64)
			if err != nil {
				t.Fatal(line, err)
			}
		}
		if value, ok := strings.CutPrefix(line, "format_name="); ok {
			format = value
		}
	}
	if format != "mp3" || seconds < 1.2 || seconds > 1.8 {
		t.Fatalf("format %q seconds %v", format, seconds)
	}
}
