package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/auth"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
	"github.com/go-chi/chi/v5"
)

func TestActionRoutesMounted(t *testing.T) {
	pool := testdb.New(t)
	srv := New(sessionTestConfig(), pool, WithActions(&actionFake{}))
	t.Cleanup(srv.Close)
	anon := sessionCall(t, srv, http.MethodGet, "/api/v1/session/sess-1/privacy", "", nil, "")
	if anon.Code == http.StatusNotFound {
		t.Fatalf("privacy route is not mounted: %d %s", anon.Code, anon.Body)
	}
	if anon.Code != http.StatusUnauthorized {
		t.Fatalf("anon %d %s", anon.Code, anon.Body)
	}
}

func TestWhatsAppActions(t *testing.T) {
	pool := testdb.New(t)
	cfg := sessionTestConfig()
	ctx, cancel := context.WithCancel(context.Background())
	accounts := auth.New(pool, cfg, WriteError, ctx)
	fake := &actionFake{}
	connected := true
	accounts.Connected = func(string) bool { return connected }
	router := chi.NewRouter()
	router.Handle("/api/auth/*", accounts)
	const mediaMB int64 = 25
	mediaBytes := mediaMB * 1024 * 1024
	MountWhatsAppActions(router, accounts, newLimiter(ctx), fake, 4*((mediaBytes+2)/3), mediaBytes)
	srv := &Server{handler: stripSlash(router), stop: cancel}
	t.Cleanup(srv.Close)

	insertAccount(t, pool, "actions@example.com", "password1", "USER")
	cookie := sessionSignIn(t, srv, "actions@example.com")
	session := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: accountID(t, pool, "actions@example.com")})
	base := "/api/v1/session/" + session.ID
	contactJID := "5511999999999"
	groupJID := "123456789012345678"
	phone := "+55 (11) 98888-7777"
	groupPath := base + "/group/" + groupJID

	anon := sessionCall(t, srv, http.MethodGet, base+"/privacy", "", nil, "")
	if anon.Code != http.StatusUnauthorized || !strings.Contains(anon.Body.String(), "Access denied") {
		t.Fatalf("anonymous %d %s", anon.Code, anon.Body)
	}
	if len(fake.calls) != 0 {
		t.Fatalf("anonymous called the service: %+v", fake.calls)
	}

	if _, err := pool.Exec(t.Context(), `UPDATE wa_sessions SET enabled = false WHERE id = $1`, session.ID); err != nil {
		t.Fatal(err)
	}
	connected = false
	disabled := sessionCall(t, srv, http.MethodGet, base+"/privacy", "", cookie, "")
	if disabled.Code != http.StatusBadRequest || !strings.Contains(disabled.Body.String(), "Session not enabled") || strings.Contains(disabled.Body.String(), "SESSION_NOT_CONNECTED") {
		t.Fatalf("disabled %d %s", disabled.Code, disabled.Body)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE wa_sessions SET enabled = true WHERE id = $1`, session.ID); err != nil {
		t.Fatal(err)
	}
	offline := sessionCall(t, srv, http.MethodGet, base+"/privacy", "", cookie, "")
	if offline.Code != http.StatusBadRequest || !strings.Contains(offline.Body.String(), `"code":"BAD_REQUEST"`) || !strings.Contains(offline.Body.String(), "Session not connected") || strings.Contains(offline.Body.String(), "SESSION_NOT_CONNECTED") {
		t.Fatalf("offline %d %s", offline.Code, offline.Body)
	}
	if len(fake.calls) != 0 {
		t.Fatalf("guard called the service: %+v", fake.calls)
	}
	connected = true

	badJSON := sessionCall(t, srv, http.MethodPut, base+"/update-profile-name", `{`, cookie, "")
	if badJSON.Code != http.StatusBadRequest || !strings.Contains(badJSON.Body.String(), `"code":"BAD_REQUEST"`) || !strings.Contains(badJSON.Body.String(), "Invalid JSON") {
		t.Fatalf("json %d %s", badJSON.Code, badJSON.Body)
	}
	sameActionIssues(t, sessionCall(t, srv, http.MethodPut, base+"/update-profile-name", `{"name":""}`, cookie, "").Body.String(), []apperr.Issue{
		{Path: "name", Code: "too_small", Message: "Too small: expected string to have >=1 characters"},
	})
	sameActionIssues(t, sessionCall(t, srv, http.MethodPut, base+"/display-picture", `{"identifier":"x","source":""}`, cookie, "").Body.String(), []apperr.Issue{
		{Path: "source", Code: "too_small", Message: "Too small: expected string to have >=1 characters"},
		{Path: "source", Code: "custom", Message: "Expected base64 media or a permitted HTTP/HTTPS URL"},
	})
	sameActionIssues(t, sessionCall(t, srv, http.MethodPut, base+"/display-picture", `{"identifier":"x","source":"not a url"}`, cookie, "").Body.String(), []apperr.Issue{
		{Path: "source", Code: "custom", Message: "Expected base64 media or a permitted HTTP/HTTPS URL"},
	})
	sameActionIssues(t, sessionCall(t, srv, http.MethodGet, base+"/display-picture", "", cookie, "").Body.String(), []apperr.Issue{
		{Path: "identifier", Code: "invalid_type", Message: "Invalid input: expected string, received undefined"},
	})
	sameActionIssues(t, sessionCall(t, srv, http.MethodPost, base+"/group", `{}`, cookie, "").Body.String(), []apperr.Issue{
		{Path: "subject", Code: "invalid_type", Message: "Invalid input: expected string, received undefined"},
	})
	sameActionIssues(t, sessionCall(t, srv, http.MethodPut, groupPath, `{"onlyAdminsCanPost":"false"}`, cookie, "").Body.String(), []apperr.Issue{
		{Path: "onlyAdminsCanPost", Code: "invalid_type", Message: "Invalid input: expected boolean, received string"},
	})
	arrayJSON := sessionCall(t, srv, http.MethodPost, groupPath+"/add", `{`, cookie, "")
	if arrayJSON.Code != http.StatusBadRequest || !strings.Contains(arrayJSON.Body.String(), "Invalid JSON") || strings.Contains(arrayJSON.Body.String(), "VALIDATION_ERROR") {
		t.Fatalf("array json %d %s", arrayJSON.Code, arrayJSON.Body)
	}
	sameActionIssues(t, sessionCall(t, srv, http.MethodPost, groupPath+"/add", `{}`, cookie, "").Body.String(), []apperr.Issue{
		{Path: "", Code: "invalid_type", Message: "Invalid input: expected array, received object"},
	})
	sameActionIssues(t, sessionCall(t, srv, http.MethodPost, groupPath+"/add", `[]`, cookie, "").Body.String(), []apperr.Issue{
		{Path: "", Code: "too_small", Message: "No participants provided"},
	})
	sameActionIssues(t, sessionCall(t, srv, http.MethodPut, base+"/privacy/last-seen", `{"privacy":1}`, cookie, "").Body.String(), []apperr.Issue{
		{Path: "privacy", Code: "invalid_value", Message: `Invalid option: expected one of "contacts"|"all"|"contact_blacklist"|"none"`},
	})
	sameActionIssues(t, sessionCall(t, srv, http.MethodPut, base+"/privacy/online", `{"privacy":"none"}`, cookie, "").Body.String(), []apperr.Issue{
		{Path: "privacy", Code: "invalid_value", Message: `Invalid option: expected one of "all"|"match_last_seen"`},
	})
	sameActionIssues(t, sessionCall(t, srv, http.MethodPut, base+"/privacy/default-disappearing-mode", `{"mode":"off"}`, cookie, "").Body.String(), []apperr.Issue{
		{Path: "mode", Code: "invalid_value", Message: `Invalid option: expected one of "ONE_DAY"|"ONE_WEEK"|"THREE_MONTHS"|"OFF"`},
	})
	if len(fake.calls) != 0 {
		t.Fatalf("validation called the service: %+v", fake.calls)
	}

	query := url.Values{}
	query.Set("identifier", phone)
	picture := sessionCall(t, srv, http.MethodGet, base+"/display-picture?"+query.Encode(), "", cookie, "")
	if picture.Code != http.StatusOK || !strings.Contains(picture.Body.String(), `"url":"https://cdn.example/p.jpg"`) || !strings.Contains(picture.Body.String(), `"base64":"YQ=="`) {
		t.Fatalf("picture %d %s", picture.Code, picture.Body)
	}
	if fake.last().op != "get-picture" || fake.last().identifier != phone {
		t.Fatalf("picture passthrough %+v", fake.last())
	}
	actionOK(t, srv, http.MethodPut, base+"/display-picture", `{"identifier":"`+phone+`","source":"https://example.com/a.jpg","extra":1}`, cookie, `"message":"Display picture updated"`)
	if fake.last().identifier != phone || fake.last().source != "https://example.com/a.jpg" {
		t.Fatalf("picture update %+v", fake.last())
	}
	actionOK(t, srv, http.MethodPut, base+"/update-profile-status", `{"status":"away"}`, cookie, `"message":"Profile status (about) updated"`, `"profileStatus":"away"`)
	if fake.last().text != "away" {
		t.Fatalf("status %+v", fake.last())
	}
	actionOK(t, srv, http.MethodPut, base+"/update-profile-name", `{"name":"Ada","extra":1}`, cookie, `"message":"Profile name updated"`, `"name":"Ada"`)
	if fake.last().text != "Ada" {
		t.Fatalf("name %+v", fake.last())
	}

	actionOK(t, srv, http.MethodGet, base+"/is-on-whatsapp/"+contactJID, "", cookie, `"isOnWhatsApp":true`)
	if fake.last().jid != contactJID {
		t.Fatalf("is-on-whatsapp jid %+v", fake.last())
	}
	about := sessionCall(t, srv, http.MethodGet, base+"/get-about/"+contactJID, "", cookie, "")
	if about.Code != http.StatusOK || !strings.Contains(about.Body.String(), `"id":"`+contactJID+`"`) || !strings.Contains(about.Body.String(), `"setAt":null`) || strings.Contains(about.Body.String(), "@") {
		t.Fatalf("about %d %s", about.Code, about.Body)
	}
	if fake.last().jid != contactJID {
		t.Fatalf("about jid %+v", fake.last())
	}
	actionOK(t, srv, http.MethodPut, base+"/block-contact/"+contactJID, "", cookie, `"message":"Contact `+contactJID+` blocked"`)
	if fake.last().jid != contactJID || strings.Contains(fake.last().jid, "@") {
		t.Fatalf("block jid %+v", fake.last())
	}
	actionOK(t, srv, http.MethodPut, base+"/unblock-contact/"+contactJID, "", cookie, `"message":"Contact `+contactJID+` unblocked"`)

	listed := sessionCall(t, srv, http.MethodGet, base+"/group", "", cookie, "")
	if listed.Code != http.StatusOK || !strings.Contains(listed.Body.String(), `"id":"120363@g.us"`) || !strings.Contains(listed.Body.String(), `"subject":"Team"`) || !strings.Contains(listed.Body.String(), `"owner":null`) || !strings.Contains(listed.Body.String(), `"participants":[]`) || strings.Contains(listed.Body.String(), "ephemeralDuration") {
		t.Fatalf("list %d %s", listed.Code, listed.Body)
	}
	created := sessionCall(t, srv, http.MethodPost, base+"/group", `{"subject":"Team","participants":["`+phone+`"],"extra":1}`, cookie, "")
	if created.Code != http.StatusOK || !strings.Contains(created.Body.String(), `"id":"created@g.us"`) || !strings.Contains(created.Body.String(), `"subject":"Team"`) {
		t.Fatalf("create %d %s", created.Code, created.Body)
	}
	if fake.last().subject != "Team" || fake.last().description != nil || len(fake.last().participants) != 1 || fake.last().participants[0] != phone {
		t.Fatalf("create input %+v", fake.last())
	}
	actionOK(t, srv, http.MethodPut, groupPath, `{"subject":"","onlyAdminsCanPost":false}`, cookie, `"message":"Group updated"`)
	updated := fake.last()
	if updated.jid != groupJID || updated.group.Subject == nil || *updated.group.Subject != "" || updated.group.OnlyAdminsCanPost == nil || *updated.group.OnlyAdminsCanPost || updated.group.Description != nil || updated.group.OnlyAdminsCanEditInfo != nil {
		t.Fatalf("update %+v", updated)
	}
	actionOK(t, srv, http.MethodPost, groupPath+"/send-invite", `{"number":"`+phone+`","message":"oi"}`, cookie, `"status":"success"`, `"id":"sent"`)
	if fake.last().jid != groupJID || fake.last().number != phone || fake.last().message == nil || *fake.last().message != "oi" {
		t.Fatalf("invite %+v", fake.last())
	}
	for _, action := range []string{ParticipantAdd, ParticipantRemove, ParticipantPromote, ParticipantDemote} {
		actionOK(t, srv, http.MethodPost, groupPath+"/"+action, `["`+phone+`"]`, cookie, `"status":"200"`, `"jid":"`+phone+`"`)
		if fake.last().action != action || fake.last().jid != groupJID || len(fake.last().participants) != 1 || fake.last().participants[0] != phone {
			t.Fatalf("participants %+v", fake.last())
		}
	}
	actionOK(t, srv, http.MethodPost, groupPath+"/invite-code", "", cookie, `"inviteCode":"invitecode"`, `"inviteUrl":"https://chat.whatsapp.com/invitecode"`)
	if fake.last().jid != groupJID {
		t.Fatalf("invite code jid %+v", fake.last())
	}
	actionOK(t, srv, http.MethodPost, groupPath+"/invite-code-revoke", "", cookie, `"message":"Invite code revoked"`, `"newInviteCode":"newcode"`, `"newInviteCodeUrl":"https://chat.whatsapp.com/newcode"`)
	actionOK(t, srv, http.MethodPost, groupPath+"/leave", "", cookie, `"message":"Left group"`)
	if fake.last().jid != groupJID {
		t.Fatalf("leave jid %+v", fake.last())
	}

	privacy := sessionCall(t, srv, http.MethodGet, base+"/privacy", "", cookie, "")
	if privacy.Code != http.StatusOK || !strings.Contains(privacy.Body.String(), `"last":"all"`) || !strings.Contains(privacy.Body.String(), `"online":"match_last_seen"`) {
		t.Fatalf("privacy %d %s", privacy.Code, privacy.Body)
	}
	privacyCases := []struct{ path, body, message, value string }{
		{"/privacy/last-seen", `{"privacy":"contacts"}`, "Last seen privacy updated", "contacts"},
		{"/privacy/online", `{"privacy":"match_last_seen"}`, "Online privacy updated", "match_last_seen"},
		{"/privacy/profile-picture", `{"privacy":"none"}`, "Profile picture privacy updated", "none"},
		{"/privacy/status", `{"privacy":"all"}`, "Status privacy updated", "all"},
		{"/privacy/read-receipts", `{"privacy":"none"}`, "Read receipts privacy updated", "none"},
		{"/privacy/groups-add", `{"privacy":"contact_blacklist"}`, "Groups add privacy updated", "contact_blacklist"},
	}
	for _, item := range privacyCases {
		actionOK(t, srv, http.MethodPut, base+item.path, item.body, cookie, `"message":"`+item.message+`"`, `"privacy":"`+item.value+`"`)
		if fake.last().op != item.path || fake.last().privacy != item.value {
			t.Fatalf("privacy %+v", fake.last())
		}
	}
	actionOK(t, srv, http.MethodPut, base+"/privacy/default-disappearing-mode", `{"mode":"ONE_WEEK"}`, cookie, `"message":"Default disappearing mode updated"`, `"mode":"ONE_WEEK"`)
	if fake.last().mode != "ONE_WEEK" {
		t.Fatalf("mode %+v", fake.last())
	}

	fake.fail = apperr.NotFound("Display picture not found")
	missing := sessionCall(t, srv, http.MethodGet, base+"/display-picture?"+query.Encode(), "", cookie, "")
	if missing.Code != http.StatusNotFound || !strings.Contains(missing.Body.String(), `"code":"NOT_FOUND"`) || !strings.Contains(missing.Body.String(), "Display picture not found") {
		t.Fatalf("service error %d %s", missing.Code, missing.Body)
	}
	for _, call := range fake.calls {
		if call.sessionID != session.ID {
			t.Fatalf("session %s", call.op)
		}
	}
}

func actionOK(t *testing.T, srv *Server, method, path, body string, cookie *http.Cookie, parts ...string) {
	t.Helper()
	res := sessionCall(t, srv, method, path, body, cookie, "")
	if res.Code != http.StatusOK {
		t.Fatalf("%s %s %d %s", method, path, res.Code, res.Body)
	}
	for _, part := range parts {
		if !strings.Contains(res.Body.String(), part) {
			t.Fatalf("%s %s missing %q in %s", method, path, part, res.Body)
		}
	}
}

func sameActionIssues(t *testing.T, raw string, want []apperr.Issue) {
	t.Helper()
	var body struct {
		OK    bool `json:"ok"`
		Error struct {
			Code    string         `json:"code"`
			Message string         `json:"message"`
			Issues  []apperr.Issue `json:"issues"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(raw), &body); err != nil {
		t.Fatal(err)
	}
	if body.OK || body.Error.Code != "VALIDATION_ERROR" || body.Error.Message != "Invalid request data" || len(body.Error.Issues) != len(want) {
		t.Fatalf("issues %s", raw)
	}
	for i := range want {
		if body.Error.Issues[i] != want[i] {
			t.Fatalf("issue %d got %+v want %+v", i, body.Error.Issues[i], want[i])
		}
	}
}

type recordedAction struct {
	op           string
	sessionID    string
	jid          string
	identifier   string
	source       string
	text         string
	privacy      string
	mode         string
	action       string
	participants []string
	subject      string
	description  *string
	group        UpdateGroupInput
	number       string
	message      *string
}

type actionFake struct {
	calls []recordedAction
	fail  error
}

func (f *actionFake) last() recordedAction {
	if len(f.calls) == 0 {
		return recordedAction{}
	}
	return f.calls[len(f.calls)-1]
}

func (f *actionFake) hit(call recordedAction) error {
	f.calls = append(f.calls, call)
	return f.fail
}

func (f *actionFake) GetDisplayPicture(_ context.Context, sessionID, identifier string) (DisplayPicture, error) {
	err := f.hit(recordedAction{op: "get-picture", sessionID: sessionID, identifier: identifier})
	if err != nil {
		return DisplayPicture{}, err
	}
	return DisplayPicture{URL: "https://cdn.example/p.jpg", Base64: "YQ=="}, nil
}

func (f *actionFake) UpdateDisplayPicture(_ context.Context, sessionID, identifier, source string) error {
	return f.hit(recordedAction{op: "put-picture", sessionID: sessionID, identifier: identifier, source: source})
}

func (f *actionFake) UpdateProfileStatus(_ context.Context, sessionID, status string) error {
	return f.hit(recordedAction{op: "status", sessionID: sessionID, text: status})
}

func (f *actionFake) UpdateProfileName(_ context.Context, sessionID, name string) error {
	return f.hit(recordedAction{op: "name", sessionID: sessionID, text: name})
}

func (f *actionFake) IsOnWhatsApp(_ context.Context, sessionID, jid string) (bool, error) {
	err := f.hit(recordedAction{op: "is-on-whatsapp", sessionID: sessionID, jid: jid})
	if err != nil {
		return false, err
	}
	return true, nil
}

func (f *actionFake) GetAbout(_ context.Context, sessionID, jid string) ([]AboutEntry, error) {
	err := f.hit(recordedAction{op: "about", sessionID: sessionID, jid: jid})
	if err != nil {
		return nil, err
	}
	return []AboutEntry{{ID: jid, Status: AboutStatus{Status: "hey"}}}, nil
}

func (f *actionFake) BlockContact(_ context.Context, sessionID, jid string) error {
	return f.hit(recordedAction{op: "block", sessionID: sessionID, jid: jid})
}

func (f *actionFake) UnblockContact(_ context.Context, sessionID, jid string) error {
	return f.hit(recordedAction{op: "unblock", sessionID: sessionID, jid: jid})
}

func (f *actionFake) ListGroups(_ context.Context, sessionID string) ([]GroupDTO, error) {
	err := f.hit(recordedAction{op: "list-groups", sessionID: sessionID})
	if err != nil {
		return nil, err
	}
	return []GroupDTO{{ID: "120363@g.us", AddressingMode: "pn", Subject: "Team", Participants: []GroupParticipant{}}}, nil
}

func (f *actionFake) CreateGroup(_ context.Context, sessionID string, in CreateGroupInput) (GroupDTO, error) {
	err := f.hit(recordedAction{
		op: "create-group", sessionID: sessionID, subject: in.Subject, description: in.Description, participants: in.Participants,
	})
	if err != nil {
		return GroupDTO{}, err
	}
	return GroupDTO{ID: "created@g.us", Subject: in.Subject, Participants: []GroupParticipant{}}, nil
}

func (f *actionFake) UpdateGroup(_ context.Context, sessionID, jid string, in UpdateGroupInput) error {
	return f.hit(recordedAction{op: "update-group", sessionID: sessionID, jid: jid, group: in})
}

func (f *actionFake) SendGroupInvite(_ context.Context, sessionID, jid string, in GroupInviteInput) (json.RawMessage, error) {
	err := f.hit(recordedAction{op: "send-invite", sessionID: sessionID, jid: jid, number: in.Number, message: in.Message})
	if err != nil {
		return nil, err
	}
	return json.RawMessage(`{"id":"sent"}`), nil
}

func (f *actionFake) UpdateGroupParticipants(_ context.Context, sessionID, jid, action string, participants []string) ([]ParticipantResult, error) {
	err := f.hit(recordedAction{op: "participants", sessionID: sessionID, jid: jid, action: action, participants: participants})
	if err != nil {
		return nil, err
	}
	jidOut := ""
	if len(participants) > 0 {
		jidOut = participants[0]
	}
	return []ParticipantResult{{Status: "200", JID: jidOut}}, nil
}

func (f *actionFake) GroupInviteCode(_ context.Context, sessionID, jid string) (string, error) {
	err := f.hit(recordedAction{op: "invite-code", sessionID: sessionID, jid: jid})
	if err != nil {
		return "", err
	}
	return "invitecode", nil
}

func (f *actionFake) RevokeGroupInviteCode(_ context.Context, sessionID, jid string) (string, error) {
	err := f.hit(recordedAction{op: "revoke", sessionID: sessionID, jid: jid})
	if err != nil {
		return "", err
	}
	return "newcode", nil
}

func (f *actionFake) LeaveGroup(_ context.Context, sessionID, jid string) error {
	return f.hit(recordedAction{op: "leave", sessionID: sessionID, jid: jid})
}

func (f *actionFake) GetPrivacy(_ context.Context, sessionID string) (PrivacySettings, error) {
	err := f.hit(recordedAction{op: "get-privacy", sessionID: sessionID})
	if err != nil {
		return nil, err
	}
	return PrivacySettings{"last": "all", "online": "match_last_seen"}, nil
}

func (f *actionFake) UpdateLastSeenPrivacy(_ context.Context, sessionID, privacy string) error {
	return f.hit(recordedAction{op: "/privacy/last-seen", sessionID: sessionID, privacy: privacy})
}

func (f *actionFake) UpdateOnlinePrivacy(_ context.Context, sessionID, privacy string) error {
	return f.hit(recordedAction{op: "/privacy/online", sessionID: sessionID, privacy: privacy})
}

func (f *actionFake) UpdateProfilePicturePrivacy(_ context.Context, sessionID, privacy string) error {
	return f.hit(recordedAction{op: "/privacy/profile-picture", sessionID: sessionID, privacy: privacy})
}

func (f *actionFake) UpdateStatusPrivacy(_ context.Context, sessionID, privacy string) error {
	return f.hit(recordedAction{op: "/privacy/status", sessionID: sessionID, privacy: privacy})
}

func (f *actionFake) UpdateReadReceiptsPrivacy(_ context.Context, sessionID, privacy string) error {
	return f.hit(recordedAction{op: "/privacy/read-receipts", sessionID: sessionID, privacy: privacy})
}

func (f *actionFake) UpdateGroupsAddPrivacy(_ context.Context, sessionID, privacy string) error {
	return f.hit(recordedAction{op: "/privacy/groups-add", sessionID: sessionID, privacy: privacy})
}

func (f *actionFake) UpdateDefaultDisappearingMode(_ context.Context, sessionID, mode string) error {
	return f.hit(recordedAction{op: "mode", sessionID: sessionID, mode: mode})
}
