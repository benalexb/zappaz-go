package chat

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/db/dbq"
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/jackc/pgx/v5"
)

// AvatarPictures is the connected session's profile-picture lookup.
type AvatarPictures interface {
	Connected(sessionID string) bool
	// Picture returns nil without an error when the contact has no picture or hides it.
	// An error means that the lookup failed and says nothing about the picture.
	Picture(ctx context.Context, sessionID, jid string) (*string, error)
}

// RefreshAvatar loads a contact picture, skipping a check newer than one hour.
// Concurrent refreshes of the same contact share one lookup.
func (s *Store) RefreshAvatar(ctx context.Context, sessionID, contactID string, pictures AvatarPictures) (ContactDTO, error) {
	if !zodUUID.MatchString(contactID) {
		return ContactDTO{}, invalidID("contactId")
	}
	value, err, _ := s.avatars.Do(sessionID+"\x00"+contactID, func() (any, error) {
		return s.refreshAvatar(ctx, sessionID, contactID, pictures)
	})
	if err != nil {
		return ContactDTO{}, err
	}
	dto, _ := value.(ContactDTO)
	return dto, nil
}

func (s *Store) refreshAvatar(ctx context.Context, sessionID, contactID string, pictures AvatarPictures) (ContactDTO, error) {
	contact, err := s.avatarContact(ctx, sessionID, contactID)
	if err != nil {
		return ContactDTO{}, err
	}
	if contact.AvatarCheckedAt != nil && clock.Now().Sub(*contact.AvatarCheckedAt) < time.Hour {
		return ContactDTOOf(contact), nil
	}
	var enabled bool
	if err := s.pool.QueryRow(ctx, `SELECT enabled FROM wa_sessions WHERE id = $1`, sessionID).Scan(&enabled); err != nil {
		return ContactDTO{}, fmt.Errorf("session enabled: %w", err)
	}
	if !enabled {
		return ContactDTO{}, apperr.New(409, apperr.CodeSessionNotEnabled, "Session is disabled")
	}
	if pictures == nil || !pictures.Connected(sessionID) {
		return ContactDTO{}, apperr.New(409, apperr.CodeSessionNotConnected, "Session is disconnected")
	}
	jid := contact.Jid
	if contact.PhoneNumber != nil && *contact.PhoneNumber != "" {
		jid = *contact.PhoneNumber + "@s.whatsapp.net"
	}
	url, err := pictures.Picture(ctx, sessionID, jid)
	if err != nil {
		unavailable := apperr.New(503, apperr.CodeProfilePictureUnavailable, "Could not update the profile picture")
		unavailable.Cause = err
		return ContactDTO{}, unavailable
	}
	var dto ContactDTO
	var conversationIDs []string
	err = s.tx(ctx, sessionID, func(ctx context.Context, tx pgx.Tx) error {
		current, bumpIDs, publishIDs, err := avatarContactTx(ctx, tx, sessionID, contactID)
		if err != nil {
			return err
		}
		if current.ID == "" {
			return apperr.New(http.StatusNotFound, apperr.CodeContactNotFound, "Contact with a conversation not found")
		}
		conversationIDs = publishIDs
		now := clock.Now()
		if _, err := tx.Exec(ctx, `
			UPDATE wa_contacts SET avatar_url = $3, avatar_checked_at = $4, revision = revision + 1, updated_at = $4
			WHERE session_id = $1 AND id = $2`, sessionID, contactID, url, now); err != nil {
			return fmt.Errorf("save avatar: %w", err)
		}
		if len(bumpIDs) == 0 {
			return nil
		}
		if _, err := tx.Exec(ctx, `
			UPDATE wa_conversations SET revision = revision + 1, updated_at = $3
			WHERE session_id = $1 AND id = ANY($2::text[])`, sessionID, bumpIDs, now); err != nil {
			return fmt.Errorf("save avatar: %w", err)
		}
		return nil
	})
	if err != nil {
		return ContactDTO{}, err
	}
	loaded, err := contactsByID(ctx, s.pool, sessionID, []string{contactID})
	if err != nil {
		return ContactDTO{}, err
	}
	row, ok := loaded[contactID]
	if !ok {
		return ContactDTO{}, apperr.New(http.StatusNotFound, apperr.CodeContactNotFound, "Contact with a conversation not found")
	}
	dto = ContactDTOOf(row)
	events.PublishChat(events.ChatChange{SessionID: sessionID, ContactID: contactID})
	for _, id := range conversationIDs {
		events.PublishChat(events.ChatChange{SessionID: sessionID, ConversationID: id})
	}
	return dto, nil
}

func (s *Store) avatarContact(ctx context.Context, sessionID, contactID string) (dbq.WaContact, error) {
	rows, err := s.pool.Query(ctx, avatarContactSQL, sessionID, contactID)
	if err != nil {
		return dbq.WaContact{}, fmt.Errorf("load avatar contact: %w", err)
	}
	found, err := pgx.CollectRows(rows, scanContact)
	if err != nil {
		return dbq.WaContact{}, fmt.Errorf("load avatar contact: %w", err)
	}
	if len(found) == 0 {
		return dbq.WaContact{}, apperr.New(http.StatusNotFound, apperr.CodeContactNotFound, "Contact with a conversation not found")
	}
	return found[0], nil
}

func avatarContactTx(ctx context.Context, tx pgx.Tx, sessionID, contactID string) (dbq.WaContact, []string, []string, error) {
	rows, err := tx.Query(ctx, avatarContactSQL, sessionID, contactID)
	if err != nil {
		return dbq.WaContact{}, nil, nil, fmt.Errorf("load avatar contact: %w", err)
	}
	found, err := pgx.CollectRows(rows, scanContact)
	if err != nil {
		return dbq.WaContact{}, nil, nil, fmt.Errorf("load avatar contact: %w", err)
	}
	if len(found) == 0 {
		return dbq.WaContact{}, nil, nil, nil
	}
	linkRows, err := tx.Query(ctx, `
		SELECT id, is_group FROM wa_conversations
		WHERE session_id = $1 AND contact_id = $2`, sessionID, contactID)
	if err != nil {
		return dbq.WaContact{}, nil, nil, fmt.Errorf("load avatar conversations: %w", err)
	}
	type link struct {
		id    string
		group bool
	}
	links, err := pgx.CollectRows(linkRows, func(row pgx.CollectableRow) (link, error) {
		var item link
		err := row.Scan(&item.id, &item.group)
		return item, err
	})
	if err != nil {
		return dbq.WaContact{}, nil, nil, fmt.Errorf("load avatar conversations: %w", err)
	}
	bumpIDs := make([]string, 0, len(links))
	publishIDs := make([]string, 0, len(links))
	for _, item := range links {
		bumpIDs = append(bumpIDs, item.id)
		if item.group {
			continue
		}
		publishIDs = append(publishIDs, item.id)
	}
	return found[0], bumpIDs, publishIDs, nil
}

const avatarContactSQL = `
	SELECT id, session_id, jid, phone_number, lid, name, push_name, local_name, is_saved, email, annotations,
		avatar_url, avatar_checked_at, revision, created_at, updated_at
	FROM wa_contacts c
	WHERE c.session_id = $1 AND c.id = $2
		AND EXISTS (
			SELECT 1 FROM wa_conversations cv
			JOIN wa_messages m ON m.session_id = cv.session_id AND m.conversation_id = cv.id
			WHERE cv.session_id = c.session_id AND cv.contact_id = c.id AND cv.is_group = false
		)`
