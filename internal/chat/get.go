package chat

import (
	"context"
	"fmt"
	"net/http"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/db"
	"github.com/benalexb/zappaz-go/internal/db/dbq"
	"github.com/jackc/pgx/v5"
)

// GetConversation returns one listed chat, including a chat that has no messages yet.
func (s *Store) GetConversation(ctx context.Context, sessionID, conversationID string) (ConversationDTO, error) {
	if !zodUUID.MatchString(conversationID) {
		return ConversationDTO{}, invalidID("conversationId")
	}
	found, err := s.listedConversation(ctx, sessionID, conversationID)
	if err != nil {
		return ConversationDTO{}, err
	}
	if found == nil {
		return ConversationDTO{}, apperr.New(http.StatusNotFound, apperr.CodeConversationNotFound, "Conversation not found")
	}
	return *found, nil
}

// listedConversation returns nil when the row is missing or the web app does not show it.
func (s *Store) listedConversation(ctx context.Context, sessionID, conversationID string) (*ConversationDTO, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+conversationColumns+` FROM wa_conversations c WHERE c.session_id = $1 AND c.id = $2 AND `+db.ListedChat, sessionID, conversationID)
	if err != nil {
		return nil, fmt.Errorf("get conversation: %w", err)
	}
	found, err := pgx.CollectRows(rows, scanConversation)
	if err != nil {
		return nil, fmt.Errorf("get conversation: %w", err)
	}
	if len(found) == 0 {
		return nil, nil
	}
	data, err := s.conversationDTOs(ctx, sessionID, found)
	if err != nil {
		return nil, err
	}
	return &data[0], nil
}

// GetMessage returns one row of a listed chat. A deleted row stays, with an empty body.
func (s *Store) GetMessage(ctx context.Context, sessionID, conversationID, messageID string) (MessageDTO, error) {
	var issues []apperr.Issue
	if !zodUUID.MatchString(conversationID) {
		issues = append(issues, apperr.Issue{Path: "conversationId", Code: "invalid_format", Message: "Invalid UUID"})
	}
	if !zodUUID.MatchString(messageID) {
		issues = append(issues, apperr.Issue{Path: "messageRecordId", Code: "invalid_format", Message: "Invalid UUID"})
	}
	if len(issues) > 0 {
		return MessageDTO{}, &apperr.Error{
			Status: 400, Code: apperr.CodeValidationError, Message: "Invalid request data", Issues: issues,
		}
	}
	found, err := s.listedMessage(ctx, sessionID, conversationID, messageID)
	if err != nil {
		return MessageDTO{}, err
	}
	if found == nil {
		return MessageDTO{}, apperr.New(http.StatusNotFound, apperr.CodeMessageNotFound, "Message not found")
	}
	return *found, nil
}

// listedMessage returns nil when the row is missing or the web app does not show its chat.
func (s *Store) listedMessage(ctx context.Context, sessionID, conversationID, messageID string) (*MessageDTO, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT `+messageColumns+` FROM wa_messages m
		WHERE m.session_id = $1 AND m.conversation_id = $2 AND m.id = $3
			AND EXISTS (
				SELECT 1 FROM wa_conversations c
				WHERE c.session_id = m.session_id AND c.id = m.conversation_id AND `+db.ListedChat+`
			)`, sessionID, conversationID, messageID)
	if err != nil {
		return nil, fmt.Errorf("get message: %w", err)
	}
	found, err := pgx.CollectRows(rows, scanMessage)
	if err != nil {
		return nil, fmt.Errorf("get message: %w", err)
	}
	if len(found) == 0 {
		return nil, nil
	}
	media, err := loadMedia(ctx, s.pool, sessionID, []string{found[0].ID})
	if err != nil {
		return nil, err
	}
	var attached *dbq.WaMessageMedium
	if item, ok := media[found[0].ID]; ok {
		attached = &item
	}
	message := MessageDTOOf(found[0], attached)
	return &message, nil
}
