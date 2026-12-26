package chat

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/db/dbq"
)

func TestContactDTODisplayName(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, int(6*time.Millisecond), time.FixedZone("x", -3*3600))
	local, name, push, phone := "Local", "Nome", "Push", "5511"
	row := dbq.WaContact{
		ID: "c1", SessionID: "s1", Jid: "5511@s.whatsapp.net", PhoneNumber: &phone, Name: &name,
		LocalName: &local, PushName: &push, Revision: 2, CreatedAt: at, UpdatedAt: at,
	}
	if got := ContactDTOOf(row).DisplayName; got != "Local" {
		t.Fatal(got)
	}
	row.LocalName = str("")
	if got := ContactDTOOf(row).DisplayName; got != "Nome" {
		t.Fatal(got)
	}
	row.Name = nil
	if got := ContactDTOOf(row).DisplayName; got != "Push" {
		t.Fatal(got)
	}
	row.PushName = nil
	if got := ContactDTOOf(row).DisplayName; got != "5511" {
		t.Fatal(got)
	}
	row.PhoneNumber = nil
	got := ContactDTOOf(row)
	if got.DisplayName != row.Jid || got.CreatedAt != "2026-01-02T06:04:05.006Z" || got.Lid != nil || got.IsSaved {
		t.Fatalf("%+v", got)
	}
}

func TestMediaDTOThumbnailAndPath(t *testing.T) {
	at := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	jpeg, png := "image/jpeg", "image/png"
	b64 := "abc"
	width := int32(4)
	row := dbq.WaMessageMedium{
		ID: "m1", SessionID: "a/b", ConversationID: "conv", MessageID: "msg", Kind: "image",
		ThumbnailBase64: &b64, ThumbnailMimeType: &jpeg, ThumbnailWidth: &width,
		StorageStatus: "ready", Revision: 1, CreatedAt: at, UpdatedAt: at,
	}
	got := MediaDTOOf(row)
	if got.Thumbnail == nil || got.Thumbnail.MimeType != "image/jpeg" || got.Thumbnail.Width == nil || *got.Thumbnail.Width != 4 || got.Thumbnail.Height != nil {
		t.Fatalf("%+v", got.Thumbnail)
	}
	if got.ContentPath != "/api/v1/session/a%2Fb/conversations/conv/media/m1/content" || got.MessageRecordID != "msg" {
		t.Fatal(got.ContentPath, got.MessageRecordID)
	}
	row.ThumbnailMimeType = &png
	if MediaDTOOf(row).Thumbnail != nil {
		t.Fatal("png thumbnail")
	}
	row.ThumbnailMimeType = &jpeg
	row.ThumbnailBase64 = str("")
	if MediaDTOOf(row).Thumbnail != nil {
		t.Fatal("empty thumbnail")
	}
}

func TestMessageDTODeletedReplyAndLocation(t *testing.T) {
	at := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	text := "oi"
	status := int32(3)
	row := dbq.WaMessage{
		ID: "id", SessionID: "s", ConversationID: "c", MessageID: "wa", Type: "text", Text: &text,
		HasLink: true, Status: &status, OrderAt: at, Revision: 1, CreatedAt: at, UpdatedAt: at,
		Content: json.RawMessage(`{
			"replyTo":{"id":"q","type":"reaction","fromMe":true,"text":"x","contacts":[{"name":"A","vcard":null,"parsed":null}]},
			"location":{"name":"Casa","thumbnail":{"mimeType":"image/jpeg","base64":"aa","width":1,"height":2}},
			"mentions":["u"]
		}`),
	}
	got := MessageDTOOf(row, nil)
	if got.Status == nil || *got.Status != "delivered" || got.Text == nil || *got.Text != "oi" || !got.HasLink {
		t.Fatalf("%+v", got)
	}
	if got.ReplyTo == nil || got.ReplyTo.Type != "unknown" || got.ReplyTo.MessageRecordID != nil || len(got.ReplyTo.Contacts) != 0 || got.ReplyTo.FromMe == nil || !*got.ReplyTo.FromMe {
		t.Fatalf("%+v", got.ReplyTo)
	}
	if got.Location == nil || got.Location.Name == nil || *got.Location.Name != "Casa" || got.Location.Latitude != nil || got.Location.Thumbnail == nil || *got.Location.Thumbnail.Width != 1 {
		t.Fatalf("%+v", got.Location)
	}
	if len(got.Mentions) != 1 || got.Contacts == nil || got.Reactions == nil {
		t.Fatal(got.Mentions, got.Contacts, got.Reactions)
	}
	bad := int32(9)
	row.Status = &bad
	row.DeletedAt = &at
	row.Type = "contact"
	gone := MessageDTOOf(row, &dbq.WaMessageMedium{ID: "med", SessionID: "s", ConversationID: "c", MessageID: "id", Kind: "image", CreatedAt: at, UpdatedAt: at})
	raw, err := json.Marshal(gone)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if doc["text"] != nil || doc["hasLink"] != false || doc["media"] != nil || doc["replyTo"] != nil || doc["location"] != nil || doc["status"] != nil {
		t.Fatal(string(raw))
	}
	if n, _ := doc["contacts"].([]any); len(n) != 0 {
		t.Fatal(string(raw))
	}
	if n, _ := doc["mentions"].([]any); len(n) != 0 {
		t.Fatal(string(raw))
	}
	row.DeletedAt = nil
	row.Status = nil
	row.Type = "contact"
	row.Text = nil
	row.HasLink = false
	row.Content = json.RawMessage(`[1]`)
	if empty := MessageDTOOf(row, nil); len(empty.Contacts) != 0 || empty.ReplyTo != nil || empty.Location != nil {
		t.Fatalf("%+v", empty)
	}
	row.Content = json.RawMessage(`{"contacts":[{"name":null,"vcard":null,"parsed":{"name":null,"firstName":null,"lastName":null,"phones":null,"emails":null,"organization":null}}]}`)
	card := MessageDTOOf(row, nil)
	if card.Status != nil || len(card.Contacts) != 1 || card.Contacts[0].Parsed == nil || card.Contacts[0].Parsed.Phones == nil || card.Contacts[0].Parsed.Emails == nil {
		t.Fatalf("%+v", card.Contacts)
	}
}

func TestConversationDTOFallsBackToJID(t *testing.T) {
	at := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	row := dbq.WaConversation{ID: "conv", SessionID: "s", Jid: "5511@s.whatsapp.net", Revision: 1, CreatedAt: at, UpdatedAt: at}
	got := ConversationDTOOf(row, nil, "", nil, nil)
	if got.DisplayName != row.Jid || got.Contact != nil || got.AvatarURL != nil || got.IsGroup || len(got.LabelIDs) != 0 || got.LastMessage != nil {
		t.Fatalf("%+v", got)
	}
	name := "Ada"
	contact := dbq.WaContact{ID: "ct", SessionID: "s", Jid: row.Jid, LocalName: &name, Revision: 1, CreatedAt: at, UpdatedAt: at}
	with := ConversationDTOOf(row, &contact, "", []string{"lab"}, &MessageDTO{ID: "m"})
	if with.DisplayName != "Ada" || with.Contact == nil || len(with.LabelIDs) != 1 || with.LastMessage == nil || with.IsGroup {
		t.Fatalf("%+v", with)
	}
}

func TestConversationDTOOfGroup(t *testing.T) {
	at := time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)
	row := dbq.WaConversation{ID: "conv", SessionID: "s", Jid: "120363000000000001@g.us", IsGroup: true, Revision: 1, CreatedAt: at, UpdatedAt: at}
	if got := ConversationDTOOf(row, nil, "Time", nil, nil); !got.IsGroup || got.DisplayName != "Time" || got.Contact != nil || got.AvatarURL != nil {
		t.Fatalf("%+v", got)
	}
	if got := ConversationDTOOf(row, nil, "", nil, nil); !got.IsGroup || got.DisplayName != row.Jid {
		t.Fatalf("group without a name %+v", got)
	}
}

func str(v string) *string { return &v }
