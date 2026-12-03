package httpapi

import (
	"net/http"
	"strings"
	"testing"

	"github.com/benalexb/zappaz-go/internal/chat"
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
}
