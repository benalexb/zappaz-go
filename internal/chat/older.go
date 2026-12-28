package chat

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/wa"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"github.com/jackc/pgx/v5"
)

// OlderSource asks the phone for the messages of a chat before one, and stores them. With more, the next call for the
// same message goes on where this one ended. Messages up to since are not wanted. *wa.Engine implements it.
type OlderSource interface {
	OlderMessages(ctx context.Context, sessionID string, before normalize.Key, at, since time.Time) (more bool, err error)
}

// olderRounds is how often one call asks the phone when nothing was stored. Phones may limit requests.
const olderRounds = 10

// OlderDTO is the result of one request. HasMore says that another request can bring more, also when Imported is 0.
type OlderDTO struct {
	Imported int  `json:"imported"`
	HasMore  bool `json:"hasMore"`
}

// FetchOlderMessages asks the phone for the messages before the oldest stored one and returns when they are stored.
// WhatsApp needs a message to start from, so a conversation without messages gets none. The phone counts messages that
// are not stored, such as notices in a group, so this asks again until something was stored, for olderRounds times and
// OlderWait at most.
func (s *Store) FetchOlderMessages(ctx context.Context, sessionID, conversationID string, source OlderSource) (OlderDTO, error) {
	if !zodUUID.MatchString(conversationID) {
		return OlderDTO{}, invalidID("conversationId")
	}
	if _, err := s.listedChatJID(ctx, sessionID, conversationID); err != nil {
		return OlderDTO{}, err
	}
	if source == nil {
		return OlderDTO{}, apperr.New(http.StatusConflict, apperr.CodeSessionNotConnected, "Session is disconnected")
	}
	key, at, since, err := s.oldestMessage(ctx, sessionID, conversationID)
	if errors.Is(err, pgx.ErrNoRows) {
		return OlderDTO{}, nil
	}
	if err != nil {
		return OlderDTO{}, fmt.Errorf("load oldest message: %w", err)
	}
	before, err := s.countUntil(ctx, sessionID, conversationID, at)
	if err != nil {
		return OlderDTO{}, err
	}
	wait, cancel := context.WithTimeout(ctx, wa.OlderWait)
	defer cancel()
	for round := 1; ; round++ {
		more, err := source.OlderMessages(wait, sessionID, key, at, since)
		if round > 1 && err != nil && ctx.Err() == nil && wait.Err() != nil {
			return OlderDTO{HasMore: true}, nil // the phone did answer, and there was no time for the rest
		}
		if err != nil {
			return OlderDTO{}, passSend(err, "fetch older messages")
		}
		after, err := s.countUntil(ctx, sessionID, conversationID, at)
		if err != nil {
			return OlderDTO{}, err
		}
		if after > before || !more || round == olderRounds {
			return OlderDTO{Imported: max(0, after-before), HasMore: more}, nil
		}
		if _, err := s.listedChatJID(ctx, sessionID, conversationID); err != nil {
			return OlderDTO{}, err // deleted during the wait
		}
	}
}

// oldestMessage returns the key and the time of the oldest message. The phone may not have a deleted one any more, so
// that comes last. The key has both identifiers of a private chat when they are known. since is when the chat was last deleted: older messages than
// that are not stored again, see historyBlocked.
func (s *Store) oldestMessage(ctx context.Context, sessionID, conversationID string) (key normalize.Key, at, since time.Time, err error) {
	var raw json.RawMessage
	var phone, lid *string
	var deleted *time.Time
	err = s.pool.QueryRow(ctx, `
		SELECT c.jid, m.message_id, m.from_me, m.order_at, m.raw_content, ct.phone_number, ct.lid, (
			SELECT d.history_before FROM wa_conversation_deletions d
			WHERE d.session_id = c.session_id AND d.jid IN (c.jid, ct.jid, ct.lid, ct.phone_number || '@s.whatsapp.net')
			ORDER BY d.deleted_at DESC LIMIT 1)
		FROM wa_messages m
		JOIN wa_conversations c ON c.session_id = m.session_id AND c.id = m.conversation_id
		LEFT JOIN wa_contacts ct ON ct.session_id = c.session_id AND ct.id = c.contact_id
		WHERE m.session_id = $1 AND m.conversation_id = $2
		ORDER BY m.deleted_at IS NOT NULL, m.order_at, m.id LIMIT 1`, sessionID, conversationID).
		Scan(&key.RemoteJID, &key.ID, &key.FromMe, &at, &raw, &phone, &lid, &deleted)
	if err != nil {
		return normalize.Key{}, time.Time{}, time.Time{}, err
	}
	if deleted != nil {
		since = *deleted
	}
	// The phone knows a group or a broadcast list by the identifier that came with the message.
	if env, err := normalize.DecodeRaw(raw); err == nil && env.Key().RemoteJID != "" {
		key.RemoteJID, key.RemoteJIDAlt = env.Key().RemoteJID, env.Key().RemoteJIDAlt
	}
	switch _, server, _ := strings.Cut(key.RemoteJID, "@"); {
	case server == "lid" && phone != nil:
		key.RemoteJIDAlt = *phone + "@s.whatsapp.net"
	case server == "s.whatsapp.net" && lid != nil:
		key.RemoteJIDAlt = *lid
	}
	return key, at, since, nil
}

// countUntil counts the messages of a conversation up to a time. New messages do not change it.
func (s *Store) countUntil(ctx context.Context, sessionID, conversationID string, at time.Time) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `
		SELECT count(*) FROM wa_messages WHERE session_id = $1 AND conversation_id = $2 AND order_at <= $3`,
		sessionID, conversationID, at).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("count older messages: %w", err)
	}
	return n, nil
}
