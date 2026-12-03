package media

import (
	"context"
	"encoding/base64"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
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
func DeletePrefix(ctx context.Context, store config.MediaStorage, name, prefix string) error {
	switch name {
	case "local":
		return deleteLocal(store.Path, prefix)
	case "s3":
		return deleteS3(ctx, store, prefix)
	default:
		return errors.New("unknown media storage configuration")
	}
}

func deleteLocal(root, prefix string) error {
	if root == "" {
		return errors.New("media storage path is empty")
	}
	root = filepath.Clean(root)
	rel := filepath.FromSlash(strings.Trim(prefix, "/"))
	target := filepath.Clean(filepath.Join(root, rel))
	if target != root && !strings.HasPrefix(target, root+string(os.PathSeparator)) {
		return errors.New("media prefix escapes storage root")
	}
	if err := os.RemoveAll(target); err != nil {
		return err
	}
	return nil
}

func deleteS3(ctx context.Context, store config.MediaStorage, prefix string) error {
	if store.Bucket == "" || store.AccessKeyID == "" || store.SecretAccessKey == "" {
		return errors.New("s3 storage is not configured")
	}
	host := store.Endpoint
	secure := true
	if host != "" {
		if u, err := url.Parse(host); err == nil && u.Host != "" {
			host = u.Host
			secure = u.Scheme != "http"
		}
	}
	lookup := minio.BucketLookupAuto
	if store.ForcePathStyle {
		lookup = minio.BucketLookupPath
	}
	client, err := minio.New(host, &minio.Options{
		Creds:        credentials.NewStaticV4(store.AccessKeyID, store.SecretAccessKey, ""),
		Secure:       secure,
		Region:       store.Region,
		BucketLookup: lookup,
	})
	if err != nil {
		return err
	}
	for object := range client.ListObjects(ctx, store.Bucket, minio.ListObjectsOptions{Prefix: prefix, Recursive: true}) {
		if object.Err != nil {
			return object.Err
		}
		if err := client.RemoveObject(ctx, store.Bucket, object.Key, minio.RemoveObjectOptions{}); err != nil {
			return err
		}
	}
	return nil
}
