package chat

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
)

func TestRefreshAvatar(t *testing.T) {
	store, pool, sessionID := testStore(t)
	contactID := "01900000-0000-7000-8000-000000000050"
	conversationID := "01900000-0000-7000-8000-000000000051"
	phone := "5511999990050"
	checked := time.Now().UTC().Add(-2 * time.Hour).Truncate(time.Millisecond) // the column keeps milliseconds
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_contacts (id, session_id, jid, phone_number, avatar_checked_at)
		VALUES ($1, $2, $3, $4, $5)`, contactID, sessionID, phone+"@s.whatsapp.net", phone, checked); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_conversations (id, session_id, contact_id, jid, created_at, updated_at)
		VALUES ($1, $2, $3, $4, now(), now())`, conversationID, sessionID, contactID, phone+"@s.whatsapp.net"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.RefreshAvatar(t.Context(), sessionID, contactID, &avatarFake{}); !isNotFound(err, apperr.CodeContactNotFound, "Contact with a conversation not found") {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_messages (id, session_id, conversation_id, message_id, order_at, raw_content)
		VALUES ($1, $2, $3, 'wa', now(), '{}'::jsonb)`, "01900000-0000-7000-8000-000000000052", sessionID, conversationID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.RefreshAvatar(t.Context(), sessionID, contactID, nil); !isStatus(err, 409, "Session is disconnected") {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE wa_sessions SET enabled = false WHERE id = $1`, sessionID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.RefreshAvatar(t.Context(), sessionID, contactID, &avatarFake{}); !isStatus(err, 409, "Session is disabled") {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE wa_sessions SET enabled = true WHERE id = $1`, sessionID); err != nil {
		t.Fatal(err)
	}
	groupID := "01900000-0000-7000-8000-000000000053"
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_conversations (id, session_id, contact_id, jid, is_group, revision, created_at, updated_at)
		VALUES ($1, $2, $3, '120363000000050@g.us', true, 1, now(), now())`, groupID, sessionID, contactID); err != nil {
		t.Fatal(err)
	}
	fake := &avatarFake{url: "https://cdn.example/a.jpg"}
	dto, err := store.RefreshAvatar(t.Context(), sessionID, contactID, fake)
	if err != nil || dto.AvatarURL == nil || *dto.AvatarURL != fake.url || fake.jid != phone+"@s.whatsapp.net" {
		t.Fatalf("%+v %v %s", dto, err, fake.jid)
	}
	var groupRevision int
	if err := pool.QueryRow(t.Context(), `SELECT revision FROM wa_conversations WHERE id = $1`, groupID).Scan(&groupRevision); err != nil {
		t.Fatal(err)
	}
	if groupRevision != 2 {
		t.Fatalf("group revision %d", groupRevision)
	}
	fake.calls = 0
	if _, err := pool.Exec(t.Context(), `UPDATE wa_contacts SET avatar_checked_at = $2 WHERE id = $1`, contactID, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	cached, err := store.RefreshAvatar(t.Context(), sessionID, contactID, fake)
	if err != nil || fake.calls != 0 || cached.AvatarURL == nil {
		t.Fatalf("%+v calls %d %v", cached, fake.calls, err)
	}
	if _, err := store.RefreshAvatar(t.Context(), sessionID, "nope", fake); !isInvalidID(err) {
		t.Fatal(err)
	}
	fake.fail = errors.New("whatsapp down")
	if _, err := pool.Exec(t.Context(), `UPDATE wa_contacts SET avatar_checked_at = $2 WHERE id = $1`, contactID, checked); err != nil {
		t.Fatal(err)
	}
	if _, err := store.RefreshAvatar(t.Context(), sessionID, contactID, fake); !isStatus(err, 503, "Could not update the profile picture") {
		t.Fatal(err)
	}
	var savedURL *string
	var savedCheck *time.Time
	load := func() {
		t.Helper()
		if err := pool.QueryRow(t.Context(), `SELECT avatar_url, avatar_checked_at FROM wa_contacts WHERE id = $1`, contactID).Scan(&savedURL, &savedCheck); err != nil {
			t.Fatal(err)
		}
	}
	if load(); savedURL == nil || *savedURL != fake.url || savedCheck == nil || !savedCheck.Equal(checked) {
		t.Fatalf("a failed lookup changed the contact: %v %v", savedURL, savedCheck)
	}

	// No picture is an answer: it clears the URL and starts the one-hour cache.
	none := &avatarFake{}
	before := dto.Revision
	dto, err = store.RefreshAvatar(t.Context(), sessionID, contactID, none)
	if err != nil || dto.AvatarURL != nil || dto.AvatarCheckedAt == nil || none.calls != 1 {
		t.Fatalf("%+v calls %d %v", dto, none.calls, err)
	}
	// The web cache keeps the old picture unless the revision is higher.
	if dto.Revision <= before {
		t.Fatalf("revision %d, was %d", dto.Revision, before)
	}
	if load(); savedURL != nil || savedCheck == nil || time.Since(*savedCheck) > time.Minute {
		t.Fatalf("no picture was not stored: %v %v", savedURL, savedCheck)
	}
	dto, err = store.RefreshAvatar(t.Context(), sessionID, contactID, none)
	if err != nil || dto.AvatarURL != nil || none.calls != 1 {
		t.Fatalf("%+v calls %d %v", dto, none.calls, err)
	}
}

// avatarFake with an empty url is a contact without a picture.
type avatarFake struct {
	url   string
	jid   string
	calls int
	fail  error
}

func (f *avatarFake) Connected(string) bool { return true }

func (f *avatarFake) Picture(_ context.Context, _, jid string) (*string, error) {
	f.calls++
	f.jid = jid
	if f.fail != nil {
		return nil, f.fail
	}
	if f.url == "" {
		return nil, nil
	}
	url := f.url
	return &url, nil
}

func isStatus(err error, status int, message string) bool {
	var app *apperr.Error
	return errors.As(err, &app) && app.Status == status && app.Message == message
}
