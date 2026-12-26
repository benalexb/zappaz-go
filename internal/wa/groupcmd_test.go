package wa

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/outbound"
	"github.com/google/go-cmp/cmp"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
)

func TestGroupCmdList(t *testing.T) {
	cli := &groupCmdClient{}
	first := &types.GroupInfo{
		JID: types.NewJID("120363000000000001", types.GroupServer), GroupName: types.GroupName{Name: "Time"},
		AddressingMode: types.AddressingModePN, GroupCreated: time.Unix(1700000000, 0),
		Participants: []types.GroupParticipant{{JID: types.NewJID("15550001111", types.DefaultUserServer), IsAdmin: true}},
	}
	second := &types.GroupInfo{
		JID: types.NewJID("120363000000000002", types.GroupServer), GroupName: types.GroupName{Name: "Outro"},
		ParticipantCount: 4,
	}
	cli.joined = []*types.GroupInfo{nil, first, second}
	eng := groupEngine(t, "open", cli, true)
	got, err := eng.ListGroups(t.Context(), "s")
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("len %d", len(got))
	}
	if diff := cmp.Diff(groupFromInfo(*first), got[0]); diff != "" {
		t.Fatal(diff)
	}
	if diff := cmp.Diff(groupFromInfo(*second), got[1]); diff != "" {
		t.Fatal(diff)
	}
	cli.listErr = errors.New("iq")
	if _, err := eng.ListGroups(t.Context(), "s"); !errors.Is(err, cli.listErr) {
		t.Fatal(err)
	}
}

func TestGroupCmdGuards(t *testing.T) {
	cli := &groupCmdClient{}
	missing := groupEngine(t, "", cli, true)
	if _, err := missing.ListGroups(t.Context(), "s"); !isCode(err, http.StatusConflict, apperr.CodeSessionNotEnabled, "Session is disabled") {
		t.Fatal(err)
	}
	disabled := groupEngine(t, "open", cli, false)
	if _, err := disabled.ListGroups(t.Context(), "s"); !isCode(err, http.StatusConflict, apperr.CodeSessionNotEnabled, "Session is disabled") {
		t.Fatal(err)
	}
	closedDisabled := groupEngine(t, "close", cli, false)
	if _, err := closedDisabled.CreateGroup(t.Context(), "s", "Time", "", nil); !isCode(err, http.StatusConflict, apperr.CodeSessionNotEnabled, "Session is disabled") {
		t.Fatal(err)
	}
	closed := groupEngine(t, "close", cli, true)
	if _, err := closed.GetGroupInviteCode(t.Context(), "s", "120363000000000001@g.us"); !isDisconnected(err) {
		t.Fatal(err)
	}
	if len(cli.calls) != 0 || len(cli.resets) != 0 {
		t.Fatal(cli.calls, cli.resets)
	}
	noClient := groupEngine(t, "open", nil, true)
	if _, err := noClient.LeaveGroup(t.Context(), "s", "120363000000000001@g.us"); !isDisconnected(err) {
		t.Fatal(err)
	}
	plain := groupEngine(t, "open", &fakeClient{}, true)
	if _, err := plain.ListGroups(t.Context(), "s"); !isDisconnected(err) {
		t.Fatal(err)
	}
}

func TestCreateGroup(t *testing.T) {
	groupJID := types.NewJID("120363000000000001", types.GroupServer)
	info := &types.GroupInfo{JID: groupJID, GroupName: types.GroupName{Name: "Time"}}
	cli := &groupCmdClient{created: info}
	eng := groupEngine(t, "open", cli, true)
	got, err := eng.CreateGroup(t.Context(), "s", "Time", "", []string{"15550001111"})
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(groupFromInfo(*info), got); diff != "" {
		t.Fatal(diff)
	}
	if len(cli.calls) != 1 || cli.calls[0] != "create" || cli.desc != "" {
		t.Fatal(cli.calls, cli.desc)
	}
	if len(cli.createdReq.Participants) != 1 || cli.createdReq.Participants[0].String() != "15550001111@s.whatsapp.net" || cli.createdReq.Name != "Time" {
		t.Fatal(cli.createdReq)
	}

	cli.calls = nil
	got, err = eng.CreateGroup(t.Context(), "s", "Time", "sobre", nil)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(groupFromInfo(*info), got); diff != "" {
		t.Fatal(diff)
	}
	if len(cli.calls) != 2 || cli.calls[0] != "create" || cli.calls[1] != "description" || cli.desc != "sobre" || cli.descJID != groupJID {
		t.Fatal(cli.calls, cli.desc, cli.descJID)
	}

	cause := errors.New("create failed")
	cli.createErr = cause
	cli.calls = nil
	if _, err := eng.CreateGroup(t.Context(), "s", "Time", "sobre", nil); !isCode(err, http.StatusBadRequest, apperr.CodeValidationError, "Failed to create group") || !errors.Is(err, cause) {
		t.Fatal(err)
	}
	if len(cli.calls) != 1 || cli.calls[0] != "create" {
		t.Fatal(cli.calls)
	}

	cli.createErr = nil
	cli.created = nil
	cli.calls = nil
	if _, err := eng.CreateGroup(t.Context(), "s", "Time", "sobre", nil); !isCode(err, http.StatusBadRequest, apperr.CodeValidationError, "Failed to create group") {
		t.Fatal(err)
	}
	if len(cli.calls) != 1 {
		t.Fatal(cli.calls)
	}

	cli.created = info
	cli.descErr = errors.New("desc failed")
	cli.calls = nil
	if _, err := eng.CreateGroup(t.Context(), "s", "Time", "sobre", nil); !isCode(err, http.StatusBadRequest, apperr.CodeValidationError, "Failed to create group") || !errors.Is(err, cli.descErr) {
		t.Fatal(err)
	}
}

func TestUpdateGroup(t *testing.T) {
	cli := &groupCmdClient{}
	eng := groupEngine(t, "open", cli, true)
	group := "120363000000000001@g.us"
	subject := "Novo"
	description := "texto"
	announce := false
	locked := true
	got, err := eng.UpdateGroup(t.Context(), "s", group, UpdateGroupInput{
		Subject: &subject, Description: &description, OnlyAdminsCanPost: &announce, OnlyAdminsCanEditInfo: &locked,
	})
	if err != nil || got.Status != "success" || got.Message != "Group updated" {
		t.Fatal(err, got)
	}
	want := []string{"name", "description", "announce", "locked"}
	if diff := cmp.Diff(want, cli.calls); diff != "" {
		t.Fatal(diff)
	}
	if len(cli.names) != 1 || cli.names[0] != "Novo" || cli.desc != "texto" || len(cli.announces) != 1 || cli.announces[0] || len(cli.locks) != 1 || !cli.locks[0] {
		t.Fatal(cli.names, cli.desc, cli.announces, cli.locks)
	}
	if cli.touched.String() != group {
		t.Fatal(cli.touched)
	}

	cli.calls = nil
	cli.announces = nil
	empty := ""
	post := false
	got, err = eng.UpdateGroup(t.Context(), "s", group, UpdateGroupInput{Subject: &empty, OnlyAdminsCanPost: &post})
	if err != nil || got.Message != "Group updated" {
		t.Fatal(err, got)
	}
	if diff := cmp.Diff([]string{"announce"}, cli.calls); diff != "" || len(cli.announces) != 1 || cli.announces[0] {
		t.Fatal(cli.calls, cli.announces)
	}

	cli.calls = nil
	cli.nameErr = errors.New("name failed")
	subject = "Outro"
	if _, err := eng.UpdateGroup(t.Context(), "s", group, UpdateGroupInput{Subject: &subject, Description: &description}); err == nil || !errors.Is(err, cli.nameErr) {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]string{"name"}, cli.calls); diff != "" {
		t.Fatal(cli.calls)
	}

	if _, err := eng.UpdateGroup(t.Context(), "s", "15550001111", UpdateGroupInput{Subject: &subject}); !isCode(err, http.StatusBadRequest, apperr.CodeValidationError, "Jid must be a group") {
		t.Fatal(err)
	}
}

func TestInvite(t *testing.T) {
	cli := &groupCmdClient{invite: "https://chat.whatsapp.com/AbCd123", revoked: "https://chat.whatsapp.com/ZyX987"}
	eng := groupEngine(t, "open", cli, true)
	group := "120363000000000001@g.us"
	got, err := eng.GetGroupInviteCode(t.Context(), "s", group)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "success" || got.InviteCode != "AbCd123" || got.InviteURL != "https://chat.whatsapp.com/AbCd123" {
		t.Fatal(got)
	}
	if len(cli.resets) != 1 || cli.resets[0] {
		t.Fatal(cli.resets)
	}

	revoked, err := eng.RevokeGroupInviteCode(t.Context(), "s", group)
	if err != nil {
		t.Fatal(err)
	}
	if revoked.Status != "success" || revoked.Message != "Invite code revoked" || revoked.NewInviteCode != "ZyX987" || revoked.NewInviteCodeURL != "https://chat.whatsapp.com/ZyX987" {
		t.Fatal(revoked)
	}
	if len(cli.resets) != 2 || !cli.resets[1] {
		t.Fatal(cli.resets)
	}

	cause := errors.New("no invite")
	cli.inviteErr = cause
	if _, err := eng.GetGroupInviteCode(t.Context(), "s", group); !isCode(err, http.StatusBadRequest, apperr.CodeValidationError, "Failed to retrieve group invite code") || !errors.Is(err, cause) {
		t.Fatal(err)
	}
	cli.inviteErr = nil
	cli.invite = "   "
	if _, err := eng.GetGroupInviteCode(t.Context(), "s", group); !isCode(err, http.StatusBadRequest, apperr.CodeValidationError, "Failed to retrieve group invite code") {
		t.Fatal(err)
	}

	prev := previewFn
	t.Cleanup(func() { previewFn = prev })
	var seen string
	previewFn = func(context.Context, string) *outbound.Preview {
		seen = "called"
		return nil
	}
	cli.invite = "CodeOnly"
	cli.sent = nil
	sent, err := eng.SendGroupInvite(t.Context(), "s", group, "15550001111", "")
	if err != nil {
		t.Fatal(err)
	}
	if sent.Status != "success" || sent.Message["status"] != "PENDING" {
		t.Fatal(sent)
	}
	if seen != "called" {
		t.Fatal(seen)
	}
	if len(cli.sent) != 1 || cli.sent[0].to.String() != "15550001111@s.whatsapp.net" {
		t.Fatal(cli.sent)
	}
	wantText := "Join my group with this invite link 👇\nhttps://chat.whatsapp.com/CodeOnly"
	if cli.sent[0].msg.GetExtendedTextMessage().GetText() != wantText {
		t.Fatal(cli.sent[0].msg.GetExtendedTextMessage().GetText())
	}

	cli.sent = nil
	if _, err := eng.SendGroupInvite(t.Context(), "s", group, "15550001111", "Venha"); err != nil {
		t.Fatal(err)
	}
	if cli.sent[0].msg.GetExtendedTextMessage().GetText() != "Venha\nhttps://chat.whatsapp.com/CodeOnly" {
		t.Fatal(cli.sent[0].msg.GetExtendedTextMessage().GetText())
	}

	cli.sendErr = errors.New("send failed")
	if _, err := eng.SendGroupInvite(t.Context(), "s", group, "15550001111", ""); !isCode(err, http.StatusBadRequest, apperr.CodeValidationError, "Failed to send group invite") || !errors.Is(err, cli.sendErr) {
		t.Fatal(err)
	}
	cli.sendErr = fmt.Errorf("%w: no LID found", whatsmeow.ErrRecipientNotOnWhatsApp)
	_, err = eng.SendGroupInvite(t.Context(), "s", group, "15550001111", "")
	requireNotOnWhatsApp(t, err)
}

func TestLeave(t *testing.T) {
	cli := &groupCmdClient{}
	eng := groupEngine(t, "open", cli, true)
	got, err := eng.LeaveGroup(t.Context(), "s", "123456789012345678")
	if err != nil || got.Status != "success" || got.Message != "Left group" {
		t.Fatal(err, got)
	}
	if cli.left.String() != "123456789012345678@g.us" {
		t.Fatal(cli.left)
	}
	cause := errors.New("leave failed")
	cli.leaveErr = cause
	if _, err := eng.LeaveGroup(t.Context(), "s", "123456789012345678@g.us"); !errors.Is(err, cause) {
		t.Fatal(err)
	}
}

func TestParticipant(t *testing.T) {
	okJID := types.NewJID("15550001111", types.DefaultUserServer)
	denied := types.NewJID("15550002222", types.DefaultUserServer)
	conflict := types.NewJID("15550003333", types.DefaultUserServer)
	cli := &groupCmdClient{partResult: []types.GroupParticipant{
		{JID: okJID},
		{JID: denied, Error: 403},
		{JID: conflict, Error: 409},
	}}
	eng := groupEngine(t, "open", cli, true)
	group := "120363000000000001@g.us"
	actions := []whatsmeow.ParticipantChange{
		whatsmeow.ParticipantChangeAdd,
		whatsmeow.ParticipantChangeRemove,
		whatsmeow.ParticipantChangePromote,
		whatsmeow.ParticipantChangeDemote,
	}
	for _, action := range actions {
		cli.partAction = ""
		got, err := eng.UpdateGroupParticipants(t.Context(), "s", group, []string{"15550001111", "15550002222@s.whatsapp.net"}, action)
		if err != nil {
			t.Fatal(action, err)
		}
		if cli.partAction != action || cli.partGroup.String() != group {
			t.Fatal(cli.partAction, cli.partGroup)
		}
		if len(cli.partJIDs) != 2 || cli.partJIDs[0].String() != "15550001111@s.whatsapp.net" || cli.partJIDs[1].String() != "15550002222@s.whatsapp.net" {
			t.Fatal(cli.partJIDs)
		}
		if len(got) != 3 || got[0].Status != "200" || got[0].JID != okJID.String() || got[1].Status != "403" || got[1].JID != denied.String() || got[2].Status != "409" || got[2].JID != conflict.String() {
			t.Fatal(got)
		}
	}
	if _, err := eng.UpdateGroupParticipants(t.Context(), "s", group, nil, "kick"); err == nil {
		t.Fatal("unsupported action")
	}
}

func groupEngine(t *testing.T, status string, cli Client, enabled bool) *Engine {
	t.Helper()
	eng := NewWith(Deps{
		Store:   &histStore{memStore: memStore{rows: map[string]Row{}}},
		Opener:  &fakeOpener{cli: cli},
		Sink:    &sendSink{},
		Forward: &sendForward{},
	})
	if status != "" {
		rt := newRuntime(eng, Row{ID: "s", UserID: "owner", Enabled: enabled, Status: status, Config: Config{ClientConnectionName: "ZappaZ"}}, eng.ctx)
		rt.mu.Lock()
		rt.client = cli
		rt.status = status
		rt.enabled = enabled
		rt.mu.Unlock()
		eng.mu.Lock()
		eng.runtimes["s"] = rt
		eng.mu.Unlock()
	}
	t.Cleanup(func() { eng.Stop(t.Context()) })
	return eng
}

type groupCmdClient struct {
	sendClient
	joined     []*types.GroupInfo
	info       *types.GroupInfo
	infoErr    error
	infoJID    types.JID
	device     string
	lid        string
	listErr    error
	created    *types.GroupInfo
	createdReq whatsmeow.ReqCreateGroup
	createErr  error
	desc       string
	descJID    types.JID
	descErr    error
	calls      []string
	names      []string
	announces  []bool
	locks      []bool
	nameErr    error
	touched    types.JID
	invite     string
	inviteErr  error
	revoked    string
	resets     []bool
	left       types.JID
	leaveErr   error
	partAction whatsmeow.ParticipantChange
	partGroup  types.JID
	partJIDs   []types.JID
	partResult []types.GroupParticipant
}

var _ groupAPI = (*groupCmdClient)(nil)

func (c *groupCmdClient) DeviceJID() string { return c.device }
func (c *groupCmdClient) LID() string       { return c.lid }

func (c *groupCmdClient) GetJoinedGroups(context.Context) ([]*types.GroupInfo, error) {
	c.calls = append(c.calls, "list")
	return c.joined, c.listErr
}

func (c *groupCmdClient) GetGroupInfo(_ context.Context, jid types.JID) (*types.GroupInfo, error) {
	c.calls = append(c.calls, "info")
	c.infoJID = jid
	return c.info, c.infoErr
}

func (c *groupCmdClient) CreateGroup(_ context.Context, req whatsmeow.ReqCreateGroup) (*types.GroupInfo, error) {
	c.calls = append(c.calls, "create")
	c.createdReq = req
	if c.createErr != nil {
		return nil, c.createErr
	}
	return c.created, nil
}

func (c *groupCmdClient) SetGroupName(_ context.Context, jid types.JID, name string) error {
	c.calls = append(c.calls, "name")
	c.names = append(c.names, name)
	c.touched = jid
	return c.nameErr
}

func (c *groupCmdClient) SetGroupDescription(_ context.Context, jid types.JID, description string) error {
	c.calls = append(c.calls, "description")
	c.desc = description
	c.descJID = jid
	return c.descErr
}

func (c *groupCmdClient) SetGroupAnnounce(_ context.Context, jid types.JID, announce bool) error {
	c.calls = append(c.calls, "announce")
	c.announces = append(c.announces, announce)
	c.touched = jid
	return nil
}

func (c *groupCmdClient) SetGroupLocked(_ context.Context, jid types.JID, locked bool) error {
	c.calls = append(c.calls, "locked")
	c.locks = append(c.locks, locked)
	c.touched = jid
	return nil
}

func (c *groupCmdClient) GetGroupInviteLink(_ context.Context, _ types.JID, reset bool) (string, error) {
	c.calls = append(c.calls, "invite")
	c.resets = append(c.resets, reset)
	if reset {
		return c.revoked, c.inviteErr
	}
	return c.invite, c.inviteErr
}

func (c *groupCmdClient) LeaveGroup(_ context.Context, jid types.JID) error {
	c.left = jid
	return c.leaveErr
}

func (c *groupCmdClient) UpdateGroupParticipants(_ context.Context, jid types.JID, participantChanges []types.JID, action whatsmeow.ParticipantChange) ([]types.GroupParticipant, error) {
	c.partGroup = jid
	c.partJIDs = participantChanges
	c.partAction = action
	return c.partResult, nil
}
