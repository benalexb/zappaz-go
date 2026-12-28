package chat

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/db/dbq"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"github.com/google/go-cmp/cmp"
)

var updateContracts *bool

func init() {
	updateContracts = flag.Bool("update", false, "rewrite contract goldens")
}

const contractJPEG = "/9j/4AAQ"

var contractAt = time.Date(2006, 1, 2, 15, 4, 5, 0, time.UTC)

func TestContract(t *testing.T) {
	stamp := isoTime(contractAt)
	if stamp != "2006-01-02T15:04:05.000Z" {
		t.Fatal(stamp)
	}
	sessionID := contractID(1)
	conversationID := contractID(2)
	contactRow := contractContact()
	contact := ContactDTOOf(contactRow)

	textRow := contractMessage(10, "text", true, str("Oi"), i32(2), contractJSON(t, map[string]any{
		"mentions": []string{"5511888880000@s.whatsapp.net"},
	}))
	textRow.ClientRequestID = str(contractID(6))
	text := MessageDTOOf(textRow, nil)

	second := MessageDTOOf(contractMessage(11, "text", false, str("Tudo bem"), i32(3), contractJSON(t, map[string]any{})), nil)
	reactions := MessageDTOOf(contractMessage(12, "text", false, str("Oi"), i32(3), contractJSON(t, map[string]any{
		"reactions": []normalize.Reaction{
			{SenderJID: "5511999990000@s.whatsapp.net", FromMe: false, Emoji: "👍", Timestamp: &stamp},
			{SenderJID: "5511888880000@s.whatsapp.net", FromMe: true, Emoji: "❤️"},
		},
	})), nil)
	yes, no := optionHash("Sim"), optionHash("Não")
	poll := MessageDTOOf(contractMessage(13, "poll", false, str("Almoço"), i32(3), contractJSON(t, map[string]any{
		"poll": normalize.Poll{
			Name: "Almoço", SelectableOptionsCount: 1,
			Options: []normalize.PollOption{{Name: "Sim", Hash: yes, Votes: 1}, {Name: "Não", Hash: no, Votes: 0}},
			Votes: []normalize.PollVote{{
				VoterID: "5511999990000@s.whatsapp.net", FromMe: false, SelectedOptions: []string{yes}, Timestamp: &stamp,
			}},
		},
	})), nil)
	reply := MessageDTOOf(contractMessage(14, "text", true, str("resposta"), i32(2), contractJSON(t, map[string]any{
		"replyTo": map[string]any{
			"id": "WA-QUOTE-1", "senderId": "5511999990000@s.whatsapp.net", "fromMe": false,
			"type": "image", "text": "foto citada",
			"media": map[string]any{
				"mimeType": "image/jpeg", "fileName": nil,
				"thumbnail": map[string]any{"mimeType": "image/jpeg", "base64": contractJPEG, "width": 8, "height": 8},
			},
		},
	})), nil)
	sharedName, vcard := "Ada Lovelace", "BEGIN:VCARD\nVERSION:3.0\nFN:Ada Lovelace\nEND:VCARD"
	first, last, org, email, phone, waid := "Ada", "Lovelace", "Analytical Engines", "ada@example.com", "+5511999990000", "5511999990000"
	contacts := MessageDTOOf(contractMessage(15, "contact", false, nil, i32(3), contractJSON(t, map[string]any{
		"contacts": []normalize.SharedContact{{
			Name: &sharedName, VCard: &vcard,
			Parsed: &normalize.ParsedVCard{
				Name: &sharedName, FirstName: &first, LastName: &last, Organization: &org,
				Phones: []normalize.VCardPhone{{Number: phone, WAID: &waid, Types: []string{"CELL"}}},
				Emails: []string{email},
			},
		}},
	})), nil)
	location := MessageDTOOf(contractMessage(16, "location", false, nil, i32(3), contractJSON(t, map[string]any{
		"location": map[string]any{
			"latitude": -23.5, "longitude": -46.625, "name": "Casa", "address": "Rua A, 10",
			"url":       "https://maps.example/pin",
			"thumbnail": map[string]any{"mimeType": "image/jpeg", "base64": contractJPEG, "width": 8, "height": 8},
		},
	})), nil)
	// The mapper keeps one location object. A closed live share is that object with ended set.
	live := MessageDTOOf(contractMessage(17, "location", false, nil, i32(3), contractJSON(t, map[string]any{
		"location": map[string]any{"latitude": -23.5, "longitude": -46.625, "ended": true},
	})), nil)
	deletedRow := contractMessage(18, "text", true, str("sumiu"), i32(4), contractJSON(t, map[string]any{
		"replyTo": map[string]any{"id": "WA-GONE", "type": "text", "text": "antes"},
	}))
	deletedRow.DeletedAt = &contractAt
	deletedMedia := contractMedia(contractID(39), deletedRow.ID, "image", "image/jpeg", false)
	deleted := MessageDTOOf(deletedRow, &deletedMedia)

	checkContract(t, "message-text.json", text)
	checkContract(t, "message-reactions.json", reactions)
	checkContract(t, "message-poll.json", poll)
	checkContract(t, "message-reply.json", reply)
	checkContract(t, "message-contacts.json", contacts)
	checkContract(t, "message-location.json", location)
	checkContract(t, "message-live-location.json", live)
	checkContract(t, "message-deleted.json", deleted)
	checkContract(t, "contact-ada.json", contact)

	var imageThumb MessageDTO
	for _, spec := range []struct {
		name, kind, mime string
		msgN, mediaN     int
		text             *string
		status           int32
	}{
		{"image", "image", "image/jpeg", 19, 40, str("foto"), 3},
		{"video", "video", "video/mp4", 21, 42, str("vídeo"), 3},
		{"audio", "audio", "audio/ogg", 23, 44, nil, 5},
		{"document", "document", "application/pdf", 25, 46, nil, 2},
		{"sticker", "sticker", "image/webp", 27, 48, nil, 3},
	} {
		plain := contractMediaMessage(t, spec.kind, spec.mime, spec.msgN, spec.mediaN, spec.text, spec.status, false)
		thumb := contractMediaMessage(t, spec.kind, spec.mime, spec.msgN+1, spec.mediaN+1, spec.text, spec.status, true)
		checkContract(t, "message-"+spec.name+".json", plain)
		checkContract(t, "message-"+spec.name+"-thumbnail.json", thumb)
		if spec.name == "image" {
			imageThumb = thumb
		}
	}
	if imageThumb.ID == "" {
		t.Fatal("image thumb")
	}

	groupJID, inviteURL := "120363000000000000@g.us", "https://chat.whatsapp.com/AbCdEf123"
	album := MessageDTOOf(contractMessage(29, "album", false, str("Media album"), i32(3), contractJSON(t, map[string]any{
		"album": normalize.Album{ExpectedImageCount: 3, ExpectedVideoCount: 1},
	})), nil)
	invite := MessageDTOOf(contractMessage(30, "group_invite", false, nil, i32(3), contractJSON(t, map[string]any{
		"groupInvite": normalize.GroupInvite{
			GroupJID: &groupJID, ExpiresAt: &stamp, URL: &inviteURL,
			Thumbnail: &normalize.Thumbnail{MimeType: "image/jpeg", Base64: contractJPEG, Width: 8, Height: 8},
		},
	})), nil)
	duration := int64(86400)
	system := MessageDTOOf(contractMessage(31, "system", false, str("Disappearing messages setting changed"), i32(3), contractJSON(t, map[string]any{
		"system": normalize.System{Kind: "disappearing_mode", Duration: &duration},
	})), nil)
	unavailable := MessageDTOOf(contractMessage(32, "unavailable", false, str("Message unavailable on this linked device"), nil, contractJSON(t, map[string]any{
		"unavailable": normalize.Unavailable{Reason: "linked_device"},
	})), nil)
	ad := MessageDTOOf(contractMessage(34, "text", false, str("Is it available?"), i32(3), contractJSON(t, map[string]any{
		"ad": normalize.Ad{
			SourceType: str("ad"), SourceID: str("120210000000000000"), SourceURL: str("https://fb.me/example"),
			SourceApp: str("facebook"), Title: str("Two-bedroom apartment"),
		},
	})), nil)
	unknown := MessageDTOOf(contractMessage(33, "unknown", false, nil, nil, contractJSON(t, map[string]any{})), nil)
	checkContract(t, "message-album.json", album)
	checkContract(t, "message-group-invite.json", invite)
	checkContract(t, "message-system.json", system)
	checkContract(t, "message-unavailable.json", unavailable)
	checkContract(t, "message-unknown.json", unknown)
	checkContract(t, "message-ad.json", ad)

	fullRow := dbq.WaConversation{
		ID: conversationID, SessionID: sessionID, ContactID: str(contact.ID), Jid: contactRow.Jid,
		LastActivityAt: &contractAt, UnreadCount: 2, LastReadMessageID: str(text.ID),
		Revision: 1, CreatedAt: contractAt, UpdatedAt: contractAt,
	}
	full := ConversationDTOOf(fullRow, &contactRow, "", []string{contractID(4)}, &text)
	emptyRow := dbq.WaConversation{
		ID: contractID(7), SessionID: sessionID, Jid: "5511888880000@s.whatsapp.net",
		Revision: 1, CreatedAt: contractAt, UpdatedAt: contractAt,
	}
	empty := ConversationDTOOf(emptyRow, nil, "", nil, nil)
	checkContract(t, "conversation-with-contact.json", full)
	checkContract(t, "conversation-empty.json", empty)

	messageScope := []any{"messages", sessionID, conversationID}
	firstCursor := contractCursor(t, messageScope, text.ID)
	lastCursor := contractCursor(t, messageScope, second.ID)
	checkContract(t, "message-page-history.json", map[string]any{
		"status": "success", "data": []MessageDTO{text, second},
		"page":       map[string]any{"hasMore": true, "nextCursor": lastCursor},
		"boundaries": map[string]any{"first": firstCursor, "last": lastCursor},
	})

	imageRow := contractMedia(contractID(41), contractID(20), "image", "image/jpeg", true)
	imageMessage := contractMessage(20, "image", false, str("foto"), i32(3), contractJSON(t, map[string]any{}))
	mediaItem := MediaItemDTO{MediaDTO: MediaDTOOf(imageRow), Message: MessageDTOOf(imageMessage, &imageRow)}
	if mediaItem.Message.ID != imageThumb.ID {
		t.Fatal(mediaItem.Message.ID)
	}
	mediaCursor := contractCursor(t, []any{"message-media", sessionID, conversationID, "image"}, imageMessage.ID)
	checkContract(t, "media-page-gallery.json", map[string]any{
		"status": "success", "data": []MediaItemDTO{mediaItem}, "count": 2,
		"page": map[string]any{"hasMore": true, "nextCursor": mediaCursor},
	})

	avatar := "https://cdn.example/ada.jpg"
	entry := LibraryEntryOf(imageThumb, LibraryConversationDTO{
		ID: conversationID, SessionID: sessionID, DisplayName: contact.DisplayName, AvatarURL: &avatar,
	})
	libraryCursor := contractCursor(t, []any{"library", sessionID, nil, "media"}, imageThumb.ID)
	checkContract(t, "library-page-media.json", map[string]any{
		"status": "success", "data": []LibraryEntryDTO{entry}, "count": 2,
		"page": map[string]any{"hasMore": true, "nextCursor": libraryCursor},
	})
}

func contractMediaMessage(t *testing.T, kind, mime string, msgN, mediaN int, text *string, status int32, thumb bool) MessageDTO {
	t.Helper()
	row := contractMessage(msgN, kind, false, text, i32(status), contractJSON(t, map[string]any{}))
	media := contractMedia(contractID(mediaN), row.ID, kind, mime, thumb)
	return MessageDTOOf(row, &media)
}

func contractMessage(n int, kind string, fromMe bool, text *string, status *int32, content json.RawMessage) dbq.WaMessage {
	id := contractID(n)
	return dbq.WaMessage{
		ID: id, SessionID: contractID(1), ConversationID: contractID(2), MessageID: fmt.Sprintf("WA%04d", n),
		FromMe: fromMe, SenderJid: str("5511999990000@s.whatsapp.net"), SenderName: str("Ada"),
		Type: kind, Text: text, Status: status, SentAt: &contractAt, OrderAt: contractAt, Revision: 1,
		Content: content, CreatedAt: contractAt, UpdatedAt: contractAt,
	}
}

func contractMedia(id, messageID, kind, mime string, thumb bool) dbq.WaMessageMedium {
	row := dbq.WaMessageMedium{
		ID: id, SessionID: contractID(1), ConversationID: contractID(2), MessageID: messageID,
		Kind: kind, MimeType: str(mime), Size: f64(2048), StorageStatus: "ready", Revision: 1,
		CreatedAt: contractAt, UpdatedAt: contractAt,
	}
	switch kind {
	case "image":
		row.Width, row.Height = i32(640), i32(480)
	case "video":
		row.Width, row.Height = i32(1280), i32(720)
		row.Duration = f64(8)
	case "audio":
		row.Voice = true
		row.Duration = f64(12.5)
	case "document":
		row.FileName = str("nota.pdf")
	case "sticker":
		row.Width, row.Height = i32(512), i32(512)
	}
	if thumb {
		row.ThumbnailBase64 = str(contractJPEG)
		row.ThumbnailMimeType = str("image/jpeg")
		row.ThumbnailWidth = i32(32)
		row.ThumbnailHeight = i32(24)
	}
	return row
}

func contractContact() dbq.WaContact {
	return dbq.WaContact{
		ID: contractID(3), SessionID: contractID(1), Jid: "5511999990000@s.whatsapp.net",
		PhoneNumber: str("5511999990000"), Lid: str("5511999990000@lid"), Name: str("Ada Name"),
		PushName: str("Ada Push"), LocalName: str("Ada"), IsSaved: true, Email: str("ada@example.com"),
		Annotations: str("cliente"), AvatarUrl: str("https://cdn.example/ada.jpg"), AvatarCheckedAt: &contractAt,
		Revision: 1, CreatedAt: contractAt, UpdatedAt: contractAt,
	}
}

func contractCursor(t *testing.T, scope []any, id string) string {
	t.Helper()
	stamp := isoTime(contractAt)
	encoded, err := EncodeCursor("contract-secret", scope, id, &stamp)
	if err != nil {
		t.Fatal(err)
	}
	gotID, gotValue, err := DecodeCursor("contract-secret", encoded, scope)
	if err != nil || gotID != id || gotValue == nil || *gotValue != stamp {
		t.Fatalf("cursor %s %v %v", gotID, gotValue, err)
	}
	return encoded
}

func contractJSON(t *testing.T, doc map[string]any) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func contractID(n int) string {
	return fmt.Sprintf("00000000-0000-4000-8000-%012d", n)
}

func optionHash(name string) string {
	sum := sha256.Sum256([]byte(name))
	return base64.StdEncoding.EncodeToString(sum[:])
}

func i32(n int32) *int32 { return &n }

func f64(n float64) *float64 { return &n }

func checkContract(t *testing.T, name string, value any) {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var pretty bytes.Buffer
	if err := json.Indent(&pretty, raw, "", "  "); err != nil {
		t.Fatal(err)
	}
	if err := pretty.WriteByte('\n'); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join("testdata", "contracts", name)
	if *updateContracts {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, pretty.Bytes(), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(want, pretty.Bytes()) {
		return
	}
	t.Fatalf("%s\n%s", name, cmp.Diff(string(want), pretty.String()))
}
