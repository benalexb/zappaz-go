package webhooks

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

const (
	userJID  = "5511999999999@s.whatsapp.net"
	selfJID  = "5511888888888@s.whatsapp.net"
	groupJID = "120363000000000000@g.us"
	lidJID   = "123456789012345@lid"
	when     = "2026-01-01T00:00:00.000Z"
	convID   = "00000000-0000-4000-8000-000000000002"
)

func TestPayloadGoldens(t *testing.T) {
	for _, tc := range payloadCases() {
		t.Run(tc.name, func(t *testing.T) {
			got, err := json.Marshal(tc.value)
			if err != nil {
				t.Fatal(err)
			}
			want, err := os.ReadFile(filepath.Join("testdata", tc.file))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want) {
				t.Fatalf("golden %s\n got %s\nwant %s", tc.file, got, want)
			}
		})
	}
}

type payloadCase struct {
	name  string
	file  string
	value any
}

func payloadCases() []payloadCase {
	code := 401
	return []payloadCase{
		{
			name: "connection.update",
			file: "connection.update.json",
			value: ConnectionUpdate{
				Connection: "close",
				IsNewLogin: true,
				LastDisconnect: &lastDisconnect{
					StatusCode: &code,
					Reason:     "connection_closed",
					Date:       when,
				},
			},
		},
		// lastDisconnect is null, not omitted: the engine struct has no omitempty.
		{
			name:  "connection.update/null",
			file:  "connection.update.null.json",
			value: ConnectionUpdate{Connection: "connecting", IsNewLogin: true},
		},
		{
			name:  "inbound-message.upsert",
			file:  "inbound-message.upsert.json",
			value: InboundMessageUpsert{Message: textMessage(false, "", "00000000-0000-4000-8000-000000000001")},
		},
		{
			name:  "inbound-message.upsert/ad",
			file:  "inbound-message.upsert.ad.json",
			value: InboundMessageUpsert{Message: adMessage()},
		},
		{
			name:  "outbound-message.upsert",
			file:  "outbound-message.upsert.json",
			value: OutboundMessageUpsert{Message: textMessage(true, "sent", "00000000-0000-4000-8000-000000000003")},
		},
		{
			name:  "messages.send",
			file:  "messages.send.json",
			value: MessagesSend{Message: textMessage(true, "pending", "00000000-0000-4000-8000-000000000004")},
		},
		{
			name: "messages.update",
			file: "messages.update.json",
			value: MessagesUpdate{Messages: []statusItem{{
				messageReference: waRef(true),
				Status:           "read",
				PollVotes: []pollVote{{
					VoterID:         userJID,
					SelectedOptions: []string{"ABC123"},
					Timestamp:       sp(when),
				}},
				Location: &updateLocation{Latitude: f64(1), Longitude: f64(2)},
			}}},
		},
		{
			name: "message-receipt.update",
			file: "message-receipt.update.json",
			value: MessageReceiptUpdate{Receipts: []receiptItem{{
				messageReference: waRef(true),
				RecipientID:      sp(userJID),
				DeliveredAt:      sp(when),
				ReadAt:           sp("2026-01-01T00:01:00.000Z"),
			}}},
		},
		{
			name: "messages.reaction",
			file: "messages.reaction.json",
			value: MessagesReaction{Reactions: []reactionItem{{
				messageReference: waRef(true),
				Sender:           reactionSender{ID: sp(userJID)},
				Emoji:            "👍",
				Timestamp:        sp(when),
			}}},
		},
		{
			name: "messages.delete/keys",
			file: "messages.delete.keys.json",
			value: MessagesDelete{Keys: []deleteKey{{
				RemoteJID:   userJID,
				ID:          "ABC123",
				Participant: selfJID,
			}}},
		},
		{
			name:  "messages.delete/all",
			file:  "messages.delete.all.json",
			value: MessagesDelete{JID: userJID, All: true},
		},
		{
			name: "messages.media-update",
			file: "messages.media-update.json",
			value: MessagesMediaUpdate{{
				Key:   mediaKey{RemoteJID: userJID, ID: "ABC123", Participant: selfJID},
				Media: &mediaPath{DirectPath: "/v/ABC123"},
			}},
		},
		{
			name: "messaging-history.set",
			file: "messaging-history.set.json",
			value: MessagingHistorySet{
				SyncType:      "FULL",
				Progress:      u32(50),
				ChunkOrder:    u32(1),
				Conversations: 2,
				Contacts:      1,
				Messages:      3,
			},
		},
		{
			name: "chats.update",
			file: "chats.update.json",
			value: ChatsUpdate{{
				ID:          userJID,
				Archived:    bp(true),
				MuteEndTime: i64(1700000000000),
				Pinned:      bp(false),
				UnreadCount: ip(0),
			}},
		},
		{
			name:  "chats.delete",
			file:  "chats.delete.json",
			value: ChatsDelete{userJID},
		},
		{
			name: "contacts.upsert",
			file: "contacts.upsert.json",
			value: ContactsUpsert{{
				ID:          userJID,
				LID:         lidJID,
				PhoneNumber: userJID,
				Name:        "fixture",
			}},
		},
		{
			name:  "contacts.update/notify",
			file:  "contacts.update.notify.json",
			value: ContactsUpdate{{ID: userJID, Notify: sp("fixture")}},
		},
		{
			name:  "contacts.update/imgUrl",
			file:  "contacts.update.img.json",
			value: ContactsUpdate{{ID: userJID, ImgURL: "changed"}},
		},
		{
			name: "groups.upsert",
			file: "groups.upsert.json",
			value: GroupsUpsert{{
				ID:             groupJID,
				AddressingMode: "pn",
				Subject:        "fixture",
				SubjectTime:    i64(1700000000),
				Size:           1,
				Creation:       i64(1700000000),
				Participants:   []groupParticipant{{ID: userJID}},
			}},
		},
		{
			name: "groups.update",
			file: "groups.update.json",
			value: GroupsUpdate{{
				ID:             groupJID,
				Author:         sp(selfJID),
				Subject:        sp("fixture"),
				SubjectOwner:   sp(selfJID),
				SubjectOwnerPN: sp(selfJID),
				SubjectTime:    i64(1700000000),
				Restrict:       bp(true),
			}},
		},
		{
			name: "group-participants.update",
			file: "group-participants.update.json",
			value: GroupParticipantsUpdate{
				ID:           groupJID,
				Author:       sp(selfJID),
				Participants: []string{userJID},
				Action:       "add",
			},
		},
		{
			name: "presence.update",
			file: "presence.update.json",
			value: PresenceUpdate{
				ID: userJID,
				Presences: map[string]presenceEntry{
					userJID: {LastKnownPresence: "unavailable", LastSeen: i64(1700000000)},
				},
			},
		},
		{
			name: "call",
			file: "call.json",
			value: Call{{
				ID:     "ABC123",
				From:   userJID,
				ChatID: userJID,
				Status: "offer",
				Date:   when,
			}},
		},
		{
			name:  "blocklist.set",
			file:  "blocklist.set.json",
			value: BlocklistSet{Blocklist: []string{userJID}},
		},
		{
			name:  "blocklist.update",
			file:  "blocklist.update.json",
			value: BlocklistUpdate{Blocklist: []string{userJID}, Type: "add"},
		},
		{
			name: "labels.edit",
			file: "labels.edit.json",
			value: LabelsEdit{
				ID:    "1",
				Name:  "fixture",
				Color: 1,
			},
		},
		{
			name: "labels.association",
			file: "labels.association.json",
			value: LabelsAssociation{
				Association: labelAssociation{Type: "chat", ChatID: userJID, LabelID: "1"},
				Type:        "add",
			},
		},
	}
}

func textMessage(fromMe bool, status, rowID string) webhookMessage {
	senderID := userJID
	if fromMe {
		senderID = selfJID
	}
	return webhookMessage{
		messageReference: messageReference{
			ID:        sp(rowID),
			ChatID:    sp(userJID),
			RemoteJID: sp(userJID),
			FromMe:    fromMe,
		},
		Sender:         sender{ID: sp(senderID)},
		Timestamp:      sp(when),
		Status:         status,
		content:        content{Type: "text", Text: sp("fixture")},
		MessageID:      sp("ABC123"),
		ConversationID: sp(convID),
	}
}

func adMessage() webhookMessage {
	message := textMessage(false, "", "00000000-0000-4000-8000-000000000001")
	message.Ad = &messageAd{
		SourceType: sp("ad"),
		SourceID:   sp("120210000000000000"),
		SourceURL:  sp("https://fb.me/example"),
		SourceApp:  sp("facebook"),
		Title:      sp("Two-bedroom apartment"),
	}
	return message
}

func waRef(fromMe bool) messageReference {
	return messageReference{
		ID:        sp("ABC123"),
		ChatID:    sp(userJID),
		RemoteJID: sp(userJID),
		FromMe:    fromMe,
	}
}

func sp(v string) *string { return &v }

func ip(v int) *int { return &v }

func i64(v int64) *int64 { return &v }

func u32(v uint32) *uint32 { return &v }

func bp(v bool) *bool { return &v }

func f64(v float64) *float64 { return &v }
