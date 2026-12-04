package wa

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waMmsRetry"
	"go.mau.fi/whatsmeow/types/events"
)

type mediaUpdate struct {
	Key   mediaUpdateKey `json:"key"`
	Media *mediaPath     `json:"media"`
	Error *mediaError    `json:"error"`
}

type mediaUpdateKey struct {
	RemoteJID   string `json:"remoteJid"`
	FromMe      bool   `json:"fromMe"`
	ID          string `json:"id"`
	Participant string `json:"participant,omitempty"`
}

type mediaPath struct {
	DirectPath string `json:"directPath"`
}

type mediaError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (rt *Runtime) onMediaRetry(ctx context.Context, evt *events.MediaRetry) bool {
	// The downloader is blocked on this id. Deliver before the lookup so a slow read cannot eat the wait.
	rt.deliverMediaRetry(evt)
	var env *normalize.Envelope
	sink := rt.sink()
	if sink != nil {
		found, err := sink.FindRawMessage(ctx, rt.id, evt.MessageID, nonAD(evt.ChatID))
		if err != nil {
			if transient(err) {
				return rt.ack(err)
			}
			slog.Error("whatsapp event persist", "sessionId", rt.id, "err", err)
			rt.forward("messages.media-update", []mediaUpdate{{Key: mediaKeyOf(evt), Error: storedError(err)}})
			return true
		}
		env = found
	}
	rt.forward("messages.media-update", []mediaUpdate{mediaUpdateOf(evt, env)})
	return true
}

func mediaUpdateOf(evt *events.MediaRetry, env *normalize.Envelope) mediaUpdate {
	key := mediaKeyOf(evt)
	if env == nil || env.Info == nil || env.Info.Message == nil {
		return mediaUpdate{Key: key, Error: &mediaError{Code: 404, Message: "Message not found"}}
	}
	secret := downloadMediaKey(env.Info.Message)
	if len(secret) == 0 {
		return mediaUpdate{Key: key, Error: &mediaError{Code: 404, Message: "Media is no longer available"}}
	}
	notif, err := whatsmeow.DecryptMediaRetryNotification(evt, secret)
	if err != nil {
		return mediaUpdate{Key: key, Error: decryptFailure(evt)}
	}
	if notif.GetResult() != waMmsRetry.MediaRetryNotification_SUCCESS || notif.GetDirectPath() == "" {
		code := retryStatus(int(notif.GetResult()))
		if notif.GetResult() == waMmsRetry.MediaRetryNotification_SUCCESS {
			code = 404
		}
		return mediaUpdate{Key: key, Error: &mediaError{
			Code:    code,
			Message: "Media re-upload failed by device (" + retryResultName(notif.GetResult()) + ")",
		}}
	}
	return mediaUpdate{Key: key, Media: &mediaPath{DirectPath: notif.GetDirectPath()}}
}

func mediaKeyOf(evt *events.MediaRetry) mediaUpdateKey {
	key := mediaUpdateKey{RemoteJID: nonAD(evt.ChatID), FromMe: evt.FromMe, ID: evt.MessageID}
	if !evt.SenderID.IsEmpty() {
		key.Participant = nonAD(evt.SenderID)
	}
	return key
}

func downloadMediaKey(msg *waE2E.Message) []byte {
	msg = normalize.InteractiveContent(msg)
	if msg == nil {
		return nil
	}
	switch {
	case msg.ImageMessage != nil:
		return msg.ImageMessage.GetMediaKey()
	case msg.VideoMessage != nil:
		return msg.VideoMessage.GetMediaKey()
	case msg.AudioMessage != nil:
		return msg.AudioMessage.GetMediaKey()
	case msg.DocumentMessage != nil:
		return msg.DocumentMessage.GetMediaKey()
	case msg.StickerMessage != nil:
		return msg.StickerMessage.GetMediaKey()
	default:
		return nil
	}
}

func decryptFailure(evt *events.MediaRetry) *mediaError {
	if evt.Error != nil {
		return &mediaError{Code: retryStatus(evt.Error.Code), Message: fmt.Sprintf("Failed to re-upload media (%d)", evt.Error.Code)}
	}
	if len(evt.Ciphertext) == 0 || len(evt.IV) == 0 {
		return &mediaError{Code: 404, Message: "Failed to re-upload media (missing ciphertext)"}
	}
	return &mediaError{Code: 404, Message: "Media re-upload failed by device"}
}

func storedError(err error) *mediaError {
	var appErr *apperr.Error
	if errors.As(err, &appErr) {
		return &mediaError{Code: appErr.Status, Message: appErr.Message}
	}
	return &mediaError{Code: 404, Message: "Message not found"}
}

func retryStatus(code int) int {
	switch code {
	case int(waMmsRetry.MediaRetryNotification_GENERAL_ERROR):
		return 418
	case int(waMmsRetry.MediaRetryNotification_SUCCESS):
		return 200
	case int(waMmsRetry.MediaRetryNotification_NOT_FOUND):
		return 404
	case int(waMmsRetry.MediaRetryNotification_DECRYPTION_ERROR):
		return 412
	default:
		return 404
	}
}

func retryResultName(result waMmsRetry.MediaRetryNotification_ResultType) string {
	switch result {
	case waMmsRetry.MediaRetryNotification_SUCCESS:
		return "SUCCESS"
	case waMmsRetry.MediaRetryNotification_NOT_FOUND:
		return "NOT_FOUND"
	case waMmsRetry.MediaRetryNotification_DECRYPTION_ERROR:
		return "DECRYPTION_ERROR"
	default:
		return "GENERAL_ERROR"
	}
}
