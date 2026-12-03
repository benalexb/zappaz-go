package httpapi

import (
	"context"
	"net/http"
	"strings"
	"testing"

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
}

type chatSendFake struct {
	store  *chat.Store
	called bool
	got    wa.SendRequest
}

func (f *chatSendFake) Connected(string) bool { return true }

func (f *chatSendFake) BuildMedia(context.Context, string, wa.MediaInput) (*waE2E.Message, error) {
	return &waE2E.Message{}, nil
}

func (f *chatSendFake) Send(ctx context.Context, sessionID string, req wa.SendRequest) (*wa.SendResult, error) {
	f.called = true
	f.got = req
	unix := uint64(1700000000)
	text := ""
	if req.Content != nil {
		text = req.Content.GetExtendedTextMessage().GetText()
	}
	env := &normalize.Envelope{Info: &waWeb.WebMessageInfo{
		Key:              &waCommon.MessageKey{RemoteJID: proto.String(req.To.String()), ID: proto.String("http-send"), FromMe: proto.Bool(true)},
		Message:          &waE2E.Message{Conversation: proto.String(text)},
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
