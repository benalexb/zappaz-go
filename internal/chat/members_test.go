package chat

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/wa"
	"github.com/google/go-cmp/cmp"
)

type rosterFake struct {
	roster wa.GroupRoster
	err    error
	asked  []string
}

func (f *rosterFake) GroupRoster(_ context.Context, sessionID, groupJID string) (wa.GroupRoster, error) {
	f.asked = append(f.asked, sessionID+" "+groupJID)
	return f.roster, f.err
}

func TestListMembers(t *testing.T) {
	store, pool, sessionID := testStore(t)
	ref, err := store.StoreMessage(t.Context(), sessionID, groupEnv(teamJID, "g1", "oi", "1001@lid", "", 1700000000), events.SourceLive, "", "")
	if err != nil || ref == nil {
		t.Fatal(err, ref)
	}
	now := time.Now()
	insertSavedContact(t, pool, sessionID, "5511888000001@s.whatsapp.net", "5511888000001", "Ada Lovelace", "", now)
	insertNamedContact(t, pool, sessionID, "1002@lid", "1002@lid", "", "Bia", "", now)
	seedContact(t, pool, sessionID, "5511888000003@s.whatsapp.net", "5511888000003", "1003@lid", now)
	fake := &rosterFake{roster: wa.GroupRoster{Name: "Vendas", Members: []wa.GroupMember{
		{JID: "1001@lid", LID: "1001@lid", PhoneJID: "5511888000001@s.whatsapp.net", Admin: true},
		{JID: "1002@lid", LID: "1002@lid"},
		{JID: "1003@lid", LID: "1003@lid", Me: true},
		{JID: "5511888000004@s.whatsapp.net", PhoneJID: "5511888000004@s.whatsapp.net"},
	}}}
	got, err := store.ListMembers(t.Context(), sessionID, ref.ConversationID, fake)
	if err != nil {
		t.Fatal(err)
	}
	want := []MemberDTO{
		{JID: "1001@lid", LID: str("1001@lid"), PhoneNumber: str("5511888000001"), Name: str("Ada Lovelace"), IsAdmin: true},
		{JID: "1002@lid", LID: str("1002@lid"), Name: str("Bia")},
		{JID: "1003@lid", LID: str("1003@lid"), PhoneNumber: str("5511888000003"), IsMe: true},
		{JID: "5511888000004@s.whatsapp.net", PhoneNumber: str("5511888000004")},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatal(diff)
	}
	if len(fake.asked) != 1 || fake.asked[0] != sessionID+" "+teamJID {
		t.Fatal(fake.asked)
	}
	if named, err := store.GetConversation(t.Context(), sessionID, ref.ConversationID); err != nil || named.DisplayName != "Vendas" {
		t.Fatal(err, named.DisplayName)
	}

	fake.roster = wa.GroupRoster{}
	if got, err := store.ListMembers(t.Context(), sessionID, ref.ConversationID, fake); err != nil || got == nil || len(got) != 0 {
		t.Fatal(err, got)
	}
}

func TestListMembersErrors(t *testing.T) {
	store, _, sessionID := testStore(t)
	group, err := store.StoreMessage(t.Context(), sessionID, groupEnv(teamJID, "g1", "oi", phoneJID, "", 1700000000), events.SourceLive, "", "")
	if err != nil {
		t.Fatal(err)
	}
	private, err := store.StoreMessage(t.Context(), sessionID, textEnv(phoneJID, "p1", "oi", false, 1700000000, ""), events.SourceLive, "", "")
	if err != nil {
		t.Fatal(err)
	}
	fake := &rosterFake{err: apperr.NotFound("The session is not a member of the group")}
	members := func(id string, groups GroupDirectory) error {
		_, err := store.ListMembers(t.Context(), sessionID, id, groups)
		return err
	}
	if err := members("bad", fake); !isInvalidID(err) {
		t.Fatal(err)
	}
	if err := members("01900000-0000-7000-8000-0000000000ff", fake); !isNotFound(err, apperr.CodeConversationNotFound, "Conversation not found") {
		t.Fatal(err)
	}
	if err := members(private.ConversationID, fake); !isCode(err, http.StatusBadRequest, apperr.CodeBadRequest, "The conversation is not a group") {
		t.Fatal(err)
	}
	if err := members(group.ConversationID, nil); !isCode(err, http.StatusConflict, apperr.CodeSessionNotConnected, "Session is disconnected") {
		t.Fatal(err)
	}
	if len(fake.asked) != 0 {
		t.Fatal(fake.asked)
	}
	if err := members(group.ConversationID, fake); !isNotFound(err, apperr.CodeNotFound, "The session is not a member of the group") {
		t.Fatal(err)
	}
	fake.err = errors.New("iq")
	if err := members(group.ConversationID, fake); !errors.Is(err, fake.err) {
		t.Fatal(err)
	}
}
