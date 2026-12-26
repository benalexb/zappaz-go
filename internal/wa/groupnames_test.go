package wa

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/google/go-cmp/cmp"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

func TestGroupRoster(t *testing.T) {
	const groupJID = "120363000000000001@g.us"
	lid := types.NewJID("1001", types.HiddenUserServer)
	phone := types.NewJID("5511888000001", types.DefaultUserServer)
	other := types.NewJID("1002", types.HiddenUserServer)
	cli := &groupCmdClient{info: &types.GroupInfo{
		GroupName: types.GroupName{Name: "Vendas"},
		Participants: []types.GroupParticipant{
			{JID: lid, LID: lid, PhoneNumber: phone, IsAdmin: true},
			{JID: other, LID: other, IsSuperAdmin: true},
			{JID: phone, PhoneNumber: phone},
			{JID: lid, LID: lid},
		},
	}}
	cli.user, cli.lid = phone.String(), lid.String()
	eng := groupEngine(t, "open", cli, true)
	got, err := eng.GroupRoster(t.Context(), "s", groupJID)
	if err != nil {
		t.Fatal(err)
	}
	want := GroupRoster{Name: "Vendas", Members: []GroupMember{
		{JID: "1001@lid", LID: "1001@lid", PhoneJID: phone.String(), Admin: true, Me: true},
		{JID: "1002@lid", LID: "1002@lid", Admin: true},
		{JID: phone.String(), PhoneJID: phone.String(), Me: true},
		{JID: "1001@lid", LID: "1001@lid", Me: true},
	}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatal(diff)
	}
	if cli.infoJID.String() != groupJID {
		t.Fatal(cli.infoJID)
	}

	for _, missing := range []error{whatsmeow.ErrNotInGroup, whatsmeow.ErrGroupNotFound} {
		cli.infoErr = missing
		if _, err := eng.GroupRoster(t.Context(), "s", groupJID); !isCode(err, http.StatusNotFound, apperr.CodeNotFound, "The session is not a member of the group") || !errors.Is(err, missing) {
			t.Fatal(err)
		}
	}
	cli.infoErr = whatsmeow.ErrNotConnected
	if _, err := eng.GroupRoster(t.Context(), "s", groupJID); !isDisconnected(err) {
		t.Fatal(err)
	}
	cli.infoErr = errors.New("iq")
	if _, err := eng.GroupRoster(t.Context(), "s", groupJID); !errors.Is(err, cli.infoErr) {
		t.Fatal(err)
	}
	if _, err := eng.GroupRoster(t.Context(), "s", phone.String()); !isCode(err, http.StatusBadRequest, apperr.CodeValidationError, "Jid must be a group") {
		t.Fatal(err)
	}
	if _, err := groupEngine(t, "close", cli, true).GroupRoster(t.Context(), "s", groupJID); !isDisconnected(err) {
		t.Fatal(err)
	}
}

func TestLoadGroupNames(t *testing.T) {
	named := func(user, name string) *types.GroupInfo {
		return &types.GroupInfo{JID: types.NewJID(user, types.GroupServer), GroupName: types.GroupName{Name: name}}
	}
	cli := &groupCmdClient{joined: []*types.GroupInfo{named("1", "Vendas"), nil, named("2", "Suporte")}}
	cli.device = "5511888000001:1@s.whatsapp.net"
	sink := &recSink{}
	eng := groupEngine(t, "open", cli, true)
	eng.sink = sink
	rt := eng.runtime("s")

	cli.listErr = errors.New("iq")
	if err := rt.loadGroupNames(t.Context(), cli); !errors.Is(err, cli.listErr) {
		t.Fatal(err)
	}
	cli.listErr = nil
	sink.groupErr = errors.New("database")
	if err := rt.loadGroupNames(t.Context(), cli); !errors.Is(err, sink.groupErr) {
		t.Fatal(err)
	}
	// Both failures left the names to the next connection.
	sink.groupErr, sink.groups = nil, nil
	if err := rt.loadGroupNames(t.Context(), cli); err != nil {
		t.Fatal(err)
	}
	want := []GroupName{{JID: "1@g.us", Name: "Vendas"}, {JID: "2@g.us", Name: "Suporte"}}
	if got := sink.groupNames(); !slices.Equal(got, want) {
		t.Fatal(got)
	}
	if err := rt.loadGroupNames(t.Context(), cli); err != nil || len(cli.calls) != 3 {
		t.Fatalf("a reconnection asked again: %v %v", cli.calls, err)
	}
	cli.device = "5511888000001:2@s.whatsapp.net"
	if err := rt.loadGroupNames(t.Context(), cli); err != nil || len(cli.calls) != 4 {
		t.Fatalf("a new login did not ask: %v %v", cli.calls, err)
	}
}

func TestConnectLoadsGroupNames(t *testing.T) {
	cli := &groupCmdClient{joined: []*types.GroupInfo{{JID: types.NewJID("1", types.GroupServer), GroupName: types.GroupName{Name: "Vendas"}}}}
	cli.fakeClient.paired = true
	cli.fakeClient.reconnect = true
	sink := &recSink{}
	eng := groupEngine(t, "open", cli, true)
	eng.sink = sink
	rt := eng.runtime("s")
	rt.onConnected(t.Context(), rt.gen)
	deadline := time.Now().Add(5 * time.Second)
	for len(sink.groupNames()) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the connection did not load the names")
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestGroupEventsStoreNames(t *testing.T) {
	cli := newFake(true)
	fwd := &eventForward{}
	eng := callEngine(t, cli, fwd)
	sink := &recSink{}
	eng.sink = sink
	if err := eng.Connect(t.Context(), "s"); err != nil {
		t.Fatal(err)
	}
	group := types.NewJID("120363000000001", types.GroupServer)
	joined := &events.JoinedGroup{GroupInfo: types.GroupInfo{JID: group, GroupName: types.GroupName{Name: "Time"}}}
	renamed := &events.GroupInfo{JID: group, Name: &types.GroupName{Name: "Novo"}}
	if !cli.emit(joined) || !cli.emit(renamed) || !cli.emit(&events.GroupInfo{JID: group, Announce: &types.GroupAnnounce{IsAnnounce: true}}) {
		t.Fatal("events were not acknowledged")
	}
	want := []GroupName{{JID: group.String(), Name: "Time"}, {JID: group.String(), Name: "Novo"}}
	if got := sink.groupNames(); !slices.Equal(got, want) {
		t.Fatal(got)
	}
	fwd.take(t, "groups.upsert")
	fwd.take(t, "groups.update")
	fwd.take(t, "groups.update")

	// The database was away: WhatsApp delivers the event again, so the webhook waits for it too.
	sink.groupErr = context.DeadlineExceeded
	if cli.emit(joined) || cli.emit(renamed) {
		t.Fatal("a name that can be stored later was acknowledged")
	}
	for _, item := range fwd.items {
		if strings.HasPrefix(item.event, "groups.") {
			t.Fatalf("forwarded %v", item)
		}
	}
	// A name that can never be stored does not stop the webhook.
	sink.groupErr = errors.New("refused")
	if !cli.emit(joined) || !cli.emit(renamed) {
		t.Fatal("events were not acknowledged")
	}
	fwd.take(t, "groups.upsert")
	fwd.take(t, "groups.update")
}
