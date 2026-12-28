package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/pgtext"
	"github.com/benalexb/zappaz-go/internal/wa/jidutil"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"github.com/jackc/pgx/v5"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waWeb"
)

// MessageUpdate is one edit, revoke, receipt, poll vote or live-location end.
type MessageUpdate struct {
	Status            *int32
	Deleted           bool
	Message           *waE2E.Message
	MessageNil        bool
	PollUpdates       []*waWeb.PollUpdate
	FinalLiveLocation *waE2E.LiveLocationMessage
	// By is the message of another person that asks for this change. Nil is the session itself.
	By *normalize.Envelope
}

// Reaction is one sender's current emoji. An empty emoji removes it.
type Reaction struct {
	SenderJID string
	FromMe    bool
	Emoji     string
	Timestamp *string
	Sent      bool // by Zappaz, just now
}

type editableMessage struct {
	ID             string
	ConversationID string
	Status         *int32
	DeletedAt      *time.Time
	EditedAt       *time.Time
	Text           *string
	HasLink        bool
	Type           string
	Content        json.RawMessage
	Raw            json.RawMessage
	IsGroup        bool
	FromMe         bool
	SenderJID      *string
}

// mayChange reports whether the sender of an edit or a deletion is the author of the message. An admin may also delete
// the messages of others.
func (row editableMessage) mayChange(update MessageUpdate) bool {
	if update.By == nil || (update.Deleted && update.By.ByGroupAdmin) {
		return true
	}
	if row.FromMe {
		return false
	}
	sender := update.By.Key()
	if !jidutil.IsGroup(sender.RemoteJID) && !strings.HasSuffix(sender.RemoteJID, "@broadcast") {
		return true // the chat has one other person, or a bot
	}
	// A group can change between phone numbers and LIDs, so either one names the person.
	authors := []string{jidutil.NormalizedUser(deref(row.SenderJID))}
	if raw, err := normalize.DecodeRaw(row.Raw); err == nil {
		authors = append(authors, jidutil.NormalizedUser(raw.Key().Participant), jidutil.NormalizedUser(raw.ParticipantAlt))
	}
	for _, jid := range []string{jidutil.NormalizedUser(sender.Participant), jidutil.NormalizedUser(sender.ParticipantAlt)} {
		if jid != "" && slices.Contains(authors, jid) {
			return true
		}
	}
	return false
}

// UpdateMessage applies a receipt, edit, revoke, poll vote or final location.
// A missing row is a no-op.
func (s *Store) UpdateMessage(ctx context.Context, sessionID string, key normalize.Key, update MessageUpdate, ownJID string) error {
	if !namesMessage(key) {
		return nil
	}
	if !pgtext.Valid(key.Participant) {
		key.Participant = "" // the sender of an edit or a revoke chooses it, and it does not help to find the message
	}
	var edited *normalize.NormalizedMessage
	if update.Message != nil {
		var err error
		edited, err = normalizeStored(sessionID, envelopeFor(key, update.Message), "")
		if err != nil {
			return err
		}
	}
	var finalText *string
	var finalLocation *normalize.Location
	if update.FinalLiveLocation != nil {
		env := envelopeFor(key, nil)
		env.Info.FinalLiveLocation = update.FinalLiveLocation
		normalized, err := normalizeStored(sessionID, env, "")
		if err != nil {
			return err
		}
		finalText = normalized.Text
		finalLocation = normalized.Location
	}
	var change *events.ChatChange
	err := s.tx(ctx, sessionID, func(ctx context.Context, tx pgx.Tx) error {
		row, err := findEditable(ctx, tx, sessionID, key)
		if err != nil || row == nil || !row.mayChange(update) {
			return err
		}
		status := maxStatus(row.Status, update.Status)
		deleted := update.Deleted || update.MessageNil
		doc := contentObject(row.Content)
		var poll *normalize.Poll
		if update.PollUpdates != nil && row.DeletedAt == nil {
			existing, err := storedPoll(doc)
			if err != nil {
				return err
			}
			if existing != nil {
				applied := normalize.ApplyPollVotes(*existing, normalize.NormalizePollVotes(update.PollUpdates, ownJID))
				poll = &applied
			}
		}
		var finalLoc *normalize.Location
		if finalLocation != nil && row.DeletedAt == nil {
			finalLoc = finalLocation
		}
		if sameInt32(status, row.Status) && edited == nil && !deleted && poll == nil && finalLoc == nil {
			return nil
		}
		next := *row
		next.Status = status
		if !deleted && edited == nil && (poll != nil || finalLoc != nil) {
			if poll != nil {
				encoded, err := json.Marshal(poll)
				if err != nil {
					return fmt.Errorf("encode poll: %w", err)
				}
				var value any
				if err := json.Unmarshal(encoded, &value); err != nil {
					return fmt.Errorf("encode poll: %w", err)
				}
				doc["poll"] = value
			}
			if finalLoc != nil {
				pin, err := json.Marshal(finalLoc)
				if err != nil {
					return fmt.Errorf("encode final location: %w", err)
				}
				var value map[string]any
				if err := json.Unmarshal(pin, &value); err != nil {
					return fmt.Errorf("encode final location: %w", err)
				}
				value["thumbnail"] = nil
				doc["type"] = "location"
				doc["location"] = value
				next.Type = "location"
				next.Text = finalText
				next.HasLink = false
			}
			body, err := marshalContent(doc)
			if err != nil {
				return err
			}
			next.Content = body
		}
		if deleted {
			now := clock.Now()
			raw, err := normalize.EncodeRaw(envelopeFor(key, nil))
			if err != nil {
				return err
			}
			next.DeletedAt = &now
			next.Text = nil
			next.HasLink = false
			next.Content = json.RawMessage(`{}`)
			next.Raw = raw
		}
		if edited != nil && !deleted && row.DeletedAt == nil {
			preview := normalize.ExtractLinkPreview(update.Message)
			body, err := editedContent(edited, update.Message, preview, doc)
			if err != nil {
				return err
			}
			raw, err := normalize.EncodeRaw(envelopeFor(key, update.Message))
			if err != nil {
				return err
			}
			now := clock.Now()
			next.Text = edited.Text
			next.HasLink = preview != nil || (edited.Text != nil && normalize.HasWhatsAppLink(*edited.Text))
			next.Content = body
			next.Raw = raw
			next.EditedAt = &now
		}
		if err := writeMessage(ctx, tx, next); err != nil {
			return err
		}
		if err := bumpConversation(ctx, tx, row.ConversationID); err != nil {
			return err
		}
		change = &events.ChatChange{
			SessionID: sessionID, ConversationID: row.ConversationID, MessageID: row.ID, Source: events.SourceUpdate,
		}
		return nil
	})
	if err != nil {
		return err
	}
	if change != nil {
		events.PublishChat(*change)
	}
	return nil
}

// StoreReaction records one emoji on the target message. A missing or deleted
// message is a no-op, as is a timestamp that is not newer than the stored one.
func (s *Store) StoreReaction(ctx context.Context, sessionID string, key normalize.Key, reaction Reaction) error {
	if !namesMessage(key) {
		return nil
	}
	if !pgtext.Valid(reaction.SenderJID) {
		return errUnstorableID
	}
	var change *events.ChatChange
	err := s.tx(ctx, sessionID, func(ctx context.Context, tx pgx.Tx) error {
		row, err := findEditable(ctx, tx, sessionID, key)
		if err != nil || row == nil || row.DeletedAt != nil {
			return err
		}
		doc := contentObject(row.Content)
		versions, _ := doc["reactionVersions"].(map[string]any)
		if reactionStale(versions[reaction.SenderJID], reaction.Timestamp, reaction.Sent) {
			return nil
		}
		doc["reactions"] = nextReactions(doc["reactions"], reaction)
		if versions == nil {
			versions = map[string]any{}
		}
		versions[reaction.SenderJID] = stringOrNil(reaction.Timestamp)
		doc["reactionVersions"] = versions
		body, err := marshalContent(doc)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE wa_messages SET content = $2, revision = revision + 1, updated_at = $3 WHERE id = $1`,
			row.ID, body, clock.Now()); err != nil {
			return fmt.Errorf("store reaction: %w", err)
		}
		if err := bumpConversation(ctx, tx, row.ConversationID); err != nil {
			return err
		}
		change = &events.ChatChange{
			SessionID: sessionID, ConversationID: row.ConversationID, MessageID: row.ID, Source: events.SourceUpdate,
		}
		return nil
	})
	if err != nil {
		return err
	}
	if change != nil {
		events.PublishChat(*change)
	}
	return nil
}

// DeleteChatMessages tombstones one chat. It publishes the change when the web app shows the chat.
func (s *Store) DeleteChatMessages(ctx context.Context, sessionID, jid string) error {
	var changes []events.ChatChange
	err := s.tx(ctx, sessionID, func(ctx context.Context, tx pgx.Tx) error {
		conversation, err := findConversationByIdentity(ctx, tx, sessionID, jid)
		if err != nil || conversation == nil {
			return err
		}
		rows, err := tx.Query(ctx, `
			SELECT id FROM wa_messages
			WHERE session_id = $1 AND conversation_id = $2 AND deleted_at IS NULL
			ORDER BY order_at, id`, sessionID, conversation.ID)
		if err != nil {
			return fmt.Errorf("list chat messages: %w", err)
		}
		defer rows.Close()
		var ids []string
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return fmt.Errorf("scan chat message: %w", err)
			}
			ids = append(ids, id)
		}
		if err := rows.Err(); err != nil {
			return fmt.Errorf("list chat messages: %w", err)
		}
		now := clock.Now()
		if _, err := tx.Exec(ctx, `
			UPDATE wa_messages SET
				deleted_at = $3, text = NULL, raw_content = '{}'::jsonb, content = '{}'::jsonb,
				revision = revision + 1, updated_at = $3
			WHERE session_id = $1 AND conversation_id = $2 AND deleted_at IS NULL`,
			sessionID, conversation.ID, now); err != nil {
			return fmt.Errorf("clear chat: %w", err)
		}
		if _, err := tx.Exec(ctx, `
			UPDATE wa_conversations SET unread_count = 0, revision = revision + 1, updated_at = $2 WHERE id = $1`,
			conversation.ID, now); err != nil {
			return fmt.Errorf("reset unread: %w", err)
		}
		if !listedJID(conversation.JID) {
			return nil
		}
		for _, id := range ids {
			changes = append(changes, events.ChatChange{
				SessionID: sessionID, ConversationID: conversation.ID, MessageID: id, Source: events.SourceUpdate,
			})
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, change := range changes {
		events.PublishChat(change)
	}
	return nil
}

func findEditable(ctx context.Context, tx pgx.Tx, sessionID string, key normalize.Key) (*editableMessage, error) {
	a := &sqlArgs{}
	session := a.add(sessionID)
	waID := a.add(key.ID)
	clause, err := identityClause(a, key.RemoteJID)
	if err != nil {
		return nil, err
	}
	query := `
		SELECT m.id, m.conversation_id, m.status, m.deleted_at, m.edited_at, m.text, m.has_link,
		       m.type, m.content, m.raw_content, c.is_group, m.from_me, m.sender_jid
		FROM wa_messages m
		JOIN wa_conversations c ON c.session_id = m.session_id AND c.id = m.conversation_id
		LEFT JOIN wa_contacts ct ON ct.session_id = c.session_id AND ct.id = c.contact_id
		WHERE m.session_id = ` + session + ` AND m.message_id = ` + waID + ` AND ` + clause + `
		ORDER BY m.created_at, m.id
		LIMIT 1`
	var row editableMessage
	err = tx.QueryRow(ctx, query, a.values...).Scan(
		&row.ID, &row.ConversationID, &row.Status, &row.DeletedAt, &row.EditedAt, &row.Text, &row.HasLink,
		&row.Type, &row.Content, &row.Raw, &row.IsGroup, &row.FromMe, &row.SenderJID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load message: %w", err)
	}
	return &row, nil
}

func findConversationByIdentity(ctx context.Context, tx pgx.Tx, sessionID, remote string) (*conversationRow, error) {
	a := &sqlArgs{}
	session := a.add(sessionID)
	clause, err := identityClause(a, remote)
	if err != nil {
		return nil, err
	}
	query := `
		SELECT c.id, c.jid, c.contact_id, c.last_message_id, c.last_activity_at, c.unread_count
		FROM wa_conversations c
		LEFT JOIN wa_contacts ct ON ct.session_id = c.session_id AND ct.id = c.contact_id
		WHERE c.session_id = ` + session + ` AND ` + clause + `
		ORDER BY c.created_at, c.id
		LIMIT 1`
	var row conversationRow
	err = tx.QueryRow(ctx, query, a.values...).Scan(
		&row.ID, &row.JID, &row.ContactID, &row.LastMessageID, &row.LastActivity, &row.Unread)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load conversation: %w", err)
	}
	return &row, nil
}

func writeMessage(ctx context.Context, tx pgx.Tx, row editableMessage) error {
	_, err := tx.Exec(ctx, `
		UPDATE wa_messages SET
			status = $2, text = $3, has_link = $4, type = $5, content = $6, raw_content = $7,
			deleted_at = $8, edited_at = $9, revision = revision + 1, updated_at = $10
		WHERE id = $1`,
		row.ID, row.Status, row.Text, row.HasLink, row.Type, row.Content, row.Raw, row.DeletedAt, row.EditedAt, clock.Now())
	if err != nil {
		return fmt.Errorf("update message: %w", err)
	}
	return nil
}

func bumpConversation(ctx context.Context, tx pgx.Tx, id string) error {
	_, err := tx.Exec(ctx, `UPDATE wa_conversations SET revision = revision + 1, updated_at = $2 WHERE id = $1`, id, clock.Now())
	if err != nil {
		return fmt.Errorf("bump conversation: %w", err)
	}
	return nil
}

func storedPoll(doc map[string]any) (*normalize.Poll, error) {
	value, ok := doc["poll"]
	if !ok || value == nil {
		return nil, nil
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, fmt.Errorf("stored poll: %w", err)
	}
	var poll normalize.Poll
	if err := json.Unmarshal(raw, &poll); err != nil {
		return nil, fmt.Errorf("stored poll: %w", err)
	}
	return &poll, nil
}

func maxStatus(stored, next *int32) *int32 {
	if next == nil {
		return stored
	}
	if stored == nil {
		return next
	}
	if *next > *stored {
		return next
	}
	return stored
}

func sameInt32(a, b *int32) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

// reactionStale reports whether a later reaction is stored. Of two in the same second, only a sent one is known to be new.
func reactionStale(previous any, timestamp *string, sent bool) bool {
	prev, ok := previous.(string)
	if !ok || timestamp == nil || *timestamp == "" {
		return false
	}
	return *timestamp < prev || *timestamp == prev && !sent
}

// nextReactions keeps one reaction for each person. The account itself can have two JIDs, a phone number and a LID.
func nextReactions(current any, reaction Reaction) []any {
	var kept []any
	items, _ := current.([]any)
	for _, item := range items {
		entry, ok := item.(map[string]any)
		if !ok || entry["senderJid"] == reaction.SenderJID || reaction.FromMe && entry["fromMe"] == true {
			continue
		}
		kept = append(kept, entry)
	}
	if reaction.Emoji != "" {
		kept = append(kept, map[string]any{
			"senderJid": reaction.SenderJID,
			"fromMe":    reaction.FromMe,
			"emoji":     reaction.Emoji,
			"timestamp": stringOrNil(reaction.Timestamp),
		})
	}
	if kept == nil {
		kept = []any{}
	}
	return kept
}
