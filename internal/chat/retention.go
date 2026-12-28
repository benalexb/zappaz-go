package chat

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/jackc/pgx/v5"
)

// PruneMessages deletes messages created at or before cutoff and fixes each affected
// conversation. An empty onlySessionID covers every session. The count is messages
// deleted in the sessions that committed. Events go out after each commit.
func (s *Store) PruneMessages(ctx context.Context, cutoff time.Time, onlySessionID string) (int64, error) {
	sessions, err := s.pruneSessionIDs(ctx, cutoff, onlySessionID)
	if err != nil {
		return 0, err
	}
	var total int64
	for _, sessionID := range sessions {
		n, conversations, err := s.pruneSession(ctx, sessionID, cutoff)
		if err != nil {
			return total, fmt.Errorf("prune session %s: %w", sessionID, err)
		}
		total += n
		// After commit. A rollback must not tell clients the messages are gone.
		for _, conversationID := range conversations {
			events.PublishChat(events.ChatChange{
				SessionID:      sessionID,
				ConversationID: conversationID,
				MessagesPruned: true,
			})
		}
	}
	return total, nil
}

func (s *Store) pruneSessionIDs(ctx context.Context, cutoff time.Time, onlySessionID string) ([]string, error) {
	const all = `
		SELECT session_id FROM wa_messages WHERE created_at <= $1
		UNION SELECT session_id FROM wa_message_ids WHERE cleared_at <= $1 ORDER BY session_id`
	const one = `
		SELECT session_id FROM wa_messages WHERE created_at <= $1 AND session_id = $2
		UNION SELECT session_id FROM wa_message_ids WHERE cleared_at <= $1 AND session_id = $2 ORDER BY session_id`
	var (
		rows pgx.Rows
		err  error
	)
	if onlySessionID == "" {
		rows, err = s.pool.Query(ctx, all, cutoff)
	} else {
		rows, err = s.pool.Query(ctx, one, cutoff, onlySessionID)
	}
	if err != nil {
		return nil, fmt.Errorf("list prune sessions: %w", err)
	}
	return scanIDs(rows)
}

func (s *Store) pruneSession(ctx context.Context, sessionID string, cutoff time.Time) (int64, []string, error) {
	var deleted int64
	var conversations []string
	err := s.tx(ctx, sessionID, func(ctx context.Context, tx pgx.Tx) error {
		// The ids that a logout kept, in case the messages come back.
		if _, err := tx.Exec(ctx, `DELETE FROM wa_message_ids WHERE session_id = $1 AND cleared_at <= $2`, sessionID, cutoff); err != nil {
			return fmt.Errorf("delete message ids: %w", err)
		}
		ids, err := affectedConversations(ctx, tx, sessionID, cutoff)
		if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `
			DELETE FROM wa_messages
			WHERE session_id = $1 AND created_at <= $2`, sessionID, cutoff)
		if err != nil {
			return fmt.Errorf("delete messages: %w", err)
		}
		for _, id := range ids {
			if err := recomputePrunedConversation(ctx, tx, sessionID, id); err != nil {
				return err
			}
		}
		deleted = tag.RowsAffected()
		conversations = ids
		return nil
	})
	if err != nil {
		return 0, nil, err
	}
	return deleted, conversations, nil
}

func affectedConversations(ctx context.Context, tx pgx.Tx, sessionID string, cutoff time.Time) ([]string, error) {
	rows, err := tx.Query(ctx, `
		SELECT DISTINCT conversation_id FROM wa_messages
		WHERE session_id = $1 AND created_at <= $2
		ORDER BY conversation_id`, sessionID, cutoff)
	if err != nil {
		return nil, fmt.Errorf("list pruned conversations: %w", err)
	}
	return scanIDs(rows)
}

func scanIDs(rows pgx.Rows) ([]string, error) {
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, fmt.Errorf("scan id: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list ids: %w", err)
	}
	return ids, nil
}

func recomputePrunedConversation(ctx context.Context, tx pgx.Tx, sessionID, conversationID string) error {
	var latestID *string
	var latestAt *time.Time
	var id string
	var at time.Time
	err := tx.QueryRow(ctx, `
		SELECT id, order_at FROM wa_messages
		WHERE session_id = $1 AND conversation_id = $2
		ORDER BY order_at DESC, id DESC
		LIMIT 1`, sessionID, conversationID).Scan(&id, &at)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("load newest message: %w", err)
	}
	if err == nil {
		latestID = &id
		latestAt = &at
	}
	var readID *string
	var readAt *time.Time
	err = tx.QueryRow(ctx, `
		SELECT last_read_message_id, last_read_order_at
		FROM wa_conversations
		WHERE session_id = $1 AND id = $2`, sessionID, conversationID).Scan(&readID, &readAt)
	if err != nil {
		return fmt.Errorf("load conversation: %w", err)
	}
	var unread int
	if readAt != nil {
		marker := ""
		if readID != nil {
			marker = *readID
		}
		unread, err = countUnreadAfter(ctx, tx, sessionID, conversationID, *readAt, marker)
	} else {
		unread, err = countLiveInbound(ctx, tx, sessionID, conversationID)
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE wa_conversations
		SET last_message_id = $3, last_activity_at = $4, unread_count = $5,
		    revision = revision + 1, updated_at = $6
		WHERE session_id = $1 AND id = $2`,
		sessionID, conversationID, latestID, latestAt, unread, clock.Now()); err != nil {
		return fmt.Errorf("recompute conversation: %w", err)
	}
	return nil
}

// countLiveInbound is the countUnreadAfter rule with no read marker:
// inbound messages that were received live.
func countLiveInbound(ctx context.Context, tx pgx.Tx, sessionID, conversationID string) (int, error) {
	var unread int
	err := tx.QueryRow(ctx, `
		SELECT count(*) FROM wa_messages
		WHERE session_id = $1 AND conversation_id = $2 AND from_me = false
		  AND content->>'liveReceived' = 'true'`,
		sessionID, conversationID).Scan(&unread)
	if err != nil {
		return 0, fmt.Errorf("count unread: %w", err)
	}
	return unread, nil
}
