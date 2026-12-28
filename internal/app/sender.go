package app

import (
	"context"
	"net/http"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/benalexb/zappaz-go/internal/wa"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"go.mau.fi/whatsmeow/proto/waE2E"
)

var (
	_ chat.Composer      = engineSender{}
	_ chat.MessageEditor = engineSender{}
)

// engineSender is the chat composer's view of the WhatsApp engine.
// Upload is session-scoped because each socket has its own media client.
type engineSender struct {
	engine *wa.Engine
}

func (s engineSender) Connected(sessionID string) bool { return s.engine.Connected(sessionID) }

func (s engineSender) Send(ctx context.Context, sessionID string, req wa.SendRequest) (*wa.SendResult, error) {
	return s.engine.Send(ctx, sessionID, req)
}

func (s engineSender) BuildMedia(ctx context.Context, sessionID string, in wa.MediaInput) (*waE2E.Message, error) {
	up := s.engine.Uploader(sessionID)
	if up == nil {
		return nil, apperr.New(http.StatusConflict, apperr.CodeSessionNotConnected, "Session is disconnected")
	}
	return wa.BuildMedia(ctx, up, in)
}

func (s engineSender) EditText(ctx context.Context, sessionID string, key normalize.Key, text string, mentions []string) (*waE2E.Message, error) {
	return s.engine.EditText(ctx, sessionID, key, text, mentions)
}

func (s engineSender) Revoke(ctx context.Context, sessionID string, key normalize.Key) (*normalize.Envelope, error) {
	return s.engine.Revoke(ctx, sessionID, key)
}

func (s engineSender) React(ctx context.Context, sessionID string, key normalize.Key, emoji string) (time.Time, error) {
	return s.engine.React(ctx, sessionID, key, emoji)
}
