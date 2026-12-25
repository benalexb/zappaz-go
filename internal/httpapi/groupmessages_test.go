package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/benalexb/zappaz-go/internal/media"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"github.com/google/uuid"
)

// The whole server is mounted with the socket closed: the other group routes answer
// "Session not connected" here, and this one still reads the database.
func TestGroupMessagesRoute(t *testing.T) {
	pool := testdb.New(t)
	cfg := sessionTestConfig()
	cfg.MediaMaxFileSizeBytes = 8 << 20
	files, err := media.New(config.MediaStorage{Path: t.TempDir()}, "fs")
	if err != nil {
		t.Fatal(err)
	}
	srv := New(cfg, pool,
		WithChat(chat.New(pool)),
		WithActions(&actionFake{}),
		WithConnected(func(string) bool { return false }),
		WithMedia(&media.Service{
			Pool: pool, Store: files, MaxBytes: cfg.MediaMaxFileSizeBytes,
			Download: func(context.Context, string, *normalize.Envelope, int64) (media.Payload, error) {
				return media.Payload{}, errors.New("download")
			},
		}),
	)
	t.Cleanup(srv.Close)

	insertAccount(t, pool, "group-msg@example.com", "password1", "USER")
	insertAccount(t, pool, "group-other@example.com", "password1", "USER")
	cookie := sessionSignIn(t, srv, "group-msg@example.com")
	owner := accountID(t, pool, "group-msg@example.com")
	session := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: owner})
	second := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: owner})
	key := guardScopedKey(t, srv, cookie, session.ID)
	secondKey := guardScopedKey(t, srv, cookie, second.ID)

	const group, otherGroup, secondGroup = "120363000000000001@g.us", "120363000000000002@g.us", "120363000000000003@g.us"
	insertGroup := func(sessionID, jid string) string {
		t.Helper()
		id := uuid.NewString()
		if _, err := pool.Exec(t.Context(), `
			INSERT INTO wa_conversations (id, session_id, jid, is_group, created_at, updated_at)
			VALUES ($1, $2, $3, true, now(), now())`, id, sessionID, jid); err != nil {
			t.Fatal(err)
		}
		return id
	}
	groupID := insertGroup(session.ID, group)
	insertGroup(session.ID, otherGroup)
	insertGroup(second.ID, secondGroup)
	at := time.Date(2026, 3, 1, 0, 0, 1, 0, time.UTC)
	rows := map[string]string{}
	// The last id needs escapes that Go would not add itself: / + = and @.
	for i, waID := range []string{"wa-1", "wa-2", "WA 4/5+6=@"} {
		rows[waID] = uuid.NewString()
		if _, err := pool.Exec(t.Context(), `
			INSERT INTO wa_messages (id, session_id, conversation_id, message_id, sender_jid, sender_name, text, order_at, raw_content)
			VALUES ($1, $2, $3, $4, '5511999999999@s.whatsapp.net', 'Ana', $4, $5, '{}'::jsonb)`,
			rows[waID], session.ID, groupID, waID, at.Add(time.Duration(i)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	payload := []byte("group-bytes")
	storageKey, err := media.StorageKey(session.ID, groupID, "WA 4/5+6=@")
	if err != nil {
		t.Fatal(err)
	}
	if err := files.Put(t.Context(), storageKey, bytes.NewReader(payload), int64(len(payload)), "image/png"); err != nil {
		t.Fatal(err)
	}
	storage := files.Name()
	insertChatMedia(t, pool, session.ID, groupID, rows["WA 4/5+6=@"], &storage, &storageKey)

	path := func(sessionID, jid string) string {
		return "/api/v1/session/" + sessionID + "/group/" + url.QueryEscape(jid) + "/messages"
	}
	base := path(session.ID, group)
	if !strings.Contains(base, "%40g.us") {
		t.Fatalf("the test must send an escaped JID: %s", base)
	}

	type envelope struct {
		Status string
		Data   []chat.MessageDTO
		Page   struct {
			HasMore    bool
			NextCursor *string
		}
		Boundaries struct{ First, Last *string }
	}
	get := func(target string) envelope {
		t.Helper()
		res := sessionCall(t, srv, http.MethodGet, target, "", nil, key)
		if res.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", target, res.Code, res.Body)
		}
		var body envelope
		if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if body.Status != "success" {
			t.Fatalf("%s: %s", target, res.Body)
		}
		return body
	}
	texts := func(body envelope) string {
		out := make([]string, len(body.Data))
		for i, message := range body.Data {
			out[i] = message.MessageID
		}
		return strings.Join(out, ",")
	}

	latest := get(base + "?limit=2")
	if texts(latest) != "wa-2,WA 4/5+6=@" || !latest.Page.HasMore || latest.Page.NextCursor == nil || latest.Boundaries.First == nil || latest.Boundaries.Last == nil || *latest.Boundaries.First != *latest.Page.NextCursor {
		t.Fatalf("latest %+v", latest)
	}
	if sender := latest.Data[0].Sender; sender.JID == nil || *sender.JID != "5511999999999@s.whatsapp.net" || sender.Name == nil || *sender.Name != "Ana" {
		t.Fatalf("sender %+v", sender)
	}
	older := get(base + "?before=" + *latest.Page.NextCursor)
	if texts(older) != "wa-1" || older.Page.HasMore || older.Page.NextCursor != nil {
		t.Fatalf("older %+v", older)
	}
	if newer := get(base + "?after=" + *older.Boundaries.Last); texts(newer) != "wa-2,WA 4/5+6=@" {
		t.Fatalf("newer %+v", newer)
	}
	if plain := get("/api/v1/session/" + session.ID + "/group/" + group + "/messages"); texts(plain) != "wa-1,wa-2,WA 4/5+6=@" {
		t.Fatalf("unescaped jid %+v", plain)
	}
	empty := sessionCall(t, srv, http.MethodGet, path(session.ID, otherGroup), "", cookie, "")
	if want := `{"status":"success","data":[],"page":{"hasMore":false,"nextCursor":null},"boundaries":{"first":null,"last":null}}`; strings.TrimSpace(empty.Body.String()) != want {
		t.Fatalf("empty %d %s", empty.Code, empty.Body)
	}

	picture := latest.Data[1].Media
	if picture == nil {
		t.Fatal("no media")
	}
	file := sessionCall(t, srv, http.MethodGet, picture.ContentPath, "", nil, key)
	if file.Code != http.StatusOK || !bytes.Equal(file.Body.Bytes(), payload) {
		t.Fatalf("contentPath %s: %d %s", picture.ContentPath, file.Code, file.Body)
	}

	fails := []struct {
		name, target, key string
		status            int
		message           string
	}{
		{"no credentials", base, "", http.StatusUnauthorized, "Access denied"},
		{"invalid key", base, "zappaz_invalid", http.StatusUnauthorized, "Invalid or expired API key"},
		{"key of another session", base, secondKey, http.StatusUnauthorized, "Access denied"},
		{"unknown session", path("missing", group), key, http.StatusUnauthorized, "Unknown session"},
		{"unknown group", path(session.ID, "120363999999999999@g.us"), key, http.StatusNotFound, "Group not found"},
		{"another session's group", path(session.ID, secondGroup), key, http.StatusNotFound, "Group not found"},
		{"cursor from another group", path(session.ID, otherGroup) + "?before=" + *latest.Page.NextCursor, key, http.StatusBadRequest, "Invalid pagination cursor"},
		{"connected route", "/api/v1/session/" + session.ID + "/group", key, http.StatusBadRequest, "Session not connected"},
	}
	for _, tc := range fails {
		res := sessionCall(t, srv, http.MethodGet, tc.target, "", nil, tc.key)
		if res.Code != tc.status || !strings.Contains(res.Body.String(), `"message":"`+tc.message+`"`) {
			t.Errorf("%s: %d %s", tc.name, res.Code, res.Body)
		}
	}
	private := sessionCall(t, srv, http.MethodGet, path(session.ID, "5511999999999@s.whatsapp.net"), "", nil, key)
	requireRouteIssue(t, private, "jid", "invalid_format", `Invalid string: must match pattern /^[\d-]+@g\.us$/`)
	limit := sessionCall(t, srv, http.MethodGet, base+"?limit=101", "", nil, key)
	requireRouteIssue(t, limit, "limit", "too_big", "Too big: expected number to be <=100")
	both := sessionCall(t, srv, http.MethodGet, base+"?before=a&after=b", "", nil, key)
	requireRouteIssue(t, both, "", "custom", "before and after are mutually exclusive")

	if _, err := pool.Exec(t.Context(), `UPDATE wa_sessions SET enabled = false WHERE id = $1`, session.ID); err != nil {
		t.Fatal(err)
	}
	if disabled := get(base + "?limit=1"); texts(disabled) != "WA 4/5+6=@" {
		t.Fatalf("disabled session %+v", disabled)
	}
}

// The docs tell clients to URL-encode a JID, and chi hands out the escaped text.
func TestRouteParamsAreDecoded(t *testing.T) {
	pool := testdb.New(t)
	fake := &actionFake{}
	srv := New(sessionTestConfig(), pool, WithActions(fake), WithConnected(func(string) bool { return true }))
	t.Cleanup(srv.Close)
	insertAccount(t, pool, "params@example.com", "password1", "USER")
	cookie := sessionSignIn(t, srv, "params@example.com")
	session := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: accountID(t, pool, "params@example.com")})
	for escaped, want := range map[string]string{
		"5511999999999%40s.whatsapp.net": "5511999999999@s.whatsapp.net",
		"5511999999999@s.whatsapp.net":   "5511999999999@s.whatsapp.net",
		"%2B55%2F11":                     "+55/11",
		"a%2540b":                        "a%40b",
		"a%2540b%40":                     "a%40b@",
	} {
		res := sessionCall(t, srv, http.MethodGet, "/api/v1/session/"+session.ID+"/get-about/"+escaped, "", cookie, "")
		if res.Code != http.StatusOK {
			t.Fatalf("%s: %d %s", escaped, res.Code, res.Body)
		}
		if got := fake.calls[len(fake.calls)-1].jid; got != want {
			t.Errorf("%s: got %q want %q", escaped, got, want)
		}
	}
	for _, sessionID := range []string{"%FF", "%40%FF"} {
		res := sessionCall(t, srv, http.MethodGet, "/api/v1/session/"+sessionID+"/get-about/5511999999999", "", cookie, "")
		if res.Code != http.StatusUnauthorized {
			t.Errorf("invalid UTF-8 %s: %d %s", sessionID, res.Code, res.Body)
		}
	}
}
