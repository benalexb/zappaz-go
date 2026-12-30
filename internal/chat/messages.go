package chat

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/db"
	"github.com/benalexb/zappaz-go/internal/db/dbq"
	"github.com/benalexb/zappaz-go/internal/jsutil"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// MessageQuery is one history page. Before walks older messages. After walks newer ones.
type MessageQuery struct {
	Limit  int
	Before string
	After  string
}

// MessageList is one page in ascending order, plus the cursors around it.
type MessageList struct {
	Data       []MessageDTO
	HasMore    bool
	NextCursor *string
	First      *string
	Last       *string
}

// MessagePage is the JSON envelope of a history page, over REST and MCP.
type MessagePage struct {
	Status     string            `json:"status"`
	Data       []MessageDTO      `json:"data"`
	Page       PageInfo          `json:"page"`
	Boundaries MessageBoundaries `json:"boundaries"`
}

// PageInfo says whether the walk can continue, and with which cursor.
type PageInfo struct {
	HasMore    bool    `json:"hasMore"`
	NextCursor *string `json:"nextCursor"`
}

// MessageBoundaries are the cursors of the first and last returned rows.
type MessageBoundaries struct {
	First *string `json:"first"`
	Last  *string `json:"last"`
}

// Envelope is the response body of the page.
func (l MessageList) Envelope() MessagePage {
	return MessagePage{
		Status: "success", Data: l.Data,
		Page:       PageInfo{HasMore: l.HasMore, NextCursor: l.NextCursor},
		Boundaries: MessageBoundaries{First: l.First, Last: l.Last},
	}
}

// ParseMessageQuery reads the history query string.
func ParseMessageQuery(values url.Values) (MessageQuery, error) {
	var issues []apperr.Issue
	query := MessageQuery{Limit: 50}
	if values.Has("limit") {
		n, more := coerceLimit(values.Get("limit"))
		issues = append(issues, more...)
		if len(more) == 0 {
			query.Limit = n
		}
	}
	if values.Has("before") {
		query.Before = values.Get("before")
		if jsutil.LenUTF16(query.Before) > 4096 {
			issues = append(issues, apperr.Issue{Path: "before", Code: "too_big", Message: "Too big: expected string to have <=4096 characters"})
		}
	}
	if values.Has("after") {
		query.After = values.Get("after")
		if jsutil.LenUTF16(query.After) > 4096 {
			issues = append(issues, apperr.Issue{Path: "after", Code: "too_big", Message: "Too big: expected string to have <=4096 characters"})
		}
	}
	if query.Before != "" && query.After != "" {
		issues = append(issues, apperr.Issue{Path: "", Code: "custom", Message: "before and after are mutually exclusive"})
	}
	if len(issues) > 0 {
		return MessageQuery{}, &apperr.Error{
			Status: 400, Code: apperr.CodeValidationError, Message: "Invalid request data", Issues: issues,
		}
	}
	return query, nil
}

// ListMessages returns one history page. The conversation must be a listed chat.
func (s *Store) ListMessages(ctx context.Context, sessionID, conversationID, secret string, query MessageQuery) (MessageList, error) {
	if err := s.RequireListed(ctx, sessionID, conversationID); err != nil {
		return MessageList{}, err
	}
	return s.messagePage(ctx, sessionID, conversationID, secret, []any{"messages", sessionID, conversationID}, query)
}

// RequireListed fails when the id is not one of a chat that the web app shows.
func (s *Store) RequireListed(ctx context.Context, sessionID, conversationID string) error {
	if err := RequireUUID("conversationId", conversationID); err != nil {
		return err
	}
	var exists bool
	err := s.pool.QueryRow(ctx, `
		SELECT EXISTS (
			SELECT 1 FROM wa_conversations c WHERE c.session_id = $1 AND c.id = $2 AND `+db.ListedChat+`
		)`, sessionID, conversationID).Scan(&exists)
	if err != nil {
		return fmt.Errorf("find conversation: %w", err)
	}
	if !exists {
		return apperr.New(http.StatusNotFound, apperr.CodeConversationNotFound, "Conversation not found")
	}
	return nil
}

// messagePage reads one page of a conversation. The caller has checked that the
// conversation exists and is of the kind it serves. scope binds the cursors.
func (s *Store) messagePage(ctx context.Context, sessionID, conversationID, secret string, scope []any, query MessageQuery) (MessageList, error) {
	cursor := query.Before
	forward := false
	if query.Before == "" {
		cursor = query.After
		forward = query.After != ""
	}
	cursorID, cursorAt, err := decodeOrderCursor(secret, cursor, scope)
	if err != nil {
		return MessageList{}, err
	}
	sql, args := messageListSQL(sessionID, conversationID, query.Limit+1, cursorID, cursorAt, forward)
	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return MessageList{}, fmt.Errorf("list messages: %w", err)
	}
	found, err := pgx.CollectRows(rows, scanMessage)
	if err != nil {
		return MessageList{}, fmt.Errorf("list messages: %w", err)
	}
	hasMore := len(found) > query.Limit
	if hasMore {
		found = found[:query.Limit]
	}
	var edge dbq.WaMessage
	if len(found) > 0 {
		edge = found[len(found)-1]
	}
	if !forward {
		slices.Reverse(found)
	}
	data, err := messageDTOs(ctx, s.pool, sessionID, found)
	if err != nil {
		return MessageList{}, err
	}
	out := MessageList{Data: data, HasMore: hasMore}
	if len(found) == 0 {
		return out, nil
	}
	first, err := EncodeCursor(secret, scope, found[0].ID, timePtr(found[0].OrderAt))
	if err != nil {
		return MessageList{}, err
	}
	last, err := EncodeCursor(secret, scope, found[len(found)-1].ID, timePtr(found[len(found)-1].OrderAt))
	if err != nil {
		return MessageList{}, err
	}
	out.First = &first
	out.Last = &last
	if !hasMore {
		return out, nil
	}
	next, err := EncodeCursor(secret, scope, edge.ID, timePtr(edge.OrderAt))
	if err != nil {
		return MessageList{}, err
	}
	out.NextCursor = &next
	return out, nil
}

func messageDTOs(ctx context.Context, pool *pgxpool.Pool, sessionID string, rows []dbq.WaMessage) ([]MessageDTO, error) {
	if len(rows) == 0 {
		return []MessageDTO{}, nil
	}
	ids := make([]string, len(rows))
	for i, row := range rows {
		ids[i] = row.ID
	}
	media, err := loadMedia(ctx, pool, sessionID, ids)
	if err != nil {
		return nil, err
	}
	out := make([]MessageDTO, len(rows))
	for i, row := range rows {
		var attached *dbq.WaMessageMedium
		if item, ok := media[row.ID]; ok {
			attached = &item
		}
		out[i] = MessageDTOOf(row, attached)
	}
	return out, nil
}

func timePtr(t time.Time) *string {
	s := isoTime(t)
	return &s
}

func invalidID(path string) error {
	return &apperr.Error{
		Status: 400, Code: apperr.CodeValidationError, Message: "Invalid request data",
		Issues: []apperr.Issue{{Path: path, Code: "invalid_format", Message: "Invalid UUID"}},
	}
}

// RequireUUID reports the zod UUID error. A valid id returns nil.
func RequireUUID(path, id string) error {
	if zodUUID.MatchString(id) {
		return nil
	}
	return invalidID(path)
}
