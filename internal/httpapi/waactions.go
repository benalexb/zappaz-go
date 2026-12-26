package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/auth"
	"github.com/benalexb/zappaz-go/internal/jsutil"
	"github.com/benalexb/zappaz-go/internal/limits"
	"github.com/benalexb/zappaz-go/internal/outbound"
	"github.com/benalexb/zappaz-go/internal/validate"
	"github.com/go-chi/chi/v5"
)

const (
	// ParticipantAdd and the siblings are the Baileys participant actions.
	ParticipantAdd     = "add"
	ParticipantRemove  = "remove"
	ParticipantPromote = "promote"
	ParticipantDemote  = "demote"

	inviteLinkPrefix = "https://chat.whatsapp.com/"
	// pictureRefineChars keeps the media refine from failing the length checks.
	// Zod reports min, max and the refine together. outbound.MediaSource returns only the first.
	pictureRefineChars = 1 << 62
)

var (
	privacyContacts   = []string{"contacts", "all", "contact_blacklist", "none"}
	privacyOnline     = []string{"all", "match_last_seen"}
	privacyReceipts   = []string{"all", "none"}
	privacyGroups     = []string{"all", "contacts", "contact_blacklist"}
	disappearingModes = []string{"ONE_DAY", "ONE_WEEK", "THREE_MONTHS", "OFF"}
)

// MountWhatsAppActions registers profile, group and privacy routes.
// Guards are waGuards (rate, session, session auth, enabled, connected).
// The connected guard already answers 400. Handlers pass service errors to WriteError.
// maxBase64Chars and maxFileBytes are the configured media caps used by the picture source check.
func MountWhatsAppActions(r chi.Router, accounts *auth.Auth, lim *limiter, svc WhatsAppActions, maxBase64Chars, maxFileBytes int64) {
	h := waActionsAPI{svc: svc, maxBase64Chars: maxBase64Chars, maxFileBytes: maxFileBytes}
	guard := r.With(waGuards(accounts, lim))
	base := "/api/v1/session/{sessionId}"
	guard.Get(base+"/display-picture", h.getDisplayPicture)
	guard.Put(base+"/display-picture", h.updateDisplayPicture)
	guard.Put(base+"/update-profile-status", h.updateProfileStatus)
	guard.Put(base+"/update-profile-name", h.updateProfileName)
	guard.Get(base+"/is-on-whatsapp/{jid}", h.isOnWhatsApp)
	guard.Get(base+"/get-about/{jid}", h.getAbout)
	guard.Put(base+"/block-contact/{jid}", h.blockContact)
	guard.Put(base+"/unblock-contact/{jid}", h.unblockContact)
	guard.Get(base+"/group", h.listGroups)
	guard.Post(base+"/group", h.createGroup)
	guard.Put(base+"/group/{jid}", h.updateGroup)
	guard.Post(base+"/group/{jid}/send-invite", h.sendGroupInvite)
	guard.Post(base+"/group/{jid}/add", h.participants(ParticipantAdd))
	guard.Post(base+"/group/{jid}/remove", h.participants(ParticipantRemove))
	guard.Post(base+"/group/{jid}/promote", h.participants(ParticipantPromote))
	guard.Post(base+"/group/{jid}/demote", h.participants(ParticipantDemote))
	guard.Post(base+"/group/{jid}/invite-code", h.groupInviteCode)
	guard.Post(base+"/group/{jid}/invite-code-revoke", h.revokeGroupInviteCode)
	guard.Post(base+"/group/{jid}/leave", h.leaveGroup)
	guard.Get(base+"/privacy", h.getPrivacy)
	guard.Put(base+"/privacy/last-seen", h.privacy("Last seen privacy updated", privacyContacts, h.svc.UpdateLastSeenPrivacy))
	guard.Put(base+"/privacy/online", h.privacy("Online privacy updated", privacyOnline, h.svc.UpdateOnlinePrivacy))
	guard.Put(base+"/privacy/profile-picture", h.privacy("Profile picture privacy updated", privacyContacts, h.svc.UpdateProfilePicturePrivacy))
	guard.Put(base+"/privacy/status", h.privacy("Status privacy updated", privacyContacts, h.svc.UpdateStatusPrivacy))
	guard.Put(base+"/privacy/read-receipts", h.privacy("Read receipts privacy updated", privacyReceipts, h.svc.UpdateReadReceiptsPrivacy))
	guard.Put(base+"/privacy/groups-add", h.privacy("Groups add privacy updated", privacyGroups, h.svc.UpdateGroupsAddPrivacy))
	guard.Put(base+"/privacy/default-disappearing-mode", h.updateDisappearing)
}

// WhatsAppActions is the engine behind these routes.
// jid and identifier are the raw request values. CreateJID runs in the engine.
// action is ParticipantAdd, ParticipantRemove, ParticipantPromote or ParticipantDemote.
// SendGroupInvite returns the send-result JSON placed in "message".
// Nil slices are written as [] and a nil privacy map as {}.
type WhatsAppActions interface {
	GetDisplayPicture(ctx context.Context, sessionID, identifier string) (DisplayPicture, error)
	UpdateDisplayPicture(ctx context.Context, sessionID, identifier, source string) error
	UpdateProfileStatus(ctx context.Context, sessionID, status string) error
	UpdateProfileName(ctx context.Context, sessionID, name string) error
	IsOnWhatsApp(ctx context.Context, sessionID, jid string) (bool, error)
	GetAbout(ctx context.Context, sessionID, jid string) ([]AboutEntry, error)
	BlockContact(ctx context.Context, sessionID, jid string) error
	UnblockContact(ctx context.Context, sessionID, jid string) error

	ListGroups(ctx context.Context, sessionID string) ([]GroupDTO, error)
	CreateGroup(ctx context.Context, sessionID string, in CreateGroupInput) (GroupDTO, error)
	UpdateGroup(ctx context.Context, sessionID, jid string, in UpdateGroupInput) error
	SendGroupInvite(ctx context.Context, sessionID, jid string, in GroupInviteInput) (json.RawMessage, error)
	UpdateGroupParticipants(ctx context.Context, sessionID, jid, action string, participants []string) ([]ParticipantResult, error)
	GroupInviteCode(ctx context.Context, sessionID, jid string) (string, error)
	RevokeGroupInviteCode(ctx context.Context, sessionID, jid string) (string, error)
	LeaveGroup(ctx context.Context, sessionID, jid string) error

	GetPrivacy(ctx context.Context, sessionID string) (PrivacySettings, error)
	UpdateLastSeenPrivacy(ctx context.Context, sessionID, privacy string) error
	UpdateOnlinePrivacy(ctx context.Context, sessionID, privacy string) error
	UpdateProfilePicturePrivacy(ctx context.Context, sessionID, privacy string) error
	UpdateStatusPrivacy(ctx context.Context, sessionID, privacy string) error
	UpdateReadReceiptsPrivacy(ctx context.Context, sessionID, privacy string) error
	UpdateGroupsAddPrivacy(ctx context.Context, sessionID, privacy string) error
	UpdateDefaultDisappearingMode(ctx context.Context, sessionID, mode string) error
}

// DisplayPicture is the GET display-picture body.
type DisplayPicture struct {
	URL    string `json:"url"`
	Base64 string `json:"base64"`
}

// AboutEntry is one get-about row. SetAt stays null (§29: no timestamp).
type AboutEntry struct {
	ID     string      `json:"id"`
	Status AboutStatus `json:"status"`
}

// AboutStatus is the nested status object.
type AboutStatus struct {
	Status string  `json:"status"`
	SetAt  *string `json:"setAt"`
}

// GroupDTO is the group object from list and create. Nullability matches groups.upsert.
type GroupDTO struct {
	ID                  string             `json:"id"`
	AddressingMode      string             `json:"addressingMode"`
	Owner               *string            `json:"owner"`
	OwnerPN             *string            `json:"ownerPn"`
	Subject             string             `json:"subject"`
	SubjectOwner        *string            `json:"subjectOwner"`
	SubjectOwnerPN      *string            `json:"subjectOwnerPn"`
	SubjectTime         *int64             `json:"subjectTime"`
	Size                int                `json:"size"`
	Creation            *int64             `json:"creation"`
	Desc                *string            `json:"desc"`
	DescID              *string            `json:"descId"`
	DescOwner           *string            `json:"descOwner"`
	DescOwnerPN         *string            `json:"descOwnerPn"`
	DescTime            *int64             `json:"descTime"`
	LinkedParent        *string            `json:"linkedParent"`
	Restrict            bool               `json:"restrict"`
	Announce            bool               `json:"announce"`
	MemberAddMode       bool               `json:"memberAddMode"`
	JoinApprovalMode    bool               `json:"joinApprovalMode"`
	IsCommunity         bool               `json:"isCommunity"`
	IsCommunityAnnounce bool               `json:"isCommunityAnnounce"`
	Participants        []GroupParticipant `json:"participants"`
	EphemeralDuration   *uint32            `json:"ephemeralDuration,omitempty"`
}

// GroupParticipant is one member of GroupDTO.
type GroupParticipant struct {
	ID          string  `json:"id"`
	PhoneNumber *string `json:"phoneNumber"`
	LID         *string `json:"lid"`
	Admin       *string `json:"admin"`
}

// CreateGroupInput is the create-group body. A missing description is nil. Participants defaults to empty.
type CreateGroupInput struct {
	Subject      string
	Description  *string
	Participants []string
}

// UpdateGroupInput carries only the fields present in the body. False is set; a missing key is nil.
type UpdateGroupInput struct {
	Subject               *string
	Description           *string
	OnlyAdminsCanPost     *bool
	OnlyAdminsCanEditInfo *bool
}

// GroupInviteInput is the send-invite body. A missing message is nil.
type GroupInviteInput struct {
	Number  string
	Message *string
}

// ParticipantResult is one add, remove, promote or demote row. Status is a decimal string such as "200".
type ParticipantResult struct {
	Status string `json:"status"`
	JID    string `json:"jid"`
}

// PrivacySettings is the flat privacy map. Keys are WhatsApp category names; unknown categories stay omitted.
type PrivacySettings map[string]string

type waActionsAPI struct {
	svc            WhatsAppActions
	maxBase64Chars int64
	maxFileBytes   int64
}

type sentBody struct {
	Status  string          `json:"status"`
	Message json.RawMessage `json:"message"`
}

func (h waActionsAPI) getDisplayPicture(w http.ResponseWriter, r *http.Request) {
	identifier, err := parseIdentifierQuery(r.URL.Query())
	if err != nil {
		WriteError(w, r, err)
		return
	}
	picture, err := h.svc.GetDisplayPicture(r.Context(), chi.URLParam(r, "sessionId"), identifier)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, picture)
}

func (h waActionsAPI) updateDisplayPicture(w http.ResponseWriter, r *http.Request) {
	body, ok := readJSON(w, r)
	if !ok {
		return
	}
	identifier, source, err := ParseDisplayPicture(body, h.maxBase64Chars, h.maxFileBytes)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	if err := h.svc.UpdateDisplayPicture(r.Context(), chi.URLParam(r, "sessionId"), identifier, source); err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "success", "message": "Display picture updated"})
}

func (h waActionsAPI) updateProfileStatus(w http.ResponseWriter, r *http.Request) {
	body, ok := readJSON(w, r)
	if !ok {
		return
	}
	status, err := parseRequiredText(body, "status")
	if err != nil {
		WriteError(w, r, err)
		return
	}
	if err := h.svc.UpdateProfileStatus(r.Context(), chi.URLParam(r, "sessionId"), status); err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"status": "success", "message": "Profile status (about) updated", "profileStatus": status,
	})
}

func (h waActionsAPI) updateProfileName(w http.ResponseWriter, r *http.Request) {
	body, ok := readJSON(w, r)
	if !ok {
		return
	}
	name, err := parseRequiredText(body, "name")
	if err != nil {
		WriteError(w, r, err)
		return
	}
	if err := h.svc.UpdateProfileName(r.Context(), chi.URLParam(r, "sessionId"), name); err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"status": "success", "message": "Profile name updated", "name": name,
	})
}

func (h waActionsAPI) isOnWhatsApp(w http.ResponseWriter, r *http.Request) {
	on, err := h.svc.IsOnWhatsApp(r.Context(), chi.URLParam(r, "sessionId"), chi.URLParam(r, "jid"))
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"isOnWhatsApp": on})
}

func (h waActionsAPI) getAbout(w http.ResponseWriter, r *http.Request) {
	about, err := h.svc.GetAbout(r.Context(), chi.URLParam(r, "sessionId"), chi.URLParam(r, "jid"))
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeArray(w, about)
}

func (h waActionsAPI) blockContact(w http.ResponseWriter, r *http.Request) {
	h.setBlocked(w, r, true)
}

func (h waActionsAPI) unblockContact(w http.ResponseWriter, r *http.Request) {
	h.setBlocked(w, r, false)
}

func (h waActionsAPI) setBlocked(w http.ResponseWriter, r *http.Request, block bool) {
	jid := chi.URLParam(r, "jid")
	sessionID := chi.URLParam(r, "sessionId")
	verb := "unblocked"
	var err error
	if block {
		verb = "blocked"
		err = h.svc.BlockContact(r.Context(), sessionID, jid)
	} else {
		err = h.svc.UnblockContact(r.Context(), sessionID, jid)
	}
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "success", "message": "Contact " + jid + " " + verb})
}

func (h waActionsAPI) listGroups(w http.ResponseWriter, r *http.Request) {
	groups, err := h.svc.ListGroups(r.Context(), chi.URLParam(r, "sessionId"))
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeArray(w, groups)
}

func (h waActionsAPI) createGroup(w http.ResponseWriter, r *http.Request) {
	body, ok := readJSON(w, r)
	if !ok {
		return
	}
	in, err := parseCreateGroup(body)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	group, err := h.svc.CreateGroup(r.Context(), chi.URLParam(r, "sessionId"), in)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, group)
}

func (h waActionsAPI) updateGroup(w http.ResponseWriter, r *http.Request) {
	body, ok := readJSON(w, r)
	if !ok {
		return
	}
	in, err := parseUpdateGroup(body)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	if err := h.svc.UpdateGroup(r.Context(), chi.URLParam(r, "sessionId"), chi.URLParam(r, "jid"), in); err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "success", "message": "Group updated"})
}

func (h waActionsAPI) sendGroupInvite(w http.ResponseWriter, r *http.Request) {
	body, ok := readJSON(w, r)
	if !ok {
		return
	}
	in, err := parseGroupInvite(body)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	sent, err := h.svc.SendGroupInvite(r.Context(), chi.URLParam(r, "sessionId"), chi.URLParam(r, "jid"), in)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, sentBody{Status: "success", Message: sent})
}

func (h waActionsAPI) participants(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		raw, ok := readJSONAny(w, r)
		if !ok {
			return
		}
		items, err := parseParticipants(raw)
		if err != nil {
			WriteError(w, r, err)
			return
		}
		result, err := h.svc.UpdateGroupParticipants(r.Context(), chi.URLParam(r, "sessionId"), chi.URLParam(r, "jid"), action, items)
		if err != nil {
			WriteError(w, r, err)
			return
		}
		writeArray(w, result)
	}
}

func (h waActionsAPI) groupInviteCode(w http.ResponseWriter, r *http.Request) {
	code, err := h.svc.GroupInviteCode(r.Context(), chi.URLParam(r, "sessionId"), chi.URLParam(r, "jid"))
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"status": "success", "inviteCode": code, "inviteUrl": inviteLinkPrefix + code,
	})
}

func (h waActionsAPI) revokeGroupInviteCode(w http.ResponseWriter, r *http.Request) {
	code, err := h.svc.RevokeGroupInviteCode(r.Context(), chi.URLParam(r, "sessionId"), chi.URLParam(r, "jid"))
	if err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"status": "success", "message": "Invite code revoked",
		"newInviteCode": code, "newInviteCodeUrl": inviteLinkPrefix + code,
	})
}

func (h waActionsAPI) leaveGroup(w http.ResponseWriter, r *http.Request) {
	if err := h.svc.LeaveGroup(r.Context(), chi.URLParam(r, "sessionId"), chi.URLParam(r, "jid")); err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "success", "message": "Left group"})
}

func (h waActionsAPI) getPrivacy(w http.ResponseWriter, r *http.Request) {
	settings, err := h.svc.GetPrivacy(r.Context(), chi.URLParam(r, "sessionId"))
	if err != nil {
		WriteError(w, r, err)
		return
	}
	if settings == nil {
		settings = PrivacySettings{}
	}
	writeJSON(w, http.StatusOK, settings)
}

func (h waActionsAPI) privacy(message string, allowed []string, update func(context.Context, string, string) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, ok := readJSON(w, r)
		if !ok {
			return
		}
		value, err := enumValue(body, "privacy", allowed)
		if err != nil {
			WriteError(w, r, err)
			return
		}
		if err := update(r.Context(), chi.URLParam(r, "sessionId"), value); err != nil {
			WriteError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "success", "message": message, "privacy": value})
	}
}

func (h waActionsAPI) updateDisappearing(w http.ResponseWriter, r *http.Request) {
	body, ok := readJSON(w, r)
	if !ok {
		return
	}
	mode, err := enumValue(body, "mode", disappearingModes)
	if err != nil {
		WriteError(w, r, err)
		return
	}
	if err := h.svc.UpdateDefaultDisappearingMode(r.Context(), chi.URLParam(r, "sessionId"), mode); err != nil {
		WriteError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"status": "success", "message": "Default disappearing mode updated", "mode": mode,
	})
}

func parseIdentifierQuery(q url.Values) (string, error) {
	data := map[string]any{}
	if values, ok := q["identifier"]; ok && len(values) > 0 {
		data["identifier"] = values[0]
	}
	v := validate.New(data)
	identifier, _ := v.String("identifier").Required().Value()
	return identifier, v.Err()
}

// ParseDisplayPicture maps a picture body with the PUT rules and the configured media caps.
// MCP and the route must reject the same input.
func ParseDisplayPicture(body map[string]any, maxChars, maxBytes int64) (string, string, error) {
	v := validate.New(body)
	identifier, _ := v.String("identifier").Required().Value()
	source, sourceOK := v.String("source").Required().Value()
	issues := errorIssues(v.Err())
	if sourceOK {
		issues = append(issues, pictureSourceIssues(source, maxChars, maxBytes)...)
	}
	if err := invalidRequest(issues); err != nil {
		return "", "", err
	}
	return identifier, source, nil
}

func parseRequiredText(body map[string]any, key string) (string, error) {
	v := validate.New(body)
	value, _ := v.String(key).Required().Min(1).Value()
	return value, v.Err()
}

func parseCreateGroup(body map[string]any) (CreateGroupInput, error) {
	v := validate.New(body)
	subject, _ := v.String("subject").Required().Value()
	description, descriptionSet := v.String("description").Optional().Value()
	participants, parts := optionalStringArray(body, "participants")
	if err := invalidRequest(append(errorIssues(v.Err()), parts...)); err != nil {
		return CreateGroupInput{}, err
	}
	in := CreateGroupInput{Subject: subject, Participants: participants}
	if descriptionSet {
		in.Description = &description
	}
	return in, nil
}

func parseUpdateGroup(body map[string]any) (UpdateGroupInput, error) {
	v := validate.New(body)
	subject, subjectSet := v.String("subject").Optional().Value()
	description, descriptionSet := v.String("description").Optional().Value()
	post, postSet := v.Bool("onlyAdminsCanPost").Optional().Value()
	edit, editSet := v.Bool("onlyAdminsCanEditInfo").Optional().Value()
	if err := v.Err(); err != nil {
		return UpdateGroupInput{}, err
	}
	var in UpdateGroupInput
	if subjectSet {
		in.Subject = &subject
	}
	if descriptionSet {
		in.Description = &description
	}
	if postSet {
		in.OnlyAdminsCanPost = &post
	}
	if editSet {
		in.OnlyAdminsCanEditInfo = &edit
	}
	return in, nil
}

func parseGroupInvite(body map[string]any) (GroupInviteInput, error) {
	v := validate.New(body)
	number, _ := v.String("number").Required().Value()
	message, messageSet := v.String("message").Optional().Value()
	if err := v.Err(); err != nil {
		return GroupInviteInput{}, err
	}
	in := GroupInviteInput{Number: number}
	if messageSet {
		in.Message = &message
	}
	return in, nil
}

func parseParticipants(raw any) ([]string, error) {
	items, ok := raw.([]any)
	if !ok {
		return nil, invalidRequest([]apperr.Issue{typeIssue("", "array", valueKind(raw))})
	}
	if len(items) == 0 {
		return nil, invalidRequest([]apperr.Issue{{Path: "", Code: "too_small", Message: "No participants provided"}})
	}
	values, issues := stringItems(items, "")
	if err := invalidRequest(issues); err != nil {
		return nil, err
	}
	return values, nil
}

func optionalStringArray(body map[string]any, key string) ([]string, []apperr.Issue) {
	raw, exists := body[key]
	if !exists {
		return []string{}, nil
	}
	items, ok := raw.([]any)
	if !ok {
		return nil, []apperr.Issue{typeIssue(key, "array", valueKind(raw))}
	}
	return stringItems(items, key)
}

func stringItems(items []any, prefix string) ([]string, []apperr.Issue) {
	out := make([]string, 0, len(items))
	var issues []apperr.Issue
	for i, item := range items {
		value, ok := item.(string)
		if !ok {
			path := strconv.Itoa(i)
			if prefix != "" {
				path = prefix + "." + path
			}
			issues = append(issues, typeIssue(path, "string", valueKind(item)))
			continue
		}
		out = append(out, value)
	}
	return out, issues
}

func enumValue(body map[string]any, key string, allowed []string) (string, error) {
	if value, ok := body[key].(string); ok {
		for _, item := range allowed {
			if value == item {
				return value, nil
			}
		}
	}
	return "", invalidRequest([]apperr.Issue{{Path: key, Code: "invalid_value", Message: enumMessage(allowed)}})
}

func enumMessage(allowed []string) string {
	quoted := make([]string, len(allowed))
	for i, value := range allowed {
		quoted[i] = strconv.Quote(value)
	}
	return "Invalid option: expected one of " + strings.Join(quoted, "|")
}

func pictureSourceIssues(value string, maxChars, maxBytes int64) []apperr.Issue {
	var issues []apperr.Issue
	n := int64(jsutil.LenUTF16(value))
	if n < 1 {
		issues = append(issues, apperr.Issue{
			Path: "source", Code: "too_small", Message: "Too small: expected string to have >=1 characters",
		})
	}
	limit := maxChars + 1024
	if n > limit {
		issues = append(issues, apperr.Issue{
			Path: "source", Code: "too_big", Message: "Too big: expected string to have <=" + strconv.FormatInt(limit, 10) + " characters",
		})
	}
	if pictureRefineFails(value, maxBytes) {
		issues = append(issues, apperr.Issue{
			Path: "source", Code: "custom", Message: "Expected base64 media or a permitted HTTP/HTTPS URL",
		})
	}
	return issues
}

func pictureRefineFails(value string, maxBytes int64) bool {
	if jsutil.LenUTF16(value) < 1 {
		return true
	}
	return outbound.MediaSource(value, pictureRefineChars, maxBytes) != nil
}

// valueKind is received, except JSON null. received reports null as object.
func valueKind(raw any) string {
	if raw == nil {
		return "null"
	}
	return received(raw)
}

// readJSONAny accepts a JSON array. readJSON rejects anything that is not an object.
func readJSONAny(w http.ResponseWriter, r *http.Request) (any, bool) {
	dec := json.NewDecoder(r.Body)
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		if errors.Is(err, io.EOF) {
			WriteError(w, r, apperr.BadRequest("Invalid JSON"))
			return nil, false
		}
		if errors.Is(err, limits.ErrBodyTooLarge) || errors.Is(err, limits.ErrBodyTimeout) || errors.Is(err, limits.ErrCapacity) {
			WriteError(w, r, bodyError(err))
			return nil, false
		}
		WriteError(w, r, apperr.BadRequest("Invalid JSON"))
		return nil, false
	}
	return v, true
}

// writeArray forces an empty slice. A nil slice would encode as null.
func writeArray[T any](w http.ResponseWriter, items []T) {
	if items == nil {
		items = []T{}
	}
	writeJSON(w, http.StatusOK, items)
}
