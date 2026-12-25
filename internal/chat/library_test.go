package chat

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestParseLibraryQuery(t *testing.T) {
	got, err := ParseLibraryQuery(nil)
	if err != nil || got.Limit != 50 || got.Kind != "media" || got.Cursor != "" || got.ConversationID != "" {
		t.Fatal(got, err)
	}
	got, err = ParseLibraryQuery(url.Values{"kind": {"link"}, "limit": {"2"}, "conversationId": {"00000000-0000-4000-8000-0000000000a1"}})
	if err != nil || got.Kind != "link" || got.Limit != 2 || got.ConversationID != "00000000-0000-4000-8000-0000000000a1" {
		t.Fatal(got, err)
	}
	for _, id := range []string{"00000000-0000-0000-0000-000000000000", "ffffffff-ffff-ffff-ffff-ffffffffffff"} {
		got, err = ParseLibraryQuery(url.Values{"conversationId": {id}})
		if err != nil || got.ConversationID != id || got.Kind != "media" {
			t.Fatal(id, got, err)
		}
	}

	_, err = ParseLibraryQuery(url.Values{"kind": {""}})
	var app *apperr.Error
	if !errors.As(err, &app) || len(app.Issues) != 1 || app.Issues[0].Path != "kind" || app.Issues[0].Code != "invalid_value" || app.Issues[0].Message != libraryKindMessage {
		t.Fatal(err)
	}
	_, err = ParseLibraryQuery(url.Values{"limit": {"0"}, "kind": {"nope"}})
	if !errors.As(err, &app) || len(app.Issues) != 2 || app.Issues[0].Path != "kind" || app.Issues[1].Path != "limit" {
		t.Fatal(err)
	}
	_, err = ParseLibraryQuery(url.Values{"conversationId": {"nope"}, "kind": {"nope"}, "limit": {"0"}})
	if !errors.As(err, &app) || len(app.Issues) != 3 || app.Issues[0].Path != "conversationId" || app.Issues[0].Message != "Invalid UUID" || app.Issues[1].Path != "kind" || app.Issues[1].Code != "invalid_value" || app.Issues[2].Path != "limit" {
		t.Fatal(err)
	}
	_, err = ParseLibraryQuery(url.Values{"conversationId": {""}})
	if !errors.As(err, &app) || len(app.Issues) != 1 || app.Issues[0].Message != "Invalid UUID" {
		t.Fatal(err)
	}
	_, err = ParseLibraryQuery(url.Values{"cursor": {strings.Repeat("a", 4096)}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = ParseLibraryQuery(url.Values{"cursor": {strings.Repeat("a", 4097)}})
	if !errors.As(err, &app) || app.Issues[0].Code != "too_big" || app.Issues[0].Message != "Too big: expected string to have <=4096 characters" {
		t.Fatal(err)
	}
	_, err = ParseLibraryQuery(url.Values{"cursor": {strings.Repeat("😀", 2048)}})
	if err != nil {
		t.Fatal(err)
	}
	_, err = ParseLibraryQuery(url.Values{"cursor": {strings.Repeat("😀", 2049)}})
	if !errors.As(err, &app) || app.Issues[0].Path != "cursor" || app.Issues[0].Code != "too_big" {
		t.Fatal(err)
	}
}

func TestListLibrary(t *testing.T) {
	store, pool, sessionID := testStore(t)
	secret := "library-secret"
	convA := libID(101)
	convB := libID(102)
	convG := libID(103)
	convE := libID(104)
	contactA := libID(201)
	contactB := libID(202)
	anaJID := "551100000030@s.whatsapp.net"
	bobChatJID := "551100000032@s.whatsapp.net"
	bobContactJID := "5511999990002@s.whatsapp.net"
	anaAvatar := "https://cdn/ana.jpg"
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_contacts (id, session_id, jid, local_name, name, avatar_url)
		VALUES ($1, $2, $3, 'Ana', 'Other', $4)`, contactA, sessionID, anaJID, anaAvatar); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_contacts (id, session_id, jid)
		VALUES ($1, $2, $3)`, contactB, sessionID, bobContactJID); err != nil {
		t.Fatal(err)
	}
	insertLibraryChat(t, pool, sessionID, convA, anaJID, &contactA, false)
	insertLibraryChat(t, pool, sessionID, convB, bobChatJID, &contactB, false)
	insertLibraryChat(t, pool, sessionID, convG, "1203630000000028@g.us", nil, true)
	insertLibraryChat(t, pool, sessionID, convE, "551100000104@s.whatsapp.net", nil, false)

	t5 := time.Date(2025, 1, 5, 0, 0, 0, 0, time.UTC)
	t4 := time.Date(2025, 1, 4, 0, 0, 0, 0, time.UTC)
	t3 := time.Date(2025, 1, 3, 0, 0, 0, 0, time.UTC)
	t2 := time.Date(2025, 1, 2, 0, 0, 0, 0, time.UTC)
	t1 := time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)
	insertLibraryMessages(t, pool, sessionID, []libSeed{
		{32, convB, "image", false, true, false, t5},
		{31, convB, "image", false, true, false, t5},
		{30, convA, "image", false, true, false, t5},
		{29, convB, "audio", false, true, false, t5},
		{28, convG, "image", false, true, false, t5},
		{27, convA, "image", false, true, true, t4},
		{26, convA, "image", false, false, false, t4},
		{25, convA, "sticker", false, true, false, t4},
		{24, convA, "image", false, true, false, t3},
		{23, convA, "video", false, true, false, t3},
		{22, convA, "audio", false, true, false, t2},
		{21, convA, "document", false, true, false, t2},
		{20, convA, "text", true, false, false, t2},
		{19, convA, "text", false, false, false, t1},
		{18, convA, "document", false, false, false, t1},
	})
	other := fixtures.Session(t, pool, fixtures.SessionOpts{})
	insertLibraryChat(t, pool, other.ID, libID(401), "551100000401@s.whatsapp.net", nil, false)
	insertLibraryMessages(t, pool, other.ID, []libSeed{{99, libID(401), "image", false, true, false, t5}})

	sessionMedia := []string{libID(32), libID(31), libID(30), libID(24), libID(23)}
	sessionAll := []string{libID(32), libID(31), libID(30), libID(29), libID(24), libID(23), libID(22), libID(21), libID(20)}
	walkLibrary(t, store, secret, sessionID, "", "media", 2, sessionMedia)
	walkLibrary(t, store, secret, sessionID, "", "all", 2, sessionAll)
	walkLibrary(t, store, secret, sessionID, "", "document", 2, []string{libID(21)})
	walkLibrary(t, store, secret, sessionID, "", "link", 2, []string{libID(20)})
	walkLibrary(t, store, secret, sessionID, convA, "media", 2, []string{libID(30), libID(24), libID(23), libID(22)})
	walkLibrary(t, store, secret, sessionID, convA, "all", 2, []string{libID(30), libID(24), libID(23), libID(22), libID(21), libID(20)})
	walkLibrary(t, store, secret, sessionID, convA, "document", 2, []string{libID(21)})
	walkLibrary(t, store, secret, sessionID, convA, "link", 2, []string{libID(20)})
	walkLibrary(t, store, secret, sessionID, convB, "media", 2, []string{libID(32), libID(31), libID(29)})
	walkLibrary(t, store, secret, sessionID, convE, "media", 2, nil)

	bare, err := store.ListLibrary(t.Context(), sessionID, secret, LibraryQuery{Limit: 50})
	if err != nil || bare.Count != len(sessionMedia) {
		t.Fatal(bare.Count, err)
	}
	page, err := store.ListLibrary(t.Context(), sessionID, secret, LibraryQuery{Limit: 50, Kind: "all"})
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]LibraryEntryDTO{}
	for _, item := range page.Data {
		byID[item.Message.ID] = item
	}
	ana := byID[libID(30)]
	if ana.Conversation.DisplayName != "Ana" || ana.Conversation.AvatarURL == nil || *ana.Conversation.AvatarURL != anaAvatar || ana.Conversation.ID != convA || ana.Conversation.SessionID != sessionID || ana.Message.Type != "image" || ana.Message.Media == nil || ana.Message.DeletedAt != nil {
		t.Fatalf("ana %+v", ana)
	}
	bob := byID[libID(32)]
	if bob.Conversation.DisplayName != bobContactJID || bob.Conversation.AvatarURL != nil || bob.Conversation.ID != convB || bob.Message.Media == nil {
		t.Fatalf("bob %+v", bob)
	}
	link := byID[libID(20)]
	if !link.Message.HasLink || link.Message.Media != nil || link.Message.Type != "text" {
		t.Fatalf("link %+v", link)
	}
	for _, missing := range []int{28, 27, 26, 25, 19, 18, 99} {
		if _, ok := byID[libID(missing)]; ok {
			t.Fatal(missing)
		}
	}

	empty, err := store.ListLibrary(t.Context(), sessionID, secret, LibraryQuery{Limit: 10, ConversationID: convE, Kind: "all"})
	if err != nil || empty.Count != 0 || len(empty.Data) != 0 || empty.Data == nil || empty.HasMore || empty.NextCursor != nil {
		t.Fatalf("empty %+v %v", empty, err)
	}
	if _, err := store.ListLibrary(t.Context(), sessionID, secret, LibraryQuery{ConversationID: libID(999)}); !isNotFound(err, apperr.CodeConversationNotFound, "Conversation not found") {
		t.Fatal(err)
	}
	if _, err := store.ListLibrary(t.Context(), sessionID, secret, LibraryQuery{ConversationID: convG, Kind: "all"}); !isNotFound(err, apperr.CodeConversationNotFound, "Conversation not found") {
		t.Fatal(err)
	}
	if _, err := store.ListLibrary(t.Context(), sessionID, secret, LibraryQuery{ConversationID: "nope"}); !isInvalidID(err) {
		t.Fatal(err)
	}
	if _, err := store.ListLibrary(t.Context(), other.ID, secret, LibraryQuery{ConversationID: convA}); !isNotFound(err, apperr.CodeConversationNotFound, "Conversation not found") {
		t.Fatal(err)
	}
	foreign, err := store.ListLibrary(t.Context(), other.ID, secret, LibraryQuery{Limit: 10, Kind: "all"})
	if err != nil || foreign.Count != 1 || foreign.Data[0].Message.ID != libID(99) {
		t.Fatalf("foreign %+v %v", foreign, err)
	}

	raw, err := json.Marshal(libraryScope(sessionID, "", "media"))
	if err != nil || string(raw) != `["library","`+sessionID+`",null,"media"]` {
		t.Fatal(string(raw), err)
	}
	value := "2025-01-05T00:00:00.000Z"
	for _, scope := range [][]any{
		{"conversations", sessionID, nil, "media"},
		libraryScope(other.ID, "", "media"),
		libraryScope(sessionID, convA, "media"),
		libraryScope(sessionID, "", "all"),
		{"library", sessionID, "null", "media"},
	} {
		encoded, err := EncodeCursor(secret, scope, libID(32), &value)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.ListLibrary(t.Context(), sessionID, secret, LibraryQuery{Limit: 2, Kind: "media", Cursor: encoded}); !isBadCursor(err) {
			t.Fatalf("%#v %v", scope, err)
		}
	}
	scoped, err := EncodeCursor(secret, libraryScope(sessionID, "", "media"), libID(32), &value)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ListLibrary(t.Context(), sessionID, secret, LibraryQuery{Limit: 2, Kind: "media", ConversationID: convA, Cursor: scoped}); !isBadCursor(err) {
		t.Fatal(err)
	}
	if _, err := store.ListLibrary(t.Context(), sessionID, secret, LibraryQuery{Kind: "media", Cursor: "tampered"}); !isBadCursor(err) {
		t.Fatal(err)
	}
	blank, err := EncodeCursor(secret, libraryScope(sessionID, "", "all"), libID(32), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ListLibrary(t.Context(), sessionID, secret, LibraryQuery{Kind: "all", Cursor: blank}); !isBadCursor(err) {
		t.Fatal(err)
	}
	yesterday := "yesterday"
	badTime, err := EncodeCursor(secret, libraryScope(sessionID, "", "all"), libID(32), &yesterday)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ListLibrary(t.Context(), sessionID, secret, LibraryQuery{Kind: "all", Cursor: badTime}); !isBadCursor(err) {
		t.Fatal(err)
	}
	old := "2020-01-01T00:00:00.000Z"
	past, err := EncodeCursor(secret, libraryScope(sessionID, "", "all"), libID(1), &old)
	if err != nil {
		t.Fatal(err)
	}
	tail, err := store.ListLibrary(t.Context(), sessionID, secret, LibraryQuery{Limit: 2, Kind: "all", Cursor: past})
	if err != nil || tail.Count != len(sessionAll) || len(tail.Data) != 0 || tail.HasMore || tail.NextCursor != nil {
		t.Fatalf("tail %+v %v", tail, err)
	}
}

type libSeed struct {
	n       int
	conv    string
	msgType string
	link    bool
	media   bool
	deleted bool
	at      time.Time
}

func libID(n int) string {
	return fmt.Sprintf("00000000-0000-4000-8000-%012d", n)
}

func insertLibraryChat(t *testing.T, pool *pgxpool.Pool, sessionID, id, jid string, contact *string, group bool) {
	t.Helper()
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_conversations (id, session_id, jid, contact_id, is_group, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5, now(), now())`, id, sessionID, jid, contact, group); err != nil {
		t.Fatal(err)
	}
}

func insertLibraryMessages(t *testing.T, pool *pgxpool.Pool, sessionID string, rows []libSeed) {
	t.Helper()
	for _, row := range rows {
		id := libID(row.n)
		var deleted *time.Time
		if row.deleted {
			deleted = &row.at
		}
		if _, err := pool.Exec(t.Context(), `
			INSERT INTO wa_messages (id, session_id, conversation_id, message_id, type, has_link, order_at, deleted_at, raw_content)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, '{}'::jsonb)`,
			id, sessionID, row.conv, "wa-"+id, row.msgType, row.link, row.at, deleted); err != nil {
			t.Fatal(err)
		}
		if !row.media {
			continue
		}
		if _, err := pool.Exec(t.Context(), `
			INSERT INTO wa_message_media (id, session_id, conversation_id, message_id, kind)
			VALUES ($1, $2, $3, $4, $5)`, libID(1000+row.n), sessionID, row.conv, id, row.msgType); err != nil {
			t.Fatal(err)
		}
	}
}

func walkLibrary(t *testing.T, store *Store, secret, sessionID, conversationID, kind string, limit int, want []string) {
	t.Helper()
	var cursor string
	var got []string
	for page := 0; ; page++ {
		body, err := store.ListLibrary(t.Context(), sessionID, secret, LibraryQuery{
			Limit: limit, Cursor: cursor, Kind: kind, ConversationID: conversationID,
		})
		if err != nil {
			t.Fatal(kind, conversationID, err)
		}
		if body.Count != len(want) || body.Data == nil || body.HasMore != (body.NextCursor != nil) {
			t.Fatalf("%s %s count %d data %d hasMore %v cursor %v", kind, conversationID, body.Count, len(body.Data), body.HasMore, body.NextCursor != nil)
		}
		for _, item := range body.Data {
			got = append(got, item.Message.ID)
		}
		if body.NextCursor == nil {
			break
		}
		cursor = *body.NextCursor
		if page > 20 {
			t.Fatal(kind, "too many pages")
		}
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("%s %s got %s want %s", kind, conversationID, strings.Join(got, ","), strings.Join(want, ","))
	}
}
