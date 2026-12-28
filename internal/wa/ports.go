package wa

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"
)

// UnloadMode is how a session leaves memory.
type UnloadMode int

const (
	// UnloadDisable logs the device out and drops the runtime.
	UnloadDisable UnloadMode = iota
	// UnloadDelete unlinks a live device and drops the runtime. The row is removed by sessions.
	UnloadDelete
)

// ErrNotFound means the session row is gone.
var ErrNotFound = errors.New("session not found")

// ErrAlreadyPaired means GetQRChannel was asked for a device that already has an identity.
var ErrAlreadyPaired = errors.New("device is already paired")

// ErrQRConnected means a QR channel was requested after Connect. That is a bug.
var ErrQRConnected = errors.New("qr channel requested while connected")

// Config is the wa_configs row the running client reads.
type Config struct {
	SyncFullHistory      bool
	MarkOnlineOnConnect  bool
	IgnoreGroups         bool
	ClientConnectionName string
	RejectCalls          bool
	MessageOnCall        string
	SignatureEnabled     bool
	SignatureName        string
}

// Row is one stored session the engine can load.
type Row struct {
	ID          string
	UserID      string
	DisplayName string
	Enabled     bool
	JID         string
	DeviceJID   string
	Status      string
	Config      Config
}

// Persisted is the connection columns written after a state change.
// Nil pointers become NULL. DeviceJID is never returned to clients.
type Persisted struct {
	Status       *string
	JID          *string
	DeviceJID    *string
	Picture      *string
	Connected    *time.Time
	Disconnected *time.Time
}

// RuntimeInfo is the in-memory view guards and DTOs read.
type RuntimeInfo struct {
	Status            string
	QR                string
	QRBase64          *string
	JID               string
	JIDAlt            string
	ProfilePictureURL string
}

// SyncState is the history-sync half of chat.session.state.
type SyncState struct {
	Status   string
	Progress json.RawMessage
}

// Forwarder receives webhook events. It must not block. Until webhooks exist it only logs.
type Forwarder interface {
	Forward(sessionID, event string, payload any)
}

// Store is the session rows the engine reads and updates.
type Store interface {
	Persist(ctx context.Context, id string, state Persisted) error
	// UpdatePicture writes profile_picture_url when the row is still open, enabled and not archived, and the URL differs.
	// A nil url stores NULL. changed is false when that WHERE clause matches nothing.
	UpdatePicture(ctx context.Context, id string, url *string) (changed bool, err error)
	DeviceJIDs(ctx context.Context) (map[string]struct{}, error)
	Active(ctx context.Context) ([]Row, error)
	// MarkConnecting sets the status of every enabled, unarchived session to connecting.
	MarkConnecting(ctx context.Context) error
	Get(ctx context.Context, id string) (Row, error)
	Conversation(ctx context.Context, sessionID, conversationID string) (jid string, group bool, ok bool, err error)
	PrivateConversation(ctx context.Context, sessionID, jid string) (conversationID string, ok bool, err error)
	// AddHistoryBatch stores the notification of the message messageID for the login deviceJID. A message that is
	// already there changes nothing, even when its batch is finished. Persist with another device deletes the batches.
	// onDemand puts it in the queue of the messages that somebody asked for.
	AddHistoryBatch(ctx context.Context, sessionID, deviceJID, messageID string, notification []byte, onDemand bool) error
	// NextHistoryBatch returns the oldest batch in one queue of that login that is not finished, or nil.
	NextHistoryBatch(ctx context.Context, sessionID, deviceJID string, onDemand bool) (*HistoryBatch, error)
	// StartHistoryBatch counts an attempt and returns how many there are now.
	StartHistoryBatch(ctx context.Context, id string) (attempts int, err error)
	FinishHistoryBatch(ctx context.Context, id string) error
}

// HistoryBatch is one stored HistorySyncNotification, as protobuf.
type HistoryBatch struct {
	ID           string
	Notification []byte
}

// Devices is the whatsmeow device table.
type Devices interface {
	IDs(ctx context.Context) ([]string, error)
	Delete(ctx context.Context, id string) error
}

// QRItem is one pairing-channel event.
type QRItem struct {
	Event   string
	Code    string
	Err     error
	Passkey bool
}

// Client is one whatsmeow connection. Tests supply a fake.
type Client interface {
	Connect() error
	Disconnect()
	Logout(ctx context.Context) error
	Paired() bool
	DeviceJID() string
	UserJID() string
	LID() string
	QR(ctx context.Context) (<-chan QRItem, error)
	Delete(ctx context.Context) error
	OnEvent(func(any) bool)
	SendPresence(ctx context.Context, available bool) error
	SubscribePresence(ctx context.Context, jid string) error
	SetAutoReconnect(on bool)
	RejectCall(ctx context.Context, from, callID string) error
}

// Opener builds a client for a session. deviceJID empty means a fresh unpaired device.
// The returned jid is empty when the stored device row was missing.
type Opener interface {
	Open(ctx context.Context, sessionID, deviceJID string, payload func() (name string, fullSync bool), reconnect func(error) bool) (Client, string, error)
}

// Deps are the engine's replaceable edges.
type Deps struct {
	Store   Store
	Devices Devices
	Opener  Opener
	Sink    MessageSink
	Forward Forwarder
}

func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	v := s
	return &v
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// logForwarder records connection updates without the QR text or a JID.
type logForwarder struct{}

func (logForwarder) Forward(sessionID, event string, payload any) {
	connection, reason := "", ""
	if body, ok := payload.(connectionUpdate); ok {
		connection = body.Connection
		if body.LastDisconnect != nil {
			reason = body.LastDisconnect.Reason
		}
	}
	// The QR string and device JID stay out of the log.
	slog.Info("whatsapp event", "sessionId", sessionID, "event", event, "connection", connection, "reason", reason)
}
