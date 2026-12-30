package app

import (
	"context"
	"strings"

	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/benalexb/zappaz-go/internal/httpapi"
	"github.com/benalexb/zappaz-go/internal/media"
	"github.com/benalexb/zappaz-go/internal/outbound"
	"github.com/benalexb/zappaz-go/internal/wa"
	"github.com/benalexb/zappaz-go/internal/waapi"
)

// mcpUploadLink is the result of create_media_upload. Source is what the send tools take.
type mcpUploadLink struct {
	UploadURL string `json:"uploadUrl"`
	Source    string `json:"source"`
	ExpiresAt string `json:"expiresAt"`
}

func (b *mcpBackend) CreateMediaUpload(_ context.Context, sessionID, kind string, size int64) (any, error) {
	link, err := b.uploads.Create(sessionID, kind, size)
	if err != nil {
		return nil, err
	}
	return mcpUploadLink{
		UploadURL: b.appURL + httpapi.UploadPath + link.Token,
		Source:    media.UploadSource + link.ID,
		ExpiresAt: link.ExpiresAt.UTC().Format("2006-01-02T15:04:05.000Z"),
	}, nil
}

// uploadType is the type to send an upload with. The upload was accepted for its kind, so this cannot refuse it.
func uploadType(kind string, file []byte, fileName string) string {
	mimeType, err := outbound.MediaType(file, fileName)
	if err != nil {
		return "application/octet-stream" // a document that neither its bytes nor its name tell
	}
	if kind == "audio" || kind == "video" {
		// The first bytes of an MP4 or WebM file do not tell a video from sound alone, so the prefix can be the other one.
		_, format, _ := strings.Cut(mimeType, "/")
		return kind + "/" + format
	}
	return mimeType
}

type mediaSend func(ctx context.Context, sessionID string, body map[string]any, sender waapi.Sender, sign chat.SignatureConfig, limits waapi.MediaLimits, decode waapi.DecodeFunc, up wa.MediaUploader) (*wa.SendResult, error)

// mcpSendMedia also takes the file of an upload. The upload is used up only when the message was sent.
func (b *mcpBackend) mcpSendMedia(ctx context.Context, sessionID, kind string, data map[string]any, sign chat.SignatureConfig, send mediaSend) (*wa.SendResult, error) {
	sent := false
	finish := func(bool) {}
	defer func() { finish(sent) }()
	decode := func(ctx context.Context, source, fileName string) ([]byte, string, error) {
		id, uploaded := strings.CutPrefix(source, media.UploadSource)
		if !uploaded {
			return outbound.DecodeMediaSource(ctx, source, fileName)
		}
		file, done, err := b.uploads.Take(sessionID, id, kind)
		if err != nil {
			return nil, "", err
		}
		finish = done
		return file, uploadType(kind, file, fileName), nil
	}
	limits := b.messages.Limits
	limits.AllowUpload = true
	result, err := send(ctx, sessionID, data, b.messages.Sender, sign, limits, decode, b.mcpUploader(sessionID))
	sent = err == nil
	return result, err
}
