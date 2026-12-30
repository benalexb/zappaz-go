package jobs

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/benalexb/zappaz-go/internal/auth"
	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/benalexb/zappaz-go/internal/media"
	"github.com/jackc/pgx/v5/pgxpool"
)

const webhookLogBatch int64 = 10000

func isoNow() string {
	return clock.Now().UTC().Format("2006-01-02T15:04:05.000Z")
}

// finish logs msg in the TypeScript words and returns nil.
// A canceled run returns ctx.Err() instead of that sentence.
func finish(ctx context.Context, err error, msg string, attrs ...any) error {
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	slog.Error(msg, append(append([]any{}, attrs...), "error", err)...)
	return nil
}

// RemoveMessages builds the hourly remove-messages job.
// A nil days skips the prune. Orphan files are reconciled either way. store may be nil.
func RemoveMessages(pool *pgxpool.Pool, days *int, store media.Storage) Job {
	return Job{
		Name:     "remove-messages",
		Schedule: Hourly(),
		Timeout:  50 * time.Minute,
		Run: func(ctx context.Context) error {
			if days != nil {
				cutoff := clock.Now().Add(-time.Duration(*days) * 24 * time.Hour)
				n, err := chat.New(pool).PruneMessages(ctx, cutoff, "")
				if err != nil {
					return finish(ctx, err, "Unknown error during periodical message clean up", "source", "removeMessages")
				}
				slog.Info(fmt.Sprintf("Periodical message clean up removed %d messages at %s", n, isoNow()))
			}
			if err := media.ReconcileOrphans(ctx, pool, store); err != nil {
				return finish(ctx, err, "Unknown error during periodical message clean up", "source", "removeMessages")
			}
			return nil
		},
	}
}

// RemoveWebhookLogs builds the hourly remove-webhook-logs job.
// The parent registers it only when retention days is set. No realtime event is published.
func RemoveWebhookLogs(pool *pgxpool.Pool, days int) Job {
	return Job{
		Name:     "remove-webhook-logs",
		Schedule: Hourly(),
		Timeout:  10 * time.Minute,
		Run: func(ctx context.Context) error {
			cutoff := clock.Now().Add(-time.Duration(days) * 24 * time.Hour)
			n, err := deleteWebhookLogs(ctx, pool, cutoff)
			if err != nil {
				return finish(ctx, err, "Unknown error during periodical webhook log clean up", "source", "removeWebhookLogs")
			}
			slog.Info(fmt.Sprintf("Periodical webhook log clean up removed %d logs at %s", n, isoNow()))
			return nil
		},
	}
}

// RemoveOAuth builds the hourly remove-oauth job. It deletes the app connections that ended by themselves.
func RemoveOAuth(pool *pgxpool.Pool) Job {
	return Job{
		Name:     "remove-oauth",
		Schedule: Hourly(),
		Timeout:  10 * time.Minute,
		Run: func(ctx context.Context) error {
			n, err := auth.PruneOAuth(ctx, pool)
			if err != nil {
				return finish(ctx, err, "Unknown error during periodical app connection clean up", "source", "removeOAuth")
			}
			if n > 0 {
				slog.Info(fmt.Sprintf("Periodical app connection clean up removed %d connections at %s", n, isoNow()))
			}
			return nil
		},
	}
}

// RemoveUploads builds the every-minute remove-uploads job. It deletes the files that an agent uploaded over MCP and did
// not send before their link expired.
func RemoveUploads(uploads *media.Uploads) Job {
	return Job{
		Name:     "remove-uploads",
		Schedule: Every(time.Minute),
		Timeout:  55 * time.Second,
		Run: func(context.Context) error {
			if n := uploads.RemoveExpired(); n > 0 {
				slog.Info(fmt.Sprintf("Removed %d expired uploads at %s", n, isoNow()))
			}
			return nil
		},
	}
}

func deleteWebhookLogs(ctx context.Context, pool *pgxpool.Pool, cutoff time.Time) (int64, error) {
	var total int64
	for {
		tag, err := pool.Exec(ctx, `
			DELETE FROM webhook_logs
			WHERE id IN (
				SELECT id FROM webhook_logs WHERE created_at <= $1 LIMIT $2
			)`, cutoff, webhookLogBatch)
		if err != nil {
			return total, fmt.Errorf("delete webhook logs: %w", err)
		}
		n := tag.RowsAffected()
		total += n
		if n < webhookLogBatch {
			return total, nil
		}
	}
}

// PictureRefresher loads one session's own profile picture.
// *wa.Engine implements it. A missing runtime returns "Session not found".
type PictureRefresher interface {
	RefreshProfilePicture(ctx context.Context, sessionID string) error
}

type pictureSession struct {
	id     string
	hasJID bool
}

// UpdateProfilePicture builds the hourly update-profile-picture job.
func UpdateProfilePicture(pool *pgxpool.Pool, pictures PictureRefresher) Job {
	return Job{
		Name:     "update-profile-picture",
		Schedule: Hourly(),
		Timeout:  10 * time.Minute,
		Run: func(ctx context.Context) error {
			sessions, err := listPictureSessions(ctx, pool)
			if err != nil {
				return finish(ctx, err, "Error during profile picture update", "source", "updateProfilePicture")
			}
			if len(sessions) == 0 {
				slog.Info(fmt.Sprintf("No sessions require profile picture update at %s", isoNow()))
				return nil
			}
			for _, session := range sessions {
				if !session.hasJID {
					continue
				}
				err := pictures.RefreshProfilePicture(ctx, session.id)
				if err == nil {
					continue
				}
				if ctx.Err() != nil {
					return ctx.Err()
				}
				slog.Error(fmt.Sprintf("Error updating profile picture for session %s", session.id),
					"sessionId", session.id, "source", "updateProfilePicture", "error", err)
			}
			return nil
		},
	}
}

func listPictureSessions(ctx context.Context, pool *pgxpool.Pool) ([]pictureSession, error) {
	rows, err := pool.Query(ctx, `
		SELECT id, (jid IS NOT NULL AND jid <> '')
		FROM wa_sessions
		WHERE status = 'open' AND archived = false AND enabled = true
		ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list open sessions: %w", err)
	}
	defer rows.Close()
	var sessions []pictureSession
	for rows.Next() {
		var row pictureSession
		if err := rows.Scan(&row.id, &row.hasJID); err != nil {
			return nil, fmt.Errorf("scan open session: %w", err)
		}
		sessions = append(sessions, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list open sessions: %w", err)
	}
	return sessions, nil
}

// RepairSessionStatus builds the every-minute check that the stored status of each session is the one of its connection.
// A server that does not run the sessions must not correct them, so run is skipped unless active.
func RepairSessionStatus(active func() bool, repair func(context.Context) error) Job {
	return Job{
		Name:     "repair-session-status",
		Schedule: Every(time.Minute),
		Timeout:  55 * time.Second,
		Run: func(ctx context.Context) error {
			if !active() {
				return nil
			}
			return repair(ctx)
		},
	}
}

// DeleteExpiredAuthSessions builds the hourly auth-session purge.
// The statement deletes by expiry. It does not read tokens, and the log does not contain them.
func DeleteExpiredAuthSessions(pool *pgxpool.Pool) Job {
	return Job{
		Name:     "delete-expired-auth-sessions",
		Schedule: Hourly(),
		Timeout:  time.Minute,
		Run: func(ctx context.Context) error {
			tag, err := pool.Exec(ctx, `DELETE FROM auth_sessions WHERE expires_at <= $1`, clock.Now())
			if err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				return fmt.Errorf("delete expired auth sessions: %w", err)
			}
			slog.Debug("Deleted expired auth sessions", "count", tag.RowsAffected())
			return nil
		},
	}
}

// ConversationMediaCleanup builds the every-minute receipt worker.
// CleanupPendingReceipts logs "Conversation cleanup worker failed" itself and keeps
// its own overlap flag, so this job returns that error without a second sentence.
func ConversationMediaCleanup(pool *pgxpool.Pool, cfg config.MediaStorage) Job {
	return Job{
		Name:       "conversation-media-cleanup",
		Schedule:   Every(time.Minute),
		RunAtStart: true,
		Timeout:    55 * time.Second,
		Run: func(ctx context.Context) error {
			err := media.CleanupPendingReceipts(ctx, pool, cfg)
			if err != nil {
				return loggedFailure{err}
			}
			return nil
		},
	}
}
