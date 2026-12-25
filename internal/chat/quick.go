package chat

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/jsutil"
	"github.com/benalexb/zappaz-go/internal/validate"
	"github.com/jackc/pgx/v5"
)

var quickCommandPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

const quickCommandMessage = "Use unaccented letters, numbers, hyphens or underscores, without /."

// QuickMessageDTO is one slash command.
type QuickMessageDTO struct {
	ID        string `json:"id"`
	SessionID string `json:"sessionId"`
	Name      string `json:"name"`
	Command   string `json:"command"`
	Message   string `json:"message"`
	CreatedAt string `json:"createdAt"`
	UpdatedAt string `json:"updatedAt"`
}

// QuickInput is a quick message after trim and lower-casing.
type QuickInput struct {
	Name    string
	Command string
	Message string
}

// ParseQuickMessage reads a strict quick-message body.
func ParseQuickMessage(data map[string]any) (QuickInput, error) {
	trimString(data, "name")
	if text, ok := data["command"].(string); ok {
		data["command"] = strings.ToLower(jsutil.Trim(text))
	}
	v := validate.New(data)
	v.Strict("name", "command", "message")
	name, _ := v.String("name").Required().Min(1).Max(60).Value()
	command, commandOK := v.String("command").Required().Min(1).Max(40).Value()
	message, messageOK := v.String("message").Required().Min(1).Max(4096).Value()
	err := v.Err()
	if commandOK && !quickCommandPattern.MatchString(command) {
		err = appendIssue(err, apperr.Issue{Path: "command", Code: "invalid_format", Message: quickCommandMessage})
	}
	if !commandOK {
		if text, ok := data["command"].(string); ok && !quickCommandPattern.MatchString(text) {
			err = appendIssue(err, apperr.Issue{Path: "command", Code: "invalid_format", Message: quickCommandMessage})
		}
	}
	if messageOK && jsutil.Trim(message) == "" {
		err = appendIssue(err, apperr.Issue{Path: "message", Code: "custom", Message: "Enter the message."})
	}
	if err != nil {
		return QuickInput{}, err
	}
	return QuickInput{Name: name, Command: command, Message: message}, nil
}

// ListQuickMessages returns the session commands in name order.
func (s *Store) ListQuickMessages(ctx context.Context, sessionID string) ([]QuickMessageDTO, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, session_id, name, command, message, created_at, updated_at
		FROM wa_quick_messages WHERE session_id = $1 ORDER BY name, id`, sessionID)
	if err != nil {
		return nil, fmt.Errorf("list quick messages: %w", err)
	}
	defer rows.Close()
	out := []QuickMessageDTO{}
	for rows.Next() {
		var item QuickMessageDTO
		var created, updated time.Time
		if err := rows.Scan(&item.ID, &item.SessionID, &item.Name, &item.Command, &item.Message, &created, &updated); err != nil {
			return nil, fmt.Errorf("list quick messages: %w", err)
		}
		item.CreatedAt = isoTime(created)
		item.UpdatedAt = isoTime(updated)
		out = append(out, item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list quick messages: %w", err)
	}
	return out, nil
}

// SaveQuickMessage inserts a command, or replaces one. A duplicate command is 409.
func (s *Store) SaveQuickMessage(ctx context.Context, sessionID string, input QuickInput, quickID string) (QuickMessageDTO, error) {
	var saved QuickMessageDTO
	var owner string
	now := clock.Now()
	err := s.tx(ctx, sessionID, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		owner, err = sessionOwner(ctx, tx, sessionID)
		if err != nil {
			return err
		}
		if quickID == "" {
			quickID, err = newID()
			if err != nil {
				return err
			}
			_, err = tx.Exec(ctx, `
				INSERT INTO wa_quick_messages (id, session_id, name, command, message, created_at, updated_at)
				VALUES ($1, $2, $3, $4, $5, $6, $6)`, quickID, sessionID, input.Name, input.Command, input.Message, now)
			saved = QuickMessageDTO{ID: quickID, SessionID: sessionID, Name: input.Name, Command: input.Command, Message: input.Message, CreatedAt: isoTime(now), UpdatedAt: isoTime(now)}
		} else {
			tag, errUpdate := tx.Exec(ctx, `
				UPDATE wa_quick_messages SET name = $3, command = $4, message = $5, updated_at = $6
				WHERE session_id = $1 AND id = $2`, sessionID, quickID, input.Name, input.Command, input.Message, now)
			if errUpdate != nil {
				err = errUpdate
			} else if tag.RowsAffected() == 0 {
				err = apperr.New(http.StatusNotFound, apperr.CodeQuickMessageNotFound, "Quick message not found")
			} else {
				saved, err = loadQuick(ctx, tx, sessionID, quickID)
			}
		}
		if duplicateCommand(err) {
			return apperr.New(http.StatusConflict, apperr.CodeQuickCommandTaken, "A quick message with this command already exists in this session")
		}
		if err != nil {
			return fmt.Errorf("save quick message: %w", err)
		}
		return nil
	})
	if err != nil {
		return QuickMessageDTO{}, err
	}
	events.PublishApp(ctx, events.AppInvalidation{Resource: events.ResourceQuickMessages, SessionID: sessionID, OwnerID: owner})
	return saved, nil
}

// DeleteQuickMessage removes one command.
func (s *Store) DeleteQuickMessage(ctx context.Context, sessionID, quickID string) error {
	var owner string
	err := s.tx(ctx, sessionID, func(ctx context.Context, tx pgx.Tx) error {
		var err error
		owner, err = sessionOwner(ctx, tx, sessionID)
		if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `DELETE FROM wa_quick_messages WHERE session_id = $1 AND id = $2`, sessionID, quickID)
		if err != nil {
			return fmt.Errorf("delete quick message: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return apperr.New(http.StatusNotFound, apperr.CodeQuickMessageNotFound, "Quick message not found")
		}
		return nil
	})
	if err != nil {
		return err
	}
	events.PublishApp(ctx, events.AppInvalidation{Resource: events.ResourceQuickMessages, SessionID: sessionID, OwnerID: owner})
	return nil
}

func loadQuick(ctx context.Context, tx pgx.Tx, sessionID, id string) (QuickMessageDTO, error) {
	var item QuickMessageDTO
	var created, updated time.Time
	err := tx.QueryRow(ctx, `
		SELECT id, session_id, name, command, message, created_at, updated_at
		FROM wa_quick_messages WHERE session_id = $1 AND id = $2`, sessionID, id).Scan(
		&item.ID, &item.SessionID, &item.Name, &item.Command, &item.Message, &created, &updated)
	if err != nil {
		return QuickMessageDTO{}, fmt.Errorf("load quick message: %w", err)
	}
	item.CreatedAt = isoTime(created)
	item.UpdatedAt = isoTime(updated)
	return item, nil
}

func appendIssue(err error, issue apperr.Issue) error {
	var app *apperr.Error
	if errors.As(err, &app) {
		app.Issues = append(app.Issues, issue)
		return app
	}
	return validation([]apperr.Issue{issue})
}
