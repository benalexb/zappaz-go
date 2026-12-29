package sessions

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/benalexb/zappaz-go/internal/db"
	"github.com/benalexb/zappaz-go/internal/db/dbq"
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/media"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Cleaner deletes session media and chat rows. The engine calls ClearSessionMessages on logout.
type Cleaner struct {
	Pool  *pgxpool.Pool
	Media config.MediaStorage
}

// NewCleaner builds the cleaner the engine and the session service share.
func NewCleaner(pool *pgxpool.Pool, store config.MediaStorage) *Cleaner {
	return &Cleaner{Pool: pool, Media: store}
}

// ClearSessionMessages removes messages and keeps the session row.
func (c *Cleaner) ClearSessionMessages(ctx context.Context, sessionID string) error {
	ids, err := c.cleanup(ctx, sessionID, false)
	if err != nil {
		return err
	}
	for _, id := range ids {
		events.PublishChat(events.ChatChange{SessionID: sessionID, ConversationID: id, MessagesPruned: true})
	}
	return nil
}

// DeleteSessionData removes the session row and everything that belongs to it.
func (c *Cleaner) DeleteSessionData(ctx context.Context, sessionID string) error {
	_, err := c.cleanup(ctx, sessionID, true)
	return err
}

func (c *Cleaner) cleanup(ctx context.Context, sessionID string, deleteSession bool) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
	defer cancel()
	var conversations []string
	err := db.InTx(ctx, c.Pool, func(q *dbq.Queries, tx pgx.Tx) error {
		if err := db.LockXact(ctx, tx, db.MediaSessionLockKey(sessionID)); err != nil {
			return err
		}
		names, err := storageNames(ctx, q, c.Media, sessionID)
		if err != nil {
			return err
		}
		prefix, err := sessionPrefix(sessionID)
		if err != nil {
			return err
		}
		// Storage IO stays inside the transaction, matching the TypeScript wipe:
		// a failure rolls the database back so a retry can finish the files.
		for _, name := range names {
			if err := media.DeletePrefix(ctx, c.Media, name, prefix); err != nil {
				return storageUnavailable(err)
			}
		}
		if err := db.LockXact(ctx, tx, db.SessionLockKey(sessionID)); err != nil {
			return err
		}
		if deleteSession {
			if err := q.DeleteWebhookLogsBySession(ctx, &sessionID); err != nil {
				return err
			}
			// An app that is connecting holds its code and then needs the session row, so the codes go first here too.
			if err := q.DeleteSessionOAuthCodes(ctx, sessionID); err != nil {
				return err
			}
			if err := q.DeleteWASession(ctx, sessionID); err != nil {
				return err
			}
			return q.DeleteConversationDeletions(ctx, sessionID)
		}
		ids, err := q.ListConversationIDs(ctx, sessionID)
		if err != nil {
			return err
		}
		conversations = ids
		if err := q.KeepMessageIDs(ctx, dbq.KeepMessageIDsParams{Now: clock.Now(), SessionID: sessionID}); err != nil {
			return err
		}
		if err := q.DeleteMessagesBySession(ctx, sessionID); err != nil {
			return err
		}
		// A handler of the ended login can have stored one after the engine cleared the device.
		if err := q.DeleteHistoryBatches(ctx, sessionID); err != nil {
			return err
		}
		if err := q.ResetConversations(ctx, dbq.ResetConversationsParams{Now: clock.Now(), SessionID: sessionID}); err != nil {
			return err
		}
		return q.DeleteConversationDeletions(ctx, sessionID)
	})
	if err != nil {
		return nil, err
	}
	return conversations, nil
}

func storageNames(ctx context.Context, q *dbq.Queries, store config.MediaStorage, sessionID string) ([]string, error) {
	configured, err := driverName(store.Driver)
	if err != nil {
		return nil, storageUnavailable(err)
	}
	seen := map[string]struct{}{configured: {}}
	mediaRows, err := q.ListMediaStorages(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	for _, name := range mediaRows {
		if name != nil && *name != "" {
			seen[*name] = struct{}{}
		}
	}
	receipts, err := q.ListDeletionStorages(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	for _, row := range receipts {
		for _, name := range row {
			if name != "" {
				seen[name] = struct{}{}
			}
		}
	}
	names := make([]string, 0, len(seen))
	for name := range seen {
		if name != "local" && name != "s3" {
			return nil, storageUnavailable(fmt.Errorf("unknown media storage %q", name))
		}
		names = append(names, name)
	}
	return names, nil
}

func driverName(driver string) (string, error) {
	switch driver {
	case "", "fs":
		return "local", nil
	case "s3":
		return "s3", nil
	default:
		return "", fmt.Errorf("unknown media driver %q", driver)
	}
}

func sessionPrefix(sessionID string) (string, error) {
	key, err := media.EncodeKey(sessionID, "conversation", "file")
	if err != nil {
		return "", err
	}
	part, _, _ := strings.Cut(key, "/")
	return part + "/", nil
}

func storageUnavailable(err error) error {
	app := apperr.New(http.StatusServiceUnavailable, apperr.CodeStorageUnavailable, "Could not remove all the media of the session. Try again.")
	app.Cause = err
	return app
}
