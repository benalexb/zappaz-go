package chat

import (
	"context"
	"errors"
	"fmt"

	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/wa/jidutil"
	"github.com/jackc/pgx/v5"
)

// BatchResult counts contacts or chats accepted and identity conflicts skipped.
type BatchResult struct {
	Processed int
	Conflicts int
}

// ContactInput is one address-book or push-name change.
// A nil name, notify or image is absent. Image "changed" is ignored and "removed" clears the avatar.
type ContactInput struct {
	ID     string
	Name   *string
	Notify *string
	ImgURL *string
	LID    string
	Phone  string
}

// ChatSummary is one history chat header. An empty name is absent.
type ChatSummary struct {
	ID   string
	Name string
}

// StoreContacts merges each private contact in its own transaction.
func (s *Store) StoreContacts(ctx context.Context, sessionID string, contacts []ContactInput) (BatchResult, error) {
	var result BatchResult
	for _, contact := range contacts {
		if contact.ID == "" {
			continue
		}
		jid := jidutil.NormalizedUser(contact.ID)
		if !jidutil.IsPrivate(jid) {
			continue
		}
		fields := contactFieldsOf(contact)
		var saved *contactRow
		err := s.tx(ctx, sessionID, func(ctx context.Context, tx pgx.Tx) error {
			row, _, err := ensureContact(ctx, tx, sessionID, jid, fields, []string{contact.LID, contact.Phone})
			if err != nil {
				return err
			}
			saved = &row
			return nil
		})
		if IsIdentityConflict(err) {
			result.Conflicts++
			continue
		}
		if err != nil {
			return result, err
		}
		events.PublishChat(events.ChatChange{SessionID: sessionID, ContactID: saved.ID})
		ids, err := s.bumpSavedConversations(ctx, sessionID, saved.ID)
		if err != nil {
			return result, err
		}
		for _, id := range ids {
			events.PublishChat(events.ChatChange{SessionID: sessionID, ConversationID: id})
		}
		result.Processed++
	}
	return result, nil
}

func (s *Store) bumpSavedConversations(ctx context.Context, sessionID, contactID string) ([]string, error) {
	var ids []string
	err := s.tx(ctx, sessionID, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			UPDATE wa_conversations SET revision = revision + 1, updated_at = $3
			WHERE session_id = $1 AND contact_id = $2
			RETURNING id, is_group`, sessionID, contactID, clock.Now())
		if err != nil {
			return fmt.Errorf("bump contact conversations: %w", err)
		}
		defer rows.Close()
		for rows.Next() {
			var id string
			var group bool
			if err := rows.Scan(&id, &group); err != nil {
				return fmt.Errorf("scan bumped conversation: %w", err)
			}
			if !group {
				ids = append(ids, id)
			}
		}
		if err := rows.Err(); err != nil {
			return fmt.Errorf("bump contact conversations: %w", err)
		}
		return nil
	})
	return ids, err
}

// StoreChatSummaries ensures a private chat exists unless a deletion receipt blocks a new row.
// A group gets only its name, and its first stored message creates the conversation.
func (s *Store) StoreChatSummaries(ctx context.Context, sessionID string, chats []ChatSummary) (BatchResult, error) {
	var result BatchResult
	for _, summary := range chats {
		if summary.ID == "" {
			continue
		}
		jid := jidutil.NormalizedUser(summary.ID)
		if jidutil.IsGroup(jid) {
			if err := s.saveGroupNames(ctx, sessionID, []GroupName{{JID: jid, Name: summary.Name}}, false); err != nil {
				return result, err
			}
			continue
		}
		if !jidutil.IsPrivate(jid) {
			continue
		}
		var saved *conversationRow
		err := s.tx(ctx, sessionID, func(ctx context.Context, tx pgx.Tx) error {
			var fields contactFields
			if summary.Name != "" {
				name := summary.Name
				fields.hasName = true
				fields.name = &name
			}
			contact, _, err := ensureContact(ctx, tx, sessionID, jid, fields, nil)
			if err != nil {
				return err
			}
			var present bool
			err = tx.QueryRow(ctx, `
				SELECT EXISTS (
					SELECT 1 FROM wa_conversation_deletions
					WHERE session_id = $1 AND jid = ANY($2::text[])
				)`, sessionID, contactJIDs(contact)).Scan(&present)
			if err != nil {
				return fmt.Errorf("load deletion receipt: %w", err)
			}
			if present {
				_, err = findConversation(ctx, tx, sessionID, contact.JID)
				if errors.Is(err, pgx.ErrNoRows) {
					return nil
				}
				if err != nil {
					return err
				}
			}
			row, err := upsertConversation(ctx, tx, sessionID, contact.JID, false, &contact.ID, true)
			if err != nil {
				return err
			}
			saved = &row
			return nil
		})
		if IsIdentityConflict(err) {
			result.Conflicts++
			continue
		}
		if err != nil {
			return result, err
		}
		if saved == nil {
			continue
		}
		events.PublishChat(events.ChatChange{
			SessionID: sessionID, ConversationID: saved.ID, ContactID: deref(saved.ContactID),
		})
		result.Processed++
	}
	return result, nil
}

func contactFieldsOf(contact ContactInput) contactFields {
	var fields contactFields
	if contact.Name != nil {
		fields.hasName = true
		fields.name = contact.Name
	}
	if contact.Notify != nil {
		fields.hasPush = true
		fields.pushName = contact.Notify
	}
	if contact.ImgURL != nil && *contact.ImgURL != "changed" {
		fields.hasAvatar = true
		if *contact.ImgURL != "removed" {
			fields.avatarURL = contact.ImgURL
		}
	}
	return fields
}
