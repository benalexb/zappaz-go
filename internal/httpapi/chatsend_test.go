package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/auth"
	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
	"github.com/benalexb/zappaz-go/internal/wa"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"github.com/go-chi/chi/v5"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"google.golang.org/protobuf/proto"
)

func TestChatSend(t *testing.T) {
	pool := testdb.New(t)
	cfg := sessionTestConfig()
	ctx, cancel := context.WithCancel(context.Background())
	accounts := auth.New(pool, cfg, WriteError, ctx)
	store := chat.New(pool)
	fake := &chatSendFake{store: store}
	r := chi.NewRouter()
	r.Handle("/api/auth/*", accounts)
	MountChatSend(r, accounts, newLimiter(ctx), store, fake, cfg.ClientSecret, 8<<20, 8, 32<<20)
	srv := &Server{handler: stripSlash(r), stop: cancel}
	t.Cleanup(srv.Close)

	insertAccount(t, pool, "send@example.com", "password1", "USER")
	cookie := sessionSignIn(t, srv, "send@example.com")
	session := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: accountID(t, pool, "send@example.com")})
	conv := fixtures.Conversation(t, pool, session.ID)
	body := `{"text":"oi","clientRequestId":"01900000-0000-7000-8000-0000000000d1"}`
	res := sessionCall(t, srv, http.MethodPost, "/api/v1/session/"+session.ID+"/conversations/"+conv.ID+"/messages/text", body, cookie, "")
	if res.Code != http.StatusCreated || !strings.Contains(res.Body.String(), `"status":"success"`) {
		t.Fatalf("send %d %s", res.Code, res.Body)
	}
	if !fake.called || !fake.got.AutoLinkPreview || fake.got.ClientRequestID != "01900000-0000-7000-8000-0000000000d1" {
		t.Fatalf("composer %+v called %v", fake.got, fake.called)
	}
	sent := chatData(t, res)
	base := "/api/v1/session/" + session.ID + "/conversations/" + conv.ID + "/messages/"
	if _, err := pool.Exec(t.Context(), `UPDATE wa_sessions SET enabled = true WHERE id = $1`, session.ID); err != nil {
		t.Fatal(err)
	}

	// §15.10: chat edit and delete answer 200 {status, data: MessageDTO}.
	res = sessionCall(t, srv, http.MethodPatch, base+sent.ID, `{"text":"novo"}`, cookie, "")
	if res.Code != http.StatusOK {
		t.Fatalf("edit %d %s", res.Code, res.Body)
	}
	edited := chatData(t, res)
	if edited.ID != sent.ID || edited.Text == nil || *edited.Text != "novo" || edited.EditedAt == nil || edited.DeletedAt != nil || fake.edited != "novo" {
		t.Fatalf("edit %s", res.Body)
	}
	res = sessionCall(t, srv, http.MethodPatch, base+sent.ID, `{"text":"novo","mentions":["5511988887777"]}`, cookie, "")
	if mentions := []string{"5511988887777@s.whatsapp.net"}; res.Code != http.StatusOK || !slices.Equal(chatData(t, res).Mentions, mentions) || !slices.Equal(fake.mentions, mentions) {
		t.Fatalf("mentions %d %s sent %v", res.Code, res.Body, fake.mentions)
	}
	res = sessionCall(t, srv, http.MethodDelete, base+sent.ID, "", cookie, "")
	if res.Code != http.StatusOK {
		t.Fatalf("delete %d %s", res.Code, res.Body)
	}
	deleted := chatData(t, res)
	if deleted.ID != sent.ID || deleted.DeletedAt == nil || fake.revoked.ID != sent.MessageID || !fake.revoked.FromMe {
		t.Fatalf("delete %s revoked %+v", res.Body, fake.revoked)
	}

	// The composer upload is a multipart body: file plus form fields.
	png := []byte("\x89PNG\r\n\x1a\n" + strings.Repeat("\x00", 32))
	res = multipartCall(t, srv, base+"media", cookie, map[string]string{
		"kind": "image", "caption": "foto", "clientRequestId": "01900000-0000-7000-8000-0000000000d2",
	}, "foto.png", png)
	if res.Code != http.StatusCreated {
		t.Fatalf("media %d %s", res.Code, res.Body)
	}
	uploaded := chatData(t, res)
	if uploaded.Type != "image" || uploaded.ClientRequestID == nil || *uploaded.ClientRequestID != "01900000-0000-7000-8000-0000000000d2" {
		t.Fatalf("media %s", res.Body)
	}
	if fake.media.Kind != "image" || fake.media.Mimetype != "image/png" || fake.media.Caption != "foto" || !bytes.Equal(fake.media.Data, png) {
		t.Fatalf("media input %+v", fake.media)
	}
	res = multipartCall(t, srv, base+"media", cookie, map[string]string{
		"kind": "image", "clientRequestId": "01900000-0000-7000-8000-0000000000d3",
	}, "", nil)
	if res.Code != http.StatusBadRequest || !strings.Contains(res.Body.String(), "Invalid input: expected file, received undefined") {
		t.Fatalf("missing file %d %s", res.Code, res.Body)
	}

	// A form repeats the field for each mention.
	res = multipartCall(t, srv, base+"media", cookie, map[string]string{
		"kind": "image", "caption": "@1001 @1002", "clientRequestId": "01900000-0000-7000-8000-0000000000d4",
	}, "foto.png", png, "1001@lid", "1002@lid")
	if res.Code != http.StatusCreated || !slices.Equal(fake.media.Mentions, []string{"1001@lid", "1002@lid"}) {
		t.Fatalf("media mentions %d %s %v", res.Code, res.Body, fake.media.Mentions)
	}
	res = sessionCall(t, srv, http.MethodPost, base+"text", `{"text":"oi @1001","mentions":["1001@lid"],"clientRequestId":"01900000-0000-7000-8000-0000000000d5"}`, cookie, "")
	if got := fake.got.Content.GetExtendedTextMessage().GetContextInfo().GetMentionedJID(); res.Code != http.StatusCreated || !slices.Equal(got, []string{"1001@lid"}) {
		t.Fatalf("text mentions %d %s %v", res.Code, res.Body, got)
	}
	fake.called = false
	res = sessionCall(t, srv, http.MethodPost, base+"text", `{"text":"oi","mentions":"1001@lid","clientRequestId":"01900000-0000-7000-8000-0000000000d6"}`, cookie, "")
	if res.Code != http.StatusBadRequest || fake.called {
		t.Fatalf("text mentions that are not a list %d %s", res.Code, res.Body)
	}
}

func chatData(t *testing.T, res *httptest.ResponseRecorder) chat.MessageDTO {
	t.Helper()
	var body struct {
		Status string          `json:"status"`
		Data   chat.MessageDTO `json:"data"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Status != "success" || body.Data.ID == "" {
		t.Fatalf("body %s", res.Body)
	}
	return body.Data
}

// multipartCall sends fields and an optional file part. An empty fileName
// leaves the file part out.
func multipartCall(t *testing.T, srv *Server, path string, cookie *http.Cookie, fields map[string]string, fileName string, data []byte, mentions ...string) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	form := multipart.NewWriter(&buf)
	for key, value := range fields {
		if err := form.WriteField(key, value); err != nil {
			t.Fatal(err)
		}
	}
	for _, mention := range mentions {
		if err := form.WriteField("mentions", mention); err != nil {
			t.Fatal(err)
		}
	}
	if fileName != "" {
		part, err := form.CreateFormFile("file", fileName)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := part.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, path, &buf)
	req.Header.Set("Content-Type", form.FormDataContentType())
	req.Header.Set("Origin", "http://localhost:3001")
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	checkResponseSchema(t, http.MethodPost, path, rec)
	return rec
}

type chatSendFake struct {
	store    *chat.Store
	called   bool
	got      wa.SendRequest
	media    wa.MediaInput
	edited   string
	mentions []string
	revoked  normalize.Key
	ids      int
}

func (f *chatSendFake) Connected(string) bool { return true }

func (f *chatSendFake) BuildMedia(_ context.Context, _ string, in wa.MediaInput) (*waE2E.Message, error) {
	f.media = in
	return &waE2E.Message{ImageMessage: &waE2E.ImageMessage{
		Mimetype: proto.String(in.Mimetype), Caption: proto.String(in.Caption), FileLength: proto.Uint64(uint64(len(in.Data))),
	}}, nil
}

func (f *chatSendFake) EditText(_ context.Context, _ string, _ normalize.Key, text string, mentions []string) (*waE2E.Message, error) {
	f.edited = text
	f.mentions = mentions
	return nil, nil
}

func (f *chatSendFake) Revoke(_ context.Context, _ string, key normalize.Key) (*normalize.Envelope, error) {
	f.revoked = key
	return &normalize.Envelope{}, nil
}

func (f *chatSendFake) React(context.Context, string, normalize.Key, string) (time.Time, error) {
	return time.Time{}, nil
}

func (f *chatSendFake) Send(ctx context.Context, sessionID string, req wa.SendRequest) (*wa.SendResult, error) {
	f.called = true
	f.got = req
	unix := uint64(1700000000)
	content := req.Content
	if text := req.Content.GetExtendedTextMessage().GetText(); text != "" {
		content = &waE2E.Message{Conversation: proto.String(text)}
	}
	f.ids++
	env := &normalize.Envelope{Info: &waWeb.WebMessageInfo{
		Key:              &waCommon.MessageKey{RemoteJID: proto.String(req.To.String()), ID: proto.String(fmt.Sprintf("http-send-%d", f.ids)), FromMe: proto.Bool(true)},
		Message:          content,
		MessageTimestamp: &unix,
	}}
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
