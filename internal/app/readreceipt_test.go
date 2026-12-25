package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/auth"
	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/benalexb/zappaz-go/internal/httpapi"
	"github.com/benalexb/zappaz-go/internal/sessions"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
	"github.com/benalexb/zappaz-go/internal/wa"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

// TestReadSendsNoReceipt: reading a conversation in zappaz only changes local state (§14.3).
// The routes run on the serve wiring around a live engine whose client records every call.
func TestReadSendsNoReceipt(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	cfg := &config.Config{
		ClientSecret: strings.Repeat("s", 32), AppURL: "http://localhost:3001",
		AllowedOrigins: []string{"http://localhost:3001"}, MediaRequestBodyBytes: 8 << 20,
		MediaStorage: config.MediaStorage{Driver: "fs", Path: t.TempDir()},
	}
	store := chat.New(pool)
	clean := sessions.NewCleaner(pool, cfg.MediaStorage)
	cli := &callClient{}
	engine := wa.NewWith(wa.Deps{
		Store:  wa.NewStore(pool),
		Opener: callOpener{cli: cli},
		Sink:   engineSink{chat: store, clear: clean},
	})
	t.Cleanup(func() { engine.Stop(context.Background()) })
	api := httpapi.New(cfg, pool,
		httpapi.WithSessions(sessions.New(pool, cfg.MediaStorage, 20, engine, clean)),
		httpapi.WithChat(store),
		httpapi.WithSender(engineSender{engine: engine}),
		httpapi.WithRealtime(runtimeAdapter{engine: engine}),
		httpapi.WithConnected(engine.IsConnected),
		httpapi.WithPictures(pictureAdapter{engine: engine}),
		httpapi.WithActions(NewActionAdapter(engine)),
	)
	t.Cleanup(api.Close)

	hash, err := auth.Hash(ctx, "password1")
	if err != nil {
		t.Fatal(err)
	}
	user := fixtures.User(t, pool, fixtures.UserOpts{Email: "reader@example.com"})
	if _, err := pool.Exec(ctx, "UPDATE users SET password_hash = $2 WHERE id = $1", user.ID, hash); err != nil {
		t.Fatal(err)
	}
	session := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: user.ID})
	if err := engine.Connect(ctx, session.ID); err != nil {
		t.Fatal(err)
	}
	cli.emit(&events.Connected{})
	if !engine.IsConnected(session.ID) {
		t.Fatal("session did not open")
	}
	peer := types.NewJID("5511888000001", types.DefaultUserServer)
	for i, id := range []string{"in1", "in2"} {
		if !cli.emit(&events.Message{
			Info: types.MessageInfo{
				MessageSource: types.MessageSource{Chat: peer, Sender: peer},
				ID:            id, PushName: "Ada", Timestamp: time.Unix(int64(1_700_000_000+i), 0),
			},
			Message: &waE2E.Message{Conversation: proto.String("oi")},
		}) {
			t.Fatalf("message %s not stored", id)
		}
	}
	var conversationID string
	var unread int
	if err := pool.QueryRow(ctx, `SELECT id, unread_count FROM wa_conversations WHERE session_id = $1`, session.ID).Scan(&conversationID, &unread); err != nil {
		t.Fatal(err)
	}
	if unread != 2 {
		t.Fatalf("unread before read %d", unread)
	}

	sign := httptest.NewRequest(http.MethodPost, "/api/auth/sign-in/email", strings.NewReader(`{"email":"reader@example.com","password":"password1"}`))
	sign.Header.Set("Content-Type", "application/json")
	sign.Header.Set("Origin", "http://localhost:3001")
	signed := httptest.NewRecorder()
	api.ServeHTTP(signed, sign)
	if signed.Code != http.StatusOK {
		t.Fatalf("sign-in %d %s", signed.Code, signed.Body)
	}
	cookie := signed.Result().Cookies()[0]
	call := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "http://localhost:3001")
		req.AddCookie(cookie)
		rec := httptest.NewRecorder()
		api.ServeHTTP(rec, req)
		return rec
	}

	// The recorder sees the engine's calls: connecting sent the presence.
	if got := cli.calls(); !strings.Contains(strings.Join(got, ","), "SendPresence") {
		t.Fatalf("recorder missed the connect presence: %v", got)
	}
	cli.reset()
	base := "/api/v1/session/" + session.ID + "/conversations/" + conversationID
	var lastRow string
	if err := pool.QueryRow(ctx, `SELECT id FROM wa_messages WHERE conversation_id = $1 AND message_id = 'in2'`, conversationID).Scan(&lastRow); err != nil {
		t.Fatal(err)
	}
	if res := call(http.MethodPost, base+"/read", `{"lastReadMessageRecordId":"`+lastRow+`"}`); res.Code != http.StatusOK {
		t.Fatalf("read %d %s", res.Code, res.Body)
	}
	if err := pool.QueryRow(ctx, `SELECT unread_count FROM wa_conversations WHERE id = $1`, conversationID).Scan(&unread); err != nil {
		t.Fatal(err)
	}
	if unread != 0 {
		t.Fatalf("unread after read %d", unread)
	}
	if res := call(http.MethodPatch, base+"/read-state", `{"read":false}`); res.Code != http.StatusOK {
		t.Fatalf("mark unread %d %s", res.Code, res.Body)
	}
	if res := call(http.MethodPatch, base+"/read-state", `{"read":true}`); res.Code != http.StatusOK {
		t.Fatalf("mark read %d %s", res.Code, res.Body)
	}
	if res := call(http.MethodGet, base+"/messages", ""); res.Code != http.StatusOK {
		t.Fatalf("messages %d %s", res.Code, res.Body)
	}
	if got := cli.calls(); len(got) != 0 {
		t.Fatalf("reading made WhatsApp calls: %v", got)
	}
}

// callClient is a connected wa.Client that records every call after reset.
type callClient struct {
	mu      sync.Mutex
	handler func(any) bool
	log     []string
}

func (c *callClient) record(name string) {
	c.mu.Lock()
	c.log = append(c.log, name)
	c.mu.Unlock()
}

func (c *callClient) reset() {
	c.mu.Lock()
	c.log = nil
	c.mu.Unlock()
}

func (c *callClient) calls() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]string(nil), c.log...)
}

func (c *callClient) emit(evt any) bool {
	c.mu.Lock()
	h := c.handler
	c.mu.Unlock()
	return h != nil && h(evt)
}

func (c *callClient) Connect() error               { c.record("Connect"); return nil }
func (c *callClient) Disconnect()                  { c.record("Disconnect") }
func (c *callClient) Logout(context.Context) error { c.record("Logout"); return nil }
func (c *callClient) Paired() bool                 { return true }
func (c *callClient) DeviceJID() string            { return "" }
func (c *callClient) UserJID() string              { return "5511999990000@s.whatsapp.net" }
func (c *callClient) LID() string                  { return "" }
func (c *callClient) Delete(context.Context) error { c.record("Delete"); return nil }
func (c *callClient) SetAutoReconnect(bool)        {}
func (c *callClient) QR(context.Context) (<-chan wa.QRItem, error) {
	return nil, nil
}
func (c *callClient) OnEvent(fn func(any) bool) {
	c.mu.Lock()
	c.handler = fn
	c.mu.Unlock()
}
func (c *callClient) SendPresence(context.Context, bool) error {
	c.record("SendPresence")
	return nil
}
func (c *callClient) SubscribePresence(context.Context, string) error {
	c.record("SubscribePresence")
	return nil
}
func (c *callClient) RejectCall(context.Context, string, string) error {
	c.record("RejectCall")
	return nil
}

// SendMessage and SendChatPresence make the client a message sender, so a receipt or
// typing indicator sent through the send path would be recorded too.
func (c *callClient) SendMessage(context.Context, types.JID, *waE2E.Message) (whatsmeow.SendResponse, error) {
	c.record("SendMessage")
	return whatsmeow.SendResponse{Timestamp: clock.Now()}, nil
}
func (c *callClient) SendChatPresence(context.Context, types.JID, types.ChatPresence, types.ChatPresenceMedia) error {
	c.record("SendChatPresence")
	return nil
}

type callOpener struct{ cli *callClient }

func (o callOpener) Open(context.Context, string, string, func() (string, bool), func(error) bool) (wa.Client, string, error) {
	return o.cli, "", nil
}
