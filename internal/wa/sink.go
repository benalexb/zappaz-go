package wa

import (
	"context"

	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waWeb"
)

// StoredRef identifies one stored message. Nil means nothing was stored.
type StoredRef struct {
	ID             string
	ConversationID string
	MessageID      string
	ContactID      string
}

// MessageUpdate is one edit, revoke, receipt, poll vote or live-location end.
type MessageUpdate struct {
	Status            *int32
	Deleted           bool
	Message           *waE2E.Message
	MessageNil        bool
	PollUpdates       []*waWeb.PollUpdate
	FinalLiveLocation *waE2E.LiveLocationMessage
}

// ContactChange is one address-book, push-name or picture change.
// A nil name, notify or image is absent. Image "changed" is ignored and "removed" clears the avatar.
type ContactChange struct {
	ID     string
	Name   *string
	Notify *string
	ImgURL *string
	LID    string
	Phone  string
}

// ChatSummary is one chat header. An empty name is absent.
type ChatSummary struct {
	ID   string
	Name string
}

// GroupName is the current name of one group.
type GroupName struct {
	JID  string
	Name string
}

// BatchCounts counts contacts or chats accepted and identity conflicts skipped.
type BatchCounts struct {
	Processed int
	Conflicts int
}

func (c *BatchCounts) add(other BatchCounts) {
	c.Processed += other.Processed
	c.Conflicts += other.Conflicts
}

// MessageSink persists chat rows and clears them on logout.
// The engine does not import the chat package; the app adapter implements this.
type MessageSink interface {
	ClearSessionMessages(ctx context.Context, sessionID string) error
	StoreMessage(ctx context.Context, sessionID string, env *normalize.Envelope, source events.Source, ownJID, clientRequestID string) (*StoredRef, error)
	UpdateMessage(ctx context.Context, sessionID string, key normalize.Key, update MessageUpdate, ownJID string) error
	DeleteChatMessages(ctx context.Context, sessionID, jid string) error
	StoreContacts(ctx context.Context, sessionID string, contacts []ContactChange) (BatchCounts, error)
	StoreChatSummaries(ctx context.Context, sessionID string, chats []ChatSummary) (BatchCounts, error)
	StoreGroupNames(ctx context.Context, sessionID string, names []GroupName) error
	EnrichContactPhones(ctx context.Context, sessionID string, lookup func(context.Context, string) (string, error), lids []string) error
	FindRawMessage(ctx context.Context, sessionID, waID, chatJID string) (*normalize.Envelope, error)
}
