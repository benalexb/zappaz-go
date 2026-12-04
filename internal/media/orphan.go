package media

import (
	"context"
	"encoding/base64"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ReconcileOrphans deletes stored objects that no live message owns.
// A nil store means persistence is off.
func ReconcileOrphans(ctx context.Context, pool *pgxpool.Pool, store Storage) error {
	if store == nil {
		return nil
	}
	return store.List(ctx, func(info ObjectInfo) error {
		sessionID, conversationID, messageID, ok := storageIdentity(info.Key)
		if !ok {
			return nil
		}
		// Younger than a day can be an upload whose row is not committed yet.
		if info.ModTime.After(clock.Now().Add(-24 * time.Hour)) {
			return nil
		}
		live, err := mediaMessageLive(ctx, pool, sessionID, conversationID, messageID)
		// A lookup failure must not delete the object. The caller retries the inventory.
		if err != nil {
			return err
		}
		if live {
			return nil
		}
		// Leave the object. The next inventory tries again. The key is not logged.
		if err := store.Delete(ctx, info.Key); err != nil {
			slog.Error("Media orphan cleanup failed; inventory will retry", "err", err)
		}
		return nil
	})
}

// storageIdentity accepts a key this process would write.
// Wrong shape, corrupt base64, or a re-encode that differs is a foreign file.
func storageIdentity(key string) (sessionID, conversationID, messageID string, ok bool) {
	parts := strings.Split(key, "/")
	if len(parts) != 3 {
		return "", "", "", false
	}
	var decoded [3]string
	for i, part := range parts {
		value, valid := decodeKeyPart(part)
		if !valid {
			return "", "", "", false
		}
		decoded[i] = value
	}
	// Decoding can succeed for a key StorageKey would have written differently.
	again, err := StorageKey(decoded[0], decoded[1], decoded[2])
	if err != nil || again != key {
		return "", "", "", false
	}
	return decoded[0], decoded[1], decoded[2], true
}

// A leading '!' is RawURLEncoding. A corrupt payload is not our key.
func decodeKeyPart(part string) (string, bool) {
	if !strings.HasPrefix(part, "!") {
		return part, true
	}
	raw, err := base64.RawURLEncoding.DecodeString(part[1:])
	if err != nil {
		return "", false
	}
	return string(raw), true
}

func mediaMessageLive(ctx context.Context, pool *pgxpool.Pool, sessionID, conversationID, messageID string) (bool, error) {
	var live bool
	err := pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM wa_messages
			WHERE session_id = $1 AND conversation_id = $2 AND message_id = $3 AND deleted_at IS NULL
		)`, sessionID, conversationID, messageID).Scan(&live)
	if err != nil {
		return false, fmt.Errorf("check live media message: %w", err)
	}
	return live, nil
}
