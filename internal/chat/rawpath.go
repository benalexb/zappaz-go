package chat

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"github.com/jackc/pgx/v5"
)

type rawHit struct {
	id             string
	conversationID string
}

// PersistRaw replaces raw_content for the message key and bumps that row's revision.
// The direct path lives inside the protobuf blob, so the whole document is stored as given.
// A missing row is success: the download treats the persist attempt as done, and retrieve checks existence.
func (s *Store) PersistRaw(ctx context.Context, sessionID string, key normalize.Key, raw []byte) error {
	if key.ID == "" || key.RemoteJID == "" {
		return nil
	}
	var changes []events.ChatChange
	err := s.tx(ctx, sessionID, func(ctx context.Context, tx pgx.Tx) error {
		found, err := writeRawContent(ctx, tx, sessionID, key, raw)
		if err != nil {
			return err
		}
		for _, row := range found {
			changes = append(changes, events.ChatChange{
				SessionID: sessionID, ConversationID: row.conversationID, MessageID: row.id, Source: events.SourceUpdate,
			})
		}
		return nil
	})
	if err != nil {
		return err
	}
	// Subscribers read the new raw_content, so this runs only after commit.
	for _, change := range changes {
		events.PublishChat(change)
	}
	return nil
}

func writeRawContent(ctx context.Context, tx pgx.Tx, sessionID string, key normalize.Key, raw []byte) ([]rawHit, error) {
	a := &sqlArgs{}
	rawArg := a.add(json.RawMessage(raw))
	nowArg := a.add(clock.Now())
	session := a.add(sessionID)
	waID := a.add(key.ID)
	fromMe := a.add(key.FromMe)
	clause, err := identityClause(a, key.RemoteJID)
	if err != nil {
		return nil, fmt.Errorf("match media message: %w", err)
	}
	query := `
		UPDATE wa_messages AS m
		SET raw_content = ` + rawArg + `, revision = m.revision + 1, updated_at = ` + nowArg + `
		FROM wa_conversations AS c
		LEFT JOIN wa_contacts AS ct ON ct.session_id = c.session_id AND ct.id = c.contact_id
		WHERE m.session_id = c.session_id
		  AND m.conversation_id = c.id
		  AND m.session_id = ` + session + `
		  AND m.message_id = ` + waID + `
		  AND m.from_me = ` + fromMe + `
		  AND ` + clause + `
		RETURNING m.id, m.conversation_id`
	rows, err := tx.Query(ctx, query, a.values...)
	if err != nil {
		return nil, fmt.Errorf("store media path: %w", err)
	}
	defer rows.Close()
	var found []rawHit
	for rows.Next() {
		var row rawHit
		if err := rows.Scan(&row.id, &row.conversationID); err != nil {
			return nil, fmt.Errorf("store media path: %w", err)
		}
		found = append(found, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store media path: %w", err)
	}
	return found, nil
}
