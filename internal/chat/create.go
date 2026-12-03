package chat

import (
	"context"
	"fmt"
	"regexp"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/jsutil"
	"github.com/benalexb/zappaz-go/internal/validate"
	"github.com/benalexb/zappaz-go/internal/wa/jidutil"
	"github.com/jackc/pgx/v5"
)

var phonePattern = regexp.MustCompile(`^[1-9]\d{6,14}$`)

// CreateInput is one way to open a private chat.
type CreateInput struct {
	ContactID string
	Phone     string
}

// ParseCreateConversation reads the contact-id branch or the phone branch.
func ParseCreateConversation(data map[string]any) (CreateInput, error) {
	_, hasContact := data["contactId"]
	_, hasPhone := data["phoneNumber"]
	switch {
	case hasContact && hasPhone:
		return CreateInput{}, validation([]apperr.Issue{{Path: "", Code: "invalid_union", Message: "Invalid input"}})
	case hasContact:
		return parseCreateContact(data)
	case hasPhone:
		return parseCreatePhone(data)
	default:
		return CreateInput{}, validation([]apperr.Issue{{Path: "", Code: "invalid_union", Message: "Invalid input"}})
	}
}

func parseCreateContact(data map[string]any) (CreateInput, error) {
	if len(data) != 1 {
		return CreateInput{}, unrecognized(data, "contactId")
	}
	v := validate.New(data)
	id, ok := v.String("contactId").Required().Value()
	if err := v.Err(); err != nil {
		return CreateInput{}, err
	}
	if !ok || !zodUUID.MatchString(id) {
		return CreateInput{}, invalidID("contactId")
	}
	return CreateInput{ContactID: id}, nil
}

func parseCreatePhone(data map[string]any) (CreateInput, error) {
	if len(data) != 1 {
		return CreateInput{}, unrecognized(data, "phoneNumber")
	}
	raw, ok := data["phoneNumber"].(string)
	if !ok {
		return CreateInput{}, validation([]apperr.Issue{{Path: "", Code: "invalid_union", Message: "Invalid input"}})
	}
	if jsutil.LenUTF16(raw) > 40 {
		return CreateInput{}, validation([]apperr.Issue{{Path: "phoneNumber", Code: "too_big", Message: "Too big: expected string to have <=40 characters"}})
	}
	cleaned := stripPhone(raw)
	if !phonePattern.MatchString(cleaned) {
		return CreateInput{}, validation([]apperr.Issue{{Path: "phoneNumber", Code: "invalid_format", Message: "Informe o telefone com código do país e DDD"}})
	}
	return CreateInput{Phone: cleaned}, nil
}

// ParseReadMessage reads the message a conversation should be marked read through.
func ParseReadMessage(data map[string]any) (string, error) {
	v := validate.New(data)
	v.Strict("lastReadMessageRecordId")
	id, ok := v.String("lastReadMessageRecordId").Required().Value()
	if err := v.Err(); err != nil {
		return "", err
	}
	if !ok || !zodUUID.MatchString(id) {
		return "", invalidID("lastReadMessageRecordId")
	}
	return id, nil
}

// ParseReadState reads the read flag.
func ParseReadState(data map[string]any) (bool, error) {
	v := validate.New(data)
	v.Strict("read")
	read, _ := v.Bool("read").Required().Value()
	if err := v.Err(); err != nil {
		return false, err
	}
	return read, nil
}

// CreateConversation opens a private chat for a contact or a phone. An existing chat is returned as created=false.
func (s *Store) CreateConversation(ctx context.Context, sessionID string, input CreateInput) (ConversationDTO, bool, error) {
	var id string
	var created bool
	err := s.tx(ctx, sessionID, func(ctx context.Context, tx pgx.Tx) error {
		contact, err := loadCreateContact(ctx, tx, sessionID, input)
		if err != nil {
			return err
		}
		if !jidutil.IsPrivate(contact.JID) {
			return apperr.NotFound("Contact not found")
		}
		found, err := findConversationByIdentity(ctx, tx, sessionID, contact.JID)
		if err != nil {
			return err
		}
		if found != nil {
			id = found.ID
			return nil
		}
		id, err = newID()
		if err != nil {
			return err
		}
		now := clock.Now()
		if _, err := tx.Exec(ctx, `
			INSERT INTO wa_conversations (id, session_id, jid, contact_id, created_at, updated_at)
			VALUES ($1, $2, $3, $4, $5, $5)`, id, sessionID, contact.JID, contact.ID, now); err != nil {
			return fmt.Errorf("create conversation: %w", err)
		}
		created = true
		return nil
	})
	if err != nil {
		return ConversationDTO{}, false, err
	}
	events.PublishChat(events.ChatChange{SessionID: sessionID, ConversationID: id})
	dto, err := s.GetConversation(ctx, sessionID, id)
	if err != nil {
		return ConversationDTO{}, false, err
	}
	return dto, created, nil
}

func loadCreateContact(ctx context.Context, tx pgx.Tx, sessionID string, input CreateInput) (contactRow, error) {
	if input.ContactID != "" {
		row, err := loadContactByID(ctx, tx, sessionID, input.ContactID)
		if err != nil {
			return contactRow{}, err
		}
		if row.ID == "" {
			return contactRow{}, apperr.NotFound("Contact not found")
		}
		return row, nil
	}
	row, _, err := ensureContact(ctx, tx, sessionID, input.Phone+"@s.whatsapp.net", contactFields{}, nil)
	if err != nil {
		return contactRow{}, err
	}
	return row, nil
}

func loadContactByID(ctx context.Context, tx pgx.Tx, sessionID, id string) (contactRow, error) {
	contacts, err := contactsByIDTx(ctx, tx, sessionID, []string{id})
	if err != nil {
		return contactRow{}, err
	}
	found, ok := contacts[id]
	if !ok {
		return contactRow{}, nil
	}
	return contactRow{
		ID: found.ID, SessionID: found.SessionID, JID: found.Jid, Phone: found.Phone, LID: found.Lid,
		Name: found.Name, PushName: found.Push, LocalName: found.Local, IsSaved: found.Saved,
	}, nil
}

func contactsByIDTx(ctx context.Context, tx pgx.Tx, sessionID string, ids []string) (map[string]dbqContact, error) {
	rows, err := tx.Query(ctx, `
		SELECT id, session_id, jid, phone_number, lid, name, push_name, local_name, is_saved
		FROM wa_contacts WHERE session_id = $1 AND id = ANY($2::text[])`, sessionID, ids)
	if err != nil {
		return nil, fmt.Errorf("load contact: %w", err)
	}
	defer rows.Close()
	out := map[string]dbqContact{}
	for rows.Next() {
		var item dbqContact
		if err := rows.Scan(&item.ID, &item.SessionID, &item.Jid, &item.Phone, &item.Lid, &item.Name, &item.Push, &item.Local, &item.Saved); err != nil {
			return nil, fmt.Errorf("load contact: %w", err)
		}
		out[item.ID] = item
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("load contact: %w", err)
	}
	return out, nil
}

type dbqContact struct {
	ID, SessionID, Jid     string
	Phone, Lid, Name, Push *string
	Local                  *string
	Saved                  bool
}

func unrecognized(data map[string]any, allowed string) error {
	v := validate.New(data)
	v.Strict(allowed)
	return v.Err()
}

func stripPhone(raw string) string {
	out := make([]rune, 0, len(raw))
	for _, r := range raw {
		switch r {
		case '+', ' ', '(', ')', '-':
			continue
		default:
			out = append(out, r)
		}
	}
	return string(out)
}
