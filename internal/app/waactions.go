package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/benalexb/zappaz-go/internal/httpapi"
	"github.com/benalexb/zappaz-go/internal/wa"
	"go.mau.fi/whatsmeow"
)

// chatInvitePrefix is what the HTTP layer prepends to an invite code.
// A code that already starts with it would be written twice.
const chatInvitePrefix = "https://chat.whatsapp.com/"

// ActionAdapter is the action routes' view of the WhatsApp engine.
// httpapi cannot import whatsmeow, and the engine group DTO is unexported.
type ActionAdapter struct {
	engine *wa.Engine
}

// NewActionAdapter binds engine to the action routes.
func NewActionAdapter(engine *wa.Engine) ActionAdapter {
	return ActionAdapter{engine: engine}
}

var _ httpapi.WhatsAppActions = ActionAdapter{}

func (a ActionAdapter) GetDisplayPicture(ctx context.Context, sessionID, identifier string) (httpapi.DisplayPicture, error) {
	picture, err := a.engine.GetDisplayPicture(ctx, sessionID, identifier)
	if err != nil {
		return httpapi.DisplayPicture{}, err
	}
	return httpapi.DisplayPicture{URL: picture.URL, Base64: picture.Base64}, nil
}

func (a ActionAdapter) UpdateDisplayPicture(ctx context.Context, sessionID, identifier, source string) error {
	_, err := a.engine.UpdateDisplayPicture(ctx, sessionID, identifier, wa.PictureSource{URL: source})
	return err
}

func (a ActionAdapter) UpdateProfileStatus(ctx context.Context, sessionID, status string) error {
	_, err := a.engine.UpdateProfileStatus(ctx, sessionID, status)
	return err
}

func (a ActionAdapter) UpdateProfileName(ctx context.Context, sessionID, name string) error {
	_, err := a.engine.UpdateProfileName(ctx, sessionID, name)
	return err
}

func (a ActionAdapter) IsOnWhatsApp(ctx context.Context, sessionID, jid string) (bool, error) {
	result, err := a.engine.IsOnWhatsApp(ctx, sessionID, jid)
	if err != nil {
		return false, err
	}
	return result.IsOnWhatsApp, nil
}

func (a ActionAdapter) GetAbout(ctx context.Context, sessionID, jid string) ([]httpapi.AboutEntry, error) {
	rows, err := a.engine.GetAbout(ctx, sessionID, jid)
	if err != nil {
		return nil, err
	}
	return aboutEntries(rows), nil
}

func (a ActionAdapter) BlockContact(ctx context.Context, sessionID, jid string) error {
	_, err := a.engine.BlockContact(ctx, sessionID, jid)
	return err
}

func (a ActionAdapter) UnblockContact(ctx context.Context, sessionID, jid string) error {
	_, err := a.engine.UnblockContact(ctx, sessionID, jid)
	return err
}

func (a ActionAdapter) ListGroups(ctx context.Context, sessionID string) ([]httpapi.GroupDTO, error) {
	groups, err := a.engine.ListGroups(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	return decodeGroups(groups)
}

func (a ActionAdapter) CreateGroup(ctx context.Context, sessionID string, in httpapi.CreateGroupInput) (httpapi.GroupDTO, error) {
	group, err := a.engine.CreateGroup(ctx, sessionID, in.Subject, optionalText(in.Description), in.Participants)
	if err != nil {
		return httpapi.GroupDTO{}, err
	}
	return decodeGroup(group)
}

func (a ActionAdapter) UpdateGroup(ctx context.Context, sessionID, jid string, in httpapi.UpdateGroupInput) error {
	_, err := a.engine.UpdateGroup(ctx, sessionID, jid, wa.UpdateGroupInput{
		Subject:               in.Subject,
		Description:           in.Description,
		OnlyAdminsCanPost:     in.OnlyAdminsCanPost,
		OnlyAdminsCanEditInfo: in.OnlyAdminsCanEditInfo,
	})
	return err
}

func (a ActionAdapter) SendGroupInvite(ctx context.Context, sessionID, jid string, in httpapi.GroupInviteInput) (json.RawMessage, error) {
	sent, err := a.engine.SendGroupInvite(ctx, sessionID, jid, in.Number, optionalText(in.Message))
	if err != nil {
		return nil, err
	}
	return messageJSON(sent.Message)
}

func (a ActionAdapter) UpdateGroupParticipants(ctx context.Context, sessionID, jid, action string, participants []string) ([]httpapi.ParticipantResult, error) {
	rows, err := a.engine.UpdateGroupParticipants(ctx, sessionID, jid, participants, participantChange(action))
	if err != nil {
		return nil, err
	}
	return participantResults(rows), nil
}

func (a ActionAdapter) GroupInviteCode(ctx context.Context, sessionID, jid string) (string, error) {
	invite, err := a.engine.GetGroupInviteCode(ctx, sessionID, jid)
	if err != nil {
		return "", err
	}
	return stripInviteCode(invite.InviteCode), nil
}

func (a ActionAdapter) RevokeGroupInviteCode(ctx context.Context, sessionID, jid string) (string, error) {
	revoked, err := a.engine.RevokeGroupInviteCode(ctx, sessionID, jid)
	if err != nil {
		return "", err
	}
	return stripInviteCode(revoked.NewInviteCode), nil
}

func (a ActionAdapter) LeaveGroup(ctx context.Context, sessionID, jid string) error {
	_, err := a.engine.LeaveGroup(ctx, sessionID, jid)
	return err
}

func (a ActionAdapter) GetPrivacy(ctx context.Context, sessionID string) (httpapi.PrivacySettings, error) {
	values, err := a.engine.GetPrivacy(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	return httpapi.PrivacySettings(values), nil
}

// setPrivacy drops the engine status body. The route writes the success JSON.
// category is the WhatsApp name: last, online, profile, status, readreceipts, groupadd.
func (a ActionAdapter) setPrivacy(ctx context.Context, sessionID, category, privacy string) error {
	_, err := a.engine.SetPrivacy(ctx, sessionID, category, privacy)
	return err
}

func (a ActionAdapter) UpdateLastSeenPrivacy(ctx context.Context, sessionID, privacy string) error {
	return a.setPrivacy(ctx, sessionID, "last", privacy)
}

func (a ActionAdapter) UpdateOnlinePrivacy(ctx context.Context, sessionID, privacy string) error {
	return a.setPrivacy(ctx, sessionID, "online", privacy)
}

func (a ActionAdapter) UpdateProfilePicturePrivacy(ctx context.Context, sessionID, privacy string) error {
	return a.setPrivacy(ctx, sessionID, "profile", privacy)
}

func (a ActionAdapter) UpdateStatusPrivacy(ctx context.Context, sessionID, privacy string) error {
	return a.setPrivacy(ctx, sessionID, "status", privacy)
}

func (a ActionAdapter) UpdateReadReceiptsPrivacy(ctx context.Context, sessionID, privacy string) error {
	return a.setPrivacy(ctx, sessionID, "readreceipts", privacy)
}

func (a ActionAdapter) UpdateGroupsAddPrivacy(ctx context.Context, sessionID, privacy string) error {
	return a.setPrivacy(ctx, sessionID, "groupadd", privacy)
}

func (a ActionAdapter) UpdateDefaultDisappearingMode(ctx context.Context, sessionID, mode string) error {
	_, err := a.engine.SetDefaultDisappearingMode(ctx, sessionID, mode)
	return err
}

// optionalText is "" when the field was omitted.
// An empty description skips the second group call. An empty invite message selects the engine default text.
func optionalText(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

// stripInviteCode removes a leading chat link. The route adds the prefix itself.
func stripInviteCode(code string) string {
	for strings.HasPrefix(code, chatInvitePrefix) {
		code = strings.TrimPrefix(code, chatInvitePrefix)
	}
	return code
}

// participantChange uses the route action. Those strings are the whatsmeow constants.
func participantChange(action string) whatsmeow.ParticipantChange {
	return whatsmeow.ParticipantChange(action)
}

func participantResults(rows []wa.GroupParticipantResult) []httpapi.ParticipantResult {
	if rows == nil {
		return nil
	}
	out := make([]httpapi.ParticipantResult, len(rows))
	for i, row := range rows {
		out[i] = httpapi.ParticipantResult{Status: row.Status, JID: row.JID}
	}
	return out
}

// aboutEntries leaves SetAt nil. User info has no status time (§29).
func aboutEntries(rows []wa.About) []httpapi.AboutEntry {
	if rows == nil {
		return nil
	}
	out := make([]httpapi.AboutEntry, len(rows))
	for i, row := range rows {
		out[i] = httpapi.AboutEntry{ID: row.ID, Status: httpapi.AboutStatus{Status: row.Status.Status}}
	}
	return out
}

func decodeGroup(src any) (httpapi.GroupDTO, error) {
	var out httpapi.GroupDTO
	if err := transferJSON(&out, src); err != nil {
		return httpapi.GroupDTO{}, err
	}
	return out, nil
}

func decodeGroups(src any) ([]httpapi.GroupDTO, error) {
	var out []httpapi.GroupDTO
	if err := transferJSON(&out, src); err != nil {
		return nil, err
	}
	return out, nil
}

func messageJSON(body map[string]any) (json.RawMessage, error) {
	raw, err := encodeJSON(body)
	if err != nil {
		return nil, fmt.Errorf("encode invite message: %w", err)
	}
	return raw, nil
}

func transferJSON(dst, src any) error {
	raw, err := encodeJSON(src)
	if err != nil {
		return fmt.Errorf("encode group: %w", err)
	}
	if err := json.Unmarshal(raw, dst); err != nil {
		return fmt.Errorf("decode group: %w", err)
	}
	return nil
}

// encodeJSON leaves '<' and '&' as characters. encoding/json escapes them unless HTML escaping is off.
func encodeJSON(v any) (json.RawMessage, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return json.RawMessage(bytes.TrimSuffix(buf.Bytes(), []byte("\n"))), nil
}
