package media

import (
	"context"
	"time"

	"github.com/benalexb/zappaz-go/internal/db"
	"github.com/benalexb/zappaz-go/internal/db/dbq"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// WithConversationMediaLock holds the shared session media lock and the exclusive
// conversation lock for at most 90 seconds. Storage IO belongs inside fn, but not an upload, which can take longer.
// The session ingestion lock is not taken here.
func WithConversationMediaLock(ctx context.Context, pool *pgxpool.Pool, sessionID, conversationID string, fn func(context.Context, pgx.Tx) error) error {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	return db.InTx(ctx, pool, func(_ *dbq.Queries, tx pgx.Tx) error {
		if err := db.LockXactShared(ctx, tx, db.MediaSessionLockKey(sessionID)); err != nil {
			return err
		}
		if err := db.LockXact(ctx, tx, db.MediaLockKey(sessionID, conversationID)); err != nil {
			return err
		}
		return fn(ctx, tx)
	})
}
