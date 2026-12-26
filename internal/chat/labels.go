package chat

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/db"
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/jsutil"
	"github.com/benalexb/zappaz-go/internal/validate"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var labelColorPattern = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// LabelDTO is one conversation label.
type LabelDTO struct {
	ID          string `json:"id"`
	SessionID   string `json:"sessionId"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Color       string `json:"color"`
}

// LabelInput is a label after trimming and lower-casing the color.
type LabelInput struct {
	Name        string
	Description string
	Color       string
}

// ParseLabel reads a strict label body.
func ParseLabel(data map[string]any) (LabelInput, error) {
	trimString(data, "name")
	trimString(data, "description")
	v := validate.New(data)
	v.Strict("name", "description", "color")
	name, _ := v.String("name").Required().Min(1).Max(60).Value()
	description, _ := v.String("description").Required().Max(500).Value()
	color, _ := v.String("color").Required().Pattern(labelColorPattern, "").Value()
	if err := v.Err(); err != nil {
		return LabelInput{}, err
	}
	return LabelInput{Name: name, Description: description, Color: strings.ToLower(color)}, nil
}

// ParseLabelIDs reads the strict list that replaces a conversation's labels.
func ParseLabelIDs(data map[string]any) ([]string, error) {
	v := validate.New(data)
	v.Strict("labelIds")
	raw, _ := data["labelIds"].([]any)
	v.Array("labelIds").Required().Max(100)
	if err := v.Err(); err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(raw))
	seen := map[string]struct{}{}
	var issues []apperr.Issue
	duplicate := false
	for i, item := range raw {
		text, ok := item.(string)
		if !ok || !zodUUID.MatchString(text) {
			issues = append(issues, apperr.Issue{Path: fmt.Sprintf("labelIds.%d", i), Code: "invalid_format", Message: "Invalid UUID"})
			continue
		}
		if _, ok := seen[text]; ok {
			duplicate = true
		}
		seen[text] = struct{}{}
		ids = append(ids, text)
	}
	if duplicate {
		issues = append(issues, apperr.Issue{Path: "labelIds", Code: "custom", Message: "Duplicate labels"})
	}
	if len(issues) > 0 {
		return nil, validation(issues)
	}
	return ids, nil
}

// ListLabels returns the session labels in name order.
func (s *Store) ListLabels(ctx context.Context, sessionID string) ([]LabelDTO, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, session_id, name, description, color
		FROM wa_conversation_labels WHERE session_id = $1 ORDER BY name, id`, sessionID)
	if err != nil {
		return nil, fmt.Errorf("list labels: %w", err)
	}
	defer rows.Close()
	out := []LabelDTO{}
	for rows.Next() {
		var item LabelDTO
		if err := rows.Scan(&item.ID, &item.SessionID, &item.Name, &item.Description, &item.Color); err != nil {
			return nil, fmt.Errorf("list labels: %w", err)
		}
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list labels: %w", err)
	}
	return out, nil
}

// SaveLabel inserts a label, or replaces one. A duplicate name is the generic unique conflict.
func (s *Store) SaveLabel(ctx context.Context, sessionID string, input LabelInput, labelID string) (LabelDTO, error) {
	var saved LabelDTO
	var owner string
	err := s.tx(ctx, sessionID, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		owner, err = sessionOwner(ctx, tx, sessionID)
		if err != nil {
			return err
		}
		if labelID == "" {
			labelID, err = newID()
			if err != nil {
				return err
			}
			_, err = tx.Exec(ctx, `
				INSERT INTO wa_conversation_labels (id, session_id, name, description, color)
				VALUES ($1, $2, $3, $4, $5)`, labelID, sessionID, input.Name, input.Description, input.Color)
		} else {
			tag, errUpdate := tx.Exec(ctx, `
				UPDATE wa_conversation_labels SET name = $3, description = $4, color = $5
				WHERE session_id = $1 AND id = $2`, sessionID, labelID, input.Name, input.Description, input.Color)
			if errUpdate != nil {
				err = errUpdate
			} else if tag.RowsAffected() == 0 {
				err = apperr.New(http.StatusNotFound, apperr.CodeLabelNotFound, "Label not found")
			}
		}
		if err != nil {
			return fmt.Errorf("save label: %w", err)
		}
		saved = LabelDTO{ID: labelID, SessionID: sessionID, Name: input.Name, Description: input.Description, Color: input.Color}
		return nil
	})
	if err != nil {
		return LabelDTO{}, err
	}
	events.PublishApp(ctx, events.AppInvalidation{Resource: events.ResourceConversationLabels, SessionID: sessionID, OwnerID: owner})
	return saved, nil
}

// DeleteLabel removes a label, bumps linked conversations, and publishes them.
func (s *Store) DeleteLabel(ctx context.Context, sessionID, labelID string) error {
	var owner string
	var conversationIDs []string
	err := s.tx(ctx, sessionID, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		owner, err = sessionOwner(ctx, tx, sessionID)
		if err != nil {
			return err
		}
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM wa_conversation_labels WHERE session_id = $1 AND id = $2)`, sessionID, labelID).Scan(&exists); err != nil {
			return fmt.Errorf("delete label: %w", err)
		}
		if !exists {
			return apperr.New(http.StatusNotFound, apperr.CodeLabelNotFound, "Label not found")
		}
		rows, err := tx.Query(ctx, `SELECT conversation_id FROM wa_conversation_label_links WHERE session_id = $1 AND label_id = $2`, sessionID, labelID)
		if err != nil {
			return fmt.Errorf("delete label: %w", err)
		}
		conversationIDs, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (string, error) {
			var id string
			err := row.Scan(&id)
			return id, err
		})
		if err != nil {
			return fmt.Errorf("delete label: %w", err)
		}
		if _, err := tx.Exec(ctx, `DELETE FROM wa_conversation_labels WHERE session_id = $1 AND id = $2`, sessionID, labelID); err != nil {
			return fmt.Errorf("delete label: %w", err)
		}
		if len(conversationIDs) == 0 {
			return nil
		}
		if _, err := tx.Exec(ctx, `
			UPDATE wa_conversations SET revision = revision + 1, updated_at = $3
			WHERE session_id = $1 AND id = ANY($2::text[])`, sessionID, conversationIDs, clock.Now()); err != nil {
			return fmt.Errorf("delete label: %w", err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	events.PublishApp(ctx, events.AppInvalidation{Resource: events.ResourceConversationLabels, SessionID: sessionID, OwnerID: owner})
	for _, id := range conversationIDs {
		events.PublishChat(events.ChatChange{SessionID: sessionID, ConversationID: id})
	}
	return nil
}

// SetConversationLabels replaces the labels on one listed chat and returns the chat.
func (s *Store) SetConversationLabels(ctx context.Context, sessionID, conversationID string, labelIDs []string) (ConversationDTO, error) {
	err := s.tx(ctx, sessionID, func(ctx context.Context, tx pgx.Tx) error {
		var exists bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM wa_conversations c WHERE c.session_id = $1 AND c.id = $2 AND `+db.ListedChat+`)`, sessionID, conversationID).Scan(&exists); err != nil {
			return fmt.Errorf("set labels: %w", err)
		}
		if !exists {
			return apperr.New(http.StatusNotFound, apperr.CodeConversationNotFound, "Conversation not found")
		}
		var count int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM wa_conversation_labels WHERE session_id = $1 AND id = ANY($2::text[])`, sessionID, labelIDs).Scan(&count); err != nil {
			return fmt.Errorf("set labels: %w", err)
		}
		if count != len(labelIDs) {
			return apperr.New(http.StatusNotFound, apperr.CodeLabelNotFound, "Label not found in this session")
		}
		if _, err := tx.Exec(ctx, `DELETE FROM wa_conversation_label_links WHERE session_id = $1 AND conversation_id = $2`, sessionID, conversationID); err != nil {
			return fmt.Errorf("set labels: %w", err)
		}
		for _, labelID := range labelIDs {
			if _, err := tx.Exec(ctx, `
				INSERT INTO wa_conversation_label_links (session_id, conversation_id, label_id)
				VALUES ($1, $2, $3)`, sessionID, conversationID, labelID); err != nil {
				return fmt.Errorf("set labels: %w", err)
			}
		}
		if _, err := tx.Exec(ctx, `
			UPDATE wa_conversations SET revision = revision + 1, updated_at = $3 WHERE session_id = $1 AND id = $2`,
			sessionID, conversationID, clock.Now()); err != nil {
			return fmt.Errorf("set labels: %w", err)
		}
		return nil
	})
	if err != nil {
		return ConversationDTO{}, err
	}
	events.PublishChat(events.ChatChange{SessionID: sessionID, ConversationID: conversationID})
	return s.GetConversation(ctx, sessionID, conversationID)
}

func sessionOwner(ctx context.Context, tx pgx.Tx, sessionID string) (string, error) {
	var owner *string
	err := tx.QueryRow(ctx, `SELECT user_id FROM wa_sessions WHERE id = $1`, sessionID).Scan(&owner)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", fmt.Errorf("session %s not found", sessionID)
	}
	if err != nil {
		return "", fmt.Errorf("session owner: %w", err)
	}
	if owner == nil {
		return "", nil
	}
	return *owner, nil
}

func trimString(data map[string]any, key string) {
	text, ok := data[key].(string)
	if !ok {
		return
	}
	data[key] = jsutil.Trim(text)
}

func validation(issues []apperr.Issue) error {
	return &apperr.Error{Status: 400, Code: apperr.CodeValidationError, Message: "Invalid request data", Issues: issues}
}

func duplicateCommand(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}
