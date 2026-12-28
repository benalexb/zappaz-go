package waapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/benalexb/zappaz-go/internal/outbound"
	"github.com/benalexb/zappaz-go/internal/wa"
	"github.com/benalexb/zappaz-go/internal/wa/jidutil"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"github.com/go-chi/chi/v5"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

var testLimits = MediaLimits{MaxBase64Chars: 1_000_000, MaxFileBytes: 1 << 20, MaxMB: 16}

func TestSendTextSignsPreviewQuoteDelayMentions(t *testing.T) {
	sender := &captureSender{}
	body := map[string]any{
		"number":        "5511999999999",
		"message":       "olá",
		"quoted":        "ABC123",
		"delay":         json.Number("1500"),
		"mentions":      []any{"551188887777"},
		"signMessage":   true,
		"signatureName": " Ana ",
		"extra":         true,
	}
	_, err := SendText(context.Background(), "sess", body, sender, chat.SignatureConfig{Enabled: false, Name: "Session"}, testLimits)
	if err != nil {
		t.Fatal(err)
	}
	if sender.sessionID != "sess" {
		t.Fatalf("session %s", sender.sessionID)
	}
	req := sender.req
	if string(req.Type) != "text" || req.QuotedID != "ABC123" || req.DelayMS != 1500 || !req.AutoLinkPreview || req.ClientRequestID != "" {
		t.Fatalf("%q quoted %q delay %d preview %v client %q", req.Type, req.QuotedID, req.DelayMS, req.AutoLinkPreview, req.ClientRequestID)
	}
	if req.Presence != types.ChatPresenceMediaText {
		t.Fatalf("presence %q", req.Presence)
	}
	wantTo := mustJID(t, "5511999999999")
	if req.To.String() != wantTo {
		t.Fatalf("to %s", req.To.String())
	}
	text := req.Content.GetExtendedTextMessage()
	if text == nil || req.Content.Conversation != nil || text.GetText() != "*Ana:*\nolá" {
		t.Fatalf("%v", req.Content)
	}
	if got, want := text.GetContextInfo().GetMentionedJID(), []string{mustJID(t, "551188887777")}; len(got) != 1 || got[0] != want[0] {
		t.Fatalf("mentions %#v", got)
	}

	body["linkPreview"] = false
	_, err = SendText(context.Background(), "sess", body, sender, chat.SignatureConfig{}, testLimits)
	if err != nil {
		t.Fatal(err)
	}
	if sender.req.AutoLinkPreview {
		t.Fatal("link preview stayed on")
	}
}

func TestSendTextBlankSignatureName(t *testing.T) {
	sender := &captureSender{}
	_, err := SendText(context.Background(), "sess", map[string]any{
		"number": "5511999999999", "message": "oi",
	}, sender, chat.SignatureConfig{Enabled: true, Name: "  "}, testLimits)
	requireApp(t, err, 400, apperr.CodeSignatureNameRequired, "Enter a name to sign the message")
	if sender.called {
		t.Fatal("sent")
	}
}

func TestSendTextBadJID(t *testing.T) {
	sender := &captureSender{}
	_, err := SendText(context.Background(), "sess", map[string]any{
		"number": "1.2.3@s.whatsapp.net", "message": "oi",
	}, sender, chat.SignatureConfig{}, testLimits)
	requireApp(t, err, 400, apperr.CodeBadRequest, "Invalid JID")
	if sender.called {
		t.Fatal("sent")
	}
}

func TestSendImageCaptionNullOmitted(t *testing.T) {
	for _, caption := range []any{"null", "undefined", ""} {
		sender := &captureSender{}
		_, err := SendImage(context.Background(), "sess", map[string]any{
			"number": "5511999999999", "source": "YQ==", "caption": caption, "quoted": "NO",
		}, sender, chat.SignatureConfig{}, testLimits, stubDecode("image/png"), memUpload{})
		if err != nil {
			t.Fatal(caption, err)
		}
		if sender.req.Content.GetImageMessage().Caption != nil || sender.req.QuotedID != "" || sender.req.Content.GetImageMessage().ContextInfo != nil {
			t.Fatalf("%q caption %v quoted %q", caption, sender.req.Content.GetImageMessage().Caption, sender.req.QuotedID)
		}
	}
	sender := &captureSender{}
	_, err := SendImage(context.Background(), "sess", map[string]any{
		"number": "5511999999999", "source": "YQ==", "caption": "foto",
	}, sender, chat.SignatureConfig{}, testLimits, stubDecode("image/png"), memUpload{})
	if err != nil {
		t.Fatal(err)
	}
	if sender.req.Content.GetImageMessage().GetCaption() != "foto" {
		t.Fatalf("%q", sender.req.Content.GetImageMessage().GetCaption())
	}
}

func TestSendAudioVoiceNoteIgnoresCaption(t *testing.T) {
	sender := &captureSender{}
	_, err := SendAudio(context.Background(), "sess", map[string]any{
		"number": "5511999999999", "source": "YQ==", "caption": "hello", "asVoiceNote": true,
		"delay": json.Number("10"), "quoted": "NO",
	}, sender, chat.SignatureConfig{}, testLimits, stubDecode("audio/ogg"), memUpload{})
	if err != nil {
		t.Fatal(err)
	}
	audio := sender.req.Content.GetAudioMessage()
	if audio == nil || !audio.GetPTT() || audio.ContextInfo != nil {
		t.Fatalf("%v", sender.req.Content)
	}
	if sender.req.QuotedID != "" || sender.req.DelayMS != 10 || sender.req.Presence != types.ChatPresenceMediaAudio || string(sender.req.Type) != "audio" {
		t.Fatalf("%+v", sender.req)
	}
}

func TestSendDocumentFileName(t *testing.T) {
	sender := &captureSender{}
	_, err := SendDocument(context.Background(), "sess", map[string]any{
		"number": "5511999999999", "source": "YQ==", "fileName": "report.final.pdf", "caption": "null",
	}, sender, chat.SignatureConfig{}, testLimits, stubDecode("application/pdf"), memUpload{})
	if err != nil {
		t.Fatal(err)
	}
	doc := sender.req.Content.GetDocumentMessage()
	if doc == nil || doc.GetFileName() != wa.FileName("report.final.pdf", "application/pdf") || doc.Caption != nil {
		t.Fatalf("%v", doc)
	}
}

func TestSendVideoGifPlayback(t *testing.T) {
	sender := &captureSender{}
	_, err := SendVideo(context.Background(), "sess", map[string]any{
		"number": "5511999999999", "source": "YQ==",
	}, sender, chat.SignatureConfig{}, testLimits, stubDecode("video/mp4"), memUpload{})
	if err != nil {
		t.Fatal(err)
	}
	if sender.req.Content.GetVideoMessage().GetGifPlayback() {
		t.Fatal("default gif")
	}
	_, err = SendVideo(context.Background(), "sess", map[string]any{
		"number": "5511999999999", "source": "YQ==", "gifPlayback": true,
	}, sender, chat.SignatureConfig{}, testLimits, stubDecode("video/mp4"), memUpload{})
	if err != nil {
		t.Fatal(err)
	}
	if !sender.req.Content.GetVideoMessage().GetGifPlayback() || sender.req.Presence != types.ChatPresenceMediaText {
		t.Fatal(sender.req.Content.GetVideoMessage().GetGifPlayback())
	}
}

func TestSendLocationFalsyAndGeocodeError(t *testing.T) {
	sender := &captureSender{}
	called := false
	geo := func(context.Context, string) (float64, float64, error) {
		called = true
		return 1, 2, nil
	}
	_, err := SendLocation(context.Background(), "sess", map[string]any{
		"number": "5511999999999",
		"location": map[string]any{
			"degreesLatitude":  json.Number("0"),
			"degreesLongitude": json.Number("0"),
			"address":          "",
		},
	}, sender, chat.SignatureConfig{}, testLimits, geo)
	requireApp(t, err, 400, apperr.CodeBadRequest, "At least one of address or coordinates is required")
	if called || sender.called {
		t.Fatal("geocode or send")
	}

	_, err = SendLocation(context.Background(), "sess", map[string]any{
		"number":   "5511999999999",
		"location": map[string]any{"degreesLatitude": json.Number("1.5"), "degreesLongitude": json.Number("-2"), "name": "Casa"},
	}, sender, chat.SignatureConfig{}, testLimits, geo)
	if err != nil {
		t.Fatal(err)
	}
	if called {
		t.Fatal("geocoded a real pin")
	}
	pin := sender.req.Content.GetLocationMessage()
	if pin.GetDegreesLatitude() != 1.5 || pin.GetDegreesLongitude() != -2 || pin.GetName() != "Casa" {
		t.Fatalf("%v", pin)
	}

	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	secret := "Rua Secreta 123"
	for _, geoErr := range []error{errors.New("nominatim down " + secret), outbound.ErrNoResult} {
		sender.called = false
		fail := func(context.Context, string) (float64, float64, error) {
			return 0, 0, geoErr
		}
		_, err = SendLocation(context.Background(), "sess", map[string]any{
			"number":   "5511999999999",
			"location": map[string]any{"address": secret, "url": "https://example.test/pin"},
		}, sender, chat.SignatureConfig{}, testLimits, fail)
		if err != nil || !sender.called {
			t.Fatal(err, sender.called)
		}
		got := sender.req.Content.GetLocationMessage()
		if got.DegreesLatitude != nil || got.DegreesLongitude != nil || got.GetAddress() != secret || got.GetURL() != "https://example.test/pin" {
			t.Fatalf("%v", got)
		}
	}
	logged := buf.String()
	if strings.Contains(logged, secret) || !strings.Contains(logged, "Error fetching location from address") {
		t.Fatalf("%s", logged)
	}
}

func TestSendContactVCard(t *testing.T) {
	sender := &captureSender{}
	_, err := SendContact(context.Background(), "sess", map[string]any{
		"number": "5511999999999",
		"delay":  json.Number("5"),
		"contact": map[string]any{
			"firstName": "Ana", "lastName": "Silva", "phoneNumber": "5511999999999",
		},
	}, sender, chat.SignatureConfig{}, testLimits)
	if err != nil {
		t.Fatal(err)
	}
	card := sender.req.Content.GetContactMessage()
	if card == nil || sender.req.Content.ContactsArrayMessage != nil {
		t.Fatalf("%v", sender.req.Content)
	}
	if !strings.Contains(card.GetVcard(), "BEGIN:VCARD") || card.GetDisplayName() != "Ana Silva" {
		t.Fatalf("%s %s", card.GetDisplayName(), card.GetVcard())
	}
	if string(sender.req.Type) != "contact" || sender.req.DelayMS != 5 || sender.req.QuotedID != "" {
		t.Fatalf("%+v", sender.req)
	}
}

func TestEditUnknownKeyAndDeleteNil(t *testing.T) {
	store := &fakeStore{}
	_, err := EditMessage(context.Background(), "sess", "wamid", map[string]any{"text": "novo", "extra": true}, nil, store)
	requireIssues(t, err, []apperr.Issue{{Path: "", Code: "unrecognized_keys", Message: `Unrecognized key: "extra"`}})
	if store.finds != 0 {
		t.Fatal("lookup ran")
	}

	store.raw = &chat.RawMessage{ID: "rec-1", ConversationID: "conv-1"}
	store.dto = chat.MessageDTO{ID: "rec-1", MessageID: "wamid"}
	sender := &captureSender{}
	dto, err := EditMessage(context.Background(), "sess", "wamid", map[string]any{"text": "novo"}, sender, store)
	if err != nil || dto.ID != "rec-1" || store.editConv != "conv-1" || store.editRecord != "rec-1" || store.edit.Text != "novo" || store.edit.Mentions != nil {
		t.Fatalf("%+v %v %+v", dto, err, store)
	}
	store.raw = nil
	_, err = EditMessage(context.Background(), "sess", "missing", map[string]any{"text": "novo"}, sender, store)
	requireApp(t, err, 404, apperr.CodeMessageNotFound, "Message not found")

	// HTTP tells an unconfirmed deletion by "deleted": null, so the reason does not become an error.
	h := Handler{Sender: sender, Store: &fakeStore{deleted: chat.APIDeleteResult{Err: errors.New("revoke-down")}}}
	rec := serve(h, http.MethodDelete, "/api/v1/session/sess/message/wamid", "")
	if rec.Code != 200 {
		t.Fatal(rec.Code, rec.Body.String())
	}
	var body struct {
		Status  string          `json:"status"`
		Deleted json.RawMessage `json:"deleted"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Status != "success" || string(body.Deleted) != "null" {
		t.Fatalf("%s", rec.Body.String())
	}

	fallback := &fakeStore{deleted: chat.APIDeleteResult{Deleted: &chat.APIDeletedMessage{MessageID: "abc"}}}
	rec = serve(Handler{Sender: sender, Store: fallback}, http.MethodDelete, "/api/v1/session/sess/message/abc", "")
	if !strings.Contains(rec.Body.String(), `"messageId":"abc"`) {
		t.Fatal(rec.Body.String())
	}
}

func TestValidationIssueOrder(t *testing.T) {
	base := []apperr.Issue{
		{Path: "number", Code: "invalid_type", Message: "Invalid input: expected string, received number"},
		{Path: "mentions", Code: "invalid_type", Message: "Invalid input: expected array, received string"},
		{Path: "quoted", Code: "invalid_type", Message: "Invalid input: expected string, received number"},
		{Path: "delay", Code: "invalid_type", Message: "Invalid input: expected int, received number"},
	}
	text := merge(badBase(), map[string]any{
		"signMessage": "x", "signatureName": json.Number("3"), "message": true, "linkPreview": "y",
	})
	_, err := SendText(context.Background(), "sess", text, nil, chat.SignatureConfig{}, testLimits)
	requireIssues(t, err, append(append([]apperr.Issue{}, base...),
		apperr.Issue{Path: "signMessage", Code: "invalid_type", Message: "Invalid input: expected boolean, received string"},
		apperr.Issue{Path: "signatureName", Code: "invalid_type", Message: "Invalid input: expected string, received number"},
		apperr.Issue{Path: "message", Code: "invalid_type", Message: "Invalid input: expected string, received boolean"},
		apperr.Issue{Path: "linkPreview", Code: "invalid_type", Message: "Invalid input: expected boolean, received string"},
	))

	_, err = SendText(context.Background(), "sess", map[string]any{
		"number": "5511999999999", "message": "oi", "signatureName": "a\nb",
	}, nil, chat.SignatureConfig{}, testLimits)
	requireIssues(t, err, []apperr.Issue{{Path: "signatureName", Code: "invalid_string", Message: "Use a single line for the signature"}})

	_, err = SendText(context.Background(), "sess", map[string]any{
		"number": "5511999999999", "message": "oi",
		"mentions": []any{json.Number("1"), strings.Repeat("m", 129)},
	}, nil, chat.SignatureConfig{}, testLimits)
	requireIssues(t, err, []apperr.Issue{
		{Path: "mentions.0", Code: "invalid_type", Message: "Invalid input: expected string, received number"},
		{Path: "mentions.1", Code: "too_big", Message: "Too big: expected string to have <=128 characters"},
	})

	image := merge(badBase(), map[string]any{"source": json.Number("3"), "fileName": json.Number("4"), "caption": false})
	_, err = SendImage(context.Background(), "sess", image, nil, chat.SignatureConfig{}, testLimits, nil, nil)
	requireIssues(t, err, append(append([]apperr.Issue{}, base...),
		apperr.Issue{Path: "source", Code: "invalid_type", Message: "Invalid input: expected string, received number"},
		apperr.Issue{Path: "fileName", Code: "invalid_type", Message: "Invalid input: expected string, received number"},
		apperr.Issue{Path: "caption", Code: "invalid_type", Message: "Invalid input: expected string, received boolean"},
	))

	video := merge(image, map[string]any{"gifPlayback": "no"})
	_, err = SendVideo(context.Background(), "sess", video, nil, chat.SignatureConfig{}, testLimits, nil, nil)
	requireIssues(t, err, append(append([]apperr.Issue{}, base...),
		apperr.Issue{Path: "source", Code: "invalid_type", Message: "Invalid input: expected string, received number"},
		apperr.Issue{Path: "fileName", Code: "invalid_type", Message: "Invalid input: expected string, received number"},
		apperr.Issue{Path: "caption", Code: "invalid_type", Message: "Invalid input: expected string, received boolean"},
		apperr.Issue{Path: "gifPlayback", Code: "invalid_type", Message: "Invalid input: expected boolean, received string"},
	))

	audio := merge(badBase(), map[string]any{"source": nil, "caption": false, "asVoiceNote": json.Number("1")})
	_, err = SendAudio(context.Background(), "sess", audio, nil, chat.SignatureConfig{}, testLimits, nil, nil)
	requireIssues(t, err, append(append([]apperr.Issue{}, base...),
		apperr.Issue{Path: "source", Code: "invalid_type", Message: "Invalid input: expected string, received null"},
		apperr.Issue{Path: "caption", Code: "invalid_type", Message: "Invalid input: expected string, received boolean"},
		apperr.Issue{Path: "asVoiceNote", Code: "invalid_type", Message: "Invalid input: expected boolean, received number"},
	))

	_, err = SendDocument(context.Background(), "sess", image, nil, chat.SignatureConfig{}, testLimits, nil, nil)
	requireIssues(t, err, append(append([]apperr.Issue{}, base...),
		apperr.Issue{Path: "source", Code: "invalid_type", Message: "Invalid input: expected string, received number"},
		apperr.Issue{Path: "fileName", Code: "invalid_type", Message: "Invalid input: expected string, received number"},
		apperr.Issue{Path: "caption", Code: "invalid_type", Message: "Invalid input: expected string, received boolean"},
	))

	_, err = SendImage(context.Background(), "sess", map[string]any{
		"number": "5511999999999", "source": "%%%",
	}, nil, chat.SignatureConfig{}, testLimits, nil, nil)
	requireIssues(t, err, []apperr.Issue{{Path: "source", Code: "custom", Message: "Expected base64 media or a permitted HTTP/HTTPS URL"}})

	contact := merge(badBase(), map[string]any{"contact": map[string]any{
		"firstName": json.Number("1"), "lastName": nil, "phoneNumber": true,
		"displayName": json.Number("1"), "organization": json.Number("2"), "url": json.Number("3"), "email": json.Number("4"),
	}})
	_, err = SendContact(context.Background(), "sess", contact, nil, chat.SignatureConfig{}, testLimits)
	requireIssues(t, err, append(append([]apperr.Issue{}, base...),
		apperr.Issue{Path: "contact.firstName", Code: "invalid_type", Message: "Invalid input: expected string, received number"},
		apperr.Issue{Path: "contact.lastName", Code: "invalid_type", Message: "Invalid input: expected string, received null"},
		apperr.Issue{Path: "contact.phoneNumber", Code: "invalid_type", Message: "Invalid input: expected string, received boolean"},
		apperr.Issue{Path: "contact.displayName", Code: "invalid_type", Message: "Invalid input: expected string, received number"},
		apperr.Issue{Path: "contact.organization", Code: "invalid_type", Message: "Invalid input: expected string, received number"},
		apperr.Issue{Path: "contact.url", Code: "invalid_type", Message: "Invalid input: expected string, received number"},
		apperr.Issue{Path: "contact.email", Code: "invalid_type", Message: "Invalid input: expected string, received number"},
	))

	location := merge(badBase(), map[string]any{"location": map[string]any{
		"degreesLatitude": "a", "degreesLongitude": nil, "name": json.Number("1"),
		"address": json.Number("2"), "url": json.Number("3"), "comment": false,
	}})
	_, err = SendLocation(context.Background(), "sess", location, nil, chat.SignatureConfig{}, testLimits, nil)
	requireIssues(t, err, append(append([]apperr.Issue{}, base...),
		apperr.Issue{Path: "location.degreesLatitude", Code: "invalid_type", Message: "Invalid input: expected number, received string"},
		apperr.Issue{Path: "location.degreesLongitude", Code: "invalid_type", Message: "Invalid input: expected number, received null"},
		apperr.Issue{Path: "location.name", Code: "invalid_type", Message: "Invalid input: expected string, received number"},
		apperr.Issue{Path: "location.address", Code: "invalid_type", Message: "Invalid input: expected string, received number"},
		apperr.Issue{Path: "location.url", Code: "invalid_type", Message: "Invalid input: expected string, received number"},
		apperr.Issue{Path: "location.comment", Code: "invalid_type", Message: "Invalid input: expected string, received boolean"},
	))
}

func TestSenderErrorMapping(t *testing.T) {
	body := map[string]any{"number": "5511999999999", "message": "oi"}
	sender := &captureSender{err: apperr.New(404, apperr.CodeSessionNotFound, "Session not found")}
	_, err := SendText(context.Background(), "sess", body, sender, chat.SignatureConfig{}, testLimits)
	requireApp(t, err, 404, apperr.CodeSessionNotFound, "Session not found")

	sender.err = apperr.New(400, apperr.CodeRecipientNotOnWhatsApp, "The recipient is not on WhatsApp")
	_, err = SendText(context.Background(), "sess", body, sender, chat.SignatureConfig{}, testLimits)
	requireApp(t, err, 400, apperr.CodeRecipientNotOnWhatsApp, "The recipient is not on WhatsApp")

	sender.err = errors.New("socket failed")
	_, err = SendText(context.Background(), "sess", body, sender, chat.SignatureConfig{}, testLimits)
	requireApp(t, err, 500, apperr.CodeInternalServerError, "Internal server error")
	var app *apperr.Error
	if !errors.As(err, &app) || app.Cause == nil || app.Cause.Error() != "socket failed" {
		t.Fatal(err)
	}
}

func TestMountRoutesAndJSON(t *testing.T) {
	r := chi.NewRouter()
	guarded := false
	Mount(r, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			guarded = true
			next.ServeHTTP(w, r)
		})
	}, Handler{})
	got := map[string]bool{}
	err := chi.Walk(r, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		got[method+" "+route] = true
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"POST /api/v1/session/{sessionId}/message/text",
		"POST /api/v1/session/{sessionId}/message/image",
		"POST /api/v1/session/{sessionId}/message/video",
		"POST /api/v1/session/{sessionId}/message/audio",
		"POST /api/v1/session/{sessionId}/message/document",
		"POST /api/v1/session/{sessionId}/message/contact",
		"POST /api/v1/session/{sessionId}/message/location",
		"PATCH /api/v1/session/{sessionId}/message/{messageId}",
		"DELETE /api/v1/session/{sessionId}/message/{messageId}",
		"PUT /api/v1/session/{sessionId}/message/{messageId}/reaction",
	}
	if len(got) != len(want) {
		t.Fatalf("%v", got)
	}
	for _, route := range want {
		if !got[route] {
			t.Fatalf("missing %s in %v", route, got)
		}
	}

	req := httptest.NewRequest(http.MethodPost, "/api/v1/session/sess/message/text", strings.NewReader("{"))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	if !guarded {
		t.Fatal("guard")
	}
	requireHTTPError(t, rec, 400, "BAD_REQUEST", "Invalid JSON")

	env := &normalize.Envelope{Info: &waWeb.WebMessageInfo{
		Key: &waCommon.MessageKey{
			RemoteJID: proto.String("5511999999999@s.whatsapp.net"),
			FromMe:    proto.Bool(true),
			ID:        proto.String("3EB0"),
		},
		Message:          &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("x")}},
		MessageTimestamp: proto.Uint64(10),
	}}
	sender := &captureSender{result: &wa.SendResult{Env: env}}
	h := Handler{
		Sender: sender,
		Signatures: func(context.Context, string) (chat.SignatureConfig, error) {
			return chat.SignatureConfig{Enabled: true, Name: "Ana"}, nil
		},
		Limits: testLimits,
	}
	rec = serve(h, http.MethodPost, "/api/v1/session/sess/message/text", `{"number":"5511999999999","message":"olá"}`)
	if rec.Code != 200 {
		t.Fatal(rec.Code, rec.Body.String())
	}
	var okBody struct {
		Status  string         `json:"status"`
		Message map[string]any `json:"message"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &okBody); err != nil {
		t.Fatal(err)
	}
	if okBody.Status != "success" || okBody.Message["status"] != "PENDING" {
		t.Fatalf("%s", rec.Body.String())
	}
	if sender.req.Content.GetExtendedTextMessage().GetText() != "*Ana:*\nolá" || !sender.req.AutoLinkPreview {
		t.Fatalf("%v", sender.req.Content)
	}
}

func TestValidationOrderHTTP(t *testing.T) {
	rec := serve(Handler{}, http.MethodPost, "/api/v1/session/sess/message/text",
		`{"number":1,"mentions":"no","quoted":2,"delay":1.5,"signMessage":"x","signatureName":3,"message":true,"linkPreview":"y","extra":true}`)
	requireHTTPError(t, rec, 400, "VALIDATION_ERROR", "Invalid request data")
	var body struct {
		Error struct {
			Issues []apperr.Issue `json:"issues"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	want := []string{"number", "mentions", "quoted", "delay", "signMessage", "signatureName", "message", "linkPreview"}
	if len(body.Error.Issues) != len(want) {
		t.Fatalf("%#v", body.Error.Issues)
	}
	for i, path := range want {
		if body.Error.Issues[i].Path != path {
			t.Fatalf("%#v", body.Error.Issues)
		}
	}
}

func serve(h Handler, method, path, raw string) *httptest.ResponseRecorder {
	r := chi.NewRouter()
	Mount(r, func(next http.Handler) http.Handler { return next }, h)
	req := httptest.NewRequest(method, path, strings.NewReader(raw))
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)
	return rec
}

func stubDecode(mimeType string) DecodeFunc {
	return func(context.Context, string, string) ([]byte, string, error) {
		return []byte("bytes"), mimeType, nil
	}
}

func mustJID(t *testing.T, number string) string {
	t.Helper()
	parsed, err := types.ParseJID(jidutil.CreateJID(number))
	if err != nil {
		t.Fatal(err)
	}
	return parsed.String()
}

func merge(parts ...map[string]any) map[string]any {
	out := map[string]any{}
	for _, part := range parts {
		for key, value := range part {
			out[key] = value
		}
	}
	return out
}

func badBase() map[string]any {
	return map[string]any{
		"number": json.Number("1"), "mentions": "no", "quoted": json.Number("2"), "delay": json.Number("1.5"), "extra": true,
	}
}

func requireApp(t *testing.T, err error, status int, code apperr.Code, message string) {
	t.Helper()
	var app *apperr.Error
	if !errors.As(err, &app) || app.Status != status || app.Code != code || app.Message != message {
		t.Fatalf("%v", err)
	}
}

func requireIssues(t *testing.T, err error, want []apperr.Issue) {
	t.Helper()
	var app *apperr.Error
	if err == nil || !errors.As(err, &app) || app.Status != 400 || app.Code != apperr.CodeValidationError || app.Message != "Invalid request data" || len(app.Issues) != len(want) {
		t.Fatalf("%v", err)
	}
	for i := range want {
		if app.Issues[i] != want[i] {
			t.Fatalf("issue %d got %#v want %#v", i, app.Issues[i], want[i])
		}
	}
}

func requireHTTPError(t *testing.T, rec *httptest.ResponseRecorder, status int, code, message string) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	var body struct {
		OK    bool `json:"ok"`
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.OK || body.Error.Code != code || body.Error.Message != message {
		t.Fatalf("%s", rec.Body.String())
	}
}

type captureSender struct {
	req       wa.SendRequest
	sessionID string
	called    bool
	err       error
	result    *wa.SendResult
}

func (c *captureSender) Send(_ context.Context, sessionID string, req wa.SendRequest) (*wa.SendResult, error) {
	c.called = true
	c.sessionID = sessionID
	c.req = req
	if c.err != nil {
		return nil, c.err
	}
	if c.result != nil {
		return c.result, nil
	}
	return &wa.SendResult{}, nil
}

func (c *captureSender) Connected(string) bool { return true }

func (c *captureSender) EditText(context.Context, string, normalize.Key, string, []string) (*waE2E.Message, error) {
	return nil, nil
}

func (c *captureSender) Revoke(context.Context, string, normalize.Key) (*normalize.Envelope, error) {
	return nil, nil
}

func (c *captureSender) React(context.Context, string, normalize.Key, string) (time.Time, error) {
	return time.Time{}, nil
}

type fakeStore struct {
	reaction   string
	raw        *chat.RawMessage
	findErr    error
	finds      int
	dto        chat.MessageDTO
	editConv   string
	editRecord string
	edit       chat.MessageEdit
	deleted    chat.APIDeleteResult
}

func (f *fakeStore) FindRawMessage(context.Context, string, string, string) (*chat.RawMessage, error) {
	f.finds++
	return f.raw, f.findErr
}

func (f *fakeStore) ReactToMessage(_ context.Context, _, conversationID, recordID, emoji string, editor chat.MessageEditor) (chat.MessageDTO, error) {
	if editor == nil {
		return chat.MessageDTO{}, errors.New("nil editor")
	}
	f.editConv, f.editRecord, f.reaction = conversationID, recordID, emoji
	return f.dto, nil
}

func (f *fakeStore) EditMessage(_ context.Context, _, conversationID, recordID string, edit chat.MessageEdit, editor chat.MessageEditor) (chat.MessageDTO, error) {
	if editor == nil {
		return chat.MessageDTO{}, errors.New("nil editor")
	}
	f.editConv = conversationID
	f.editRecord = recordID
	f.edit = edit
	return f.dto, nil
}

func (f *fakeStore) DeleteMessageForEveryone(context.Context, string, string, chat.MessageEditor) chat.APIDeleteResult {
	return f.deleted
}

type memUpload struct{}

func (memUpload) Upload(ctx context.Context, data []byte, _ whatsmeow.MediaType) (whatsmeow.UploadResponse, error) {
	if err := ctx.Err(); err != nil {
		return whatsmeow.UploadResponse{}, err
	}
	return whatsmeow.UploadResponse{
		URL: "https://cdn.example/obj", DirectPath: "/v/obj",
		MediaKey: bytes.Repeat([]byte{1}, 32), FileEncSHA256: bytes.Repeat([]byte{2}, 32),
		FileSHA256: bytes.Repeat([]byte{3}, 32), FileLength: uint64(len(data)),
	}, nil
}

func TestReactToMessageRoute(t *testing.T) {
	store := &fakeStore{raw: &chat.RawMessage{ID: "rec-1", ConversationID: "conv-1"}, dto: chat.MessageDTO{ID: "rec-1"}}
	h := Handler{Sender: &captureSender{}, Store: store}
	const path = "/api/v1/session/sess/message/wamid/reaction"
	for _, emoji := range []string{"👍", ""} {
		store.reaction = "none"
		rec := serve(h, http.MethodPut, path, `{"emoji":"`+emoji+`"}`)
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"id":"rec-1"`) || store.editConv != "conv-1" || store.editRecord != "rec-1" || store.reaction != emoji {
			t.Fatalf("%d %s %+v", rec.Code, rec.Body, store)
		}
	}
	finds := store.finds
	for _, body := range []string{`{}`, `{"emoji":"ok"}`, `{"emoji":"👍👍"}`, `{"emoji":1}`, `{"emoji":"👍","x":1}`} {
		requireHTTPError(t, serve(h, http.MethodPut, path, body), 400, "VALIDATION_ERROR", "Invalid request data")
	}
	if store.finds != finds {
		t.Fatal("a refused body looked for the message")
	}
	store.raw = nil
	requireHTTPError(t, serve(h, http.MethodPut, path, `{"emoji":"👍"}`), 404, "MESSAGE_NOT_FOUND", "Message not found")
}
