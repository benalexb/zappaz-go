package chat

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/benalexb/zappaz-go/internal/db"
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/media"
	"github.com/jackc/pgx/v5"
)

const isoMilli = "2006-01-02T15:04:05.000Z"

// ConversationDeletion is the receipt a conversation delete returns.
type ConversationDeletion struct {
	ConversationID string
	MediaCleanup   string
}

// DeleteConversation records a deletion receipt, removes the conversation and its files.
// A second call returns the existing receipt. A broadcast list or a channel is not found.
func (s *Store) DeleteConversation(ctx context.Context, sessionID, conversationID string, store config.MediaStorage) (ConversationDeletion, error) {
	var deletedAt time.Time
	err := media.WithConversationMediaLock(ctx, s.pool, sessionID, conversationID, func(ctx context.Context, tx pgx.Tx) error {
		if err := db.LockXact(ctx, tx, db.SessionLockKey(sessionID)); err != nil {
			return err
		}
		at, err := deleteConversation(ctx, tx, sessionID, conversationID, media.ConfiguredName(store.Driver))
		if err != nil {
			return err
		}
		deletedAt = at
		return nil
	})
	if err != nil {
		return ConversationDeletion{}, err
	}
	events.PublishChat(events.ChatChange{
		SessionID:      sessionID,
		ConversationID: conversationID,
		DeletedConversation: &events.DeletedConversation{
			ConversationID: conversationID,
			DeletedAt:      deletedAt.UTC().Format(isoMilli),
		},
	})
	cleanup := "pending"
	if media.CleanupConversation(ctx, s.pool, store, sessionID, conversationID) {
		cleanup = "complete"
	}
	return ConversationDeletion{ConversationID: conversationID, MediaCleanup: cleanup}, nil
}

func deleteConversation(ctx context.Context, tx pgx.Tx, sessionID, conversationID, configured string) (time.Time, error) {
	var existing time.Time
	err := tx.QueryRow(ctx, `
		SELECT deleted_at FROM wa_conversation_deletions
		WHERE session_id = $1 AND conversation_id = $2`, sessionID, conversationID).Scan(&existing)
	if err == nil {
		return existing, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, fmt.Errorf("load deletion receipt: %w", err)
	}
	var jid string
	var activity *time.Time
	err = tx.QueryRow(ctx, `
		SELECT jid, last_activity_at FROM wa_conversations c
		WHERE c.session_id = $1 AND c.id = $2 AND `+db.ListedChat, sessionID, conversationID).Scan(&jid, &activity)
	if errors.Is(err, pgx.ErrNoRows) {
		return time.Time{}, apperr.New(http.StatusNotFound, apperr.CodeConversationNotFound, "Conversation not found")
	}
	if err != nil {
		return time.Time{}, fmt.Errorf("load conversation: %w", err)
	}
	names, err := deletionStorages(ctx, tx, sessionID, conversationID, configured)
	if err != nil {
		return time.Time{}, err
	}
	deletedAt := clock.Now()
	historyBefore := deletedAt
	if activity != nil && activity.After(deletedAt) {
		historyBefore = *activity
	}
	var filesDeleted *time.Time
	if len(names) == 0 {
		filesDeleted = &deletedAt
	}
	if _, err := tx.Exec(ctx, `
		INSERT INTO wa_conversation_deletions
			(conversation_id, session_id, jid, deleted_at, history_before, storages, files_deleted_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7)`,
		conversationID, sessionID, jid, deletedAt, historyBefore, names, filesDeleted); err != nil {
		return time.Time{}, fmt.Errorf("insert deletion receipt: %w", err)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM wa_conversations WHERE id = $1`, conversationID); err != nil {
		return time.Time{}, fmt.Errorf("delete conversation: %w", err)
	}
	return deletedAt, nil
}

func deletionStorages(ctx context.Context, tx pgx.Tx, sessionID, conversationID, configured string) ([]string, error) {
	rows, err := tx.Query(ctx, `
		SELECT DISTINCT storage FROM wa_message_media
		WHERE session_id = $1 AND conversation_id = $2 AND storage IS NOT NULL
		ORDER BY storage`, sessionID, conversationID)
	if err != nil {
		return nil, fmt.Errorf("list media storage: %w", err)
	}
	defer rows.Close()
	seen := map[string]struct{}{}
	var names []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, fmt.Errorf("list media storage: %w", err)
		}
		if name == "" {
			continue
		}
		if _, ok := seen[name]; ok {
			continue
		}
		seen[name] = struct{}{}
		names = append(names, name)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list media storage: %w", err)
	}
	if configured != "" {
		if _, ok := seen[configured]; !ok {
			names = append(names, configured)
		}
	}
	if names == nil {
		names = []string{}
	}
	return names, nil
}
