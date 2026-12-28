package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/db"
	"github.com/benalexb/zappaz-go/internal/db/dbq"
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/wa/jidutil"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"golang.org/x/sync/singleflight"
)

// Store writes chat rows. Every write holds the session advisory lock and
// publishes only after the transaction commits.
type Store struct {
	pool    *pgxpool.Pool
	avatars singleflight.Group
}

// New returns a store for the application pool.
func New(pool *pgxpool.Pool) *Store { return &Store{pool: pool} }

// Ref identifies one stored message.
type Ref struct {
	ID             string
	ConversationID string
	MessageID      string
	ContactID      string
}

func (s *Store) tx(ctx context.Context, sessionID string, fn func(context.Context, pgx.Tx) error) error {
	return db.InTx(ctx, s.pool, func(_ *dbq.Queries, tx pgx.Tx) error {
		if err := db.LockXact(ctx, tx, db.SessionLockKey(sessionID)); err != nil {
			return err
		}
		return fn(ctx, tx)
	})
}

// StoreMessage persists one envelope. A nil ref means nothing was stored.
// An empty source is live, matching the TypeScript default.
func (s *Store) StoreMessage(ctx context.Context, sessionID string, env *normalize.Envelope, source events.Source, ownJID, clientRequestID string) (*Ref, error) {
	source = liveSource(source)
	if env == nil || env.Info == nil || env.Info.Key == nil {
		return nil, nil
	}
	env = storableHints(env)
	key := env.Key()
	if key.ID == "" || key.RemoteJID == "" {
		return nil, nil
	}
	if normalize.IsIgnoredChatMessage(env.Info) {
		return nil, nil
	}
	if revoked, ok := normalize.RevokedMessageKey(env.Info); ok {
		if err := s.UpdateMessage(ctx, sessionID, revoked, MessageUpdate{Deleted: true}, ownJID); err != nil {
			return nil, err
		}
		return nil, nil
	}
	if jidutil.IsStatusBroadcast(key.RemoteJID) {
		return nil, nil
	}
	remote := jidutil.NormalizedUser(key.RemoteJID)
	content := normalize.InteractiveContent(env.Info.Message)
	if content.GetProtocolMessage() != nil {
		return nil, s.applyProtocol(ctx, sessionID, env, content.GetProtocolMessage(), source, ownJID)
	}
	normalized, err := normalizeStored(sessionID, env, ownJID)
	if err != nil {
		return nil, err
	}
	if reaction := content.GetReactionMessage(); reaction.GetKey().GetID() != "" {
		sender := remote
		if normalized.Sender.ID != nil {
			sender = *normalized.Sender.ID
		}
		return nil, s.StoreReaction(ctx, sessionID, reactionTarget(key, reaction), Reaction{
			SenderJID: sender,
			FromMe:    normalized.FromMe,
			Emoji:     reaction.GetText(),
			Timestamp: normalized.Timestamp,
		})
	}
	if !storableKey(key) {
		return nil, errUnstorableID
	}
	fromMe, err := replyFromMe(normalized, env, ownJID)
	if err != nil {
		return nil, err
	}
	preview := normalize.ExtractLinkPreview(env.Info.Message)
	body, err := storedContent(normalized, env.Info.Message, preview, fromMe, source == events.SourceLive)
	if err != nil {
		return nil, err
	}
	raw, err := normalize.EncodeRaw(env)
	if err != nil {
		return nil, err
	}
	cols, hasMedia := mediaOf(content, normalized)
	var ref *Ref
	var changed, contactChanged bool
	err = s.tx(ctx, sessionID, func(ctx context.Context, tx pgx.Tx) error {
		var contact *contactRow
		if jidutil.IsPrivate(remote) {
			aliases, err := jidutil.MessageContactIdentifiers(jidutil.MessageKey{
				RemoteJID: key.RemoteJID, RemoteJIDAlt: env.RemoteJIDAlt, AddressingMode: env.AddressingMode,
			})
			if err != nil {
				return err
			}
			var fields contactFields
			if !key.FromMe && env.Info.GetPushName() != "" {
				name := env.Info.GetPushName()
				fields.hasPush = true
				fields.pushName = &name
			}
			if env.OldNumber != "" {
				if err := changeNumber(ctx, tx, sessionID, env.OldNumber, remote, env.RemoteJIDAlt); err != nil {
					return err
				}
			}
			row, rowChanged, err := ensureContact(ctx, tx, sessionID, remote, fields, aliases)
			if err != nil {
				return err
			}
			contact = &row
			contactChanged = rowChanged
		}
		canonical := remote
		if contact != nil {
			canonical = contact.JID
		}
		if source == events.SourceHistory {
			drop, err := historyBlocked(ctx, tx, sessionID, historyJIDs(contact, remote), canonical, normalized.Timestamp)
			if err != nil {
				return err
			}
			if drop {
				return nil
			}
		}
		var contactID *string
		if contact != nil {
			contactID = &contact.ID
		}
		conversation, err := upsertConversation(ctx, tx, sessionID, canonical, !jidutil.IsPrivate(remote), contactID, false)
		if err != nil {
			return err
		}
		existing, err := findMessageByWAID(ctx, tx, sessionID, conversation.ID, key.ID)
		if err != nil {
			return err
		}
		if existing != nil {
			ref = &Ref{ID: existing.ID, ConversationID: conversation.ID, MessageID: key.ID, ContactID: deref(conversation.ContactID)}
			if clientRequestID != "" && (existing.ClientRequestID == nil || *existing.ClientRequestID != clientRequestID) {
				if err := setClientRequest(ctx, tx, existing.ID, conversation.ID, clientRequestID); err != nil {
					return err
				}
				changed = true
			}
			return nil
		}
		hasLink := preview != nil || (normalized.Text != nil && normalize.HasWhatsAppLink(*normalized.Text))
		saved, ids, err := insertMessage(ctx, tx, sessionID, conversation, key, normalized, body, raw, clientRequestID, hasLink, env.Info.Status, source)
		if err != nil {
			return err
		}
		if hasMedia {
			if err := insertMedia(ctx, tx, sessionID, conversation.ID, ids, saved.Type, cols); err != nil {
				return err
			}
		}
		if err := advanceConversation(ctx, tx, conversation, saved, source); err != nil {
			return err
		}
		ref = &Ref{ID: saved.ID, ConversationID: conversation.ID, MessageID: key.ID, ContactID: deref(conversation.ContactID)}
		changed = true
		return nil
	})
	if err != nil {
		return nil, err
	}
	if ref == nil {
		return nil, nil
	}
	if changed && listedJID(remote) {
		events.PublishChat(events.ChatChange{
			SessionID: sessionID, ConversationID: ref.ConversationID, ContactID: ref.ContactID,
			MessageID: ref.ID, Source: source,
		})
	} else if contactChanged && ref.ContactID != "" {
		events.PublishChat(events.ChatChange{SessionID: sessionID, ConversationID: ref.ConversationID, ContactID: ref.ContactID})
	}
	return ref, nil
}

// applyProtocol applies an edit or a deletion that WhatsApp sent. Its sender writes the key in it, so the chat is the
// one it arrived in, and UpdateMessage checks who may change the message. Only the phone writes the history.
func (s *Store) applyProtocol(ctx context.Context, sessionID string, env *normalize.Envelope, protocol *waE2E.ProtocolMessage, source events.Source, ownJID string) error {
	if protocol.GetKey().GetID() == "" {
		return nil
	}
	target := normalize.Key{
		RemoteJID:   env.Key().RemoteJID,
		ID:          protocol.GetKey().GetID(),
		FromMe:      protocol.GetKey().GetFromMe(),
		Participant: protocol.GetKey().GetParticipant(),
	}
	var by *normalize.Envelope
	if source == events.SourceLive && !env.Key().FromMe {
		by = env
	}
	if protocol.Type != nil && *protocol.Type == waE2E.ProtocolMessage_REVOKE {
		return s.UpdateMessage(ctx, sessionID, target, MessageUpdate{Deleted: true, By: by}, ownJID)
	}
	if protocol.Type != nil && *protocol.Type == waE2E.ProtocolMessage_MESSAGE_EDIT && protocol.EditedMessage != nil {
		return s.UpdateMessage(ctx, sessionID, target, MessageUpdate{Message: protocol.EditedMessage, By: by}, ownJID)
	}
	return nil
}

func reactionTarget(envelope normalize.Key, reaction *waE2E.ReactionMessage) normalize.Key {
	target := normalize.Key{
		RemoteJID:   envelope.RemoteJID,
		ID:          reaction.GetKey().GetID(),
		FromMe:      reaction.GetKey().GetFromMe(),
		Participant: reaction.GetKey().GetParticipant(),
	}
	return target
}

func historyJIDs(contact *contactRow, remote string) []string {
	if contact == nil {
		return []string{remote}
	}
	return contactJIDs(*contact)
}

func historyBlocked(ctx context.Context, tx pgx.Tx, sessionID string, jids []string, canonical string, timestamp *string) (bool, error) {
	var before time.Time
	err := tx.QueryRow(ctx, `
		SELECT history_before FROM wa_conversation_deletions
		WHERE session_id = $1 AND jid = ANY($2::text[])
		ORDER BY deleted_at DESC LIMIT 1`, sessionID, jids).Scan(&before)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("load deletion receipt: %w", err)
	}
	var id string
	if timestamp == nil {
		return true, nil
	}
	err = tx.QueryRow(ctx, `SELECT id FROM wa_conversations WHERE session_id = $1 AND jid = $2`, sessionID, canonical).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return true, nil
	}
	if err != nil {
		return false, fmt.Errorf("load conversation for history: %w", err)
	}
	sent, err := time.Parse(time.RFC3339Nano, *timestamp)
	if err != nil {
		return false, fmt.Errorf("parse message timestamp: %w", err)
	}
	return !sent.After(before), nil
}

type conversationRow struct {
	ID            string
	JID           string
	ContactID     *string
	LastMessageID *string
	LastActivity  *time.Time
	Unread        int32
}

func upsertConversation(ctx context.Context, tx pgx.Tx, sessionID, jid string, group bool, contactID *string, bump bool) (conversationRow, error) {
	row, err := findConversation(ctx, tx, sessionID, jid)
	if errors.Is(err, pgx.ErrNoRows) {
		return insertConversation(ctx, tx, sessionID, jid, group, contactID)
	}
	if err != nil {
		return conversationRow{}, err
	}
	if contactID == nil && !bump {
		return row, nil
	}
	_, err = tx.Exec(ctx, `
		UPDATE wa_conversations SET
			contact_id = COALESCE($2, contact_id),
			revision = revision + CASE WHEN $3 THEN 1 ELSE 0 END,
			updated_at = $4
		WHERE id = $1`, row.ID, contactID, bump, clock.Now())
	if err != nil {
		return conversationRow{}, fmt.Errorf("update conversation: %w", err)
	}
	if contactID != nil {
		row.ContactID = contactID
	}
	return row, nil
}

func findConversation(ctx context.Context, tx pgx.Tx, sessionID, jid string) (conversationRow, error) {
	var row conversationRow
	err := tx.QueryRow(ctx, `
		SELECT id, jid, contact_id, last_message_id, last_activity_at, unread_count
		FROM wa_conversations WHERE session_id = $1 AND jid = $2`, sessionID, jid).Scan(
		&row.ID, &row.JID, &row.ContactID, &row.LastMessageID, &row.LastActivity, &row.Unread)
	if err != nil {
		return conversationRow{}, err
	}
	return row, nil
}

func insertConversation(ctx context.Context, tx pgx.Tx, sessionID, jid string, group bool, contactID *string) (conversationRow, error) {
	id, err := newID()
	if err != nil {
		return conversationRow{}, err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO wa_conversations (id, session_id, jid, is_group, contact_id, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$6)`, id, sessionID, jid, group, contactID, clock.Now())
	if err != nil {
		return conversationRow{}, fmt.Errorf("insert conversation: %w", err)
	}
	return conversationRow{ID: id, JID: jid, ContactID: contactID}, nil
}

type storedMessage struct {
	ID              string
	Type            string
	OrderAt         time.Time
	FromMe          bool
	ClientRequestID *string
}

func findMessageByWAID(ctx context.Context, tx pgx.Tx, sessionID, conversationID, waID string) (*storedMessage, error) {
	var row storedMessage
	err := tx.QueryRow(ctx, `
		SELECT id, type, order_at, client_request_id
		FROM wa_messages
		WHERE session_id = $1 AND conversation_id = $2 AND message_id = $3`,
		sessionID, conversationID, waID).Scan(&row.ID, &row.Type, &row.OrderAt, &row.ClientRequestID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("load message: %w", err)
	}
	return &row, nil
}

// messageIDs are the ids and the first revisions of a new message and its media.
type messageIDs struct {
	message       string
	revision      int32
	media         string
	mediaRevision int32
}

// takeMessageIDs returns the ids that the message had before a logout deleted it, or new ones. The revisions go on from
// the old ones, because a client keeps the copy with the highest revision.
func takeMessageIDs(ctx context.Context, tx pgx.Tx, sessionID, conversationID, waID string, source events.Source) (messageIDs, error) {
	message, err := newID()
	if err != nil {
		return messageIDs{}, err
	}
	media, err := newID()
	if err != nil {
		return messageIDs{}, err
	}
	ids := messageIDs{message: message, revision: 1, media: media, mediaRevision: 1}
	// The sender chooses the WhatsApp id, so a live message can repeat an old one.
	if source != events.SourceHistory {
		return ids, nil
	}
	err = tx.QueryRow(ctx, `
		DELETE FROM wa_message_ids
		WHERE session_id = $1 AND conversation_id = $2 AND message_id = $3
		RETURNING id, revision + 1, COALESCE(media_id, $4), COALESCE(media_revision, 0) + 1`,
		sessionID, conversationID, waID, media).Scan(&ids.message, &ids.revision, &ids.media, &ids.mediaRevision)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return messageIDs{}, fmt.Errorf("take message ids: %w", err)
	}
	return ids, nil
}

func insertMessage(ctx context.Context, tx pgx.Tx, sessionID string, conversation conversationRow, key normalize.Key, message *normalize.NormalizedMessage, body, raw json.RawMessage, clientRequestID string, hasLink bool, status *waWeb.WebMessageInfo_Status, source events.Source) (storedMessage, messageIDs, error) {
	ids, err := takeMessageIDs(ctx, tx, sessionID, conversation.ID, key.ID, source)
	if err != nil {
		return storedMessage{}, messageIDs{}, err
	}
	now := clock.Now()
	orderAt := now
	var sentAt *time.Time
	if message.Timestamp != nil {
		sent, err := time.Parse(time.RFC3339Nano, *message.Timestamp)
		if err != nil {
			return storedMessage{}, messageIDs{}, fmt.Errorf("parse message timestamp: %w", err)
		}
		sentAt = &sent
		orderAt = sent
	}
	msgType := message.Type
	if msgType == "" {
		msgType = "unknown"
	}
	if msgType == "reaction" {
		msgType = "unknown"
	}
	var request *string
	if clientRequestID != "" {
		request = &clientRequestID
	}
	var statusValue *int32
	if status != nil {
		value := int32(*status)
		statusValue = &value
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO wa_messages (
			id, session_id, conversation_id, message_id, from_me, sender_jid, sender_name, type, text,
			has_link, sent_at, order_at, status, content, raw_content, client_request_id, revision, created_at, updated_at
		) VALUES (
			$1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$18
		)`,
		ids.message, sessionID, conversation.ID, key.ID, message.FromMe, message.Sender.ID, message.Sender.Name, msgType, message.Text,
		hasLink, sentAt, orderAt, statusValue, body, raw, request, ids.revision, now)
	if err != nil {
		return storedMessage{}, messageIDs{}, fmt.Errorf("insert message: %w", err)
	}
	return storedMessage{ID: ids.message, Type: msgType, OrderAt: orderAt, FromMe: message.FromMe, ClientRequestID: request}, ids, nil
}

func setClientRequest(ctx context.Context, tx pgx.Tx, messageID, conversationID, requestID string) error {
	now := clock.Now()
	if _, err := tx.Exec(ctx, `
		UPDATE wa_messages SET client_request_id = $2, revision = revision + 1, updated_at = $3 WHERE id = $1`,
		messageID, requestID, now); err != nil {
		return fmt.Errorf("set client request: %w", err)
	}
	if _, err := tx.Exec(ctx, `
		UPDATE wa_conversations SET revision = revision + 1, updated_at = $2 WHERE id = $1`, conversationID, now); err != nil {
		return fmt.Errorf("bump conversation: %w", err)
	}
	return nil
}

func insertMedia(ctx context.Context, tx pgx.Tx, sessionID, conversationID string, ids messageIDs, kind string, cols mediaColumns) error {
	_, err := tx.Exec(ctx, `
		INSERT INTO wa_message_media (
			id, session_id, conversation_id, message_id, kind, mime_type, file_name, size, duration,
			width, height, voice, revision, created_at, updated_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$14)`,
		ids.media, sessionID, conversationID, ids.message, kind, cols.mime, cols.fileName, cols.size, cols.duration,
		cols.width, cols.height, cols.voice, ids.mediaRevision, clock.Now())
	if err != nil {
		return fmt.Errorf("insert message media: %w", err)
	}
	return nil
}

func advanceConversation(ctx context.Context, tx pgx.Tx, conversation conversationRow, saved storedMessage, source events.Source) error {
	lastID := ""
	if conversation.LastMessageID != nil {
		lastID = *conversation.LastMessageID
	}
	newer := conversation.LastActivity == nil || saved.OrderAt.After(*conversation.LastActivity) ||
		(saved.OrderAt.Equal(*conversation.LastActivity) && saved.ID > lastID)
	_, err := tx.Exec(ctx, `
		UPDATE wa_conversations SET
			last_message_id = CASE WHEN $2 THEN $3 ELSE last_message_id END,
			last_activity_at = CASE WHEN $2 THEN $4 ELSE last_activity_at END,
			unread_count = unread_count + $5,
			revision = revision + 1,
			updated_at = $6
		WHERE id = $1`, conversation.ID, newer, saved.ID, saved.OrderAt, inboundUnread(source, conversation, saved), clock.Now())
	if err != nil {
		return fmt.Errorf("advance conversation: %w", err)
	}
	return nil
}

func inboundUnread(source events.Source, conversation conversationRow, saved storedMessage) int {
	if source != events.SourceLive || !listedJID(conversation.JID) || saved.FromMe {
		return 0
	}
	return 1
}

// listedJID reports a chat that the web app shows. A broadcast list and a channel are stored, and
// nothing about them is counted or published. db.ListedChat is the same rule for a query.
func listedJID(jid string) bool { return jidutil.IsPrivate(jid) || jidutil.IsGroup(jid) }

func deref(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}
