package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
)

func TestListConversationsRoute(t *testing.T) {
	pool := testdb.New(t)
	cfg := sessionTestConfig()
	srv := New(cfg, pool, WithChat(chat.New(pool)))
	t.Cleanup(srv.Close)
	insertAccount(t, pool, "chat@example.com", "password1", "USER")
	cookie := sessionSignIn(t, srv, "chat@example.com")
	session := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: accountID(t, pool, "chat@example.com")})

	missing := sessionCall(t, srv, http.MethodGet, "/api/v1/session/missing/conversations", "", nil, "")
	if missing.Code != http.StatusUnauthorized || !strings.Contains(missing.Body.String(), "Unknown session") {
		t.Fatalf("missing %d %s", missing.Code, missing.Body)
	}
	bad := sessionCall(t, srv, http.MethodGet, "/api/v1/session/"+session.ID+"/conversations?limit=0", "", cookie, "")
	if bad.Code != http.StatusBadRequest || !strings.Contains(bad.Body.String(), "Too small: expected number to be >=1") {
		t.Fatalf("limit %d %s", bad.Code, bad.Body)
	}
	empty := sessionCall(t, srv, http.MethodGet, "/api/v1/session/"+session.ID+"/conversations", "", cookie, "")
	if empty.Code != http.StatusOK || !strings.Contains(empty.Body.String(), `"data":[]`) || !strings.Contains(empty.Body.String(), `"hasMore":false`) || !strings.Contains(empty.Body.String(), `"nextCursor":null`) {
		t.Fatalf("empty %d %s", empty.Code, empty.Body)
	}
	missingChat := sessionCall(t, srv, http.MethodGet, "/api/v1/session/"+session.ID+"/conversations/01900000-0000-7000-8000-000000000099/messages", "", cookie, "")
	if missingChat.Code != http.StatusNotFound || !strings.Contains(missingChat.Body.String(), "Conversation not found") {
		t.Fatalf("missing chat %d %s", missingChat.Code, missingChat.Body)
	}
	badID := sessionCall(t, srv, http.MethodGet, "/api/v1/session/"+session.ID+"/conversations/nope/messages", "", cookie, "")
	if badID.Code != http.StatusBadRequest || !strings.Contains(badID.Body.String(), "Invalid UUID") {
		t.Fatalf("bad id %d %s", badID.Code, badID.Body)
	}
	both := sessionCall(t, srv, http.MethodGet, "/api/v1/session/"+session.ID+"/conversations/01900000-0000-7000-8000-000000000099/messages?before=a&after=b", "", cookie, "")
	if both.Code != http.StatusBadRequest || !strings.Contains(both.Body.String(), "before and after are mutually exclusive") {
		t.Fatalf("both %d %s", both.Code, both.Body)
	}

	missingOne := sessionCall(t, srv, http.MethodGet, "/api/v1/session/"+session.ID+"/conversations/01900000-0000-7000-8000-000000000099", "", cookie, "")
	if missingOne.Code != http.StatusNotFound || !strings.Contains(missingOne.Body.String(), "Conversation not found") {
		t.Fatalf("missing one %d %s", missingOne.Code, missingOne.Body)
	}
	badOne := sessionCall(t, srv, http.MethodGet, "/api/v1/session/"+session.ID+"/conversations/nope", "", cookie, "")
	if badOne.Code != http.StatusBadRequest || !strings.Contains(badOne.Body.String(), "Invalid UUID") {
		t.Fatalf("bad one %d %s", badOne.Code, badOne.Body)
	}
	missingMessage := sessionCall(t, srv, http.MethodGet, "/api/v1/session/"+session.ID+"/conversations/01900000-0000-7000-8000-000000000099/messages/01900000-0000-7000-8000-000000000098", "", cookie, "")
	if missingMessage.Code != http.StatusNotFound || !strings.Contains(missingMessage.Body.String(), "Message not found") {
		t.Fatalf("missing message %d %s", missingMessage.Code, missingMessage.Body)
	}
	badMessage := sessionCall(t, srv, http.MethodGet, "/api/v1/session/"+session.ID+"/conversations/nope/messages/also", "", cookie, "")
	if badMessage.Code != http.StatusBadRequest || !strings.Contains(badMessage.Body.String(), `"path":"conversationId"`) || !strings.Contains(badMessage.Body.String(), `"path":"messageRecordId"`) {
		t.Fatalf("bad message %d %s", badMessage.Code, badMessage.Body)
	}
	badMediaID := sessionCall(t, srv, http.MethodGet, "/api/v1/session/"+session.ID+"/conversations/nope/media?kind=nope", "", cookie, "")
	if badMediaID.Code != http.StatusBadRequest || !strings.Contains(badMediaID.Body.String(), "Invalid UUID") || strings.Contains(badMediaID.Body.String(), "Invalid option") {
		t.Fatalf("bad media id %d %s", badMediaID.Code, badMediaID.Body)
	}
	badKind := sessionCall(t, srv, http.MethodGet, "/api/v1/session/"+session.ID+"/conversations/01900000-0000-7000-8000-000000000099/media?kind=nope", "", cookie, "")
	if badKind.Code != http.StatusBadRequest || !strings.Contains(badKind.Body.String(), "Invalid option: expected one of") {
		t.Fatalf("bad kind %d %s", badKind.Code, badKind.Body)
	}
}

func TestChatWriteRoutes(t *testing.T) {
	pool := testdb.New(t)
	cfg := sessionTestConfig()
	srv := New(cfg, pool, WithChat(chat.New(pool)))
	t.Cleanup(srv.Close)
	insertAccount(t, pool, "write@example.com", "password1", "USER")
	cookie := sessionSignIn(t, srv, "write@example.com")
	session := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: accountID(t, pool, "write@example.com")})
	base := "/api/v1/session/" + session.ID

	created := sessionCall(t, srv, http.MethodPost, base+"/conversations", `{"phoneNumber":"+55 (11) 98888-0001"}`, cookie, "")
	if created.Code != http.StatusCreated || !strings.Contains(created.Body.String(), `"jid":"5511988880001@s.whatsapp.net"`) {
		t.Fatalf("create %d %s", created.Code, created.Body)
	}
	again := sessionCall(t, srv, http.MethodPost, base+"/conversations", `{"phoneNumber":"5511988880001"}`, cookie, "")
	if again.Code != http.StatusOK || !strings.Contains(again.Body.String(), `"jid":"5511988880001@s.whatsapp.net"`) {
		t.Fatalf("again %d %s", again.Code, again.Body)
	}
	id := conversationIDFrom(t, created.Body.String())
	removed := sessionCall(t, srv, http.MethodDelete, base+"/conversations/"+id, "", cookie, "")
	if removed.Code != http.StatusOK || !strings.Contains(removed.Body.String(), `"mediaCleanup"`) {
		t.Fatalf("delete %d %s", removed.Code, removed.Body)
	}

	label := sessionCall(t, srv, http.MethodPost, base+"/conversation-labels", `{"name":"vip","description":"","color":"#112233"}`, cookie, "")
	if label.Code != http.StatusCreated || !strings.Contains(label.Body.String(), `"name":"vip"`) {
		t.Fatalf("label %d %s", label.Code, label.Body)
	}
	dup := sessionCall(t, srv, http.MethodPost, base+"/conversation-labels", `{"name":"vip","description":"","color":"#112233"}`, cookie, "")
	if dup.Code != http.StatusConflict || !strings.Contains(dup.Body.String(), "A resource with the same unique fields already exists") {
		t.Fatalf("dup %d %s", dup.Code, dup.Body)
	}
	quick := sessionCall(t, srv, http.MethodPost, base+"/quick-messages", `{"name":"Oi","command":"Oi","message":"olá"}`, cookie, "")
	if quick.Code != http.StatusCreated || !strings.Contains(quick.Body.String(), `"command":"oi"`) {
		t.Fatalf("quick %d %s", quick.Code, quick.Body)
	}
	quickDup := sessionCall(t, srv, http.MethodPost, base+"/quick-messages", `{"name":"Outro","command":"oi","message":"x"}`, cookie, "")
	if quickDup.Code != http.StatusConflict || !strings.Contains(quickDup.Body.String(), "Já existe uma mensagem rápida com este comando nesta sessão.") { //nolint:misspell // pt-BR product copy
		t.Fatalf("quick dup %d %s", quickDup.Code, quickDup.Body)
	}
	text := sessionCall(t, srv, http.MethodGet, base+"/conversations/"+id+"/messages/text", "", cookie, "")
	if text.Code != http.StatusBadRequest || !strings.Contains(text.Body.String(), "Invalid UUID") {
		t.Fatalf("text %d %s", text.Code, text.Body)
	}
	post := sessionCall(t, srv, http.MethodPost, base+"/conversations/"+id+"/messages/01900000-0000-7000-8000-000000000001", `{}`, cookie, "")
	if post.Code != http.StatusNotFound || !strings.Contains(post.Body.String(), "Route not found") {
		t.Fatalf("post %d %s", post.Code, post.Body)
	}
}

func conversationIDFrom(t *testing.T, body string) string {
	t.Helper()
	const key = `"id":"`
	at := strings.Index(body, key)
	if at < 0 {
		t.Fatal(body)
	}
	rest := body[at+len(key):]
	end := strings.Index(rest, `"`)
	if end < 0 {
		t.Fatal(body)
	}
	return rest[:end]
}

// TestLabelAndQuickMessageUpdates covers PATCH for both libraries: the saved
// body, the invalidation, the pt-BR 404 and the unique conflicts.
func TestLabelAndQuickMessageUpdates(t *testing.T) {
	pool := testdb.New(t)
	cfg := sessionTestConfig()
	srv := New(cfg, pool, WithChat(chat.New(pool)))
	t.Cleanup(srv.Close)
	insertAccount(t, pool, "library@example.com", "password1", "USER")
	cookie := sessionSignIn(t, srv, "library@example.com")
	session := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: accountID(t, pool, "library@example.com")})
	base := "/api/v1/session/" + session.ID
	var mu sync.Mutex
	var resources []events.Resource
	stop := events.Default().SubscribeApp(func(inv events.AppInvalidation) {
		if inv.SessionID != session.ID {
			return
		}
		mu.Lock()
		resources = append(resources, inv.Resource)
		mu.Unlock()
	})
	t.Cleanup(stop)
	invalidated := func(want events.Resource) {
		t.Helper()
		mu.Lock()
		defer mu.Unlock()
		if len(resources) != 1 || resources[0] != want {
			t.Fatalf("invalidations %v", resources)
		}
		resources = nil
	}
	missing := "01900000-0000-7000-8000-0000000000ff"

	vip := sessionCall(t, srv, http.MethodPost, base+"/conversation-labels", `{"name":"vip","description":"","color":"#112233"}`, cookie, "")
	other := sessionCall(t, srv, http.MethodPost, base+"/conversation-labels", `{"name":"novo","description":"","color":"#445566"}`, cookie, "")
	if vip.Code != http.StatusCreated || other.Code != http.StatusCreated {
		t.Fatalf("create %d %d", vip.Code, other.Code)
	}
	labelID := conversationIDFrom(t, vip.Body.String())
	mu.Lock()
	resources = nil
	mu.Unlock()
	res := sessionCall(t, srv, http.MethodPatch, base+"/conversation-labels/"+labelID,
		`{"name":"  cliente  ","description":"pago","color":"#AABBCC"}`, cookie, "")
	// The name is trimmed and the color stored in lower case, as on create.
	var label struct {
		Status string        `json:"status"`
		Data   chat.LabelDTO `json:"data"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &label); err != nil || res.Code != http.StatusOK {
		t.Fatalf("label update %d %s", res.Code, res.Body)
	}
	wantLabel := chat.LabelDTO{ID: labelID, SessionID: session.ID, Name: "cliente", Description: "pago", Color: "#aabbcc"}
	if label.Status != "success" || label.Data != wantLabel {
		t.Fatalf("label update %s", res.Body)
	}
	invalidated(events.ResourceConversationLabels)
	list := sessionCall(t, srv, http.MethodGet, base+"/conversation-labels", "", cookie, "")
	if !strings.Contains(list.Body.String(), `"name":"cliente"`) || strings.Contains(list.Body.String(), `"name":"vip"`) {
		t.Fatalf("label list %s", list.Body)
	}
	res = sessionCall(t, srv, http.MethodPatch, base+"/conversation-labels/"+missing, `{"name":"x","description":"","color":"#112233"}`, cookie, "")
	if res.Code != http.StatusNotFound || !strings.Contains(res.Body.String(), "Etiqueta não encontrada") {
		t.Fatalf("label missing %d %s", res.Code, res.Body)
	}
	res = sessionCall(t, srv, http.MethodPatch, base+"/conversation-labels/"+labelID, `{"name":"novo","description":"","color":"#112233"}`, cookie, "")
	if res.Code != http.StatusConflict || !strings.Contains(res.Body.String(), "A resource with the same unique fields already exists") {
		t.Fatalf("label dup %d %s", res.Code, res.Body)
	}

	oi := sessionCall(t, srv, http.MethodPost, base+"/quick-messages", `{"name":"Oi","command":"oi","message":"olá"}`, cookie, "")
	tchau := sessionCall(t, srv, http.MethodPost, base+"/quick-messages", `{"name":"Tchau","command":"tchau","message":"até"}`, cookie, "")
	if oi.Code != http.StatusCreated || tchau.Code != http.StatusCreated {
		t.Fatalf("quick create %d %d", oi.Code, tchau.Code)
	}
	quickID := conversationIDFrom(t, oi.Body.String())
	mu.Lock()
	resources = nil
	mu.Unlock()
	res = sessionCall(t, srv, http.MethodPatch, base+"/quick-messages/"+quickID, `{"name":"Bom dia","command":"  BomDia ","message":"bom dia!"}`, cookie, "")
	if res.Code != http.StatusOK {
		t.Fatalf("quick update %d %s", res.Code, res.Body)
	}
	for _, part := range []string{`"id":"` + quickID + `"`, `"name":"Bom dia"`, `"command":"bomdia"`, `"message":"bom dia!"`} {
		if !strings.Contains(res.Body.String(), part) {
			t.Fatalf("quick update missing %s: %s", part, res.Body)
		}
	}
	invalidated(events.ResourceQuickMessages)
	res = sessionCall(t, srv, http.MethodPatch, base+"/quick-messages/"+missing, `{"name":"x","command":"x","message":"x"}`, cookie, "")
	if res.Code != http.StatusNotFound || !strings.Contains(res.Body.String(), "Mensagem rápida não encontrada") {
		t.Fatalf("quick missing %d %s", res.Code, res.Body)
	}
	res = sessionCall(t, srv, http.MethodPatch, base+"/quick-messages/"+quickID, `{"name":"x","command":"Tchau","message":"x"}`, cookie, "")
	if res.Code != http.StatusConflict || !strings.Contains(res.Body.String(), "Já existe uma mensagem rápida com este comando nesta sessão.") { //nolint:misspell // pt-BR product copy
		t.Fatalf("quick dup %d %s", res.Code, res.Body)
	}
}
