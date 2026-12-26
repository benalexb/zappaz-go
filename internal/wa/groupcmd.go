package wa

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/wa/jidutil"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

// groupAPI is the whatsmeow group surface. It stays off Client so connect-only fakes do not stub it.
type groupAPI interface {
	GetJoinedGroups(ctx context.Context) ([]*types.GroupInfo, error)
	GetGroupInfo(ctx context.Context, jid types.JID) (*types.GroupInfo, error)
	CreateGroup(ctx context.Context, req whatsmeow.ReqCreateGroup) (*types.GroupInfo, error)
	SetGroupName(ctx context.Context, jid types.JID, name string) error
	SetGroupDescription(ctx context.Context, jid types.JID, description string) error
	SetGroupAnnounce(ctx context.Context, jid types.JID, announce bool) error
	SetGroupLocked(ctx context.Context, jid types.JID, locked bool) error
	GetGroupInviteLink(ctx context.Context, jid types.JID, reset bool) (string, error)
	LeaveGroup(ctx context.Context, jid types.JID) error
	UpdateGroupParticipants(ctx context.Context, jid types.JID, participantChanges []types.JID, action whatsmeow.ParticipantChange) ([]types.GroupParticipant, error)
}

// UpdateGroupInput changes only the fields the caller set. Nil leaves the group alone.
// An empty subject or description is not a change: TS treats those strings as absent.
type UpdateGroupInput struct {
	Subject               *string `json:"subject,omitempty"`
	Description           *string `json:"description,omitempty"`
	OnlyAdminsCanPost     *bool   `json:"onlyAdminsCanPost,omitempty"`
	OnlyAdminsCanEditInfo *bool   `json:"onlyAdminsCanEditInfo,omitempty"`
}

// GroupAck is the status body for update and leave.
type GroupAck struct {
	Status  string `json:"status"`
	Message string `json:"message"`
}

// GroupInvite is the current invite code and its chat.whatsapp.com URL.
type GroupInvite struct {
	Status     string `json:"status"`
	InviteCode string `json:"inviteCode"`
	InviteURL  string `json:"inviteUrl"`
}

// GroupInviteRevoked is the replacement code after a reset.
type GroupInviteRevoked struct {
	Status           string `json:"status"`
	Message          string `json:"message"`
	NewInviteCode    string `json:"newInviteCode"`
	NewInviteCodeURL string `json:"newInviteCodeUrl"`
}

// GroupParticipantResult is one participant-change status. Status is "200" or the WhatsApp error code.
type GroupParticipantResult struct {
	Status string `json:"status"`
	JID    string `json:"jid"`
}

// GroupInviteSent is the send-group-invite body. Message is the §15 send result.
type GroupInviteSent struct {
	Status  string         `json:"status"`
	Message map[string]any `json:"message"`
}

func (m *meowClient) groupReady() (*whatsmeow.Client, error) {
	if m == nil || m.cli == nil {
		return nil, whatsmeow.ErrClientIsNil
	}
	return m.cli, nil
}

func (m *meowClient) GetJoinedGroups(ctx context.Context) ([]*types.GroupInfo, error) {
	cli, err := m.groupReady()
	if err != nil {
		return nil, err
	}
	return cli.GetJoinedGroups(ctx)
}

func (m *meowClient) GetGroupInfo(ctx context.Context, jid types.JID) (*types.GroupInfo, error) {
	cli, err := m.groupReady()
	if err != nil {
		return nil, err
	}
	return cli.GetGroupInfo(ctx, jid)
}

func (m *meowClient) CreateGroup(ctx context.Context, req whatsmeow.ReqCreateGroup) (*types.GroupInfo, error) {
	cli, err := m.groupReady()
	if err != nil {
		return nil, err
	}
	return cli.CreateGroup(ctx, req)
}

func (m *meowClient) SetGroupName(ctx context.Context, jid types.JID, name string) error {
	cli, err := m.groupReady()
	if err != nil {
		return err
	}
	return cli.SetGroupName(ctx, jid, name)
}

// SetGroupDescription is the name §12.15 uses. whatsmeow marks it as an alias of SetGroupTopic.
func (m *meowClient) SetGroupDescription(ctx context.Context, jid types.JID, description string) error {
	cli, err := m.groupReady()
	if err != nil {
		return err
	}
	return cli.SetGroupDescription(ctx, jid, description) //nolint:staticcheck
}

func (m *meowClient) SetGroupAnnounce(ctx context.Context, jid types.JID, announce bool) error {
	cli, err := m.groupReady()
	if err != nil {
		return err
	}
	return cli.SetGroupAnnounce(ctx, jid, announce)
}

func (m *meowClient) SetGroupLocked(ctx context.Context, jid types.JID, locked bool) error {
	cli, err := m.groupReady()
	if err != nil {
		return err
	}
	return cli.SetGroupLocked(ctx, jid, locked)
}

func (m *meowClient) GetGroupInviteLink(ctx context.Context, jid types.JID, reset bool) (string, error) {
	cli, err := m.groupReady()
	if err != nil {
		return "", err
	}
	return cli.GetGroupInviteLink(ctx, jid, reset)
}

func (m *meowClient) LeaveGroup(ctx context.Context, jid types.JID) error {
	cli, err := m.groupReady()
	if err != nil {
		return err
	}
	return cli.LeaveGroup(ctx, jid)
}

func (m *meowClient) UpdateGroupParticipants(ctx context.Context, jid types.JID, participantChanges []types.JID, action whatsmeow.ParticipantChange) ([]types.GroupParticipant, error) {
	cli, err := m.groupReady()
	if err != nil {
		return nil, err
	}
	return cli.UpdateGroupParticipants(ctx, jid, participantChanges, action)
}

// ListGroups returns the joined groups. A missing or disabled runtime is 409 SESSION_NOT_ENABLED.
func (e *Engine) ListGroups(ctx context.Context, sessionID string) ([]groupDTO, error) {
	api, err := e.groupClient(sessionID)
	if err != nil {
		return nil, err
	}
	infos, err := api.GetJoinedGroups(ctx)
	if err != nil {
		return nil, groupOpErr(err, "list groups", "")
	}
	out := make([]groupDTO, 0, len(infos))
	for _, info := range infos {
		if info == nil {
			continue
		}
		out = append(out, groupFromInfo(*info))
	}
	return out, nil
}

// GroupRoster is the name and the members of a group.
type GroupRoster struct {
	Name    string
	Members []GroupMember
}

// GroupMember is one member. JID is how the group addresses the member: the LID or the phone JID, whichever of the
// two WhatsApp uses there. PhoneJID and LID are empty when WhatsApp does not tell them.
type GroupMember struct {
	JID      string
	PhoneJID string
	LID      string
	Admin    bool
	Me       bool
}

// GroupRoster asks WhatsApp who is in a group now.
func (e *Engine) GroupRoster(ctx context.Context, sessionID, groupJID string) (GroupRoster, error) {
	api, err := e.groupClient(sessionID)
	if err != nil {
		return GroupRoster{}, err
	}
	jid, err := parseGroupJID(groupJID)
	if err != nil {
		return GroupRoster{}, err
	}
	info, err := api.GetGroupInfo(ctx, jid)
	if errors.Is(err, whatsmeow.ErrNotInGroup) || errors.Is(err, whatsmeow.ErrGroupNotFound) {
		missing := apperr.NotFound("The session is not a member of the group")
		missing.Cause = err
		return GroupRoster{}, missing
	}
	if err != nil {
		return GroupRoster{}, groupOpErr(err, "get group info", "")
	}
	phone, lid := "", ""
	if own, ok := api.(Client); ok {
		phone, lid = own.UserJID(), own.LID()
	}
	out := GroupRoster{Name: info.Name, Members: make([]GroupMember, len(info.Participants))}
	for i, item := range info.Participants {
		member := GroupMember{
			JID: nonAD(item.JID), PhoneJID: nonAD(item.PhoneNumber), LID: nonAD(item.LID), Admin: item.IsAdmin || item.IsSuperAdmin,
		}
		member.Me = (phone != "" && member.PhoneJID == phone) || (lid != "" && member.LID == lid)
		out.Members[i] = member
	}
	return out, nil
}

// CreateGroup creates the group, then sets a description when one was given.
// ReqCreateGroup has no description field, so that second call matches TS.
// Any failure of either call is 400 "Failed to create group". The returned DTO is the create payload.
func (e *Engine) CreateGroup(ctx context.Context, sessionID, subject, description string, participants []string) (groupDTO, error) {
	api, err := e.groupClient(sessionID)
	if err != nil {
		return groupDTO{}, err
	}
	jids, err := parseUserJIDs(participants)
	if err != nil {
		return groupDTO{}, err
	}
	info, err := api.CreateGroup(ctx, whatsmeow.ReqCreateGroup{Name: subject, Participants: jids})
	if err != nil {
		return groupDTO{}, groupOpErr(err, "", "Failed to create group")
	}
	if info == nil {
		return groupDTO{}, apperr.Validation("Failed to create group")
	}
	if description != "" {
		if err := api.SetGroupDescription(ctx, info.JID, description); err != nil {
			return groupDTO{}, groupOpErr(err, "", "Failed to create group")
		}
	}
	return groupFromInfo(*info), nil
}

// UpdateGroup applies the provided fields in TS order: name, description, announce, locked.
// The calls stay sequential so WhatsApp does not see a burst.
func (e *Engine) UpdateGroup(ctx context.Context, sessionID, groupJID string, in UpdateGroupInput) (GroupAck, error) {
	api, err := e.groupClient(sessionID)
	if err != nil {
		return GroupAck{}, err
	}
	jid, err := parseGroupJID(groupJID)
	if err != nil {
		return GroupAck{}, err
	}
	if in.Subject != nil && *in.Subject != "" {
		if err := api.SetGroupName(ctx, jid, *in.Subject); err != nil {
			return GroupAck{}, groupOpErr(err, "set group name", "")
		}
	}
	if in.Description != nil && *in.Description != "" {
		if err := api.SetGroupDescription(ctx, jid, *in.Description); err != nil {
			return GroupAck{}, groupOpErr(err, "set group description", "")
		}
	}
	if in.OnlyAdminsCanPost != nil {
		if err := api.SetGroupAnnounce(ctx, jid, *in.OnlyAdminsCanPost); err != nil {
			return GroupAck{}, groupOpErr(err, "set group announce", "")
		}
	}
	if in.OnlyAdminsCanEditInfo != nil {
		if err := api.SetGroupLocked(ctx, jid, *in.OnlyAdminsCanEditInfo); err != nil {
			return GroupAck{}, groupOpErr(err, "set group locked", "")
		}
	}
	return GroupAck{Status: "success", Message: "Group updated"}, nil
}

// GetGroupInviteCode returns the current code. GetGroupInviteLink is called with reset false.
func (e *Engine) GetGroupInviteCode(ctx context.Context, sessionID, groupJID string) (GroupInvite, error) {
	code, url, err := e.groupInvite(ctx, sessionID, groupJID, false)
	if err != nil {
		return GroupInvite{}, err
	}
	return GroupInvite{Status: "success", InviteCode: code, InviteURL: url}, nil
}

// RevokeGroupInviteCode resets the link. GetGroupInviteLink is called with reset true.
func (e *Engine) RevokeGroupInviteCode(ctx context.Context, sessionID, groupJID string) (GroupInviteRevoked, error) {
	code, url, err := e.groupInvite(ctx, sessionID, groupJID, true)
	if err != nil {
		return GroupInviteRevoked{}, err
	}
	return GroupInviteRevoked{
		Status: "success", Message: "Invite code revoked", NewInviteCode: code, NewInviteCodeURL: url,
	}, nil
}

// LeaveGroup leaves the group.
func (e *Engine) LeaveGroup(ctx context.Context, sessionID, groupJID string) (GroupAck, error) {
	api, err := e.groupClient(sessionID)
	if err != nil {
		return GroupAck{}, err
	}
	jid, err := parseGroupJID(groupJID)
	if err != nil {
		return GroupAck{}, err
	}
	if err := api.LeaveGroup(ctx, jid); err != nil {
		return GroupAck{}, groupOpErr(err, "leave group", "")
	}
	return GroupAck{Status: "success", Message: "Left group"}, nil
}

// UpdateGroupParticipants adds, removes, promotes or demotes. Each row is {status, jid}.
func (e *Engine) UpdateGroupParticipants(ctx context.Context, sessionID, groupJID string, participants []string, action whatsmeow.ParticipantChange) ([]GroupParticipantResult, error) {
	api, err := e.groupClient(sessionID)
	if err != nil {
		return nil, err
	}
	jid, err := parseGroupJID(groupJID)
	if err != nil {
		return nil, err
	}
	if err := supportedParticipantAction(action); err != nil {
		return nil, err
	}
	jids, err := parseUserJIDs(participants)
	if err != nil {
		return nil, err
	}
	changed, err := api.UpdateGroupParticipants(ctx, jid, jids, action)
	if err != nil {
		return nil, groupOpErr(err, "update group participants", "")
	}
	out := make([]GroupParticipantResult, 0, len(changed))
	for _, item := range changed {
		status := "200"
		if item.Error != 0 {
			status = strconv.Itoa(item.Error)
		}
		out = append(out, GroupParticipantResult{Status: status, JID: nonAD(item.JID)})
	}
	return out, nil
}

// SendGroupInvite sends the default invite text, or the caller message with the link appended, through Engine.Send.
// Link preview is on. A send failure is 400 "Failed to send group invite", except for a number without WhatsApp. The link and the JIDs are not logged.
func (e *Engine) SendGroupInvite(ctx context.Context, sessionID, groupJID, number, message string) (GroupInviteSent, error) {
	_, url, err := e.groupInvite(ctx, sessionID, groupJID, false)
	if err != nil {
		return GroupInviteSent{}, err
	}
	targets, err := parseUserJIDs([]string{number})
	if err != nil {
		return GroupInviteSent{}, err
	}
	text := "Join my group with this invite link 👇\n" + url
	if message != "" {
		text = message + "\n" + url
	}
	sent, err := e.Send(ctx, sessionID, SendRequest{
		To:              targets[0],
		Content:         &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String(text)}},
		Type:            "text",
		AutoLinkPreview: true,
	})
	if err != nil {
		return GroupInviteSent{}, groupOpErr(err, "", "Failed to send group invite")
	}
	if sent == nil || sent.Env == nil {
		return GroupInviteSent{}, apperr.Validation("Failed to send group invite")
	}
	body, err := SendResponseJSON(sent.Env)
	if err != nil {
		return GroupInviteSent{}, groupOpErr(err, "", "Failed to send group invite")
	}
	return GroupInviteSent{Status: "success", Message: body}, nil
}

func (e *Engine) groupInvite(ctx context.Context, sessionID, groupJID string, reset bool) (string, string, error) {
	api, err := e.groupClient(sessionID)
	if err != nil {
		return "", "", err
	}
	jid, err := parseGroupJID(groupJID)
	if err != nil {
		return "", "", err
	}
	link, err := api.GetGroupInviteLink(ctx, jid, reset)
	if err != nil {
		if reset {
			return "", "", groupOpErr(err, "revoke group invite", "")
		}
		return "", "", groupOpErr(err, "", "Failed to retrieve group invite code")
	}
	code, url, ok := inviteParts(link)
	if !ok {
		if reset {
			return "", "", errors.New("revoke group invite: empty code")
		}
		return "", "", apperr.Validation("Failed to retrieve group invite code")
	}
	return code, url, nil
}

// A missing runtime is disabled. send.go reports that case as disconnected; actions do not (§29).
func (e *Engine) groupClient(sessionID string) (groupAPI, error) {
	rt := e.runtime(sessionID)
	if rt == nil || !rt.enabledNow() {
		return nil, apperr.New(http.StatusConflict, apperr.CodeSessionNotEnabled, "Session is disabled")
	}
	rt.mu.Lock()
	cli := rt.client
	open := rt.status == "open"
	rt.mu.Unlock()
	api, ok := cli.(groupAPI)
	if !open || cli == nil || !ok {
		return nil, disconnected(nil)
	}
	return api, nil
}

func parseGroupJID(raw string) (types.JID, error) {
	created := jidutil.CreateJID(raw)
	if !jidutil.IsGroup(created) {
		return types.JID{}, apperr.Validation("Jid must be a group")
	}
	jid, err := types.ParseJID(created)
	if err != nil {
		return types.JID{}, apperr.BadRequest("Invalid JID")
	}
	return jid, nil
}

func parseUserJIDs(raw []string) ([]types.JID, error) {
	out := make([]types.JID, len(raw))
	for i, item := range raw {
		jid, err := types.ParseJID(jidutil.CreateJID(item))
		if err != nil {
			return nil, apperr.BadRequest("Invalid JID")
		}
		out[i] = jid
	}
	return out, nil
}

func supportedParticipantAction(action whatsmeow.ParticipantChange) error {
	switch action {
	case whatsmeow.ParticipantChangeAdd, whatsmeow.ParticipantChangeRemove, whatsmeow.ParticipantChangePromote, whatsmeow.ParticipantChangeDemote:
		return nil
	default:
		return fmt.Errorf("update group participants: unsupported action %q", action)
	}
}

// whatsmeow returns the full invite URL. TS returns only the code and builds the URL itself.
func inviteParts(link string) (string, string, bool) {
	code := strings.TrimPrefix(strings.TrimSpace(link), whatsmeow.InviteLinkPrefix)
	if code == "" || strings.ContainsAny(code, "/?#") {
		return "", "", false
	}
	return code, whatsmeow.InviteLinkPrefix + code, true
}

// A dropped socket stays 409. Other failures use validation when the route has a fixed 400 message.
func groupOpErr(err error, op, validation string) error {
	if err == nil {
		return nil
	}
	var app *apperr.Error
	if errors.As(err, &app) {
		if app.Code == apperr.CodeSessionNotConnected || app.Code == apperr.CodeSessionNotEnabled || app.Code == apperr.CodeRecipientNotOnWhatsApp {
			return err
		}
	}
	if errors.Is(err, whatsmeow.ErrNotConnected) || errors.Is(err, whatsmeow.ErrNotLoggedIn) || errors.Is(err, whatsmeow.ErrClientIsNil) {
		return disconnected(err)
	}
	if validation != "" {
		out := apperr.Validation(validation)
		out.Cause = err
		return out
	}
	return fmt.Errorf("%s: %w", op, err)
}
