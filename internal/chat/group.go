package chat

import (
	"context"
	"errors"
	"fmt"
	"regexp"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/jsutil"
	"github.com/jackc/pgx/v5"
)

var groupJID = regexp.MustCompile(`^[\d-]+@g\.us$`)

// RequireGroupJID checks the jid path parameter. A valid group JID returns nil.
func RequireGroupJID(jid string) error {
	if issues := checkAPIString("jid", jid, groupJID, `Invalid string: must match pattern /^[\d-]+@g\.us$/`); len(issues) > 0 {
		return validation(issues)
	}
	return nil
}

// ListGroupMessages returns one page of a group's stored messages.
// It reads only the database, so it has only what the session stored.
func (s *Store) ListGroupMessages(ctx context.Context, sessionID, jid, secret string, query MessageQuery) (MessageList, error) {
	var conversationID string
	err := s.pool.QueryRow(ctx, `
		SELECT id FROM wa_conversations WHERE session_id = $1 AND jid = $2 AND is_group = true`,
		sessionID, jid).Scan(&conversationID)
	if errors.Is(err, pgx.ErrNoRows) {
		return MessageList{}, apperr.NotFound("Group not found")
	}
	if err != nil {
		return MessageList{}, fmt.Errorf("list group messages: %w", err)
	}
	list, err := s.messagePage(ctx, sessionID, conversationID, secret, []any{"group-messages", sessionID, jid}, query)
	if err != nil {
		return MessageList{}, err
	}
	for i := range list.Data {
		if media := list.Data[i].Media; media != nil {
			media.ContentPath = groupMediaPath(sessionID, list.Data[i].MessageID)
		}
	}
	return list, nil
}

// groupMediaPath is the download by WhatsApp message id. The chat media route that
// MediaDTOOf points to serves only private conversations.
func groupMediaPath(sessionID, messageID string) string {
	return fmt.Sprintf("/api/v1/session/%s/message/%s/media/binary",
		jsutil.EncodeURIComponent(sessionID), jsutil.EncodeURIComponent(messageID))
}
