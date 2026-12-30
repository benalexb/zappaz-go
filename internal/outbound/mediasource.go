package outbound

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/benalexb/zappaz-go/internal/media"
	"github.com/gabriel-vasile/mimetype"
)

const (
	msgInvalidSource = "Invalid media source, must be a URL or base64 string"
	msgUnknownMIME   = "Could not determine mimetype from the provided source"
	msgFetch404      = "Could not fetch file from URL"
	octetStream      = "application/octet-stream"
	sniffBytes       = 3072
)

var mediaURLInText = regexp.MustCompile(`(?i)https?://[^\s<>"']+`)

// DecodeMediaSource loads a URL or base64 payload using the production client and config size limits.
func DecodeMediaSource(ctx context.Context, source, fileName string) ([]byte, string, error) {
	maxBytes, maxMB, err := configuredMediaLimit()
	if err != nil {
		return nil, "", err
	}
	return defaultClient().DecodeMediaSource(ctx, source, fileName, maxBytes, maxMB)
}

// DecodeMediaSource loads source. maxBytes is MediaMaxFileSizeBytes and maxMB is the number printed in the 413 message.
func (c *Client) DecodeMediaSource(ctx context.Context, source, fileName string, maxBytes int64, maxMB int) ([]byte, string, error) {
	if isHTTPURL(source) {
		return c.fetchMedia(ctx, source, fileName, maxBytes, maxMB)
	}
	payload := decodeDataPrefix.ReplaceAllString(source, "")
	size, ok := base64PayloadSize(payload)
	if !ok {
		return nil, "", apperr.BadRequest(msgInvalidSource)
	}
	if size > maxBytes {
		return nil, "", fileTooLarge(maxMB)
	}
	data, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return nil, "", apperr.BadRequest(msgInvalidSource)
	}
	if int64(len(data)) > maxBytes {
		return nil, "", fileTooLarge(maxMB)
	}
	mediaType, err := MediaType(data, fileName)
	if err != nil {
		return nil, "", err
	}
	return data, mediaType, nil
}

// MediaType tells the type of a file by its bytes, or by the extension of fileName when the bytes do not tell.
func MediaType(data []byte, fileName string) (string, error) {
	mediaType, found := mimeFromBytes(data, fileName)
	if !found {
		return "", apperr.BadRequest(msgUnknownMIME)
	}
	return mediaType, nil
}

func configuredMediaLimit() (int64, int, error) {
	cfg, err := config.Load()
	if err != nil {
		return 0, 0, fmt.Errorf("media size limit: %w", err)
	}
	return cfg.MediaMaxFileSizeBytes, cfg.MediaMaxFileSizeMB, nil
}

func fileTooLarge(mb int) error {
	return apperr.New(http.StatusRequestEntityTooLarge, apperr.CodePayloadTooLarge, fmt.Sprintf("File exceeds %d MiB", mb))
}

func isHTTPURL(raw string) bool {
	lower := strings.ToLower(raw)
	if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	return scheme == "http" || scheme == "https"
}

func (c *Client) fetchMedia(ctx context.Context, raw, fileName string, maxBytes int64, maxMB int) ([]byte, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		warnMedia(0, err)
		return nil, "", apperr.BadRequest(msgUnknownMIME)
	}
	resp, err := c.Do(ctx, req, maxBytes)
	if resp != nil && resp.Status == http.StatusNotFound {
		return nil, "", apperr.BadRequest(msgFetch404)
	}
	if errors.Is(err, ErrBodyTooLarge) {
		return nil, "", fileTooLarge(maxMB)
	}
	if err != nil || resp == nil || resp.Status < 200 || resp.Status >= 300 {
		status := 0
		if resp != nil {
			status = resp.Status
		}
		warnMedia(status, err)
		return nil, "", apperr.BadRequest(msgUnknownMIME)
	}
	mediaType, found := mimeFromHeader(resp.Header.Get("Content-Type"))
	if !found {
		mediaType, found = mimeFromBytes(resp.Body, fileName)
	}
	if !found {
		return nil, "", apperr.BadRequest(msgUnknownMIME)
	}
	return resp.Body, mediaType, nil
}

func warnMedia(status int, err error) {
	if err != nil {
		slog.Warn("Error fetching file from URL", "source", "getMimeTypeFromUrl", "err", mediaURLInText.ReplaceAllString(err.Error(), "[media URL]"))
		return
	}
	slog.Warn("Error fetching file from URL", "source", "getMimeTypeFromUrl", "status", status)
}

func mimeFromHeader(header string) (string, bool) {
	if strings.TrimSpace(header) == "" {
		return "", false
	}
	mediaType, params, err := mime.ParseMediaType(header)
	if err != nil || mediaType == "" || strings.EqualFold(mediaType, octetStream) {
		return "", false
	}
	mediaType = strings.ToLower(mediaType)
	// Voice notes are only rendered when the codecs parameter survives.
	if strings.HasPrefix(mediaType, "audio/") {
		if codecs := params["codecs"]; codecs != "" {
			return mediaType + "; codecs=" + codecs, true
		}
	}
	return mediaType, true
}

func mimeFromBytes(data []byte, fileName string) (string, bool) {
	sniffed := sniff(data)
	if isOpus(data) {
		// WhatsApp shows a voice note only with the codec in its type.
		return "audio/ogg; codecs=opus", true
	}
	if sniffed != "" && sniffed != octetStream {
		return sniffed, true
	}
	if ext := media.TypeForExtension(fileName); ext != "" {
		return ext, true
	}
	return "", false
}

// isOpus looks for the header packet of Opus in the first page of an Ogg file. The page header is 27 bytes and one more
// for its only packet (RFC 7845, section 5.1).
func isOpus(data []byte) bool {
	return len(data) > 36 && string(data[:4]) == "OggS" && string(data[28:36]) == "OpusHead"
}

func sniff(data []byte) string {
	head := data
	if len(head) > sniffBytes {
		head = head[:sniffBytes]
	}
	detected := mimetype.Detect(head)
	if detected == nil {
		return octetStream
	}
	mediaType, _, err := mime.ParseMediaType(detected.String())
	if err != nil || mediaType == "" {
		return octetStream
	}
	return strings.ToLower(mediaType)
}
