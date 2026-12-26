package chat

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/jpeg"
	"reflect"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"google.golang.org/protobuf/proto"
)

const (
	phoneJID = "5511888000001@s.whatsapp.net"
	lidJID   = "1001@lid"
)

func TestStoreMessageMergesPhoneAndLID(t *testing.T) {
	store, pool, sessionID := testStore(t)
	changes := collect(t, sessionID)
	first, err := store.StoreMessage(t.Context(), sessionID, textEnv(phoneJID, "m1", "oi", false, 1700000000, "Ada"), events.SourceLive, "", "")
	if err != nil || first == nil {
		t.Fatal(err, first)
	}
	secondEnv := textEnv(lidJID, "m2", "lá", false, 1700000001, "")
	secondEnv.RemoteJIDAlt = phoneJID
	second, err := store.StoreMessage(t.Context(), sessionID, secondEnv, events.SourceLive, "", "")
	if err != nil || second == nil {
		t.Fatal(err, second)
	}
	if first.ConversationID != second.ConversationID {
		t.Fatalf("conversations %s %s", first.ConversationID, second.ConversationID)
	}
	if count(t, pool, `SELECT count(*) FROM wa_contacts WHERE session_id = $1`, sessionID) != 1 {
		t.Fatal("expected one contact")
	}
	var phone, lid, push, jid string
	if err := pool.QueryRow(t.Context(), `SELECT jid, phone_number, lid, push_name FROM wa_contacts WHERE session_id = $1`, sessionID).Scan(&jid, &phone, &lid, &push); err != nil {
		t.Fatal(err)
	}
	if jid != phoneJID || phone != "5511888000001" || lid != lidJID || push != "Ada" {
		t.Fatalf("contact %s %s %s %s", jid, phone, lid, push)
	}
	if count(t, pool, `SELECT unread_count FROM wa_conversations WHERE id = $1`, first.ConversationID) != 2 {
		t.Fatal("unread")
	}
	if len(changes()) != 2 {
		t.Fatalf("publishes %d", len(changes()))
	}
}

func TestStoreMessageRefusesTwoConversations(t *testing.T) {
	store, pool, sessionID := testStore(t)
	phoneID := seedContact(t, pool, sessionID, phoneJID, "5511888000001", "", time.Unix(100, 0))
	lidID := seedContact(t, pool, sessionID, lidJID, "", lidJID, time.Unix(200, 0))
	seedConversation(t, pool, sessionID, phoneID, phoneJID)
	seedConversation(t, pool, sessionID, lidID, lidJID)
	env := textEnv(phoneJID, "m1", "oi", false, 1700000000, "")
	env.RemoteJIDAlt = lidJID
	_, err := store.StoreMessage(t.Context(), sessionID, env, events.SourceLive, "", "")
	var appErr *apperr.Error
	if !IsIdentityConflict(err) || !errors.As(err, &appErr) || appErr.Status != 409 {
		t.Fatal(err)
	}
	if count(t, pool, `SELECT count(*) FROM wa_contacts WHERE session_id = $1`, sessionID) != 2 {
		t.Fatal("contacts changed")
	}
	if count(t, pool, `SELECT count(*) FROM wa_messages WHERE session_id = $1`, sessionID) != 0 {
		t.Fatal("message stored")
	}
}

func TestContactFieldPrecedence(t *testing.T) {
	store, pool, sessionID := testStore(t)
	older := time.Unix(100, 0).UTC()
	newer := time.Unix(200, 0).UTC()
	_ = insertSavedContact(t, pool, sessionID, phoneJID, "5511888000001", "Local", "a@example.com", older)
	lidID := insertNamedContact(t, pool, sessionID, lidJID, lidJID, "WhatsApp", "Push", "https://avatar.example/a", newer)
	moved := seedConversation(t, pool, sessionID, lidID, lidJID)
	result, err := store.StoreContacts(t.Context(), sessionID, []ContactInput{{ID: phoneJID, LID: lidJID}})
	if err != nil || result.Processed != 1 || result.Conflicts != 0 {
		t.Fatal(err, result)
	}
	if count(t, pool, `SELECT count(*) FROM wa_contacts WHERE session_id = $1`, sessionID) != 1 {
		t.Fatal("contacts")
	}
	var survivor, local, email, name, push, avatar string
	var saved bool
	if err := pool.QueryRow(t.Context(), `
		SELECT id, local_name, email, name, push_name, avatar_url, is_saved FROM wa_contacts WHERE session_id = $1`, sessionID).
		Scan(&survivor, &local, &email, &name, &push, &avatar, &saved); err != nil {
		t.Fatal(err)
	}
	if survivor != lidID || !saved || local != "Local" || email != "a@example.com" || name != "WhatsApp" || push != "Push" || avatar != "https://avatar.example/a" {
		t.Fatalf("%s %s %s %s %s %s %v", survivor, local, email, name, push, avatar, saved)
	}
	var contactID string
	if err := pool.QueryRow(t.Context(), `SELECT contact_id FROM wa_conversations WHERE id = $1`, moved).Scan(&contactID); err != nil {
		t.Fatal(err)
	}
	if contactID != lidID {
		t.Fatalf("conversation moved to %s", contactID)
	}
}

func TestStoreMessageDuplicateClientRequestAndUnread(t *testing.T) {
	store, pool, sessionID := testStore(t)
	env := textEnv(phoneJID, "m1", "veja https://example.com", false, 1700000000, "Ada")
	if _, err := store.StoreMessage(t.Context(), sessionID, env, events.SourceLive, "", "a"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.StoreMessage(t.Context(), sessionID, env, events.SourceLive, "", "b"); err != nil {
		t.Fatal(err)
	}
	var request string
	var messageRevision, unread int
	if err := pool.QueryRow(t.Context(), `
		SELECT m.client_request_id, m.revision, c.unread_count
		FROM wa_messages m JOIN wa_conversations c ON c.id = m.conversation_id
		WHERE m.session_id = $1 AND m.message_id = 'm1'`, sessionID).
		Scan(&request, &messageRevision, &unread); err != nil {
		t.Fatal(err)
	}
	if request != "b" || messageRevision != 2 || unread != 1 {
		t.Fatalf("request %s message %d unread %d", request, messageRevision, unread)
	}
	if _, err := store.StoreMessage(t.Context(), sessionID, env, events.SourceLive, "", "b"); err != nil {
		t.Fatal(err)
	}
	if count(t, pool, `SELECT revision FROM wa_messages WHERE session_id = $1 AND message_id = 'm1'`, sessionID) != 2 {
		t.Fatal("revision changed")
	}
	if count(t, pool, `SELECT count(*) FROM wa_messages WHERE session_id = $1 AND has_link`, sessionID) != 1 {
		t.Fatal("link")
	}
	if count(t, pool, `SELECT unread_count FROM wa_conversations WHERE session_id = $1`, sessionID) != 1 {
		t.Fatal("unread changed")
	}
}

func TestHistoryDoesNotMarkUnreadAndRespectsDeletion(t *testing.T) {
	store, pool, sessionID := testStore(t)
	if _, err := store.StoreMessage(t.Context(), sessionID, textEnv(phoneJID, "live", "oi", false, 1700000000, "Ada"), events.SourceLive, "", ""); err != nil {
		t.Fatal(err)
	}
	before := time.Unix(1700000100, 0).UTC()
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_conversation_deletions (conversation_id, session_id, jid, deleted_at, history_before)
		VALUES ($1,$2,$3,$4,$5)`, uuid.NewString(), sessionID, phoneJID, before, before); err != nil {
		t.Fatal(err)
	}
	dropped, err := store.StoreMessage(t.Context(), sessionID, textEnv(phoneJID, "old", "velha", false, 1700000100, ""), events.SourceHistory, "", "")
	if err != nil || dropped != nil {
		t.Fatal(err, dropped)
	}
	if _, err := store.StoreMessage(t.Context(), sessionID, textEnv(phoneJID, "new", "nova", false, 1700000101, ""), events.SourceHistory, "", ""); err != nil {
		t.Fatal(err)
	}
	own, err := store.StoreMessage(t.Context(), sessionID, textEnv(phoneJID, "mine", "eu", true, 1700000200, ""), events.SourceLive, phoneJID, "")
	if err != nil || own == nil {
		t.Fatal(err)
	}
	if count(t, pool, `SELECT count(*) FROM wa_messages WHERE session_id = $1 AND message_id = 'old'`, sessionID) != 0 {
		t.Fatal("old history stored")
	}
	var unread int
	var live bool
	if err := pool.QueryRow(t.Context(), `
		SELECT c.unread_count, (m.content->>'liveReceived')::boolean
		FROM wa_messages m JOIN wa_conversations c ON c.id = m.conversation_id
		WHERE m.message_id = 'new'`).Scan(&unread, &live); err != nil {
		t.Fatal(err)
	}
	if unread != 1 || live {
		t.Fatalf("unread %d live %v", unread, live)
	}
	if count(t, pool, `SELECT unread_count FROM wa_conversations WHERE session_id = $1`, sessionID) != 1 {
		t.Fatal("own message counted")
	}
}

// A history batch that an error or a restart interrupted is imported from its beginning again.
func TestHistoryStoredTwice(t *testing.T) {
	store, pool, sessionID := testStore(t)
	state := func() string {
		t.Helper()
		var out string
		if err := pool.QueryRow(t.Context(), `
			SELECT concat_ws(' ',
				(SELECT string_agg(m.id || '/' || m.revision || '/' || coalesce(m.status::text, ''), ',' ORDER BY m.id) FROM wa_messages m WHERE m.session_id = $1),
				(SELECT string_agg(c.id || '/' || c.unread_count || '/' || coalesce(c.last_message_id, ''), ',' ORDER BY c.id) FROM wa_conversations c WHERE c.session_id = $1),
				(SELECT count(*) FROM wa_contacts WHERE session_id = $1))`, sessionID).Scan(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	var first string
	for range 2 {
		if _, err := store.StoreChatSummaries(t.Context(), sessionID, []ChatSummary{{ID: phoneJID, Name: "Ada"}}); err != nil {
			t.Fatal(err)
		}
		for i, id := range []string{"h2", "h1"} {
			if _, err := store.StoreMessage(t.Context(), sessionID, textEnv(phoneJID, id, "oi", false, 1700000000-uint64(i), "Ada"), events.SourceHistory, "", ""); err != nil {
				t.Fatal(err)
			}
		}
		if first == "" {
			first = state()
			if n := count(t, pool, `SELECT count(*) FROM wa_messages WHERE session_id = $1`, sessionID); n != 2 {
				t.Fatalf("%d messages", n)
			}
		}
	}
	if again := state(); again != first {
		t.Fatalf("the second import changed\n%s\nto\n%s", first, again)
	}
}

func TestUpdateEditRevokeReceiptPollAndLiveLocation(t *testing.T) {
	store, pool, sessionID := testStore(t)
	if _, err := store.StoreMessage(t.Context(), sessionID, textEnv(phoneJID, "m1", "Hello", false, 1700000000, "Ada"), events.SourceLive, "", ""); err != nil {
		t.Fatal(err)
	}
	editType := waE2E.ProtocolMessage_MESSAGE_EDIT
	edit := textEnv(phoneJID, "edit-1", "", false, 1700000002, "")
	edit.Info.Message = &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
		Key:           &waCommon.MessageKey{RemoteJID: proto.String(phoneJID), ID: proto.String("m1"), FromMe: proto.Bool(false)},
		Type:          &editType,
		EditedMessage: &waE2E.Message{Conversation: proto.String("Editado")},
	}}
	if ref, err := store.StoreMessage(t.Context(), sessionID, edit, events.SourceLive, "", ""); err != nil || ref != nil {
		t.Fatal(err, ref)
	}
	var text string
	var edited bool
	if err := pool.QueryRow(t.Context(), `SELECT text, edited_at IS NOT NULL FROM wa_messages WHERE message_id = 'm1'`).Scan(&text, &edited); err != nil {
		t.Fatal(err)
	}
	if text != "Editado" || !edited {
		t.Fatalf("%s %v", text, edited)
	}
	delivered := int32(waWeb.WebMessageInfo_DELIVERY_ACK)
	pending := int32(waWeb.WebMessageInfo_PENDING)
	read := int32(waWeb.WebMessageInfo_READ)
	if err := store.UpdateMessage(t.Context(), sessionID, normalize.Key{RemoteJID: phoneJID, ID: "m1"}, MessageUpdate{Status: &delivered}, ""); err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateMessage(t.Context(), sessionID, normalize.Key{RemoteJID: phoneJID, ID: "m1"}, MessageUpdate{Status: &pending}, ""); err != nil {
		t.Fatal(err)
	}
	if count(t, pool, `SELECT status FROM wa_messages WHERE message_id = 'm1'`) != int(delivered) {
		t.Fatal("status went backwards")
	}
	if err := store.UpdateMessage(t.Context(), sessionID, normalize.Key{RemoteJID: phoneJID, ID: "m1"}, MessageUpdate{Status: &read}, ""); err != nil {
		t.Fatal(err)
	}
	if count(t, pool, `SELECT status FROM wa_messages WHERE message_id = 'm1'`) != int(read) {
		t.Fatal("status")
	}
	revokeType := waE2E.ProtocolMessage_REVOKE
	revoke := textEnv(phoneJID, "revoke-1", "", false, 1700000003, "")
	revoke.Info.Message = &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
		Key:  &waCommon.MessageKey{RemoteJID: proto.String(phoneJID), ID: proto.String("m1"), FromMe: proto.Bool(false)},
		Type: &revokeType,
	}}
	if _, err := store.StoreMessage(t.Context(), sessionID, revoke, events.SourceLive, "", ""); err != nil {
		t.Fatal(err)
	}
	var deleted bool
	var raw string
	err := pool.QueryRow(t.Context(), `SELECT text IS NULL, deleted_at IS NOT NULL, content::text, raw_content::text FROM wa_messages WHERE message_id = 'm1'`).Scan(new(bool), &deleted, new(string), &raw)
	if err != nil || !deleted || !json.Valid([]byte(raw)) {
		t.Fatal(err, deleted, raw)
	}
	if count(t, pool, `SELECT count(*) FROM wa_messages WHERE message_id = 'm1' AND content = '{}'::jsonb`) != 1 {
		t.Fatal("content")
	}

	poll := textEnv(phoneJID, "poll", "", false, 1700000004, "")
	poll.Info.Message = &waE2E.Message{PollCreationMessageV3: &waE2E.PollCreationMessage{
		Name: proto.String("Pergunta"),
		Options: []*waE2E.PollCreationMessage_Option{
			{OptionName: proto.String("Sim")},
		},
	}}
	if _, err := store.StoreMessage(t.Context(), sessionID, poll, events.SourceLive, "", ""); err != nil {
		t.Fatal(err)
	}
	hash := hashOption("Sim")
	if err := store.UpdateMessage(t.Context(), sessionID, normalize.Key{RemoteJID: phoneJID, ID: "poll"}, MessageUpdate{PollUpdates: []*waWeb.PollUpdate{{
		PollUpdateMessageKey: &waCommon.MessageKey{RemoteJID: proto.String(phoneJID), FromMe: proto.Bool(false)},
		Vote:                 &waE2E.PollVoteMessage{SelectedOptions: [][]byte{hash}},
		SenderTimestampMS:    proto.Int64(3000),
	}}}, ""); err != nil {
		t.Fatal(err)
	}
	var votes int
	if err := pool.QueryRow(t.Context(), `SELECT (content->'poll'->'options'->0->>'votes')::int FROM wa_messages WHERE message_id = 'poll'`).Scan(&votes); err != nil {
		t.Fatal(err)
	}
	if votes != 1 {
		t.Fatal(votes)
	}
	if err := store.UpdateMessage(t.Context(), sessionID, normalize.Key{RemoteJID: phoneJID, ID: "poll"}, MessageUpdate{
		FinalLiveLocation: &waE2E.LiveLocationMessage{DegreesLatitude: proto.Float64(1), DegreesLongitude: proto.Float64(2)},
	}, ""); err != nil {
		t.Fatal(err)
	}
	var kind string
	var liveText *string
	var ended, hasLink bool
	if err := pool.QueryRow(t.Context(), `SELECT type, text, (content->'location'->>'ended')::bool, has_link FROM wa_messages WHERE message_id = 'poll'`).Scan(&kind, &liveText, &ended, &hasLink); err != nil {
		t.Fatal(err)
	}
	if kind != "location" || liveText != nil || !ended || hasLink {
		t.Fatalf("%s %v %v %v", kind, liveText, ended, hasLink)
	}
}

func TestReactionsReplaceOnlyNewer(t *testing.T) {
	store, pool, sessionID := testStore(t)
	if _, err := store.StoreMessage(t.Context(), sessionID, textEnv(phoneJID, "m1", "oi", false, 1700000000, "Ada"), events.SourceLive, "", ""); err != nil {
		t.Fatal(err)
	}
	react := func(id, emoji string, unix uint64) {
		t.Helper()
		env := textEnv(phoneJID, id, "", false, unix, "")
		env.Info.Message = &waE2E.Message{ReactionMessage: &waE2E.ReactionMessage{
			Key:  &waCommon.MessageKey{RemoteJID: proto.String(phoneJID), ID: proto.String("m1"), FromMe: proto.Bool(false)},
			Text: proto.String(emoji),
		}}
		if ref, err := store.StoreMessage(t.Context(), sessionID, env, events.SourceLive, "", ""); err != nil || ref != nil {
			t.Fatal(err, ref)
		}
	}
	react("r2", "👍", 1700000002)
	react("r1", "👎", 1700000001)
	var emoji, version string
	if err := pool.QueryRow(t.Context(), `
		SELECT content->'reactions'->0->>'emoji', content->'reactionVersions'->>$1 FROM wa_messages WHERE message_id = 'm1'`, phoneJID).
		Scan(&emoji, &version); err != nil {
		t.Fatal(err)
	}
	if emoji != "👍" {
		t.Fatal(emoji)
	}
	react("r3", "❤️", 1700000003)
	if err := pool.QueryRow(t.Context(), `SELECT content->'reactions'->0->>'emoji' FROM wa_messages WHERE message_id = 'm1'`).Scan(&emoji); err != nil {
		t.Fatal(err)
	}
	if emoji != "❤️" {
		t.Fatal(emoji)
	}
	react("r4", "", 1700000004)
	if count(t, pool, `SELECT jsonb_array_length(content->'reactions') FROM wa_messages WHERE message_id = 'm1'`) != 0 {
		t.Fatal("reaction remained")
	}
}

func TestStoreLinkPreview(t *testing.T) {
	store, pool, sessionID := testStore(t)
	env := textEnv(phoneJID, "link", "", false, 1700000000, "Ada")
	env.Info.Message = &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
		Text: proto.String("see https://example.com/a"), MatchedText: proto.String("https://example.com/a"), Title: proto.String("Example"),
	}}
	if _, err := store.StoreMessage(t.Context(), sessionID, env, events.SourceLive, "", ""); err != nil {
		t.Fatal(err)
	}
	assertPreview(t, pool, "link", true, "https://example.com/a")
	editType := waE2E.ProtocolMessage_MESSAGE_EDIT
	edit := textEnv(phoneJID, "edit-link", "", false, 1700000002, "")
	edit.Info.Message = &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
		Key:  &waCommon.MessageKey{RemoteJID: proto.String(phoneJID), ID: proto.String("link"), FromMe: proto.Bool(false)},
		Type: &editType,
		EditedMessage: &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
			Text: proto.String("oi"),
		}},
	}}
	if ref, err := store.StoreMessage(t.Context(), sessionID, edit, events.SourceLive, "", ""); err != nil || ref != nil {
		t.Fatal(err, ref)
	}
	assertPreview(t, pool, "link", false, "")
}

func assertPreview(t *testing.T, pool *pgxpool.Pool, messageID string, hasLink bool, url string) {
	t.Helper()
	var linked bool
	var content []byte
	if err := pool.QueryRow(t.Context(), `SELECT has_link, content FROM wa_messages WHERE message_id = $1`, messageID).Scan(&linked, &content); err != nil {
		t.Fatal(err)
	}
	if linked != hasLink {
		t.Fatalf("has_link %v", linked)
	}
	var doc map[string]any
	if err := json.Unmarshal(content, &doc); err != nil {
		t.Fatal(err)
	}
	if url == "" {
		if doc["linkPreview"] != nil {
			t.Fatal(doc["linkPreview"])
		}
		return
	}
	preview, _ := doc["linkPreview"].(map[string]any)
	if preview["url"] != url || preview["title"] != "Example" {
		t.Fatal(preview)
	}
}

func TestDeleteChatMessages(t *testing.T) {
	store, pool, sessionID := testStore(t)
	if _, err := store.StoreMessage(t.Context(), sessionID, textEnv(phoneJID, "m1", "oi", false, 1700000000, "Ada"), events.SourceLive, "", ""); err != nil {
		t.Fatal(err)
	}
	linked := textEnv(lidJID, "m2", "tchau", false, 1700000001, "")
	linked.RemoteJIDAlt = phoneJID
	if _, err := store.StoreMessage(t.Context(), sessionID, linked, events.SourceLive, "", ""); err != nil {
		t.Fatal(err)
	}
	if err := store.DeleteChatMessages(t.Context(), sessionID, lidJID); err != nil {
		t.Fatal(err)
	}
	if count(t, pool, `SELECT count(*) FROM wa_messages WHERE session_id = $1 AND deleted_at IS NULL`, sessionID) != 0 {
		t.Fatal("messages survived a clear addressed by the LID")
	}
	if count(t, pool, `SELECT unread_count FROM wa_conversations WHERE session_id = $1`, sessionID) != 0 {
		t.Fatal("unread")
	}
	if count(t, pool, `SELECT count(*) FROM wa_messages WHERE session_id = $1 AND raw_content = '{}'::jsonb AND content = '{}'::jsonb AND text IS NULL`, sessionID) != 2 {
		t.Fatal("tombstone")
	}
}

func TestStoreMessageSkipsIgnoredStatusAndListUnread(t *testing.T) {
	store, pool, sessionID := testStore(t)
	ignored := textEnv(phoneJID, "psa", "", false, 1700000000, "")
	stub := waWeb.WebMessageInfo_CHAT_PSA
	ignored.Info.MessageStubType = &stub
	ignored.Info.Message = nil
	if ref, err := store.StoreMessage(t.Context(), sessionID, ignored, events.SourceLive, "", ""); err != nil || ref != nil {
		t.Fatal(err, ref)
	}
	if ref, err := store.StoreMessage(t.Context(), sessionID, textEnv("status@broadcast", "st", "x", false, 1700000000, ""), events.SourceLive, "", ""); err != nil || ref != nil {
		t.Fatal(err, ref)
	}
	group, err := store.StoreMessage(t.Context(), sessionID, textEnv("1700000000@broadcast", "g1", "oi", false, 1700000000, "Ada"), events.SourceLive, "", "")
	if err != nil || group == nil {
		t.Fatal(err, group)
	}
	if count(t, pool, `SELECT count(*) FROM wa_messages WHERE session_id = $1`, sessionID) != 1 {
		t.Fatal("unexpected rows")
	}
	var unread int
	var isGroup bool
	if err := pool.QueryRow(t.Context(), `SELECT unread_count, is_group FROM wa_conversations WHERE id = $1`, group.ConversationID).Scan(&unread, &isGroup); err != nil {
		t.Fatal(err)
	}
	if unread != 0 || !isGroup {
		t.Fatalf("unread %d group %v", unread, isGroup)
	}
}

func TestStoreMessageMedia(t *testing.T) {
	store, pool, sessionID := testStore(t)
	env := textEnv(phoneJID, "img", "", false, 1700000000, "Ada")
	env.Info.Message = &waE2E.Message{ImageMessage: &waE2E.ImageMessage{
		Mimetype: proto.String("image/jpeg"), Caption: proto.String("foto"),
		FileLength: proto.Uint64(5), Width: proto.Uint32(10), Height: proto.Uint32(20),
	}}
	if _, err := store.StoreMessage(t.Context(), sessionID, env, events.SourceLive, "", ""); err != nil {
		t.Fatal(err)
	}
	var kind, mime string
	var size float64
	var width, height int
	var voice bool
	if err := pool.QueryRow(t.Context(), `
		SELECT kind, mime_type, size, width, height, voice FROM wa_message_media WHERE session_id = $1`, sessionID).
		Scan(&kind, &mime, &size, &width, &height, &voice); err != nil {
		t.Fatal(err)
	}
	if kind != "image" || mime != "image/jpeg" || size != 5 || width != 10 || height != 20 || voice {
		t.Fatalf("%s %s %v %d %d %v", kind, mime, size, width, height, voice)
	}
	if count(t, pool, `SELECT count(*) FROM wa_messages WHERE session_id = $1 AND text = 'foto' AND has_link = false`, sessionID) != 1 {
		t.Fatal("caption")
	}
}

func TestStoreSummariesHonorDeletionReceipts(t *testing.T) {
	store, pool, sessionID := testStore(t)
	before := time.Unix(1700000000, 0).UTC()
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_conversation_deletions (conversation_id, session_id, jid, deleted_at, history_before)
		VALUES ($1,$2,$3,$4,$5)`, uuid.NewString(), sessionID, phoneJID, before, before); err != nil {
		t.Fatal(err)
	}
	blocked, err := store.StoreChatSummaries(t.Context(), sessionID, []ChatSummary{{ID: phoneJID, Name: "Ada"}})
	if err != nil || blocked.Processed != 0 {
		t.Fatal(err, blocked)
	}
	if count(t, pool, `SELECT count(*) FROM wa_conversations WHERE session_id = $1`, sessionID) != 0 {
		t.Fatal("summary recreated a deleted chat")
	}
	open, err := store.StoreChatSummaries(t.Context(), sessionID, []ChatSummary{{ID: "5511888000002@s.whatsapp.net", Name: "Bia"}})
	if err != nil || open.Processed != 1 {
		t.Fatal(err, open)
	}
	if count(t, pool, `SELECT count(*) FROM wa_conversations WHERE session_id = $1 AND jid = '5511888000002@s.whatsapp.net'`, sessionID) != 1 {
		t.Fatal("summary missing")
	}
}

func testStore(t *testing.T) (*Store, *pgxpool.Pool, string) {
	t.Helper()
	pool := testdb.New(t)
	session := fixtures.Session(t, pool, fixtures.SessionOpts{})
	return New(pool), pool, session.ID
}

func collect(t *testing.T, sessionID string) func() []events.ChatChange {
	t.Helper()
	var got []events.ChatChange
	stop := events.Default().SubscribeChat(func(change events.ChatChange) {
		if change.SessionID == sessionID {
			got = append(got, change)
		}
	})
	t.Cleanup(stop)
	return func() []events.ChatChange { return got }
}

func textEnv(remote, id, text string, fromMe bool, unix uint64, push string) *normalize.Envelope {
	env := &normalize.Envelope{Info: &waWeb.WebMessageInfo{
		Key:              &waCommon.MessageKey{RemoteJID: proto.String(remote), ID: proto.String(id), FromMe: proto.Bool(fromMe)},
		Message:          &waE2E.Message{Conversation: proto.String(text)},
		MessageTimestamp: &unix,
	}}
	if push != "" {
		env.Info.PushName = &push
	}
	return env
}

func count(t *testing.T, pool *pgxpool.Pool, query string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(t.Context(), query, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func seedContact(t *testing.T, pool *pgxpool.Pool, sessionID, jid, phone, lid string, created time.Time) string {
	t.Helper()
	return seedContactRow(t, pool, sessionID, jid, phone, lid, false, "", "", "", "", "", created)
}

func insertSavedContact(t *testing.T, pool *pgxpool.Pool, sessionID, jid, phone, local, email string, created time.Time) string {
	t.Helper()
	return seedContactRow(t, pool, sessionID, jid, phone, "", true, local, "", "", email, "", created)
}

func insertNamedContact(t *testing.T, pool *pgxpool.Pool, sessionID, jid, lid, name, push, avatar string, created time.Time) string {
	t.Helper()
	return seedContactRow(t, pool, sessionID, jid, "", lid, false, "", name, push, "", avatar, created)
}

func seedContactRow(t *testing.T, pool *pgxpool.Pool, sessionID, jid, phone, lid string, saved bool, local, name, push, email, avatar string, created time.Time) string {
	t.Helper()
	id := uuid.NewString()
	_, err := pool.Exec(t.Context(), `
		INSERT INTO wa_contacts (
			id, session_id, jid, phone_number, lid, is_saved, local_name, name, push_name, email, avatar_url,
			revision, created_at, updated_at
		) VALUES (
			$1,$2,$3, NULLIF($4, ''), NULLIF($5, ''), $6, NULLIF($7, ''), NULLIF($8, ''), NULLIF($9, ''),
			NULLIF($10, ''), NULLIF($11, ''), 1, $12, $12
		)`, id, sessionID, jid, phone, lid, saved, local, name, push, email, avatar, created)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func seedConversation(t *testing.T, pool *pgxpool.Pool, sessionID, contactID, jid string) string {
	t.Helper()
	id := uuid.NewString()
	_, err := pool.Exec(t.Context(), `
		INSERT INTO wa_conversations (id, session_id, contact_id, jid, is_group, created_at, updated_at)
		VALUES ($1,$2,$3,$4,false,$5,$5)`, id, sessionID, contactID, jid, time.Unix(100, 0).UTC())
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func hashOption(name string) []byte {
	sum := sha256.Sum256([]byte(name))
	return sum[:]
}

// TestStoreMessageNonImageMedia stores a video, a document, a voice note and an audio file
// and reads back every wa_message_media column StoreMessage writes (§12.9, §13).
func TestStoreMessageNonImageMedia(t *testing.T) {
	store, pool, sessionID := testStore(t)
	cases := []struct {
		id       string
		message  *waE2E.Message
		kind     string
		msgType  string
		text     *string
		mime     string
		fileName *string
		size     float64
		duration *float64
		width    *int32
		height   *int32
		voice    bool
	}{
		{
			id: "vid",
			message: &waE2E.Message{VideoMessage: &waE2E.VideoMessage{
				Mimetype: proto.String("video/mp4"), Caption: proto.String("olha"), FileLength: proto.Uint64(2048),
				Seconds: proto.Uint32(7), Width: proto.Uint32(640), Height: proto.Uint32(360),
			}},
			kind: "video", msgType: "video", text: proto.String("olha"), mime: "video/mp4", size: 2048,
			duration: ptrFloat(7), width: ptrInt32(640), height: ptrInt32(360),
		},
		{
			id: "doc",
			message: &waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{
				Mimetype: proto.String("application/pdf"), FileName: proto.String("contrato.pdf"),
				Title: proto.String("contrato.pdf"), FileLength: proto.Uint64(4096), PageCount: proto.Uint32(3),
			}},
			kind: "document", msgType: "document", mime: "application/pdf", fileName: proto.String("contrato.pdf"), size: 4096,
		},
		{
			id: "ptt",
			message: &waE2E.Message{AudioMessage: &waE2E.AudioMessage{
				Mimetype: proto.String("audio/ogg; codecs=opus"), FileLength: proto.Uint64(900),
				Seconds: proto.Uint32(3), PTT: proto.Bool(true),
			}},
			kind: "audio", msgType: "audio", mime: "audio/ogg; codecs=opus", size: 900, duration: ptrFloat(3), voice: true,
		},
		{
			id: "mp3",
			message: &waE2E.Message{AudioMessage: &waE2E.AudioMessage{
				Mimetype: proto.String("audio/mpeg"), FileLength: proto.Uint64(12000), Seconds: proto.Uint32(181),
			}},
			kind: "audio", msgType: "audio", mime: "audio/mpeg", size: 12000, duration: ptrFloat(181),
		},
	}
	for i, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			env := textEnv(phoneJID, tc.id, "", false, uint64(1700000000+i), "Ada")
			env.Info.Message = tc.message
			ref, err := store.StoreMessage(t.Context(), sessionID, env, events.SourceLive, "", "")
			if err != nil || ref == nil {
				t.Fatal(err, ref)
			}
			var msgType string
			var text *string
			var rowID string
			if err := pool.QueryRow(t.Context(), `SELECT id, type, text FROM wa_messages WHERE session_id = $1 AND message_id = $2`, sessionID, tc.id).
				Scan(&rowID, &msgType, &text); err != nil {
				t.Fatal(err)
			}
			if msgType != tc.msgType || !sameString(text, tc.text) {
				t.Fatalf("message type %q text %v", msgType, deref(text))
			}
			var (
				kind, status            string
				mime, fileName          *string
				storage, key, thumb     *string
				size, duration          *float64
				width, height           *int32
				voice                   bool
				persisted               *time.Time
				conversationID, mediaID string
			)
			if err := pool.QueryRow(t.Context(), `
				SELECT id, conversation_id, kind, mime_type, file_name, size, duration, width, height, voice,
				       thumbnail_base64, storage, key, persisted_at, storage_status
				FROM wa_message_media WHERE session_id = $1 AND message_id = $2`, sessionID, rowID).
				Scan(&mediaID, &conversationID, &kind, &mime, &fileName, &size, &duration, &width, &height, &voice,
					&thumb, &storage, &key, &persisted, &status); err != nil {
				t.Fatal(err)
			}
			if mediaID == "" || conversationID != ref.ConversationID {
				t.Fatalf("media %q conversation %q want %q", mediaID, conversationID, ref.ConversationID)
			}
			if kind != tc.kind || deref(mime) != tc.mime || !sameString(fileName, tc.fileName) || size == nil || *size != tc.size {
				t.Fatalf("kind %q mime %v file %v size %v", kind, deref(mime), deref(fileName), size)
			}
			if !sameFloat(duration, tc.duration) || !sameInt32(width, tc.width) || !sameInt32(height, tc.height) || voice != tc.voice {
				t.Fatalf("duration %v width %v height %v voice %v", duration, width, height, voice)
			}
			// Media is downloaded on demand (§16.5): nothing is stored at ingestion.
			if thumb != nil || storage != nil || key != nil || persisted != nil || status != "not_saved" {
				t.Fatalf("thumb %v storage %v key %v persisted %v status %q", thumb != nil, storage, key, persisted, status)
			}
		})
	}
	if count(t, pool, `SELECT count(*) FROM wa_message_media WHERE session_id = $1`, sessionID) != len(cases) {
		t.Fatal("media rows")
	}
}

func ptrFloat(v float64) *float64 { return &v }
func ptrInt32(v int32) *int32     { return &v }

func sameFloat(got, want *float64) bool {
	return (got == nil) == (want == nil) && (got == nil || *got == *want)
}

// TestStoreLinkPreviewThumbnail stores the JPEG WhatsApp attached to an
// inbound link preview, and drops a broken one without losing the preview.
func TestStoreLinkPreviewThumbnail(t *testing.T) {
	store, pool, sessionID := testStore(t)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 3, 2)), &jpeg.Options{Quality: 80}); err != nil {
		t.Fatal(err)
	}
	raw := buf.Bytes()
	cases := []struct {
		id    string
		thumb []byte
		want  map[string]any
	}{
		{"preview-jpeg", raw, map[string]any{
			"mimeType": "image/jpeg", "base64": base64.StdEncoding.EncodeToString(raw), "width": float64(3), "height": float64(2),
		}},
		{"preview-broken", raw[:len(raw)/2], nil},
	}
	for i, tc := range cases {
		env := textEnv(phoneJID, tc.id, "", false, uint64(1700000000+i), "Ada")
		env.Info.Message = &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
			Text: proto.String("see https://example.com/a"), MatchedText: proto.String("https://example.com/a"),
			Title: proto.String("Example"), JPEGThumbnail: tc.thumb,
		}}
		if _, err := store.StoreMessage(t.Context(), sessionID, env, events.SourceLive, "", ""); err != nil {
			t.Fatal(err)
		}
		var content []byte
		if err := pool.QueryRow(t.Context(), `SELECT content FROM wa_messages WHERE message_id = $1`, tc.id).Scan(&content); err != nil {
			t.Fatal(err)
		}
		var doc struct {
			LinkPreview struct {
				URL       string         `json:"url"`
				Thumbnail map[string]any `json:"thumbnail"`
			} `json:"linkPreview"`
		}
		if err := json.Unmarshal(content, &doc); err != nil {
			t.Fatal(err)
		}
		if doc.LinkPreview.URL != "https://example.com/a" || !reflect.DeepEqual(doc.LinkPreview.Thumbnail, tc.want) {
			t.Fatalf("%s: %s", tc.id, content)
		}
	}
}
