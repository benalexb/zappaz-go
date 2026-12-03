package httpapi

import (
	"net/http"
	"strings"
	"testing"

	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
)

func TestContactRoutes(t *testing.T) {
	pool := testdb.New(t)
	cfg := sessionTestConfig()
	srv := New(cfg, pool, WithChat(chat.New(pool)))
	t.Cleanup(srv.Close)
	insertAccount(t, pool, "contacts@example.com", "password1", "USER")
	cookie := sessionSignIn(t, srv, "contacts@example.com")
	session := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: accountID(t, pool, "contacts@example.com")})
	base := "/api/v1/session/" + session.ID

	created := sessionCall(t, srv, http.MethodPost, base+"/contacts", `{"name":"Ana","phoneNumber":"+55 (11) 97777-0001","email":""}`, cookie, "")
	if created.Code != http.StatusCreated || !strings.Contains(created.Body.String(), `"displayName":"Ana"`) || !strings.Contains(created.Body.String(), `"isSaved":true`) {
		t.Fatalf("create %d %s", created.Code, created.Body)
	}
	again := sessionCall(t, srv, http.MethodPost, base+"/contacts", `{"name":"Ana","phoneNumber":"5511977770001"}`, cookie, "")
	if again.Code != http.StatusConflict || !strings.Contains(again.Body.String(), "Este telefone já está salvo nos contatos desta sessão") {
		t.Fatalf("again %d %s", again.Code, again.Body)
	}
	listed := sessionCall(t, srv, http.MethodGet, base+"/contacts?q=", "", cookie, "")
	if listed.Code != http.StatusOK || !strings.Contains(listed.Body.String(), `"displayName":"Ana"`) {
		t.Fatalf("list %d %s", listed.Code, listed.Body)
	}
	id := conversationIDFrom(t, created.Body.String())
	bad := sessionCall(t, srv, http.MethodPatch, base+"/contacts/nope", `{"name":"B"}`, cookie, "")
	if bad.Code != http.StatusBadRequest || !strings.Contains(bad.Body.String(), "Invalid UUID") {
		t.Fatalf("bad id %d %s", bad.Code, bad.Body)
	}
	updated := sessionCall(t, srv, http.MethodPatch, base+"/contacts/"+id, `{"name":"Ana Costa"}`, cookie, "")
	if updated.Code != http.StatusOK || !strings.Contains(updated.Body.String(), `"displayName":"Ana Costa"`) {
		t.Fatalf("update %d %s", updated.Code, updated.Body)
	}
	removed := sessionCall(t, srv, http.MethodDelete, base+"/contacts/"+id, "", cookie, "")
	if removed.Code != http.StatusOK || !strings.Contains(removed.Body.String(), `"isSaved":false`) {
		t.Fatalf("delete %d %s", removed.Code, removed.Body)
	}
}
