package realtime

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/benalexb/zappaz-go/internal/db/dbq"
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/webhooks"
	"github.com/google/go-cmp/cmp"
)

var updateContracts *bool

func init() {
	updateContracts = flag.Bool("update", false, "rewrite contract goldens")
}

const contractStamp = "2006-01-02T15:04:05.000Z"

var contractAt = time.Date(2006, 1, 2, 15, 4, 5, 0, time.UTC)

func TestContract(t *testing.T) {
	if contractAt.UTC().Format("2006-01-02T15:04:05.000Z") != contractStamp {
		t.Fatal(contractAt)
	}
	sessionID := contractID(1)
	contactRow := contractContact()
	contact := chat.ContactDTOOf(contactRow)
	textRow := contractMessage(10, "text", true, "Oi", 2)
	textRow.ClientRequestID = contractStr(contractID(6))
	textRow.Content = json.RawMessage(`{"mentions":["5511888880000@s.whatsapp.net"]}`)
	text := chat.MessageDTOOf(textRow, nil)
	imageRow := contractMessage(20, "image", false, "foto", 3)
	imageMedia := contractImage(contractID(41), imageRow.ID, true)
	image := chat.MessageDTOOf(imageRow, &imageMedia)
	media := chat.MediaDTOOf(imageMedia)
	conversation := chat.ConversationDTOOf(dbq.WaConversation{
		ID: contractID(2), SessionID: sessionID, ContactID: contractStr(contact.ID), Jid: contactRow.Jid,
		LastActivityAt: &contractAt, UnreadCount: 2, LastReadMessageID: contractStr(text.ID),
		Revision: 1, CreatedAt: contractAt, UpdatedAt: contractAt,
	}, &contactRow, "", []string{contractID(4)}, &text)

	checkContract(t, "event-contact.json", chatEvent(contractID(60), sessionID, map[string]any{"contact": contact}))
	checkContract(t, "event-typing.json", chatEvent(contractID(61), sessionID, map[string]string{"conversationId": contractID(2)}))
	checkContract(t, "event-conversation.json", chatEvent(contractID(62), sessionID, map[string]any{"conversation": conversation}))
	checkContract(t, "event-conversation-deleted.json", chatEvent(contractID(63), sessionID, map[string]string{
		"conversationId": contractID(2), "deletedAt": contractStamp,
	}))
	checkContract(t, "event-message.json", chatEvent(contractID(64), sessionID, map[string]any{
		"message": text, "source": string(events.SourceLive),
	}))
	checkContract(t, "event-media.json", chatEvent(contractID(65), sessionID, map[string]any{"media": media, "message": image}))
	checkContract(t, "event-state.json", chatEvent(contractID(66), sessionID, sessionState(sessionID, "idle", nil)))
	checkContract(t, "event-state-progress.json", chatEvent(contractID(67), sessionID, sessionState(sessionID, "error", map[string]any{
		"phase": "error", "messages": 4, "contacts": 2, "conversations": 1, "errorId": contractID(77),
	})))
	checkContract(t, "event-revoked.json", map[string]string{"sessionId": sessionID})

	for _, item := range []struct {
		file     string
		id       int
		resource events.Resource
		webhook  string
		deleted  bool
	}{
		{"invalidate-sessions.json", 69, events.ResourceSessions, "", true},
		{"invalidate-webhooks.json", 70, events.ResourceWebhooks, "", false},
		{"invalidate-usage.json", 71, events.ResourceUsage, "", false},
		{"invalidate-logs.json", 72, events.ResourceLogs, contractID(5), false},
		{"invalidate-conversation-labels.json", 73, events.ResourceConversationLabels, "", false},
		{"invalidate-quick-messages.json", 74, events.ResourceQuickMessages, "", false},
	} {
		checkContract(t, item.file, appInvalidation(contractID(item.id), string(item.resource), sessionID, item.webhook, item.deleted))
	}

	checkContract(t, "resync.json", map[string]int{"version": 1})
	log := contractLog()
	checkContract(t, "webhook-log.json", log)
	checkContract(t, "log-entry.json", map[string]any{"version": 1, "type": "webhook-log.created", "data": log})
	checkContract(t, "log-revoked.json", map[string]string{"sessionId": sessionID, "webhookId": contractID(5)})

	// Bodies are the ackErr, ackSub and ackLog values. Log FORBIDDEN repeats the session object.
	for _, item := range []struct {
		file string
		body map[string]any
	}{
		{"ack-subscribe-ok.json", ackSub(sessionID, true)},
		{"ack-subscribe-rate-limited.json", ackErr("RATE_LIMITED", "Too many subscription requests")},
		{"ack-subscribe-invalid.json", ackErr("VALIDATION_ERROR", "Invalid session subscription")},
		{"ack-subscribe-limit.json", ackErr("RATE_LIMITED", "Subscription limit reached")},
		{"ack-subscribe-internal.json", ackErr("INTERNAL_SERVER_ERROR", "Subscription failed")},
		{"ack-subscribe-forbidden.json", ackErr("FORBIDDEN", "Access denied")},
		{"ack-log-ok.json", ackLog(sessionID, contractID(5), true)},
		{"ack-log-invalid.json", ackErr("VALIDATION_ERROR", "Invalid log subscription")},
	} {
		checkContract(t, item.file, item.body)
	}
}

func chatEvent(eventID, sessionID string, data any) map[string]any {
	return map[string]any{
		"version": 1, "eventId": eventID, "occurredAt": contractStamp, "sessionId": sessionID, "data": data,
	}
}

func sessionState(sessionID, status string, progress map[string]any) map[string]any {
	payload := map[string]any{
		"sessionId": sessionID, "connected": true, "enabled": true, "syncStatus": status,
	}
	if len(progress) > 0 {
		payload["syncProgress"] = progress
	}
	return payload
}

func appInvalidation(eventID, resource, sessionID, webhook string, deleted bool) map[string]any {
	var webhookID *string
	if webhook != "" {
		webhookID = &webhook
	}
	return map[string]any{
		"version": 1, "eventId": eventID, "resource": resource, "sessionId": sessionID,
		"webhookId": webhookID, "deleted": deleted,
	}
}

func contractLog() webhooks.LogDTO {
	url := "https://hooks.example/zap"
	event := "messages.upsert"
	sessionID := contractID(1)
	name := "Entregas"
	waEvent := contractID(76)
	return webhooks.LogDTO{
		ID: contractID(75), URL: &url, WebhookID: contractID(5), CreatedAt: contractStamp,
		Response: json.RawMessage(`{"status":200}`), Event: &event, SessionID: &sessionID,
		WebhookDisplayName: &name, WaSessionEventID: &waEvent,
		Payload: json.RawMessage(`{"event":"messages.upsert"}`),
	}
}

func contractContact() dbq.WaContact {
	return dbq.WaContact{
		ID: contractID(3), SessionID: contractID(1), Jid: "5511999990000@s.whatsapp.net",
		PhoneNumber: contractStr("5511999990000"), Lid: contractStr("5511999990000@lid"),
		Name: contractStr("Ada Name"), PushName: contractStr("Ada Push"), LocalName: contractStr("Ada"),
		IsSaved: true, Email: contractStr("ada@example.com"), Annotations: contractStr("cliente"),
		AvatarUrl: contractStr("https://cdn.example/ada.jpg"), AvatarCheckedAt: &contractAt,
		Revision: 1, CreatedAt: contractAt, UpdatedAt: contractAt,
	}
}

func contractMessage(n int, kind string, fromMe bool, text string, status int32) dbq.WaMessage {
	body := text
	code := status
	return dbq.WaMessage{
		ID: contractID(n), SessionID: contractID(1), ConversationID: contractID(2),
		MessageID: fmt.Sprintf("WA%04d", n), FromMe: fromMe,
		SenderJid: contractStr("5511999990000@s.whatsapp.net"), SenderName: contractStr("Ada"),
		Type: kind, Text: &body, Status: &code, SentAt: &contractAt, OrderAt: contractAt, Revision: 1,
		Content: json.RawMessage(`{}`), CreatedAt: contractAt, UpdatedAt: contractAt,
	}
}

func contractImage(id, messageID string, thumb bool) dbq.WaMessageMedium {
	row := dbq.WaMessageMedium{
		ID: id, SessionID: contractID(1), ConversationID: contractID(2), MessageID: messageID,
		Kind: "image", MimeType: contractStr("image/jpeg"), Size: contractF64(2048),
		Width: contractI32(640), Height: contractI32(480), StorageStatus: "ready", Revision: 1,
		CreatedAt: contractAt, UpdatedAt: contractAt,
	}
	if !thumb {
		return row
	}
	row.ThumbnailBase64 = contractStr("/9j/4AAQ")
	row.ThumbnailMimeType = contractStr("image/jpeg")
	row.ThumbnailWidth = contractI32(32)
	row.ThumbnailHeight = contractI32(24)
	return row
}

func contractID(n int) string {
	return fmt.Sprintf("00000000-0000-4000-8000-%012d", n)
}

func contractStr(v string) *string { return &v }

func contractI32(n int32) *int32 { return &n }

func contractF64(n float64) *float64 { return &n }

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
