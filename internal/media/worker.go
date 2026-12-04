package media

import (
	"context"
	"fmt"
	"log/slog"
	"sync/atomic"

	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/jackc/pgx/v5/pgxpool"
)

// pendingReceiptLimit keeps one minute tick short. The next tick takes the rest.
const pendingReceiptLimit = 50

// cleanupRunning blocks a second tick while the first batch is still working.
var cleanupRunning atomic.Bool

// CleanupPendingReceipts deletes files for the oldest receipts that are still pending.
// A call that arrives while one is running returns nil. The flag clears when the run ends, including on error.
func CleanupPendingReceipts(ctx context.Context, pool *pgxpool.Pool, store config.MediaStorage) error {
	if !cleanupRunning.CompareAndSwap(false, true) {
		return nil
	}
	defer cleanupRunning.Store(false)
	pending, err := pendingReceipts(ctx, pool)
	if err != nil {
		return cleanupWorkerFailed(err)
	}
	for _, item := range pending {
		// A false result is already logged. The receipt stays pending for the next tick.
		CleanupConversation(ctx, pool, store, item.sessionID, item.conversationID)
	}
	return nil
}

func cleanupWorkerFailed(err error) error {
	err = fmt.Errorf("list pending conversation deletions: %w", err)
	slog.Error("Conversation cleanup worker failed", "err", err)
	return err
}

type conversationReceipt struct {
	sessionID      string
	conversationID string
}

func pendingReceipts(ctx context.Context, pool *pgxpool.Pool) ([]conversationReceipt, error) {
	rows, err := pool.Query(ctx, `
		SELECT session_id, conversation_id
		FROM wa_conversation_deletions
		WHERE files_deleted_at IS NULL
		ORDER BY deleted_at ASC
		LIMIT $1`, pendingReceiptLimit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []conversationReceipt
	for rows.Next() {
		var item conversationReceipt
		if err := rows.Scan(&item.sessionID, &item.conversationID); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}
