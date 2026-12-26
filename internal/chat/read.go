package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/db"
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"github.com/jackc/pgx/v5"
)

// RawMessage is a stored envelope plus the row that holds it.
type RawMessage struct {
	Envelope       *normalize.Envelope
	ID             string
	ConversationID string
	MessageID      string
}

// FindRawMessage loads up to two rows with the WhatsApp id. A second match is
// AMBIGUOUS_MESSAGE_ID. No match returns nil.
func (s *Store) FindRawMessage(ctx context.Context, sessionID, waID, chatJID string) (*RawMessage, error) {
	if waID == "" {
		return nil, nil
	}
	a := &sqlArgs{}
	where := "m.session_id = " + a.add(sessionID) + " AND m.message_id = " + a.add(waID)
	if chatJID != "" {
		clause, err := identityClause(a, chatJID)
		if err != nil {
			return nil, err
		}
		where += " AND " + clause
	}
	rows, err := s.pool.Query(ctx, `
		SELECT m.id, m.conversation_id, m.message_id, m.raw_content
		FROM wa_messages m
		JOIN wa_conversations c ON c.session_id = m.session_id AND c.id = m.conversation_id
		LEFT JOIN wa_contacts ct ON ct.session_id = c.session_id AND ct.id = c.contact_id
		WHERE `+where+` LIMIT 2`, a.values...)
	if err != nil {
		return nil, fmt.Errorf("find message: %w", err)
	}
	defer rows.Close()
	var found []rawRow
	for rows.Next() {
		var row rawRow
		if err := rows.Scan(&row.id, &row.conversationID, &row.messageID, &row.raw); err != nil {
			return nil, fmt.Errorf("find message: %w", err)
		}
		found = append(found, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("find message: %w", err)
	}
	if len(found) > 1 {
		return nil, apperr.New(http.StatusConflict, apperr.CodeAmbiguousMessageID, "AMBIGUOUS_MESSAGE_ID: specify the conversation")
	}
	if len(found) == 0 {
		return nil, nil
	}
	env, err := normalize.DecodeRaw(found[0].raw)
	if err != nil {
		return nil, err
	}
	return &RawMessage{
		Envelope: env, ID: found[0].id, ConversationID: found[0].conversationID, MessageID: found[0].messageID,
	}, nil
}

// ReadConversation moves the read marker to a message and recounts unread.
// A marker that is already at or after the message is left in place.
func (s *Store) ReadConversation(ctx context.Context, sessionID, conversationID, messageID string) error {
	err := s.tx(ctx, sessionID, func(ctx context.Context, tx pgx.Tx) error {
		marker, err := loadReadMarker(ctx, tx, sessionID, conversationID)
		if err != nil {
			return err
		}
		if marker == nil {
			return apperr.New(http.StatusNotFound, apperr.CodeMessageNotFound, "Message not found")
		}
		message, err := loadReadMessage(ctx, tx, sessionID, conversationID, messageID)
		if err != nil {
			return err
		}
		if message == nil {
			return apperr.New(http.StatusNotFound, apperr.CodeMessageNotFound, "Message not found")
		}
		if !message.after(marker) {
			return nil
		}
		unread, err := countUnreadAfter(ctx, tx, sessionID, conversationID, message.orderAt, message.id)
		if err != nil {
			return err
		}
		if err := setReadMarker(ctx, tx, conversationID, &message.id, &message.orderAt, unread); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return err
	}
	events.PublishChat(events.ChatChange{SessionID: sessionID, ConversationID: conversationID})
	return nil
}

// SetReadState marks a conversation read or unread. Read receipts are not sent.
func (s *Store) SetReadState(ctx context.Context, sessionID, conversationID string, read bool) error {
	err := s.tx(ctx, sessionID, func(ctx context.Context, tx pgx.Tx) error {
		marker, err := loadReadMarker(ctx, tx, sessionID, conversationID)
		if err != nil {
			return err
		}
		if marker == nil {
			return apperr.New(http.StatusNotFound, apperr.CodeConversationNotFound, "Conversation not found")
		}
		latest, err := loadLatestMessage(ctx, tx, sessionID, conversationID)
		if err != nil {
			return err
		}
		if latest == nil {
			return apperr.New(http.StatusNotFound, apperr.CodeConversationEmpty, "The conversation has no messages")
		}
		if read {
			return setReadMarker(ctx, tx, conversationID, &latest.id, &latest.orderAt, 0)
		}
		_, err = tx.Exec(ctx, `
			UPDATE wa_conversations
			SET unread_count = GREATEST(1, unread_count), last_read_message_id = NULL, last_read_order_at = NULL,
			    revision = revision + 1, updated_at = $2
			WHERE id = $1`, conversationID, clock.Now())
		if err != nil {
			return fmt.Errorf("set read state: %w", err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	events.PublishChat(events.ChatChange{SessionID: sessionID, ConversationID: conversationID})
	return nil
}

type rawRow struct {
	id, conversationID, messageID string
	raw                           json.RawMessage
}

type readPoint struct {
	id      string
	orderAt time.Time
}

type readMarker struct {
	id      string
	orderAt *time.Time
}

func (p readPoint) after(marker *readMarker) bool {
	if marker.orderAt == nil {
		return true
	}
	if p.orderAt.Before(*marker.orderAt) {
		return false
	}
	if p.orderAt.Equal(*marker.orderAt) && p.id <= marker.id {
		return false
	}
	return true
}

func loadReadMarker(ctx context.Context, tx pgx.Tx, sessionID, conversationID string) (*readMarker, error) {
	var marker readMarker
	var id *string
	err := tx.QueryRow(ctx, `
		SELECT last_read_message_id, last_read_order_at
		FROM wa_conversations c
		WHERE c.session_id = $1 AND c.id = $2 AND `+db.ListedChat, sessionID, conversationID).Scan(&id, &marker.orderAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load conversation: %w", err)
	}
	if id != nil {
		marker.id = *id
	}
	return &marker, nil
}

func loadReadMessage(ctx context.Context, tx pgx.Tx, sessionID, conversationID, messageID string) (*readPoint, error) {
	var point readPoint
	err := tx.QueryRow(ctx, `
		SELECT id, order_at FROM wa_messages
		WHERE session_id = $1 AND conversation_id = $2 AND id = $3`, sessionID, conversationID, messageID).Scan(&point.id, &point.orderAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load message: %w", err)
	}
	return &point, nil
}

func loadLatestMessage(ctx context.Context, tx pgx.Tx, sessionID, conversationID string) (*readPoint, error) {
	var point readPoint
	err := tx.QueryRow(ctx, `
		SELECT id, order_at FROM wa_messages
		WHERE session_id = $1 AND conversation_id = $2
		ORDER BY order_at DESC, id DESC
		LIMIT 1`, sessionID, conversationID).Scan(&point.id, &point.orderAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load latest message: %w", err)
	}
	return &point, nil
}

func countUnreadAfter(ctx context.Context, tx pgx.Tx, sessionID, conversationID string, orderAt time.Time, messageID string) (int, error) {
	var unread int
	err := tx.QueryRow(ctx, `
		SELECT count(*) FROM wa_messages
		WHERE session_id = $1 AND conversation_id = $2 AND from_me = false
		  AND content->>'liveReceived' = 'true'
		  AND (order_at > $3 OR (order_at = $3 AND id > $4))`,
		sessionID, conversationID, orderAt, messageID).Scan(&unread)
	if err != nil {
		return 0, fmt.Errorf("count unread: %w", err)
	}
	return unread, nil
}

func setReadMarker(ctx context.Context, tx pgx.Tx, conversationID string, messageID *string, orderAt *time.Time, unread int) error {
	_, err := tx.Exec(ctx, `
		UPDATE wa_conversations
		SET last_read_message_id = $2, last_read_order_at = $3, unread_count = $4,
		    revision = revision + 1, updated_at = $5
		WHERE id = $1`, conversationID, messageID, orderAt, unread, clock.Now())
	if err != nil {
		return fmt.Errorf("set read marker: %w", err)
	}
	return nil
}
