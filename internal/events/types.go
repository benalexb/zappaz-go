package events

import "encoding/json"

// Source is why a chat row changed. Empty means "update".
type Source string

const (
	SourceLive    Source = "live"
	SourceHistory Source = "history"
	SourceSend    Source = "send"
	SourceUpdate  Source = "update"
)

// Resource is the app screen an invalidation refreshes.
type Resource string

const (
	ResourceSessions           Resource = "sessions"
	ResourceWebhooks           Resource = "webhooks"
	ResourceUsage              Resource = "usage"
	ResourceLogs               Resource = "logs"
	ResourceConversationLabels Resource = "conversation-labels"
	ResourceQuickMessages      Resource = "quick-messages"
)

// Typing is a presence blip for one conversation.
type Typing struct {
	ConversationID string
}

// DeletedConversation is the receipt left after a conversation row is removed.
type DeletedConversation struct {
	ConversationID string
	DeletedAt      string
}

// SessionState is the connection and history-sync snapshot.
type SessionState struct {
	Connected    bool
	Enabled      bool
	SyncStatus   string
	SyncProgress json.RawMessage
}

// ChatChange is one committed chat mutation. Publish it after the transaction commits.
type ChatChange struct {
	SessionID           string
	ConversationID      string
	ContactID           string
	MessageID           string // the row id; ConversationID must be set too
	MediaID             string
	Source              Source
	MessagesPruned      bool // messages were removed, so the conversation may be empty now
	Typing              *Typing
	DeletedConversation *DeletedConversation
	State               *SessionState
	ForUser             *ForUser
}

// ForUser is an event for the tabs of one user, because it shows what belongs to that person and not to the session.
// It is sent as it is, and only to sockets that are logged in, not to those with an API key.
type ForUser struct {
	UserID string
	Event  string
	Data   any // must not change after it is published
}

// RealtimeOrigin is the socket that caused a request. Background work leaves it nil.
type RealtimeOrigin struct {
	SocketID string
	UserID   string
}

// AppInvalidation tells other tabs to refetch one resource.
// An empty OwnerID notifies only admins. An empty WebhookID is JSON null.
type AppInvalidation struct {
	Resource  Resource
	SessionID string
	WebhookID string
	OwnerID   string
	Deleted   bool
	Origin    *RealtimeOrigin
}
