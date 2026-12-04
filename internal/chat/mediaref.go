package chat

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// MediaRef is the attachment stored for one wa_messages row.
// MimeType and FileName are nil when those columns are NULL.
type MediaRef struct {
	ID       string
	MimeType *string
	FileName *string
}

// MediaForMessage loads the attachment for a wa_messages row id.
// messageRowID is wa_messages.id, not the WhatsApp message id.
// No row is (nil, nil).
func (s *Store) MediaForMessage(ctx context.Context, sessionID, messageRowID string) (*MediaRef, error) {
	var ref MediaRef
	err := s.pool.QueryRow(ctx, `
		SELECT id, mime_type, file_name
		FROM wa_message_media
		WHERE session_id = $1 AND message_id = $2`, sessionID, messageRowID).
		Scan(&ref.ID, &ref.MimeType, &ref.FileName)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load message media: %w", err)
	}
	return &ref, nil
}
