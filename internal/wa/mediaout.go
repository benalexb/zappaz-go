package wa

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"log/slog"
	"math"
	"net/http"
	"regexp"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/limits"
	"github.com/benalexb/zappaz-go/internal/media"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"golang.org/x/image/draw"
	"golang.org/x/sync/errgroup"
	"google.golang.org/protobuf/proto"

	_ "golang.org/x/image/webp"
	_ "image/gif"
	_ "image/png"
)

const maxImagePixels = 25_000_000

// uploadURL matches a media URL inside an upload error. The log keeps the failure and drops the URL.
var uploadURL = regexp.MustCompile(`(?i)https?://\S+`)

// MediaUploader sends plaintext bytes to WhatsApp.
// *whatsmeow.Client implements it. Tests pass a fake so no live client is required.
type MediaUploader interface {
	Upload(ctx context.Context, data []byte, mediaType whatsmeow.MediaType) (whatsmeow.UploadResponse, error)
}

// MediaInput is one outbound image, video, audio file, or document.
type MediaInput struct {
	Kind        string
	Data        []byte
	Mimetype    string
	Caption     string
	Mentions    []string // JIDs
	FileName    string
	GifPlayback bool
	PTT         bool
}

type mediaMeta struct {
	thumb      []byte
	width      uint32
	height     uint32
	hasSize    bool
	seconds    uint32
	hasSeconds bool
}

type carried struct {
	url, direct, mime *string
	length            *uint64
	stamp             *int64
	key, encSHA, sha  []byte
}

// BuildMedia uploads plaintext and builds the WhatsApp media message.
// Thumbnail and duration failures are logged and do not fail the send.
func BuildMedia(ctx context.Context, up MediaUploader, in MediaInput) (*waE2E.Message, error) {
	kind, err := whatsType(in.Kind)
	if err != nil {
		return nil, err
	}
	var uploaded whatsmeow.UploadResponse
	var meta mediaMeta
	g, gctx := errgroup.WithContext(ctx)
	g.Go(func() error {
		resp, err := up.Upload(gctx, in.Data, kind)
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
				return err
			}
			return uploadFailed(err)
		}
		uploaded = resp
		return nil
	})
	if in.Kind == "image" || in.Kind == "video" || in.Kind == "audio" {
		g.Go(func() error {
			got, err := collectMeta(gctx, in)
			if err != nil {
				if !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
					slog.Warn("Failed to obtain media metadata", "err", err)
				}
				return nil
			}
			meta = got
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return nil, err
	}
	return assemble(in, uploaded, meta), nil
}

func uploadFailed(err error) error {
	slog.Error("Media upload failed", "err", uploadURL.ReplaceAllString(err.Error(), "[redacted]"))
	app := apperr.New(http.StatusInternalServerError, apperr.CodeInternalServerError, "Internal server error")
	app.Cause = err
	return app
}

func collectMeta(ctx context.Context, in MediaInput) (mediaMeta, error) {
	release, ok := limits.TryMedia()
	if !ok {
		return mediaMeta{}, nil
	}
	defer release()
	switch in.Kind {
	case "image":
		return imageMeta(in.Data)
	case "video":
		thumb, err := media.VideoThumb(ctx, in.Data)
		if err != nil {
			return mediaMeta{}, err
		}
		return mediaMeta{thumb: thumb}, nil
	case "audio":
		seconds, err := media.AudioSeconds(ctx, in.Data)
		if err != nil {
			return mediaMeta{}, err
		}
		return mediaMeta{seconds: seconds, hasSeconds: true}, nil
	default:
		return mediaMeta{}, nil
	}
}

func imageMeta(data []byte) (mediaMeta, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return mediaMeta{}, fmt.Errorf("image config: %w", err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > math.MaxUint32 || cfg.Height > math.MaxUint32 {
		return mediaMeta{}, errors.New("image dimensions are unusable")
	}
	meta := mediaMeta{width: uint32(cfg.Width), height: uint32(cfg.Height), hasSize: true}
	// Skip the full decode when the pixel count is over the limit. Dimensions still travel with the message.
	if cfg.Width > maxImagePixels || cfg.Height > maxImagePixels/cfg.Width {
		return meta, nil
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return mediaMeta{}, fmt.Errorf("image decode: %w", err)
	}
	thumb, err := jpegThumb(src, cfg.Width, cfg.Height)
	if err != nil {
		return mediaMeta{}, err
	}
	meta.thumb = thumb
	return meta, nil
}

func jpegThumb(src image.Image, width, height int) ([]byte, error) {
	const dstW = 32
	dstH := int(math.Round(float64(height) * float64(dstW) / float64(width)))
	if dstH < 1 {
		dstH = 1
	}
	dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	draw.ApproxBiLinear.Scale(dst, dst.Bounds(), src, src.Bounds(), draw.Src, nil)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 50}); err != nil {
		return nil, fmt.Errorf("jpeg thumbnail: %w", err)
	}
	return buf.Bytes(), nil
}

func assemble(in MediaInput, up whatsmeow.UploadResponse, meta mediaMeta) *waE2E.Message {
	base := carry(up, in.Mimetype)
	caption := optionalCaption(in.Kind, in.Caption)
	mentions := MentionContext(in.Mentions)
	switch in.Kind {
	case "image":
		msg := &waE2E.ImageMessage{
			URL: base.url, DirectPath: base.direct, Mimetype: base.mime,
			MediaKey: base.key, FileEncSHA256: base.encSHA, FileSHA256: base.sha,
			FileLength: base.length, MediaKeyTimestamp: base.stamp, Caption: caption,
			ContextInfo: mentions,
		}
		if meta.hasSize {
			msg.Width = proto.Uint32(meta.width)
			msg.Height = proto.Uint32(meta.height)
		}
		if len(meta.thumb) > 0 {
			msg.JPEGThumbnail = meta.thumb
		}
		return &waE2E.Message{ImageMessage: msg}
	case "video":
		msg := &waE2E.VideoMessage{
			URL: base.url, DirectPath: base.direct, Mimetype: base.mime,
			MediaKey: base.key, FileEncSHA256: base.encSHA, FileSHA256: base.sha,
			FileLength: base.length, MediaKeyTimestamp: base.stamp, Caption: caption,
			ContextInfo: mentions,
			GifPlayback: proto.Bool(in.GifPlayback),
		}
		if len(meta.thumb) > 0 {
			msg.JPEGThumbnail = meta.thumb
		}
		return &waE2E.Message{VideoMessage: msg}
	case "audio":
		msg := &waE2E.AudioMessage{
			URL: base.url, DirectPath: base.direct, Mimetype: base.mime,
			MediaKey: base.key, FileEncSHA256: base.encSHA, FileSHA256: base.sha,
			FileLength: base.length, MediaKeyTimestamp: base.stamp,
			ContextInfo: mentions, PTT: proto.Bool(in.PTT),
		}
		if meta.hasSeconds {
			msg.Seconds = proto.Uint32(meta.seconds)
		}
		return &waE2E.Message{AudioMessage: msg}
	default:
		return &waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{
			URL: base.url, DirectPath: base.direct, Mimetype: base.mime,
			MediaKey: base.key, FileEncSHA256: base.encSHA, FileSHA256: base.sha,
			FileLength: base.length, MediaKeyTimestamp: base.stamp, Caption: caption,
			ContextInfo: mentions,
			FileName:    proto.String(in.FileName),
		}}
	}
}

func carry(up whatsmeow.UploadResponse, mime string) carried {
	return carried{
		url:    proto.String(up.URL),
		direct: proto.String(up.DirectPath),
		mime:   proto.String(mime),
		length: proto.Uint64(up.FileLength),
		stamp:  proto.Int64(clock.Now().Unix()),
		key:    up.MediaKey,
		encSHA: up.FileEncSHA256,
		sha:    up.FileSHA256,
	}
}

func optionalCaption(kind, caption string) *string {
	if kind == "audio" || caption == "" {
		return nil
	}
	return proto.String(caption)
}

func whatsType(kind string) (whatsmeow.MediaType, error) {
	switch kind {
	case "image":
		return whatsmeow.MediaImage, nil
	case "video":
		return whatsmeow.MediaVideo, nil
	case "audio":
		return whatsmeow.MediaAudio, nil
	case "document":
		return whatsmeow.MediaDocument, nil
	default:
		return "", fmt.Errorf("unsupported media kind %q", kind)
	}
}
