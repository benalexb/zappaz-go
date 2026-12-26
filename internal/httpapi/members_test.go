package httpapi

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
	"github.com/benalexb/zappaz-go/internal/wa"
	"github.com/google/uuid"
)

type groupsFake struct{ asked string }

func (f *groupsFake) GroupRoster(_ context.Context, sessionID, groupJID string) (wa.GroupRoster, error) {
	f.asked = sessionID + " " + groupJID
	return wa.GroupRoster{Name: "Vendas", Members: []wa.GroupMember{{JID: "1001@lid", LID: "1001@lid", Admin: true}}}, nil
}

func TestConversationMembers(t *testing.T) {
	pool := testdb.New(t)
	groups := &groupsFake{}
	srv := New(sessionTestConfig(), pool, WithChat(chat.New(pool)), WithGroups(groups))
	t.Cleanup(srv.Close)
	insertAccount(t, pool, "members@example.com", "password1", "USER")
	cookie := sessionSignIn(t, srv, "members@example.com")
	session := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: accountID(t, pool, "members@example.com")})
	id := uuid.NewString()
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_conversations (id, session_id, jid, is_group, created_at, updated_at)
		VALUES ($1, $2, '120363000000000001@g.us', true, now(), now())`, id, session.ID); err != nil {
		t.Fatal(err)
	}
	path := func(conversationID string) string {
		return "/api/v1/session/" + session.ID + "/conversations/" + conversationID + "/members"
	}
	res := sessionCall(t, srv, http.MethodGet, path(id), "", cookie, "")
	const want = `{"data":[{"jid":"1001@lid","phoneNumber":null,"lid":"1001@lid","name":null,"isAdmin":true,"isMe":false}],"status":"success"}`
	if res.Code != http.StatusOK || strings.TrimSpace(res.Body.String()) != want {
		t.Fatalf("%d %s", res.Code, res.Body)
	}
	if groups.asked != session.ID+" 120363000000000001@g.us" {
		t.Fatal(groups.asked)
	}
	if res := sessionCall(t, srv, http.MethodGet, path(uuid.NewString()), "", cookie, ""); res.Code != http.StatusNotFound {
		t.Fatalf("%d %s", res.Code, res.Body)
	}
	if res := sessionCall(t, srv, http.MethodGet, path(fixtures.Conversation(t, pool, session.ID).ID), "", cookie, ""); res.Code != http.StatusBadRequest {
		t.Fatalf("%d %s", res.Code, res.Body)
	}
}
