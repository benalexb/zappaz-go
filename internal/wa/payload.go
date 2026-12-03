package wa

import (
	"encoding/json"
	"time"

	"github.com/benalexb/zappaz-go/internal/wa/normalize"
)

// historySet is messaging-history.set. Counts replace the raw arrays.
type historySet struct {
	SyncType      string  `json:"syncType"`
	Progress      *uint32 `json:"progress"`
	ChunkOrder    *uint32 `json:"chunkOrder"`
	Conversations int     `json:"conversations"`
	Contacts      int     `json:"contacts"`
	Messages      int     `json:"messages"`
}

type statusUpdate struct {
	normalize.MessageReference
	Status    string               `json:"status,omitempty"`
	PollVotes []normalize.PollVote `json:"pollVotes,omitempty"`
}

type reactionSender struct {
	ID     *string `json:"id"`
	FromMe bool    `json:"fromMe"`
}

type reactionItem struct {
	normalize.MessageReference
	Sender    reactionSender `json:"sender"`
	Emoji     string         `json:"emoji"`
	Timestamp *string        `json:"timestamp"`
}

type receiptItem struct {
	normalize.MessageReference
	RecipientID *string `json:"recipientId"`
	DeliveredAt *string `json:"deliveredAt"`
	ReadAt      *string `json:"readAt"`
	PlayedAt    *string `json:"playedAt"`
}

type deleteAll struct {
	JID string `json:"jid"`
	All bool   `json:"all"`
}

type deleteKey struct {
	RemoteJID   string `json:"remoteJid"`
	FromMe      bool   `json:"fromMe"`
	ID          string `json:"id"`
	Participant string `json:"participant,omitempty"`
}

type deleteKeys struct {
	Keys []deleteKey `json:"keys"`
}

type contactUpsert struct {
	ID          string `json:"id"`
	LID         string `json:"lid"`
	PhoneNumber string `json:"phoneNumber"`
	Name        string `json:"name"`
}

type contactNotify struct {
	ID     string  `json:"id"`
	Notify *string `json:"notify"`
}

type contactPicture struct {
	ID     string `json:"id"`
	ImgURL string `json:"imgUrl"`
}

type chatPatch struct {
	ID          string `json:"id"`
	Archived    *bool  `json:"archived,omitempty"`
	MuteEndTime *int64 `json:"muteEndTime,omitempty"`
	Pinned      *bool  `json:"pinned,omitempty"`
	UnreadCount *int   `json:"unreadCount,omitempty"`
}

// webhookMessage overlays the stored row onto the normalized message.
// The caller passes NormalizeWithThumbnails so media previews are already set.
func webhookMessage(n *normalize.NormalizedMessage, ref *StoredRef) (map[string]any, error) {
	raw, err := json.Marshal(n)
	if err != nil {
		return nil, err
	}
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, err
	}
	var messageID any
	if n != nil && n.ID != nil {
		messageID = *n.ID
	}
	body["id"] = nil
	body["conversationId"] = nil
	if ref != nil {
		if ref.ID != "" {
			body["id"] = ref.ID
		}
		if ref.MessageID != "" {
			messageID = ref.MessageID
		}
		if ref.ConversationID != "" {
			body["conversationId"] = ref.ConversationID
		}
	}
	body["messageId"] = messageID
	return body, nil
}

func isoTime(t time.Time) *string {
	if t.IsZero() {
		return nil
	}
	s := t.UTC().Format("2006-01-02T15:04:05.000Z")
	return &s
}

func isoMillis(ms int64) *string {
	if ms <= 0 {
		return nil
	}
	return isoTime(time.UnixMilli(ms))
}

func boolPtr(v bool) *bool { return &v }

func int64Ptr(v int64) *int64 { return &v }
