package chat

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/db"
	"github.com/benalexb/zappaz-go/internal/db/dbq"
	"github.com/benalexb/zappaz-go/internal/jsutil"
	"github.com/jackc/pgx/v5"
)

// MediaItemDTO is one attachment with the message it belongs to.
type MediaItemDTO struct {
	MediaDTO
	Message MessageDTO `json:"message"`
}

// MediaQuery is the gallery filter. An empty Kind keeps every attachment.
type MediaQuery struct {
	Limit  int
	Cursor string
	Kind   string
}

// MediaList is one page. Count is the whole filter, not the page.
type MediaList struct {
	Data       []MediaItemDTO
	Count      int
	HasMore    bool
	NextCursor *string
}

const mediaKindMessage = `Invalid option: expected one of "image"|"video"|"audio"|"document"|"sticker"|"gallery"`

// ParseMediaQuery reads the media list query string.
func ParseMediaQuery(values url.Values) (MediaQuery, error) {
	var issues []apperr.Issue
	query := MediaQuery{Limit: 50}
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
	if values.Has("kind") {
		query.Kind = values.Get("kind")
		switch query.Kind {
		case "image", "video", "audio", "document", "sticker", "gallery":
		default:
			issues = append(issues, apperr.Issue{Path: "kind", Code: "invalid_value", Message: mediaKindMessage})
		}
	}
	if len(issues) > 0 {
		return MediaQuery{}, &apperr.Error{
			Status: 400, Code: apperr.CodeValidationError, Message: "Invalid request data", Issues: issues,
		}
	}
	return query, nil
}

// ListMedia returns attachments of one private chat. Gallery is newest first. Other kinds are oldest first.
func (s *Store) ListMedia(ctx context.Context, sessionID, conversationID, secret string, query MediaQuery) (MediaList, error) {
	if _, err := s.GetConversation(ctx, sessionID, conversationID); err != nil {
		return MediaList{}, err
	}
	var kind any
	if query.Kind != "" {
		kind = query.Kind
	}
	scope := []any{"message-media", sessionID, conversationID, kind}
	cursorID, cursorValue, err := DecodeCursor(secret, query.Cursor, scope)
	if err != nil {
		return MediaList{}, err
	}
	var cursorAt *time.Time
	if cursorID != "" {
		if cursorValue == nil {
			return MediaList{}, invalidCursor()
		}
		at, err := time.Parse(dtoTime, *cursorValue)
		if err != nil {
			return MediaList{}, invalidCursor()
		}
		cursorAt = &at
	}
	var out MediaList
	err = db.InTx(ctx, s.pool, func(_ *dbq.Queries, tx pgx.Tx) error {
		where, args, _ := mediaFilterSQL(sessionID, conversationID, query.Kind, "", nil)
		from := ` FROM wa_messages m
			JOIN wa_message_media md ON md.session_id = m.session_id AND md.conversation_id = m.conversation_id AND md.message_id = m.id
			JOIN wa_conversations c ON c.session_id = m.session_id AND c.id = m.conversation_id
			WHERE `
		if err := tx.QueryRow(ctx, `SELECT count(*)`+from+where, args...).Scan(&out.Count); err != nil {
			return fmt.Errorf("count media: %w", err)
		}
		where, args, dir := mediaFilterSQL(sessionID, conversationID, query.Kind, cursorID, cursorAt)
		args = append(args, query.Limit+1)
		rows, err := tx.Query(ctx, `SELECT `+prefixed("m", messageColumns)+`, `+prefixed("md", mediumColumns)+from+where+
			` ORDER BY m.order_at `+dir+`, m.id `+dir+fmt.Sprintf(" LIMIT $%d", len(args)), args...)
		if err != nil {
			return fmt.Errorf("list media: %w", err)
		}
		found, err := pgx.CollectRows(rows, scanMediaRow)
		if err != nil {
			return fmt.Errorf("list media: %w", err)
		}
		out.HasMore = len(found) > query.Limit
		if out.HasMore {
			found = found[:query.Limit]
		}
		out.Data = make([]MediaItemDTO, len(found))
		for i, row := range found {
			mapped := MessageDTOOf(row.message, &row.media)
			out.Data[i] = MediaItemDTO{MediaDTO: MediaDTOOf(row.media), Message: mapped}
		}
		if !out.HasMore || len(found) == 0 {
			return nil
		}
		last := found[len(found)-1]
		formatted := isoTime(last.message.OrderAt)
		encoded, err := EncodeCursor(secret, scope, last.message.ID, &formatted)
		if err != nil {
			return err
		}
		out.NextCursor = &encoded
		return nil
	})
	return out, err
}

type mediaRow struct {
	message dbq.WaMessage
	media   dbq.WaMessageMedium
}

func scanMediaRow(row pgx.CollectableRow) (mediaRow, error) {
	var item mediaRow
	err := row.Scan(
		&item.message.ID, &item.message.SessionID, &item.message.ConversationID, &item.message.MessageID, &item.message.FromMe,
		&item.message.SenderJid, &item.message.SenderName, &item.message.Type, &item.message.Text, &item.message.HasLink,
		&item.message.SentAt, &item.message.OrderAt, &item.message.Revision, &item.message.EditedAt, &item.message.DeletedAt,
		&item.message.ClientRequestID, &item.message.Status, &item.message.Content, &item.message.RawContent,
		&item.message.CreatedAt, &item.message.UpdatedAt,
		&item.media.ID, &item.media.SessionID, &item.media.ConversationID, &item.media.MessageID, &item.media.Kind,
		&item.media.MimeType, &item.media.FileName, &item.media.Size, &item.media.Duration, &item.media.Width, &item.media.Height,
		&item.media.Voice, &item.media.ThumbnailBase64, &item.media.ThumbnailMimeType, &item.media.ThumbnailWidth,
		&item.media.ThumbnailHeight, &item.media.StorageStatus, &item.media.Revision, &item.media.CreatedAt, &item.media.UpdatedAt,
	)
	return item, err
}

func prefixed(alias, columns string) string {
	parts := strings.Split(columns, ", ")
	for i, part := range parts {
		parts[i] = alias + "." + part
	}
	return strings.Join(parts, ", ")
}
