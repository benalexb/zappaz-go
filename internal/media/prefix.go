package media

import (
	"context"
	"encoding/base64"
	"errors"
	"regexp"
	"strings"

	"github.com/benalexb/zappaz-go/internal/config"
)

var safeKey = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// EncodeKey is the object key for one media file. Dots and slashes are encoded so a session id cannot escape its prefix.
func EncodeKey(parts ...string) (string, error) {
	out := make([]string, len(parts))
	for i, part := range parts {
		if part == "" || len(part) > 1024 {
			return "", errors.New("invalid media identity")
		}
		if safeKey.MatchString(part) {
			out[i] = part
			continue
		}
		out[i] = "!" + base64.RawURLEncoding.EncodeToString([]byte(part))
	}
	return strings.Join(out, "/"), nil
}

// ConversationPrefix is the object prefix for one conversation, including the trailing slash.
func ConversationPrefix(sessionID, conversationID string) (string, error) {
	key, err := EncodeKey(sessionID, conversationID, "file")
	if err != nil {
		return "", err
	}
	head, rest, ok := strings.Cut(key, "/")
	if !ok {
		return "", errors.New("invalid media identity")
	}
	tail, _, ok := strings.Cut(rest, "/")
	if !ok {
		return "", errors.New("invalid media identity")
	}
	return head + "/" + tail + "/", nil
}

// ConfiguredName is the receipt storage name for a driver. An empty driver is the local disk.
func ConfiguredName(driver string) string {
	if driver == "" || driver == "fs" {
		return "local"
	}
	return "s3"
}

// DeletePrefix removes every object under prefix. prefix must end with a slash.
// name is "local" or "s3", which may differ from the active driver when a receipt names the other one.
func DeletePrefix(ctx context.Context, cfg config.MediaStorage, name, prefix string) error {
	store, err := New(cfg, name)
	if err != nil {
		return err
	}
	return store.DeletePrefix(ctx, prefix)
}
