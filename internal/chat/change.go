package chat

import (
	"context"

	"github.com/benalexb/zappaz-go/internal/events"
)

// ChangeSnapshot is the current state of the rows a ChatChange names, in the shape of the
// HTTP responses. A row that is gone or that the web app does not show is nil. So is a conversation
// without messages, which no list shows, unless the change is what emptied it.
type ChangeSnapshot struct {
	Conversation *ConversationDTO
	Contact      *ContactDTO
	Message      *MessageDTO
}

// LoadChange reads what a committed change left behind. The rows can be newer than the
// change; receivers compare revisions.
func (s *Store) LoadChange(ctx context.Context, change events.ChatChange) (ChangeSnapshot, error) {
	var out ChangeSnapshot
	var err error
	if change.ConversationID != "" {
		if out.Conversation, err = s.listedConversation(ctx, change.SessionID, change.ConversationID); err != nil {
			return ChangeSnapshot{}, err
		}
		if out.Conversation != nil && out.Conversation.LastMessage == nil && !change.MessagesPruned {
			out.Conversation = nil
		}
	}
	if change.ContactID != "" {
		found, err := contactsByID(ctx, s.pool, change.SessionID, []string{change.ContactID})
		if err != nil {
			return ChangeSnapshot{}, err
		}
		if row, ok := found[change.ContactID]; ok {
			contact := ContactDTOOf(row)
			out.Contact = &contact
		}
	}
	if change.MessageID != "" {
		if out.Message, err = s.listedMessage(ctx, change.SessionID, change.ConversationID, "id", change.MessageID); err != nil {
			return ChangeSnapshot{}, err
		}
	}
	return out, nil
}
