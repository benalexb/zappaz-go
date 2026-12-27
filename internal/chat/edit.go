package chat

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/db"
	"github.com/benalexb/zappaz-go/internal/db/dbq"
	"github.com/benalexb/zappaz-go/internal/jsutil"
	"github.com/benalexb/zappaz-go/internal/validate"
	"github.com/benalexb/zappaz-go/internal/wa"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"github.com/jackc/pgx/v5"
	"go.mau.fi/whatsmeow/proto/waE2E"
)

const (
	editTextRequired = "Enter the message text"
	editTextLimit    = 65536
	editTextTooLong  = "Use at most 65,536 characters"
	// confirmedStoreTimeout is for the row of an edit or a deletion that WhatsApp already has.
	confirmedStoreTimeout = 30 * time.Second
)

// MessageEditor sends a text edit or a revoke. The chat tests fake it, so this path does not open a WhatsApp socket.
type MessageEditor interface {
	Connected(sessionID string) bool
	EditText(ctx context.Context, sessionID string, key normalize.Key, text string, mentions []string) (*waE2E.Message, error)
	Revoke(ctx context.Context, sessionID string, key normalize.Key) (*normalize.Envelope, error)
}

// APIDeleteResult is the API delete-for-everyone result.
// Deleted stays nil when the id is missing, ambiguous, or WhatsApp did not confirm. Err then says why.
// Err is not a second return value because HTTP answers those cases with "deleted": null, not with an error.
type APIDeleteResult struct {
	Deleted *APIDeletedMessage
	Err     error
}

// APIDeletedMessage records a revoke WhatsApp accepted.
// Envelope is that revoke proto. The HTTP layer turns it into the Baileys send JSON.
type APIDeletedMessage struct {
	MessageID string
	Envelope  *normalize.Envelope
}

// MessageEdit is the new content of a text message.
type MessageEdit struct {
	Text string
	// Mentions are the JIDs that the edited message mentions. Nil keeps the current ones, except those whose
	// @number the edit removes from the text. An empty list removes all of them.
	Mentions []string
}

type loadedMessage struct {
	row dbq.WaMessage
	jid string
	dto MessageDTO
}

// ParseEditMessage reads the strict edit body.
// Surrounding spaces are kept: the schema only rejects a value that is empty after trim.
func ParseEditMessage(data map[string]any) (MessageEdit, error) {
	v := validate.New(data)
	text, ok := v.String("text").Required().Value()
	err := v.Err()
	if ok {
		err = editTextIssues(err, text)
	}
	rest := validate.New(data)
	mentions := TakeMentions(rest)
	rest.Strict("text", "mentions")
	var extra *apperr.Error
	if errors.As(rest.Err(), &extra) {
		for _, issue := range extra.Issues {
			err = appendIssue(err, issue)
		}
	}
	if err != nil {
		return MessageEdit{}, err
	}
	jids, err := ResolveMentions(mentions)
	if err != nil {
		return MessageEdit{}, err
	}
	return MessageEdit{Text: text, Mentions: jids}, nil
}

func editTextIssues(err error, text string) error {
	n := jsutil.LenUTF16(text)
	if n < 1 {
		err = appendIssue(err, apperr.Issue{Path: "text", Code: "too_small", Message: editTextRequired})
	}
	if n > editTextLimit {
		err = appendIssue(err, apperr.Issue{Path: "text", Code: "too_big", Message: editTextTooLong})
	}
	if jsutil.Trim(text) == "" {
		err = appendIssue(err, apperr.Issue{Path: "text", Code: "custom", Message: editTextRequired})
	}
	return err
}

// EditMessage replaces the caller's own text. EditText is skipped when neither the text nor the mentions change.
func (s *Store) EditMessage(ctx context.Context, sessionID, conversationID, recordID string, edit MessageEdit, editor MessageEditor) (MessageDTO, error) {
	if err := requireMessageIDs(conversationID, recordID); err != nil {
		return MessageDTO{}, err
	}
	loaded, err := s.loadChatMessage(ctx, sessionID, conversationID, recordID)
	if err != nil {
		return MessageDTO{}, err
	}
	if !loaded.row.FromMe {
		return MessageDTO{}, apperr.Forbidden("Only your own messages can be edited")
	}
	if loaded.row.Type != "text" || loaded.row.DeletedAt != nil || loaded.dto.Interactive != nil {
		return MessageDTO{}, apperr.New(http.StatusConflict, apperr.CodeMessageNotEditable, "Only existing text messages and text replies can be edited")
	}
	own, err := s.liveSession(ctx, sessionID, editor)
	if err != nil {
		return MessageDTO{}, err
	}
	var before string
	if loaded.row.Text != nil {
		before = *loaded.row.Text
	}
	mentions := edit.Mentions
	if mentions == nil {
		mentions = keptMentions(loaded.dto.Mentions, before, edit.Text)
	}
	if before == edit.Text && sameMentions(mentions, loaded.dto.Mentions) {
		return loaded.dto, nil
	}
	key := normalize.Key{ID: loaded.row.MessageID, RemoteJID: loaded.jid, FromMe: true}
	content, err := editor.EditText(ctx, sessionID, key, edit.Text, mentions)
	if err != nil {
		slog.Warn("WhatsApp edit could not be confirmed", "sessionId", sessionID, "err", err)
		failed := apperr.New(http.StatusBadGateway, apperr.CodeMessageEditFailed, "WhatsApp edit could not be confirmed; do not retry automatically")
		failed.Cause = err
		return MessageDTO{}, failed
	}
	// The next edit starts from the mentions of the stored message.
	ctx, cancel := confirmedStoreContext(ctx)
	defer cancel()
	// A confirmed edit may omit the proto. Store the same content the editor was given.
	if content == nil {
		content = wa.BuildEditContent(edit.Text, mentions)
	}
	if err := s.UpdateMessage(ctx, sessionID, key, MessageUpdate{Message: content}, own); err != nil {
		return MessageDTO{}, err
	}
	saved, err := s.loadChatMessage(ctx, sessionID, conversationID, recordID)
	if err != nil {
		return MessageDTO{}, err
	}
	return saved.dto, nil
}

// DeleteChatMessage revokes one of the caller's messages in a listed chat.
func (s *Store) DeleteChatMessage(ctx context.Context, sessionID, conversationID, recordID string, editor MessageEditor) (MessageDTO, error) {
	if err := requireMessageIDs(conversationID, recordID); err != nil {
		return MessageDTO{}, err
	}
	jid, err := s.listedChatJID(ctx, sessionID, conversationID)
	if err != nil {
		return MessageDTO{}, err
	}
	own, err := s.liveSession(ctx, sessionID, editor)
	if err != nil {
		return MessageDTO{}, err
	}
	loaded, err := s.loadChatMessage(ctx, sessionID, conversationID, recordID)
	if err != nil {
		return MessageDTO{}, err
	}
	if !loaded.row.FromMe {
		return MessageDTO{}, apperr.Forbidden("Only your own messages can be deleted for everyone")
	}
	if loaded.row.DeletedAt != nil {
		return loaded.dto, nil
	}
	key := normalize.Key{ID: loaded.row.MessageID, RemoteJID: jid, FromMe: true}
	if _, err := editor.Revoke(ctx, sessionID, key); err != nil {
		slog.Warn("WhatsApp deletion could not be confirmed", "sessionId", sessionID, "err", err)
		return MessageDTO{}, unconfirmedDelete(err)
	}
	ctx, cancel := confirmedStoreContext(ctx)
	defer cancel()
	if err := s.UpdateMessage(ctx, sessionID, key, MessageUpdate{Deleted: true}, own); err != nil {
		return MessageDTO{}, err
	}
	saved, err := s.loadChatMessage(ctx, sessionID, conversationID, recordID)
	if err != nil {
		return MessageDTO{}, err
	}
	return saved.dto, nil
}

// DeleteMessageForEveryone is the API delete by WhatsApp id.
// Not found, ambiguous, and a failed revoke all come back as Deleted nil with the reason in Err. A failed tombstone is logged and still counts as success.
func (s *Store) DeleteMessageForEveryone(ctx context.Context, sessionID, messageID string, editor MessageEditor) APIDeleteResult {
	found, err := s.FindRawMessage(ctx, sessionID, messageID, "")
	// A cleared chat keeps its rows without the key, so there is nothing left to name in a revoke.
	if err != nil || found == nil || found.Envelope.Key().RemoteJID == "" {
		warnAPIDelete(sessionID, messageID, err)
		if err == nil {
			err = apperr.New(http.StatusNotFound, apperr.CodeMessageNotFound, "Message not found")
		}
		return APIDeleteResult{Err: err}
	}
	key := found.Envelope.Key()
	if key.ID == "" {
		key.ID = found.MessageID
	}
	if editor == nil {
		err := errors.New("message editor is not configured")
		warnAPIDelete(sessionID, messageID, err)
		return APIDeleteResult{Err: err}
	}
	revoked, err := editor.Revoke(ctx, sessionID, key)
	if err != nil {
		warnAPIDelete(sessionID, messageID, err)
		return APIDeleteResult{Err: unconfirmedDelete(err)}
	}
	ctx, cancel := confirmedStoreContext(ctx)
	defer cancel()
	own, ownErr := s.ownJID(ctx, sessionID)
	if ownErr != nil {
		slog.Error("WhatsApp deletion was confirmed but the session jid could not be read", "sessionId", sessionID, "err", ownErr)
		own = ""
	}
	if err := s.UpdateMessage(ctx, sessionID, key, MessageUpdate{Deleted: true}, own); err != nil {
		slog.Error("WhatsApp deletion was confirmed but the chat row was not updated", "sessionId", sessionID, "err", err)
	}
	return APIDeleteResult{Deleted: &APIDeletedMessage{MessageID: key.ID, Envelope: revoked}}
}

// confirmedStoreContext detaches from the request, which can end while WhatsApp confirms an edit or a deletion.
// The stored message still has to follow WhatsApp.
func confirmedStoreContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), confirmedStoreTimeout)
}

func unconfirmedDelete(cause error) error {
	err := apperr.New(http.StatusBadGateway, apperr.CodeInternalServerError, "WhatsApp deletion could not be confirmed")
	err.Cause = cause
	return err
}

func warnAPIDelete(sessionID, messageID string, err error) {
	args := []any{"sessionId", sessionID}
	if err != nil {
		args = append(args, "err", err)
	}
	slog.Warn("Could not delete message "+messageID+" because it was not found", args...)
}

func requireMessageIDs(conversationID, recordID string) error {
	var issues []apperr.Issue
	if !zodUUID.MatchString(conversationID) {
		issues = append(issues, apperr.Issue{Path: "conversationId", Code: "invalid_format", Message: "Invalid UUID"})
	}
	if !zodUUID.MatchString(recordID) {
		issues = append(issues, apperr.Issue{Path: "messageRecordId", Code: "invalid_format", Message: "Invalid UUID"})
	}
	if len(issues) == 0 {
		return nil
	}
	return &apperr.Error{Status: http.StatusBadRequest, Code: apperr.CodeValidationError, Message: "Invalid request data", Issues: issues}
}

func (s *Store) loadChatMessage(ctx context.Context, sessionID, conversationID, recordID string) (loadedMessage, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT `+messageColumns+` FROM wa_messages m
		WHERE m.session_id = $1 AND m.conversation_id = $2 AND m.id = $3`, sessionID, conversationID, recordID)
	if err != nil {
		return loadedMessage{}, fmt.Errorf("load message: %w", err)
	}
	found, err := pgx.CollectRows(rows, scanMessage)
	if err != nil {
		return loadedMessage{}, fmt.Errorf("load message: %w", err)
	}
	if len(found) == 0 {
		return loadedMessage{}, apperr.New(http.StatusNotFound, apperr.CodeMessageNotFound, "Message not found")
	}
	var jid string
	err = s.pool.QueryRow(ctx, `SELECT jid FROM wa_conversations WHERE session_id = $1 AND id = $2`, sessionID, conversationID).Scan(&jid)
	if errors.Is(err, pgx.ErrNoRows) {
		return loadedMessage{}, apperr.New(http.StatusNotFound, apperr.CodeMessageNotFound, "Message not found")
	}
	if err != nil {
		return loadedMessage{}, fmt.Errorf("load message: %w", err)
	}
	media, err := loadMedia(ctx, s.pool, sessionID, []string{found[0].ID})
	if err != nil {
		return loadedMessage{}, err
	}
	var attached *dbq.WaMessageMedium
	if item, ok := media[found[0].ID]; ok {
		attached = &item
	}
	return loadedMessage{row: found[0], jid: jid, dto: MessageDTOOf(found[0], attached)}, nil
}

// listedChatJID is the WhatsApp address of a chat the web app shows.
func (s *Store) listedChatJID(ctx context.Context, sessionID, conversationID string) (string, error) {
	var jid string
	err := s.pool.QueryRow(ctx, `
		SELECT jid FROM wa_conversations c
		WHERE c.session_id = $1 AND c.id = $2 AND `+db.ListedChat, sessionID, conversationID).Scan(&jid)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", apperr.New(http.StatusNotFound, apperr.CodeConversationNotFound, "Conversation not found")
	}
	if err != nil {
		return "", fmt.Errorf("load conversation: %w", err)
	}
	return jid, nil
}

func (s *Store) liveSession(ctx context.Context, sessionID string, editor MessageEditor) (string, error) {
	own, enabled, err := s.sessionEnabled(ctx, sessionID)
	if err != nil {
		return "", err
	}
	if !enabled {
		return "", apperr.New(http.StatusConflict, apperr.CodeSessionNotEnabled, "Session is disabled")
	}
	if editor == nil || !editor.Connected(sessionID) {
		return "", apperr.New(http.StatusConflict, apperr.CodeSessionNotConnected, "Session is disconnected")
	}
	return own, nil
}

func (s *Store) ownJID(ctx context.Context, sessionID string) (string, error) {
	own, _, err := s.sessionEnabled(ctx, sessionID)
	return own, err
}

func (s *Store) sessionEnabled(ctx context.Context, sessionID string) (string, bool, error) {
	var enabled bool
	var jid *string
	err := s.pool.QueryRow(ctx, `SELECT enabled, jid FROM wa_sessions WHERE id = $1`, sessionID).Scan(&enabled, &jid)
	if err != nil {
		return "", false, fmt.Errorf("session enabled: %w", err)
	}
	if jid == nil {
		return "", enabled, nil
	}
	return *jid, enabled, nil
}
