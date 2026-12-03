package chat

import (
	"context"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/db/dbq"
	"github.com/benalexb/zappaz-go/internal/jsutil"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// zodUUID is the zod v4 uuid check, including the two documented sentinels.
var zodUUID = regexp.MustCompile(`^(?:[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[1-8][0-9a-fA-F]{3}-[89abAB][0-9a-fA-F]{3}-[0-9a-fA-F]{12}|00000000-0000-0000-0000-000000000000|ffffffff-ffff-ffff-ffff-ffffffffffff)$`)

// ConversationQuery is the list filter after the zod defaults.
type ConversationQuery struct {
	Limit   int
	Cursor  string
	Q       string
	LabelID string
}

// ConversationList is one page of private chats that have a message.
type ConversationList struct {
	Data       []ConversationDTO
	HasMore    bool
	NextCursor *string
}

// ParseConversationQuery reads the conversation list query string.
func ParseConversationQuery(values url.Values) (ConversationQuery, error) {
	var issues []apperr.Issue
	query := ConversationQuery{Limit: 50, Q: ""}
	if values.Has("limit") {
		n, more := coerceLimit(values.Get("limit"))
		issues = append(issues, more...)
		if len(more) == 0 {
			query.Limit = n
		}
	}
	if values.Has("cursor") {
		query.Cursor = values.Get("cursor")
		if jsutil.LenUTF16(query.Cursor) > 4096 {
			issues = append(issues, apperr.Issue{Path: "cursor", Code: "too_big", Message: "Too big: expected string to have <=4096 characters"})
		}
	}
	if values.Has("q") {
		query.Q = values.Get("q")
		if jsutil.LenUTF16(query.Q) > 200 {
			issues = append(issues, apperr.Issue{Path: "q", Code: "too_big", Message: "Too big: expected string to have <=200 characters"})
		}
	}
	if values.Has("labelId") {
		query.LabelID = values.Get("labelId")
		if !zodUUID.MatchString(query.LabelID) {
			issues = append(issues, apperr.Issue{Path: "labelId", Code: "invalid_format", Message: "Invalid UUID"})
		}
	}
	if len(issues) > 0 {
		return ConversationQuery{}, &apperr.Error{
			Status: 400, Code: apperr.CodeValidationError, Message: "Invalid request data", Issues: issues,
		}
	}
	return query, nil
}

// ListConversations returns one keyset page. The cursor is bound to the same search and label.
func (s *Store) ListConversations(ctx context.Context, sessionID, secret string, query ConversationQuery) (ConversationList, error) {
	scope := conversationScope(sessionID, query)
	cursorID, cursorValue, err := DecodeCursor(secret, query.Cursor, scope)
	if err != nil {
		return ConversationList{}, err
	}
	var cursorAt *time.Time
	if cursorValue != nil {
		at, err := time.Parse(dtoTime, *cursorValue)
		if err != nil {
			return ConversationList{}, invalidCursor()
		}
		cursorAt = &at
	}
	sql, args := conversationListSQL(sessionID, query, cursorID, cursorAt)
	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return ConversationList{}, fmt.Errorf("list conversations: %w", err)
	}
	found, err := pgx.CollectRows(rows, scanConversation)
	if err != nil {
		return ConversationList{}, fmt.Errorf("list conversations: %w", err)
	}
	hasMore := len(found) > query.Limit
	if hasMore {
		found = found[:query.Limit]
	}
	data, err := s.conversationDTOs(ctx, sessionID, found)
	if err != nil {
		return ConversationList{}, err
	}
	out := ConversationList{Data: data, HasMore: hasMore}
	if !hasMore || len(found) == 0 {
		return out, nil
	}
	last := found[len(found)-1]
	var value *string
	if last.LastActivityAt != nil {
		formatted := isoTime(*last.LastActivityAt)
		value = &formatted
	}
	encoded, err := EncodeCursor(secret, scope, last.ID, value)
	if err != nil {
		return ConversationList{}, err
	}
	out.NextCursor = &encoded
	return out, nil
}

func conversationScope(sessionID string, query ConversationQuery) []any {
	var label any
	if query.LabelID != "" {
		label = query.LabelID
	}
	return []any{"conversations", sessionID, query.Q, label}
}

func (s *Store) conversationDTOs(ctx context.Context, sessionID string, rows []dbq.WaConversation) ([]ConversationDTO, error) {
	if len(rows) == 0 {
		return []ConversationDTO{}, nil
	}
	contactIDs := make([]string, 0, len(rows))
	messageIDs := make([]string, 0, len(rows))
	conversationIDs := make([]string, len(rows))
	seenContact := map[string]struct{}{}
	for i, row := range rows {
		conversationIDs[i] = row.ID
		if row.ContactID != nil {
			if _, ok := seenContact[*row.ContactID]; !ok {
				seenContact[*row.ContactID] = struct{}{}
				contactIDs = append(contactIDs, *row.ContactID)
			}
		}
		if row.LastMessageID != nil {
			messageIDs = append(messageIDs, *row.LastMessageID)
		}
	}
	contacts, err := contactsByID(ctx, s.pool, sessionID, contactIDs)
	if err != nil {
		return nil, err
	}
	messages, err := loadMessages(ctx, s.pool, sessionID, messageIDs)
	if err != nil {
		return nil, err
	}
	media, err := loadMedia(ctx, s.pool, sessionID, messageIDs)
	if err != nil {
		return nil, err
	}
	labels, err := loadLabels(ctx, s.pool, sessionID, conversationIDs)
	if err != nil {
		return nil, err
	}
	out := make([]ConversationDTO, len(rows))
	for i, row := range rows {
		var contact *dbq.WaContact
		if row.ContactID != nil {
			if found, ok := contacts[*row.ContactID]; ok {
				contact = &found
			}
		}
		var last *MessageDTO
		if row.LastMessageID != nil {
			if message, ok := messages[*row.LastMessageID]; ok {
				var attached *dbq.WaMessageMedium
				if item, ok := media[message.ID]; ok {
					attached = &item
				}
				mapped := MessageDTOOf(message, attached)
				last = &mapped
			}
		}
		out[i] = ConversationDTOOf(row, contact, labels[row.ID], last)
	}
	return out, nil
}

func coerceLimit(raw string) (int, []apperr.Issue) {
	n, kind := jsNumber(strings.TrimSpace(raw))
	switch kind {
	case numberNaN:
		return 0, []apperr.Issue{{Path: "limit", Code: "invalid_type", Message: "Invalid input: expected number, received NaN"}}
	case numberInf:
		message := "Invalid input: expected number, received Infinity"
		if n < 0 {
			message = "Invalid input: expected number, received -Infinity"
		}
		return 0, []apperr.Issue{{Path: "limit", Code: "invalid_type", Message: message}}
	}
	var issues []apperr.Issue
	switch {
	case n > maxSafeInteger:
		issues = append(issues, apperr.Issue{Path: "limit", Code: "too_big", Message: "Too big: expected int to be <=9007199254740991"})
	case n < -maxSafeInteger:
		issues = append(issues, apperr.Issue{Path: "limit", Code: "too_small", Message: "Too small: expected int to be >=-9007199254740991"})
	case math.Trunc(n) != n:
		issues = append(issues, apperr.Issue{Path: "limit", Code: "invalid_type", Message: "Invalid input: expected int, received number"})
	}
	if n > 100 {
		issues = append(issues, apperr.Issue{Path: "limit", Code: "too_big", Message: "Too big: expected number to be <=100"})
	}
	if n < 1 {
		issues = append(issues, apperr.Issue{Path: "limit", Code: "too_small", Message: "Too small: expected number to be >=1"})
	}
	if len(issues) > 0 {
		return 0, issues
	}
	return int(n), nil
}

type jsKind int

const (
	numberOK jsKind = iota
	numberNaN
	numberInf
)

func contactsByID(ctx context.Context, pool *pgxpool.Pool, sessionID string, ids []string) (map[string]dbq.WaContact, error) {
	out := map[string]dbq.WaContact{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := pool.Query(ctx, `
		SELECT id, session_id, jid, phone_number, lid, name, push_name, local_name, is_saved, email, annotations,
			avatar_url, avatar_checked_at, revision, created_at, updated_at
		FROM wa_contacts WHERE session_id = $1 AND id = ANY($2::text[])`, sessionID, ids)
	if err != nil {
		return nil, fmt.Errorf("list conversation contacts: %w", err)
	}
	items, err := pgx.CollectRows(rows, scanContact)
	if err != nil {
		return nil, fmt.Errorf("list conversation contacts: %w", err)
	}
	for _, item := range items {
		out[item.ID] = item
	}
	return out, nil
}

func loadMessages(ctx context.Context, pool *pgxpool.Pool, sessionID string, ids []string) (map[string]dbq.WaMessage, error) {
	out := map[string]dbq.WaMessage{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := pool.Query(ctx, `
		SELECT id, session_id, conversation_id, message_id, from_me, sender_jid, sender_name, type, text, has_link,
			sent_at, order_at, revision, edited_at, deleted_at, client_request_id, status, content, raw_content,
			created_at, updated_at
		FROM wa_messages WHERE session_id = $1 AND id = ANY($2::text[])`, sessionID, ids)
	if err != nil {
		return nil, fmt.Errorf("list conversation messages: %w", err)
	}
	items, err := pgx.CollectRows(rows, scanMessage)
	if err != nil {
		return nil, fmt.Errorf("list conversation messages: %w", err)
	}
	for _, item := range items {
		out[item.ID] = item
	}
	return out, nil
}

func loadMedia(ctx context.Context, pool *pgxpool.Pool, sessionID string, messageIDs []string) (map[string]dbq.WaMessageMedium, error) {
	out := map[string]dbq.WaMessageMedium{}
	if len(messageIDs) == 0 {
		return out, nil
	}
	rows, err := pool.Query(ctx, `
		SELECT id, session_id, conversation_id, message_id, kind, mime_type, file_name, size, duration, width, height,
			voice, thumbnail_base64, thumbnail_mime_type, thumbnail_width, thumbnail_height, storage_status, revision,
			created_at, updated_at
		FROM wa_message_media WHERE session_id = $1 AND message_id = ANY($2::text[])`, sessionID, messageIDs)
	if err != nil {
		return nil, fmt.Errorf("list conversation media: %w", err)
	}
	items, err := pgx.CollectRows(rows, scanMedium)
	if err != nil {
		return nil, fmt.Errorf("list conversation media: %w", err)
	}
	for _, item := range items {
		out[item.MessageID] = item
	}
	return out, nil
}

func loadLabels(ctx context.Context, pool *pgxpool.Pool, sessionID string, conversationIDs []string) (map[string][]string, error) {
	out := map[string][]string{}
	rows, err := pool.Query(ctx, `
		SELECT conversation_id, label_id FROM wa_conversation_label_links
		WHERE session_id = $1 AND conversation_id = ANY($2::text[])
		ORDER BY conversation_id, label_id`, sessionID, conversationIDs)
	if err != nil {
		return nil, fmt.Errorf("list conversation labels: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var conversationID, labelID string
		if err := rows.Scan(&conversationID, &labelID); err != nil {
			return nil, fmt.Errorf("list conversation labels: %w", err)
		}
		out[conversationID] = append(out[conversationID], labelID)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list conversation labels: %w", err)
	}
	return out, nil
}

func scanConversation(row pgx.CollectableRow) (dbq.WaConversation, error) {
	var item dbq.WaConversation
	err := row.Scan(
		&item.ID, &item.SessionID, &item.ContactID, &item.Jid, &item.IsGroup, &item.LastMessageID, &item.LastActivityAt,
		&item.UnreadCount, &item.LastReadMessageID, &item.LastReadOrderAt, &item.Revision, &item.CreatedAt, &item.UpdatedAt,
	)
	return item, err
}

func scanContact(row pgx.CollectableRow) (dbq.WaContact, error) {
	var item dbq.WaContact
	err := row.Scan(
		&item.ID, &item.SessionID, &item.Jid, &item.PhoneNumber, &item.Lid, &item.Name, &item.PushName, &item.LocalName,
		&item.IsSaved, &item.Email, &item.Annotations, &item.AvatarUrl, &item.AvatarCheckedAt, &item.Revision,
		&item.CreatedAt, &item.UpdatedAt,
	)
	return item, err
}

func scanMessage(row pgx.CollectableRow) (dbq.WaMessage, error) {
	var item dbq.WaMessage
	err := row.Scan(
		&item.ID, &item.SessionID, &item.ConversationID, &item.MessageID, &item.FromMe, &item.SenderJid, &item.SenderName,
		&item.Type, &item.Text, &item.HasLink, &item.SentAt, &item.OrderAt, &item.Revision, &item.EditedAt, &item.DeletedAt,
		&item.ClientRequestID, &item.Status, &item.Content, &item.RawContent, &item.CreatedAt, &item.UpdatedAt,
	)
	return item, err
}

func scanMedium(row pgx.CollectableRow) (dbq.WaMessageMedium, error) {
	var item dbq.WaMessageMedium
	err := row.Scan(
		&item.ID, &item.SessionID, &item.ConversationID, &item.MessageID, &item.Kind, &item.MimeType, &item.FileName,
		&item.Size, &item.Duration, &item.Width, &item.Height, &item.Voice, &item.ThumbnailBase64, &item.ThumbnailMimeType,
		&item.ThumbnailWidth, &item.ThumbnailHeight, &item.StorageStatus, &item.Revision, &item.CreatedAt, &item.UpdatedAt,
	)
	return item, err
}

func jsNumber(raw string) (float64, jsKind) {
	if raw == "" {
		return 0, numberOK
	}
	if raw == "Infinity" || raw == "+Infinity" {
		return math.Inf(1), numberInf
	}
	if raw == "-Infinity" {
		return math.Inf(-1), numberInf
	}
	if len(raw) > 2 && (raw[0] == '0') && (raw[1] == 'x' || raw[1] == 'X') {
		v, err := strconv.ParseUint(raw[2:], 16, 64)
		if err != nil {
			return 0, numberNaN
		}
		return float64(v), numberOK
	}
	n, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(n) || math.IsInf(n, 0) {
		return 0, numberNaN
	}
	return n, numberOK
}
