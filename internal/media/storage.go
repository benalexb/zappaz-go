package media

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/benalexb/zappaz-go/internal/config"
)

// ErrNotExist is a missing object. Delete treats that case as success.
var ErrNotExist = errors.New("media object does not exist")

// errInvalidMediaIdentity is the TypeScript mediaStorageKey sentence.
// EncodeKey reports the same failure in lowercase and stays that way.
var errInvalidMediaIdentity = errors.New("Invalid media identity") //nolint:staticcheck // ST1005: TypeScript sentence.

// Object is one stored blob. The caller closes it.
type Object interface {
	io.ReadSeekCloser
	io.ReaderAt
}

// ObjectInfo is what Stat and List report. The driver does not keep a content type.
type ObjectInfo struct {
	Key     string
	Size    int64
	ModTime time.Time
}

// Storage is the disk driver ("local") or the S3 driver ("s3").
type Storage interface {
	Name() string
	Put(ctx context.Context, key string, r io.Reader, size int64, contentType string) error
	Stat(ctx context.Context, key string) (ObjectInfo, error)
	Open(ctx context.Context, key string) (Object, error)
	Delete(ctx context.Context, key string) error
	DeletePrefix(ctx context.Context, prefix string) error
	List(ctx context.Context, fn func(ObjectInfo) error) error
}

// New builds a driver even when persistence is disabled. Cleanup still has to delete old objects.
// An empty driver, "fs", and "local" are the disk. "s3" is S3. Anything else is refused.
func New(cfg config.MediaStorage, driver string) (Storage, error) {
	switch driver {
	case "", "fs", "local":
		return newFS(cfg)
	case "s3":
		return newS3(cfg)
	default:
		return nil, fmt.Errorf("unknown media storage driver %q", driver)
	}
}

var (
	activeOnce  sync.Once
	activeStore Storage
)

// Active is nil when persistence is off.
// The first enabled call builds the driver and later calls reuse it.
// A failed build is logged and kept as nil: there is no fallback driver.
func Active(cfg config.MediaStorage) Storage {
	if !cfg.Enabled {
		return nil
	}
	activeOnce.Do(func() { activeStore = openActive(cfg) })
	return activeStore
}

func openActive(cfg config.MediaStorage) Storage {
	store, err := New(cfg, cfg.Driver)
	if err != nil {
		slog.Error("media storage unavailable", "err", err)
		return nil
	}
	return store
}

// StorageKey is the object key for one WhatsApp message id.
// EncodeKey's lowercase failure is replaced with the TypeScript sentence.
func StorageKey(sessionID, conversationID, waMessageID string) (string, error) {
	key, err := EncodeKey(sessionID, conversationID, waMessageID)
	if err != nil {
		return "", errInvalidMediaIdentity
	}
	return key, nil
}

// SessionPrefix is the first encoded segment plus a slash, the prefix session cleanup deletes.
func SessionPrefix(sessionID string) (string, error) {
	encoded, err := EncodeKey(sessionID)
	if err != nil {
		return "", errInvalidMediaIdentity
	}
	return encoded + "/", nil
}

// A trailing slash stops a prefix delete from also matching a sibling key.
func validPrefix(prefix string) error {
	if !strings.HasSuffix(prefix, "/") {
		return errors.New("media prefix must end with /")
	}
	return nil
}
