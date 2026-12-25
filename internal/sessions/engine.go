package sessions

import (
	"context"
	"time"

	"github.com/benalexb/zappaz-go/internal/wa"
)

// Engine is the in-process WhatsApp runtime. *wa.Engine implements it.
type Engine interface {
	Load(ctx context.Context, row wa.Row) error
	WaitForQR(ctx context.Context, id string, max time.Duration) *string
	Connect(ctx context.Context, id string) error
	Logout(ctx context.Context, id string) error
	Unload(ctx context.Context, id string, mode wa.UnloadMode) error
	Archive(ctx context.Context, id string, mark func(context.Context) error) error
	Enabled(id string) bool
	Reconfigure(id string, cfg wa.Config, displayName string)
	Info(id string) (wa.RuntimeInfo, bool)
	QRCodeBase64(id string) *string
	Status(id string) (string, bool)
	SyncState(id string) wa.SyncState
	AcknowledgeHistorySyncError(sessionID, errorID string)
	SubscribeConversationPresence(ctx context.Context, sessionID, conversationID string) (bool, error)
	IsConnected(id string) bool
}
