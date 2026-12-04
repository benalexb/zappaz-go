package wa

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"net/http"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/limits"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/appstate"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

const (
	ownPhone = "5511888000001"
	ownJID   = ownPhone + "@s.whatsapp.net"
	ownLID   = "1234567890123@lid"
)

func TestActionGuards(t *testing.T) {
	cli := newFake(true)
	missing := actionEngine(t, false, true, "open", cli)
	disabled := actionEngine(t, true, false, "open", cli)
	closed := actionEngine(t, true, true, "close", cli)
	unplugged := actionEngine(t, true, true, "open", nil)
	for _, call := range actionCalls() {
		if err := call.fn(missing, "s"); !isCode(err, http.StatusConflict, apperr.CodeSessionNotEnabled, "Session is disabled") {
			t.Fatalf("%s missing: %v", call.name, err)
		}
		if err := call.fn(disabled, "s"); !isCode(err, http.StatusConflict, apperr.CodeSessionNotEnabled, "Session is disabled") {
			t.Fatalf("%s disabled: %v", call.name, err)
		}
		if err := call.fn(closed, "s"); !isCode(err, http.StatusConflict, apperr.CodeSessionNotConnected, "Session is disconnected") {
			t.Fatalf("%s closed: %v", call.name, err)
		}
		if err := call.fn(unplugged, "s"); !isCode(err, http.StatusConflict, apperr.CodeSessionNotConnected, "Session is disconnected") {
			t.Fatalf("%s client: %v", call.name, err)
		}
	}
}

func TestActionProfileName(t *testing.T) {
	fake := newActionFake()
	eng := actionEngine(t, true, true, "open", fake)
	got, err := eng.UpdateProfileName(t.Context(), "s", "Ada")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "success" || got.Message != "Profile name updated" || got.Name != "Ada" {
		t.Fatal(got)
	}
	if len(fake.patch.Mutations) != 1 || fake.patch.Mutations[0].Value.GetPushNameSetting().GetName() != "Ada" {
		t.Fatal(fake.patch)
	}
}

func TestActionProfileStatus(t *testing.T) {
	fake := newActionFake()
	eng := actionEngine(t, true, true, "open", fake)
	got, err := eng.UpdateProfileStatus(t.Context(), "s", "na academia")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "success" || got.Message != "Profile status (about) updated" || got.ProfileStatus != "na academia" {
		t.Fatal(got)
	}
	if fake.status.Text == nil || *fake.status.Text != "na academia" {
		t.Fatal(fake.status)
	}
}

func TestActionIsOnWhatsApp(t *testing.T) {
	fake := newActionFake()
	eng := actionEngine(t, true, true, "open", fake)
	fake.onWA = []types.IsOnWhatsAppResponse{{IsIn: true}}
	got, err := eng.IsOnWhatsApp(t.Context(), "s", ownPhone)
	if err != nil {
		t.Fatal(err)
	}
	if !got.IsOnWhatsApp || len(fake.phones) != 1 || fake.phones[0] != "+"+ownPhone {
		t.Fatalf("%+v phones %v", got, fake.phones)
	}
	fake.onWA = []types.IsOnWhatsAppResponse{{IsIn: false}}
	got, err = eng.IsOnWhatsApp(t.Context(), "s", ownJID)
	if err != nil || got.IsOnWhatsApp {
		t.Fatal(got, err)
	}
	for _, id := range []string{"123@lid", "120363123456789012345@g.us", "not-a-phone"} {
		_, err = eng.IsOnWhatsApp(t.Context(), "s", id)
		if !isCode(err, http.StatusBadRequest, apperr.CodeBadRequest, "Invalid JID") {
			t.Fatalf("%s: %v", id, err)
		}
	}
	fake.onErr = errors.New("usync down")
	if _, err = eng.IsOnWhatsApp(t.Context(), "s", ownPhone); !errors.Is(err, fake.onErr) {
		t.Fatal(err)
	}
}

func TestAboutContact(t *testing.T) {
	fake := newActionFake()
	eng := actionEngine(t, true, true, "open", fake)
	jid := types.NewJID(ownPhone, types.DefaultUserServer)
	fake.about = map[types.JID]types.UserInfo{jid: {Status: "oi"}}
	got, err := eng.GetAbout(t.Context(), "s", ownPhone)
	if err != nil {
		t.Fatal(err)
	}
	if fake.aboutJID != jid {
		t.Fatal(fake.aboutJID)
	}
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var decoded []map[string]any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	if len(decoded) != 1 || decoded[0]["id"] != ownJID {
		t.Fatal(string(raw))
	}
	status, _ := decoded[0]["status"].(map[string]any)
	if status["status"] != "oi" || status["setAt"] != nil {
		t.Fatal(string(raw))
	}
	fake.about = map[types.JID]types.UserInfo{}
	_, err = eng.GetAbout(t.Context(), "s", ownPhone)
	if !isCode(err, http.StatusNotFound, apperr.CodeNotFound, "Unable to determine status of contact: "+ownPhone) {
		t.Fatal(err)
	}
}

func TestBlockContact(t *testing.T) {
	fake := newActionFake()
	eng := actionEngine(t, true, true, "open", fake)
	jid := types.NewJID(ownPhone, types.DefaultUserServer)
	got, err := eng.BlockContact(t.Context(), "s", ownPhone)
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "success" || got.Message != "Contact "+ownPhone+" blocked" {
		t.Fatal(got)
	}
	if fake.blockJID != jid || fake.blockAction != events.BlocklistChangeActionBlock || fake.blockHash != "" {
		t.Fatalf("%s %s %q", fake.blockJID, fake.blockAction, fake.blockHash)
	}
	got, err = eng.UnblockContact(t.Context(), "s", ownJID)
	if err != nil {
		t.Fatal(err)
	}
	if got.Message != "Contact "+ownJID+" unblocked" || fake.blockAction != events.BlocklistChangeActionUnblock {
		t.Fatal(got, fake.blockAction)
	}
}

func TestPrivacySettings(t *testing.T) {
	fake := newActionFake()
	eng := actionEngine(t, true, true, "open", fake)
	fake.privacy = &types.PrivacySettings{
		LastSeen: types.PrivacySettingAll,
		Online:   types.PrivacySettingMatchLastSeen,
		Stickers: types.PrivacySettingNone,
	}
	got, err := eng.GetPrivacy(t.Context(), "s")
	if err != nil {
		t.Fatal(err)
	}
	if !fake.privacyFresh {
		t.Fatal("cache was not ignored")
	}
	if len(got) != 3 || got["last"] != "all" || got["online"] != "match_last_seen" || got["stickers"] != "none" {
		t.Fatal(got)
	}
	if _, ok := got["profile"]; ok {
		t.Fatal(got)
	}
	for _, item := range []struct {
		category string
		value    string
		message  string
	}{
		{"last", "contacts", "Last seen privacy updated"},
		{"online", "match_last_seen", "Online privacy updated"},
		{"profile", "none", "Profile picture privacy updated"},
		{"status", "all", "Status privacy updated"},
		{"readreceipts", "none", "Read receipts privacy updated"},
		{"groupadd", "contacts", "Groups add privacy updated"},
	} {
		change, err := eng.SetPrivacy(t.Context(), "s", item.category, item.value)
		if err != nil {
			t.Fatal(item.category, err)
		}
		if change.Status != "success" || change.Message != item.message || change.Privacy != item.value {
			t.Fatal(change)
		}
		if string(fake.setKind) != item.category || string(fake.setValue) != item.value {
			t.Fatal(fake.setKind, fake.setValue)
		}
	}
	if _, err := eng.SetPrivacy(t.Context(), "s", "calladd", "all"); !isCode(err, http.StatusBadRequest, apperr.CodeBadRequest, "Invalid request") {
		t.Fatal(err)
	}
}

func TestDisappearingMode(t *testing.T) {
	fake := newActionFake()
	eng := actionEngine(t, true, true, "open", fake)
	for _, item := range []struct {
		mode string
		want time.Duration
	}{
		{"ONE_DAY", 86400 * time.Second},
		{"ONE_WEEK", 604800 * time.Second},
		{"THREE_MONTHS", 7776000 * time.Second},
		{"OFF", 0},
	} {
		fake.timerSet = false
		got, err := eng.SetDefaultDisappearingMode(t.Context(), "s", item.mode)
		if err != nil {
			t.Fatal(item.mode, err)
		}
		if got.Status != "success" || got.Message != "Default disappearing mode updated" || got.Mode != item.mode {
			t.Fatal(got)
		}
		if !fake.timerSet || fake.timer != item.want {
			t.Fatal(item.mode, fake.timerSet, fake.timer)
		}
	}
	if _, err := eng.SetDefaultDisappearingMode(t.Context(), "s", "TWO_DAYS"); !isCode(err, http.StatusBadRequest, apperr.CodeBadRequest, "Invalid request") {
		t.Fatal(err)
	}
}

func TestDisplayPicture(t *testing.T) {
	src := widePNG(t)
	own := types.NewJID(ownPhone, types.DefaultUserServer)
	group := types.NewJID("120363123456789012345", types.GroupServer)
	other := types.NewJID("5511888000002", types.DefaultUserServer)

	t.Run("own", func(t *testing.T) {
		fake := newActionFake()
		eng := actionEngine(t, true, true, "open", fake)
		got, err := eng.UpdateDisplayPicture(t.Context(), "s", ownPhone, PictureSource{Bytes: src})
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != "success" || got.Message != "Display picture updated" || !fake.photoJID.IsEmpty() {
			t.Fatal(got, fake.photoJID)
		}
		assertProfileJPEG(t, fake.photo)
	})
	t.Run("own lid", func(t *testing.T) {
		fake := newActionFake()
		eng := actionEngine(t, true, true, "open", fake)
		if _, err := eng.UpdateDisplayPicture(t.Context(), "s", ownLID, PictureSource{Bytes: src}); err != nil {
			t.Fatal(err)
		}
		if !fake.photoJID.IsEmpty() {
			t.Fatal(fake.photoJID)
		}
	})
	t.Run("group", func(t *testing.T) {
		fake := newActionFake()
		eng := actionEngine(t, true, true, "open", fake)
		if _, err := eng.UpdateDisplayPicture(t.Context(), "s", group.String(), PictureSource{Bytes: src}); err != nil {
			t.Fatal(err)
		}
		if fake.photoJID != group {
			t.Fatal(fake.photoJID)
		}
	})
	t.Run("contact", func(t *testing.T) {
		fake := newActionFake()
		eng := actionEngine(t, true, true, "open", fake)
		if _, err := eng.UpdateDisplayPicture(t.Context(), "s", other.User, PictureSource{Bytes: src}); err != nil {
			t.Fatal(err)
		}
		if fake.photoJID != other {
			t.Fatal(fake.photoJID)
		}
	})
	t.Run("denied", func(t *testing.T) {
		for _, cause := range []error{
			whatsmeow.ErrIQNotAuthorized,
			&whatsmeow.IQError{Code: http.StatusUnauthorized, Text: "nope"},
		} {
			fake := newActionFake()
			eng := actionEngine(t, true, true, "open", fake)
			fake.photoErr = cause
			_, err := eng.UpdateDisplayPicture(t.Context(), "s", group.String(), PictureSource{Bytes: src})
			if !isCode(err, http.StatusBadRequest, apperr.CodeBadRequest, "Access denied to update display picture. If you are updating a group, make sure you are an admin and the group exists.") {
				t.Fatal(err)
			}
		}
	})
	t.Run("other error", func(t *testing.T) {
		fake := newActionFake()
		eng := actionEngine(t, true, true, "open", fake)
		fake.photoErr = errors.New("picture failed")
		_, err := eng.UpdateDisplayPicture(t.Context(), "s", ownPhone, PictureSource{Bytes: src})
		if !errors.Is(err, fake.photoErr) {
			t.Fatal(err)
		}
		var app *apperr.Error
		if errors.As(err, &app) {
			t.Fatal(app)
		}
	})
	t.Run("garbage", func(t *testing.T) {
		fake := newActionFake()
		eng := actionEngine(t, true, true, "open", fake)
		if _, err := eng.UpdateDisplayPicture(t.Context(), "s", ownPhone, PictureSource{Bytes: []byte("nope")}); err == nil || fake.photo != nil {
			t.Fatal(err, fake.photo)
		}
	})
	t.Run("empty source", func(t *testing.T) {
		fake := newActionFake()
		eng := actionEngine(t, true, true, "open", fake)
		_, err := eng.UpdateDisplayPicture(t.Context(), "s", ownPhone, PictureSource{})
		if !isCode(err, http.StatusBadRequest, apperr.CodeBadRequest, "Invalid media source, must be a URL or base64 string") {
			t.Fatal(err)
		}
	})
	t.Run("missing", func(t *testing.T) {
		fake := newActionFake()
		eng := actionEngine(t, true, true, "open", fake)
		_, err := eng.GetDisplayPicture(t.Context(), "s", ownPhone)
		if !isCode(err, http.StatusNotFound, apperr.CodeNotFound, "Display picture not found") {
			t.Fatal(err)
		}
		if fake.picJID != own || fake.picParams == nil || fake.picParams.Preview {
			t.Fatal(fake.picJID, fake.picParams)
		}
	})
	for _, cause := range []error{whatsmeow.ErrProfilePictureNotSet, whatsmeow.ErrProfilePictureUnauthorized} {
		t.Run(cause.Error(), func(t *testing.T) {
			fake := newActionFake()
			eng := actionEngine(t, true, true, "open", fake)
			fake.picErr = cause
			_, err := eng.GetDisplayPicture(t.Context(), "s", ownPhone)
			if !isCode(err, http.StatusNotFound, apperr.CodeNotFound, "Display picture not found") {
				t.Fatal(err)
			}
		})
	}
	t.Run("download", func(t *testing.T) {
		fake := newActionFake()
		eng := actionEngine(t, true, true, "open", fake)
		const pictureURL = "https://cdn.example/picture"
		fake.picInfo = &types.ProfilePictureInfo{URL: pictureURL}
		body := []byte("jpeg-bytes")
		prev := fetchPicture
		fetchPicture = func(context.Context, string) (int, []byte, error) {
			return http.StatusOK, body, nil
		}
		t.Cleanup(func() { fetchPicture = prev })
		got, err := eng.GetDisplayPicture(t.Context(), "s", ownPhone)
		if err != nil {
			t.Fatal(err)
		}
		if got.URL != pictureURL || got.Base64 != base64.StdEncoding.EncodeToString(body) {
			t.Fatal(got)
		}
		fetchPicture = func(context.Context, string) (int, []byte, error) {
			return http.StatusNotFound, nil, nil
		}
		_, err = eng.GetDisplayPicture(t.Context(), "s", ownPhone)
		if !isCode(err, http.StatusNotFound, apperr.CodeNotFound, "Display picture not found") {
			t.Fatal(err)
		}
	})
}

func TestDisplayPictureCapacity(t *testing.T) {
	var releases []func()
	t.Cleanup(func() {
		for _, release := range releases {
			release()
		}
	})
	for range 4 {
		release, ok := limits.TryMedia()
		if !ok {
			t.Fatal("media semaphore")
		}
		releases = append(releases, release)
	}
	fake := newActionFake()
	eng := actionEngine(t, true, true, "open", fake)
	_, err := eng.UpdateDisplayPicture(t.Context(), "s", ownPhone, PictureSource{Bytes: []byte{1}})
	if !isCode(err, http.StatusTooManyRequests, apperr.CodeRateLimited, "Resource capacity exceeded; retry later") {
		t.Fatal(err)
	}
	if fake.photo != nil {
		t.Fatal("converted while the semaphore was full")
	}
}

func assertProfileJPEG(t *testing.T, raw []byte) {
	t.Helper()
	img, format, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	if format != "jpeg" || img.Bounds().Dx() != 640 || img.Bounds().Dy() != 640 {
		t.Fatalf("%s %v", format, img.Bounds())
	}
}

func actionEngine(t *testing.T, present, enabled bool, status string, cli Client) *Engine {
	t.Helper()
	eng := NewWith(Deps{
		Store:  &memStore{rows: map[string]Row{}},
		Opener: &fakeOpener{cli: cli},
		Sink:   &recSink{},
	})
	t.Cleanup(func() { eng.Stop(context.Background()) })
	if !present {
		return eng
	}
	rt := newRuntime(eng, Row{
		ID: "s", UserID: "owner", Enabled: enabled, Status: status, JID: ownJID,
		Config: Config{ClientConnectionName: "ZappaZ"},
	}, eng.ctx)
	rt.mu.Lock()
	rt.client = cli
	rt.status = status
	rt.enabled = enabled
	rt.jid = ownJID
	rt.jidAlt = ownLID
	rt.mu.Unlock()
	eng.mu.Lock()
	eng.runtimes["s"] = rt
	eng.mu.Unlock()
	return eng
}

type actionCall struct {
	name string
	fn   func(*Engine, string) error
}

func actionCalls() []actionCall {
	ctx := context.Background()
	return []actionCall{
		{"name", func(e *Engine, id string) error { _, err := e.UpdateProfileName(ctx, id, "A"); return err }},
		{"status", func(e *Engine, id string) error { _, err := e.UpdateProfileStatus(ctx, id, "A"); return err }},
		{"picture", func(e *Engine, id string) error {
			_, err := e.UpdateDisplayPicture(ctx, id, ownPhone, PictureSource{Bytes: []byte{1}})
			return err
		}},
		{"get picture", func(e *Engine, id string) error { _, err := e.GetDisplayPicture(ctx, id, ownPhone); return err }},
		{"on whatsapp", func(e *Engine, id string) error { _, err := e.IsOnWhatsApp(ctx, id, ownPhone); return err }},
		{"about", func(e *Engine, id string) error { _, err := e.GetAbout(ctx, id, ownPhone); return err }},
		{"block", func(e *Engine, id string) error { _, err := e.BlockContact(ctx, id, ownPhone); return err }},
		{"unblock", func(e *Engine, id string) error { _, err := e.UnblockContact(ctx, id, ownPhone); return err }},
		{"privacy", func(e *Engine, id string) error { _, err := e.GetPrivacy(ctx, id); return err }},
		{"set privacy", func(e *Engine, id string) error { _, err := e.SetPrivacy(ctx, id, "last", "all"); return err }},
		{"disappear", func(e *Engine, id string) error { _, err := e.SetDefaultDisappearingMode(ctx, id, "OFF"); return err }},
	}
}

type actionFake struct {
	fakeClient
	patch        appstate.PatchInfo
	status       types.SetStatusInput
	photoJID     types.JID
	photo        []byte
	photoErr     error
	picJID       types.JID
	picParams    *whatsmeow.GetProfilePictureParams
	picInfo      *types.ProfilePictureInfo
	picErr       error
	phones       []string
	onWA         []types.IsOnWhatsAppResponse
	onErr        error
	aboutJID     types.JID
	about        map[types.JID]types.UserInfo
	blockJID     types.JID
	blockAction  events.BlocklistChangeAction
	blockHash    string
	privacy      *types.PrivacySettings
	privacyFresh bool
	setKind      types.PrivacySettingType
	setValue     types.PrivacySetting
	timer        time.Duration
	timerSet     bool
}

func newActionFake() *actionFake {
	return &actionFake{fakeClient: *newFake(true)}
}

func (f *actionFake) SendAppState(_ context.Context, patch appstate.PatchInfo) error {
	f.patch = patch
	return nil
}

func (f *actionFake) SetStatusMessage(_ context.Context, status types.SetStatusInput) error {
	f.status = status
	return nil
}

func (f *actionFake) SetGroupPhoto(_ context.Context, jid types.JID, avatar []byte) (string, error) {
	f.photoJID = jid
	f.photo = append([]byte(nil), avatar...)
	if f.photoErr != nil {
		return "", f.photoErr
	}
	return "pic", nil
}

func (f *actionFake) GetProfilePictureInfo(_ context.Context, jid types.JID, params *whatsmeow.GetProfilePictureParams) (*types.ProfilePictureInfo, error) {
	f.picJID = jid
	f.picParams = params
	return f.picInfo, f.picErr
}

func (f *actionFake) IsOnWhatsApp(_ context.Context, phones []string) ([]types.IsOnWhatsAppResponse, error) {
	f.phones = append([]string(nil), phones...)
	return f.onWA, f.onErr
}

func (f *actionFake) GetUserInfo(_ context.Context, jids []types.JID) (map[types.JID]types.UserInfo, error) {
	if len(jids) > 0 {
		f.aboutJID = jids[0]
	}
	return f.about, nil
}

func (f *actionFake) UpdateBlocklist(_ context.Context, jid types.JID, action events.BlocklistChangeAction, dhash string) (*types.Blocklist, error) {
	f.blockJID = jid
	f.blockAction = action
	f.blockHash = dhash
	return &types.Blocklist{}, nil
}

func (f *actionFake) TryFetchPrivacySettings(_ context.Context, ignoreCache bool) (*types.PrivacySettings, error) {
	f.privacyFresh = ignoreCache
	return f.privacy, nil
}

func (f *actionFake) SetPrivacySetting(_ context.Context, name types.PrivacySettingType, value types.PrivacySetting) (types.PrivacySettings, error) {
	f.setKind = name
	f.setValue = value
	return types.PrivacySettings{}, nil
}

func (f *actionFake) SetDefaultDisappearingTimer(_ context.Context, timer time.Duration) error {
	f.timer = timer
	f.timerSet = true
	return nil
}
