package wa

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/benalexb/zappaz-go/internal/limits"
	"github.com/benalexb/zappaz-go/internal/outbound"
	"github.com/benalexb/zappaz-go/internal/wa/jidutil"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

const (
	msgPictureDenied  = "Access denied to update display picture. If you are updating a group, make sure you are an admin and the group exists."
	msgPictureMissing = "Display picture not found"
	msgInvalidSource  = "Invalid media source, must be a URL or base64 string"
	msgInvalidJID     = "Invalid JID"
	msgDisappear      = "Default disappearing mode updated"

	disappearDay    = 86400 * time.Second
	disappearWeek   = 604800 * time.Second
	disappearMonths = 7776000 * time.Second
)

// PictureSource is the new display picture.
// A non-empty URL is fetched through the SSRF client. Otherwise Bytes are the image.
type PictureSource struct {
	URL   string
	Bytes []byte
}

// StatusMessage is a TS success body that only carries status and message.
type StatusMessage struct {
	Status  string `json:"status"`
	Message string `json:"message"`
}

// ProfileNameResult is the push-name update body.
type ProfileNameResult struct {
	Status  string `json:"status"`
	Message string `json:"message"`
	Name    string `json:"name"`
}

// ProfileStatusResult is the about-text update body.
type ProfileStatusResult struct {
	Status        string `json:"status"`
	Message       string `json:"message"`
	ProfileStatus string `json:"profileStatus"`
}

// PrivacyChange is one privacy-setting update body.
type PrivacyChange struct {
	Status  string `json:"status"`
	Message string `json:"message"`
	Privacy string `json:"privacy"`
}

// DisappearingModeResult is the default-timer update body.
type DisappearingModeResult struct {
	Status  string `json:"status"`
	Message string `json:"message"`
	Mode    string `json:"mode"`
}

// OnWhatsAppResult reports whether a phone number is registered.
type OnWhatsAppResult struct {
	IsOnWhatsApp bool `json:"isOnWhatsApp"`
}

// DisplayPicture is a downloaded profile or group photo.
type DisplayPicture struct {
	URL    string `json:"url"`
	Base64 string `json:"base64"`
}

// About is one contact status.
type About struct {
	ID     string      `json:"id"`
	Status AboutStatus `json:"status"`
}

// AboutStatus is the text WhatsApp shows for a contact.
// SetAt stays nil: the user-info result has no status time.
type AboutStatus struct {
	Status string  `json:"status"`
	SetAt  *string `json:"setAt"`
}

// sessionActions is the whatsmeow surface these calls need.
// It stays off Client so connect-only fakes do not stub it.
type sessionActions interface {
	SendAppState(ctx context.Context, patch appstate.PatchInfo) error
	SetStatusMessage(ctx context.Context, status types.SetStatusInput) error
	SetGroupPhoto(ctx context.Context, jid types.JID, avatar []byte) (string, error)
	GetProfilePictureInfo(ctx context.Context, jid types.JID, params *whatsmeow.GetProfilePictureParams) (*types.ProfilePictureInfo, error)
	IsOnWhatsApp(ctx context.Context, phones []string) ([]types.IsOnWhatsAppResponse, error)
	GetUserInfo(ctx context.Context, jids []types.JID) (map[types.JID]types.UserInfo, error)
	UpdateBlocklist(ctx context.Context, jid types.JID, action events.BlocklistChangeAction, dhash string) (*types.Blocklist, error)
	TryFetchPrivacySettings(ctx context.Context, ignoreCache bool) (*types.PrivacySettings, error)
	SetPrivacySetting(ctx context.Context, name types.PrivacySettingType, value types.PrivacySetting) (types.PrivacySettings, error)
	SetDefaultDisappearingTimer(ctx context.Context, timer time.Duration) error
}

func (m *meowClient) SendAppState(ctx context.Context, patch appstate.PatchInfo) error {
	return m.cli.SendAppState(ctx, patch)
}

func (m *meowClient) SetStatusMessage(ctx context.Context, status types.SetStatusInput) error {
	return m.cli.SetStatusMessage(ctx, status)
}

func (m *meowClient) SetGroupPhoto(ctx context.Context, jid types.JID, avatar []byte) (string, error) {
	return m.cli.SetGroupPhoto(ctx, jid, avatar)
}

func (m *meowClient) GetProfilePictureInfo(ctx context.Context, jid types.JID, params *whatsmeow.GetProfilePictureParams) (*types.ProfilePictureInfo, error) {
	return m.cli.GetProfilePictureInfo(ctx, jid, params)
}

func (m *meowClient) IsOnWhatsApp(ctx context.Context, phones []string) ([]types.IsOnWhatsAppResponse, error) {
	return m.cli.IsOnWhatsApp(ctx, phones)
}

func (m *meowClient) GetUserInfo(ctx context.Context, jids []types.JID) (map[types.JID]types.UserInfo, error) {
	return m.cli.GetUserInfo(ctx, jids)
}

func (m *meowClient) UpdateBlocklist(ctx context.Context, jid types.JID, action events.BlocklistChangeAction, dhash string) (*types.Blocklist, error) {
	return m.cli.UpdateBlocklist(ctx, jid, action, dhash)
}

func (m *meowClient) TryFetchPrivacySettings(ctx context.Context, ignoreCache bool) (*types.PrivacySettings, error) {
	return m.cli.TryFetchPrivacySettings(ctx, ignoreCache)
}

func (m *meowClient) SetPrivacySetting(ctx context.Context, name types.PrivacySettingType, value types.PrivacySetting) (types.PrivacySettings, error) {
	return m.cli.SetPrivacySetting(ctx, name, value)
}

func (m *meowClient) SetDefaultDisappearingTimer(ctx context.Context, timer time.Duration) error {
	return m.cli.SetDefaultDisappearingTimer(ctx, timer)
}

// UpdateProfileName sets the account push name.
func (e *Engine) UpdateProfileName(ctx context.Context, sessionID, name string) (ProfileNameResult, error) {
	_, cli, err := e.actionSlot(sessionID)
	if err != nil {
		return ProfileNameResult{}, err
	}
	if err := cli.SendAppState(ctx, appstate.BuildSettingPushName(name)); err != nil {
		return ProfileNameResult{}, err
	}
	return ProfileNameResult{Status: "success", Message: "Profile name updated", Name: name}, nil
}

// UpdateProfileStatus sets the account about text.
func (e *Engine) UpdateProfileStatus(ctx context.Context, sessionID, status string) (ProfileStatusResult, error) {
	_, cli, err := e.actionSlot(sessionID)
	if err != nil {
		return ProfileStatusResult{}, err
	}
	text := status
	if err := cli.SetStatusMessage(ctx, types.SetStatusInput{Text: &text}); err != nil {
		return ProfileStatusResult{}, err
	}
	return ProfileStatusResult{Status: "success", Message: "Profile status (about) updated", ProfileStatus: status}, nil
}

// UpdateDisplayPicture replaces this account's photo, or a group's when identifier is a group.
func (e *Engine) UpdateDisplayPicture(ctx context.Context, sessionID, identifier string, source PictureSource) (StatusMessage, error) {
	rt, cli, err := e.actionSlot(sessionID)
	if err != nil {
		return StatusMessage{}, err
	}
	jid, err := actionJID(identifier)
	if err != nil {
		return StatusMessage{}, err
	}
	raw, err := pictureBytes(ctx, source)
	if err != nil {
		return StatusMessage{}, err
	}
	release, ok := limits.TryMedia()
	if !ok {
		return StatusMessage{}, apperr.RateLimited("Resource capacity exceeded; retry later")
	}
	defer release()
	jpeg, err := profileJPEG(raw)
	if err != nil {
		return StatusMessage{}, err
	}
	// Baileys omits the iq target when the photo belongs to this account. EmptyJID does that.
	target := jid
	if sameAccount(rt, jid) {
		target = types.EmptyJID
	}
	if _, err := cli.SetGroupPhoto(ctx, target, jpeg); err != nil {
		if whatsApp401(err) {
			return StatusMessage{}, apperr.BadRequest(msgPictureDenied)
		}
		return StatusMessage{}, err
	}
	return StatusMessage{Status: "success", Message: "Display picture updated"}, nil
}

// GetDisplayPicture downloads the full-size photo for identifier.
func (e *Engine) GetDisplayPicture(ctx context.Context, sessionID, identifier string) (DisplayPicture, error) {
	_, cli, err := e.actionSlot(sessionID)
	if err != nil {
		return DisplayPicture{}, err
	}
	jid, err := actionJID(identifier)
	if err != nil {
		return DisplayPicture{}, err
	}
	info, err := cli.GetProfilePictureInfo(ctx, jid, &whatsmeow.GetProfilePictureParams{Preview: false})
	if err != nil {
		if errors.Is(err, whatsmeow.ErrProfilePictureNotSet) || errors.Is(err, whatsmeow.ErrProfilePictureUnauthorized) {
			return DisplayPicture{}, apperr.NotFound(msgPictureMissing)
		}
		return DisplayPicture{}, err
	}
	if info == nil || info.URL == "" {
		return DisplayPicture{}, apperr.NotFound(msgPictureMissing)
	}
	body, err := downloadDisplayPicture(ctx, info.URL)
	if err != nil {
		return DisplayPicture{}, err
	}
	return DisplayPicture{URL: info.URL, Base64: base64.StdEncoding.EncodeToString(body)}, nil
}

// IsOnWhatsApp reports whether a phone JID is registered. Other identifiers are rejected.
func (e *Engine) IsOnWhatsApp(ctx context.Context, sessionID, identifier string) (OnWhatsAppResult, error) {
	_, cli, err := e.actionSlot(sessionID)
	if err != nil {
		return OnWhatsAppResult{}, err
	}
	jid, err := actionJID(identifier)
	if err != nil {
		return OnWhatsAppResult{}, err
	}
	if jid.Server != types.DefaultUserServer || jid.User == "" {
		return OnWhatsAppResult{}, apperr.BadRequest(msgInvalidJID)
	}
	rows, err := cli.IsOnWhatsApp(ctx, lookupForms(jid.User))
	if err != nil {
		return OnWhatsAppResult{}, err
	}
	on := slices.ContainsFunc(rows, func(row types.IsOnWhatsAppResponse) bool { return row.IsIn })
	return OnWhatsAppResult{IsOnWhatsApp: on}, nil
}

// GetAbout reads one contact's status text. A missing row is 404.
func (e *Engine) GetAbout(ctx context.Context, sessionID, identifier string) ([]About, error) {
	_, cli, err := e.actionSlot(sessionID)
	if err != nil {
		return nil, err
	}
	jid, err := actionJID(identifier)
	if err != nil {
		return nil, err
	}
	rows, err := cli.GetUserInfo(ctx, []types.JID{jid})
	if err != nil {
		return nil, err
	}
	info, ok := rows[jid]
	if !ok {
		return nil, apperr.NotFound("Unable to determine status of contact: " + identifier)
	}
	return []About{{ID: jid.String(), Status: AboutStatus{Status: info.Status, SetAt: nil}}}, nil
}

// BlockContact blocks identifier.
func (e *Engine) BlockContact(ctx context.Context, sessionID, identifier string) (StatusMessage, error) {
	return e.setBlocked(ctx, sessionID, identifier, events.BlocklistChangeActionBlock, "blocked")
}

// UnblockContact removes identifier from the block list.
func (e *Engine) UnblockContact(ctx context.Context, sessionID, identifier string) (StatusMessage, error) {
	return e.setBlocked(ctx, sessionID, identifier, events.BlocklistChangeActionUnblock, "unblocked")
}

func (e *Engine) setBlocked(ctx context.Context, sessionID, identifier string, action events.BlocklistChangeAction, verb string) (StatusMessage, error) {
	_, cli, err := e.actionSlot(sessionID)
	if err != nil {
		return StatusMessage{}, err
	}
	jid, err := actionJID(identifier)
	if err != nil {
		return StatusMessage{}, err
	}
	_, err = cli.UpdateBlocklist(ctx, jid, action, "")
	if errors.Is(err, whatsmeow.ErrRecipientNotOnWhatsApp) {
		if jid, err = knownNumber(ctx, cli, jid, err); err == nil {
			_, err = cli.UpdateBlocklist(ctx, jid, action, "")
		}
	}
	if err != nil {
		if missing := notOnWhatsApp(err); missing != nil {
			return StatusMessage{}, missing
		}
		return StatusMessage{}, err
	}
	return StatusMessage{Status: "success", Message: "Contact " + identifier + " " + verb}, nil
}

// GetPrivacy returns the known WhatsApp privacy categories. Unknown keys are omitted.
func (e *Engine) GetPrivacy(ctx context.Context, sessionID string) (map[string]string, error) {
	_, cli, err := e.actionSlot(sessionID)
	if err != nil {
		return nil, err
	}
	settings, err := cli.TryFetchPrivacySettings(ctx, true)
	if err != nil {
		return nil, err
	}
	return privacyValues(settings), nil
}

// SetPrivacy updates one category. category is the WhatsApp name (last, online, profile, status, readreceipts, groupadd).
func (e *Engine) SetPrivacy(ctx context.Context, sessionID, category, value string) (PrivacyChange, error) {
	_, cli, err := e.actionSlot(sessionID)
	if err != nil {
		return PrivacyChange{}, err
	}
	kind, message, ok := privacyKind(category)
	if !ok {
		return PrivacyChange{}, apperr.BadRequest("Invalid request")
	}
	if _, err := cli.SetPrivacySetting(ctx, kind, types.PrivacySetting(value)); err != nil {
		return PrivacyChange{}, err
	}
	return PrivacyChange{Status: "success", Message: message, Privacy: value}, nil
}

// SetDefaultDisappearingMode sets the account default timer. mode is ONE_DAY, ONE_WEEK, THREE_MONTHS, or OFF.
func (e *Engine) SetDefaultDisappearingMode(ctx context.Context, sessionID, mode string) (DisappearingModeResult, error) {
	_, cli, err := e.actionSlot(sessionID)
	if err != nil {
		return DisappearingModeResult{}, err
	}
	timer, ok := disappearingDuration(mode)
	if !ok {
		return DisappearingModeResult{}, apperr.BadRequest("Invalid request")
	}
	if err := cli.SetDefaultDisappearingTimer(ctx, timer); err != nil {
		return DisappearingModeResult{}, err
	}
	return DisappearingModeResult{Status: "success", Message: msgDisappear, Mode: mode}, nil
}

func (e *Engine) actionSlot(sessionID string) (*Runtime, sessionActions, error) {
	rt := e.runtime(sessionID)
	if rt == nil {
		return nil, nil, sessionDisabled()
	}
	rt.mu.Lock()
	enabled := rt.enabled
	open := rt.status == "open"
	cli := rt.client
	rt.mu.Unlock()
	if !enabled {
		return nil, nil, sessionDisabled()
	}
	if !open || cli == nil {
		return nil, nil, disconnected(nil)
	}
	actions, ok := cli.(sessionActions)
	if !ok {
		return nil, nil, fmt.Errorf("whatsapp profile actions are unavailable")
	}
	return rt, actions, nil
}

func sessionDisabled() error {
	return apperr.New(http.StatusConflict, apperr.CodeSessionNotEnabled, "Session is disabled")
}

func actionJID(identifier string) (types.JID, error) {
	parsed, err := types.ParseJID(jidutil.CreateJID(identifier))
	if err != nil || parsed.Server == "" {
		return types.EmptyJID, apperr.BadRequest(msgInvalidJID)
	}
	return parsed.ToNonAD(), nil
}

func sameAccount(rt *Runtime, jid types.JID) bool {
	rt.mu.Lock()
	own, alt := rt.jid, rt.jidAlt
	rt.mu.Unlock()
	id := jidutil.NormalizedUser(jid.ToNonAD().String())
	if id == "" {
		return false
	}
	if own != "" && jidutil.NormalizedUser(own) == id {
		return true
	}
	return alt != "" && jidutil.NormalizedUser(alt) == id
}

func pictureBytes(ctx context.Context, source PictureSource) ([]byte, error) {
	if source.URL != "" {
		data, _, err := outbound.DecodeMediaSource(ctx, source.URL, "")
		return data, err
	}
	if len(source.Bytes) == 0 {
		return nil, apperr.BadRequest(msgInvalidSource)
	}
	return source.Bytes, nil
}

func whatsApp401(err error) bool {
	var iq *whatsmeow.IQError
	return errors.As(err, &iq) && iq.Code == http.StatusUnauthorized
}

// fetchPicture downloads a WhatsApp CDN URL. Tests replace it; production refuses private addresses.
var fetchPicture = fetchPictureOutbound

func fetchPictureOutbound(ctx context.Context, rawURL string) (int, []byte, error) {
	cfg, err := config.Load()
	if err != nil {
		return 0, nil, fmt.Errorf("display picture limit: %w", err)
	}
	client := outbound.New(outbound.Options{AllowPrivate: false})
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return 0, nil, fmt.Errorf("display picture request: %w", err)
	}
	resp, err := client.Do(ctx, req, cfg.MediaMaxFileSizeBytes)
	if resp == nil {
		if err == nil {
			return 0, nil, errors.New("empty display picture response")
		}
		return 0, nil, err
	}
	return resp.Status, resp.Body, err
}

func downloadDisplayPicture(ctx context.Context, rawURL string) ([]byte, error) {
	status, body, err := fetchPicture(ctx, rawURL)
	if status >= http.StatusOK && status < http.StatusMultipleChoices {
		return body, err
	}
	if status != 0 {
		return nil, apperr.NotFound(msgPictureMissing)
	}
	if err != nil {
		return nil, err
	}
	return nil, apperr.NotFound(msgPictureMissing)
}

func privacyValues(settings *types.PrivacySettings) map[string]string {
	out := map[string]string{}
	if settings == nil {
		return out
	}
	pairs := []struct {
		key   string
		value types.PrivacySetting
	}{
		{string(types.PrivacySettingTypeLastSeen), settings.LastSeen},
		{string(types.PrivacySettingTypeOnline), settings.Online},
		{string(types.PrivacySettingTypeProfile), settings.Profile},
		{string(types.PrivacySettingTypeStatus), settings.Status},
		{string(types.PrivacySettingTypeGroupAdd), settings.GroupAdd},
		{string(types.PrivacySettingTypeReadReceipts), settings.ReadReceipts},
		{string(types.PrivacySettingTypeCallAdd), settings.CallAdd},
		{string(types.PrivacySettingTypeMessages), settings.Messages},
		{string(types.PrivacySettingTypeDefense), settings.Defense},
		{string(types.PrivacySettingTypeStickers), settings.Stickers},
	}
	for _, pair := range pairs {
		if pair.value == "" {
			continue
		}
		out[pair.key] = string(pair.value)
	}
	return out
}

func privacyKind(category string) (types.PrivacySettingType, string, bool) {
	switch types.PrivacySettingType(category) {
	case types.PrivacySettingTypeLastSeen:
		return types.PrivacySettingTypeLastSeen, "Last seen privacy updated", true
	case types.PrivacySettingTypeOnline:
		return types.PrivacySettingTypeOnline, "Online privacy updated", true
	case types.PrivacySettingTypeProfile:
		return types.PrivacySettingTypeProfile, "Profile picture privacy updated", true
	case types.PrivacySettingTypeStatus:
		return types.PrivacySettingTypeStatus, "Status privacy updated", true
	case types.PrivacySettingTypeReadReceipts:
		return types.PrivacySettingTypeReadReceipts, "Read receipts privacy updated", true
	case types.PrivacySettingTypeGroupAdd:
		return types.PrivacySettingTypeGroupAdd, "Groups add privacy updated", true
	default:
		return "", "", false
	}
}

func disappearingDuration(mode string) (time.Duration, bool) {
	switch mode {
	case "ONE_DAY":
		return disappearDay, true
	case "ONE_WEEK":
		return disappearWeek, true
	case "THREE_MONTHS":
		return disappearMonths, true
	case "OFF":
		return 0, true
	default:
		return 0, false
	}
}
