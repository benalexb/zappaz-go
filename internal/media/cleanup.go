package media

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// CleanupConversation deletes files named by a conversation receipt.
// A missing receipt or one that already finished returns true.
// A failure leaves files_deleted_at empty so the retry job can run, and returns false.
func CleanupConversation(ctx context.Context, pool *pgxpool.Pool, store config.MediaStorage, sessionID, conversationID string) bool {
	err := WithConversationMediaLock(ctx, pool, sessionID, conversationID, func(ctx context.Context, tx pgx.Tx) error {
		var storages []string
		var finished *time.Time
		err := tx.QueryRow(ctx, `
			SELECT storages, files_deleted_at
			FROM wa_conversation_deletions
			WHERE session_id = $1 AND conversation_id = $2`, sessionID, conversationID).Scan(&storages, &finished)
		if errors.Is(err, pgx.ErrNoRows) || finished != nil {
			return nil
		}
		if err != nil {
			return fmt.Errorf("load deletion receipt: %w", err)
		}
		prefix, err := ConversationPrefix(sessionID, conversationID)
		if err != nil {
			return err
		}
		for _, name := range storages {
			if name != "local" && name != "s3" {
				return errors.New("unknown media storage configuration")
			}
			if err := DeletePrefix(ctx, store, name, prefix); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(ctx, `
			UPDATE wa_conversation_deletions SET files_deleted_at = $2 WHERE conversation_id = $1`,
			conversationID, clock.Now()); err != nil {
			return fmt.Errorf("mark files deleted: %w", err)
		}
		return nil
	})
	if err != nil {
		slog.Error("Conversation media cleanup pending; durable job will retry", "err", err, "sessionId", sessionID, "conversationId", conversationID)
		return false
	}
	return true
}
