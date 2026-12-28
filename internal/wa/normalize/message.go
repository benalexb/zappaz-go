package normalize

import (
	"strconv"
	"strings"

	"github.com/benalexb/zappaz-go/internal/pgtext"
	"github.com/benalexb/zappaz-go/internal/wa/jidutil"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waWeb"
)

var statusNames = []string{"error", "pending", "sent", "delivered", "read", "played"}

// Normalize turns an envelope into the public message. A contact-identity
// conflict is returned and the caller must not forward the message.
func Normalize(sessionID string, env *Envelope, ownJID string) (*NormalizedMessage, error) {
	if env == nil {
		env = &Envelope{}
	}
	info := env.Info
	if info == nil {
		info = &waWeb.WebMessageInfo{}
	}
	key := env.Key()
	reference, err := NormalizeReference(key)
	if err != nil {
		return nil, err
	}
	content := NormalizeContent(info.Message)
	if content == nil {
		content = &waE2E.Message{}
	}
	out := &NormalizedMessage{
		MessageReference: reference,
		IsGroup:          reference.ChatID != nil && jidutil.IsGroup(*reference.ChatID),
		Sender:           senderOf(key, reference.ChatID, info.PushName, ownJID),
		Timestamp:        FormatUnix(info.MessageTimestamp),
		Content:          ContentFields(sessionID, deref(reference.ID), content),
	}
	if info.Status != nil && *info.Status >= 0 && int(*info.Status) < len(statusNames) {
		out.Status = statusNames[*info.Status]
	}
	if out.Poll != nil {
		updated := ApplyPollVotes(*out.Poll, NormalizePollVotes(info.PollUpdates, ownJID))
		out.Poll = &updated
	}
	if info.Message == nil && !stubPresent(info) && info.FinalLiveLocation == nil {
		out.Type = "unavailable"
		out.Unavailable = &Unavailable{Reason: "missing_content"}
		text := "Message content unavailable"
		out.Text = &text
	}
	if info.FinalLiveLocation != nil {
		out.Type = "location"
		out.Text = nil
		out.Location = pinLocation(info.FinalLiveLocation.DegreesLatitude, info.FinalLiveLocation.DegreesLongitude, nil, nil, nil)
		out.Location.Ended = true
	}
	applyStub(out, info)
	out.Reactions = historyReactions(info, ownJID)
	out.Receipts = historyReceipts(info, key)
	if ctx := MessageContext(content); ctx != nil && ctx.StanzaID != nil && *ctx.StanzaID != "" {
		reply := &ReplyTo{ID: *ctx.StanzaID}
		if ctx.Participant != nil && *ctx.Participant != "" {
			reply.SenderID = ctx.Participant
		}
		if ctx.QuotedMessage != nil {
			reply.Content = ContentFields(sessionID, "", NormalizeContent(ctx.QuotedMessage))
		}
		out.ReplyTo = reply
	}
	if ctx := MessageContext(content); ctx != nil && len(ctx.MentionedJID) > 0 {
		out.Mentions = append([]string(nil), ctx.MentionedJID...)
	}
	out.Ad = adOf(MessageContext(content))
	return out, nil
}

// NormalizeReference derives the phone and LID shown to API clients.
func NormalizeReference(key Key) (MessageReference, error) {
	ids, err := jidutil.MessageContactIdentifiers(jidutil.MessageKey{
		RemoteJID:      key.RemoteJID,
		RemoteJIDAlt:   key.RemoteJIDAlt,
		AddressingMode: key.AddressingMode,
	})
	if err != nil {
		return MessageReference{}, err
	}
	phone, lid, err := jidutil.ContactIdentifiers(ids...)
	if err != nil {
		return MessageReference{}, err
	}
	out := MessageReference{FromMe: key.FromMe}
	if key.ID != "" {
		out.ID = &key.ID
	}
	if key.RemoteJID != "" {
		out.ChatID = &key.RemoteJID
	}
	if phone != "" {
		remote := phone + "@s.whatsapp.net"
		out.RemoteJID = &remote
	}
	if lid != "" {
		out.LID = &lid
	}
	return out, nil
}

// IsIgnoredChatMessage reports protocol stubs that must not be stored, and the notices of a group, such as a member
// who left: the chat has no text for them.
func IsIgnoredChatMessage(info *waWeb.WebMessageInfo) bool {
	if info == nil || info.MessageStubType == nil || *info.MessageStubType == 0 {
		return false
	}
	name := info.MessageStubType.String()
	if info.Message == nil && !strings.HasPrefix(name, "CALL_") && (strings.Contains(name, "GROUP") || strings.HasPrefix(name, "COMMUNITY_")) {
		return true
	}
	switch *info.MessageStubType {
	case waWeb.WebMessageInfo_E2E_ENCRYPTED,
		waWeb.WebMessageInfo_E2E_ENCRYPTED_NOW,
		waWeb.WebMessageInfo_BIZ_PRIVACY_MODE_INIT_FB,
		waWeb.WebMessageInfo_BIZ_COEX_PRIVACY_INIT,
		waWeb.WebMessageInfo_CHAT_PSA,
		waWeb.WebMessageInfo_BIZ_COEX_PRIVACY_TRANSITION,
		waWeb.WebMessageInfo_BIZ_PRIVACY_MODE_TO_FB,
		waWeb.WebMessageInfo_BIZ_BOT_1P_MESSAGING_ENABLED,
		waWeb.WebMessageInfo_BIZ_CUSTOMER_3PD_DATA_SHARING_OPT_OUT_MESSAGE:
		return true
	default:
		return false
	}
}

// RevokedMessageKey is the key a REVOKE stub deletes. The stub parameter replaces the id when it is non-empty.
func RevokedMessageKey(info *waWeb.WebMessageInfo) (Key, bool) {
	if info == nil || info.MessageStubType == nil || *info.MessageStubType != waWeb.WebMessageInfo_REVOKE {
		return Key{}, false
	}
	key := (&Envelope{Info: info}).Key()
	if len(info.MessageStubParameters) > 0 && info.MessageStubParameters[0] != "" {
		key.ID = info.MessageStubParameters[0]
	}
	return key, true
}

func senderOf(key Key, chatID, pushName *string, ownJID string) Sender {
	sender := Sender{}
	if key.FromMe {
		if ownJID != "" {
			sender.ID = &ownJID
		} else if key.Participant != "" {
			sender.ID = &key.Participant
		}
	} else if key.Participant != "" {
		sender.ID = &key.Participant
	} else if chatID != nil {
		sender.ID = chatID
	}
	if pushName != nil && *pushName != "" {
		sender.Name = pushName
	}
	return sender
}

func applyStub(out *NormalizedMessage, info *waWeb.WebMessageInfo) {
	if info.MessageStubType == nil {
		return
	}
	switch *info.MessageStubType {
	case waWeb.WebMessageInfo_DISAPPEARING_MODE:
		duration, ok := stubInt(info)
		out.Type = "system"
		out.System = &System{Kind: "disappearing_mode"}
		if ok {
			out.System.Duration = &duration
		}
		text := "Disappearing messages setting changed"
		if ok && duration == 0 {
			text = "Disappearing messages turned off"
		}
		out.Text = &text
	case waWeb.WebMessageInfo_BLOCK_CONTACT:
		out.Type = "system"
		out.System = &System{Kind: "block_contact"}
		text := "Block setting changed"
		if len(info.MessageStubParameters) > 0 {
			switch info.MessageStubParameters[0] {
			case "true":
				blocked := true
				out.System.Blocked = &blocked
				text = "Contact blocked"
			case "false":
				blocked := false
				out.System.Blocked = &blocked
				text = "Contact unblocked"
			}
		}
		out.Text = &text
	}
}

func stubPresent(info *waWeb.WebMessageInfo) bool {
	return info.MessageStubType != nil && *info.MessageStubType != 0
}

func stubInt(info *waWeb.WebMessageInfo) (int64, bool) {
	if len(info.MessageStubParameters) == 0 {
		return 0, false
	}
	value := info.MessageStubParameters[0]
	if value == "" {
		return 0, true
	}
	number, err := strconv.ParseInt(value, 10, 64)
	if err != nil || number < 0 {
		return 0, false
	}
	return number, true
}

func historyReactions(info *waWeb.WebMessageInfo, ownJID string) []Reaction {
	if len(info.Reactions) == 0 {
		return nil
	}
	var reactions []Reaction
	for _, reaction := range info.Reactions {
		if reaction == nil {
			continue
		}
		id, fromMe := reactionSender(reaction.Key, ownJID)
		if id == "" || !pgtext.Valid(id) { // cleaned, it could become the ID of another sender
			continue
		}
		reactions = append(reactions, Reaction{
			SenderJID: id,
			FromMe:    fromMe,
			Emoji:     deref(reaction.Text),
			Timestamp: timestampMillis(reaction.SenderTimestampMS),
		})
	}
	return reactions
}

func reactionSender(key *waCommon.MessageKey, ownJID string) (string, bool) {
	if key == nil {
		return "", false
	}
	if key.GetFromMe() {
		return ownJID, true
	}
	if participant := jidutil.NormalizedUser(key.GetParticipant()); participant != "" {
		return participant, false
	}
	return deref(key.RemoteJID), false
}

func historyReceipts(info *waWeb.WebMessageInfo, key Key) []Receipt {
	if len(info.UserReceipt) == 0 {
		return nil
	}
	reference, err := NormalizeReference(key)
	if err != nil {
		return nil
	}
	receipts := make([]Receipt, 0, len(info.UserReceipt))
	for _, receipt := range info.UserReceipt {
		if receipt == nil {
			continue
		}
		receipts = append(receipts, Receipt{
			MessageReference: reference,
			RecipientID:      receipt.UserJID,
			DeliveredAt:      receiptTime(receipt.ReceiptTimestamp),
			ReadAt:           receiptTime(receipt.ReadTimestamp),
			PlayedAt:         receiptTime(receipt.PlayedTimestamp),
		})
	}
	return receipts
}

func receiptTime(seconds *int64) *string {
	if seconds == nil || *seconds <= 0 {
		return nil
	}
	return formatUnixInt(*seconds)
}
