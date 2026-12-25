package chat

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/jsutil"
	"github.com/jackc/pgx/v5"
)

var (
	apiPhone = regexp.MustCompile(`^\d{1,15}$`)
	apiLID   = regexp.MustCompile(`^\d+@lid$`)
	apiJID   = regexp.MustCompile(`^\d+@(s\.whatsapp\.net|lid)$`)
)

// APIMessageFilters narrow a session message read. Empty fields are unset.
// Phone, lid, and jid are AND-ed, each through identityClause.
type APIMessageFilters struct {
	ConversationID string
	PhoneNumber    string
	LID            string
	JID            string
}

// APIMessageQuery is one session-wide history page plus those filters.
type APIMessageQuery struct {
	MessageQuery
	APIMessageFilters
}

// ParseAPIMessagesQuery reads MessageQuerySchema extended with the message filters.
func ParseAPIMessagesQuery(values url.Values) (APIMessageQuery, error) {
	query := APIMessageQuery{MessageQuery: MessageQuery{Limit: 50}}
	var issues []apperr.Issue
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
	filters, filterIssues := parseAPIMessageFilters(values)
	issues = append(issues, filterIssues...)
	// Empty before is falsy in the zod refine, so it does not clash with after.
	if query.Before != "" && query.After != "" {
		issues = append(issues, apperr.Issue{Path: "", Code: "custom", Message: "before and after are mutually exclusive"})
	}
	if len(issues) > 0 {
		return APIMessageQuery{}, validation(issues)
	}
	query.APIMessageFilters = filters
	return query, nil
}

// ParseAPIMessageLookup reads GetMessageQuerySchema. Unknown query keys are ignored.
func ParseAPIMessageLookup(values url.Values) (APIMessageFilters, error) {
	filters, issues := parseAPIMessageFilters(values)
	if !hasAPIMessageFilter(values) {
		issues = append(issues, apperr.Issue{Path: "", Code: "custom", Message: "At least one conversation filter is required"})
	}
	if len(issues) > 0 {
		return APIMessageFilters{}, validation(issues)
	}
	return filters, nil
}

// ValidateAPIMessageID checks the WhatsApp id length from GetMessageParamsSchema.
func ValidateAPIMessageID(messageID string) error {
	if jsutil.LenUTF16(messageID) < 1 {
		return validation([]apperr.Issue{{Path: "messageId", Code: "too_small", Message: "Too small: expected string to have >=1 characters"}})
	}
	if jsutil.LenUTF16(messageID) > 128 {
		return validation([]apperr.Issue{{Path: "messageId", Code: "too_big", Message: "Too big: expected string to have <=128 characters"}})
	}
	return nil
}

func parseAPIMessageFilters(values url.Values) (APIMessageFilters, []apperr.Issue) {
	var filters APIMessageFilters
	var issues []apperr.Issue
	if values.Has("conversationId") {
		filters.ConversationID = values.Get("conversationId")
		if !zodUUID.MatchString(filters.ConversationID) {
			issues = append(issues, apperr.Issue{Path: "conversationId", Code: "invalid_format", Message: "Invalid UUID"})
		}
	}
	if values.Has("phoneNumber") {
		filters.PhoneNumber = values.Get("phoneNumber")
		if !apiPhone.MatchString(filters.PhoneNumber) {
			issues = append(issues, apperr.Issue{Path: "phoneNumber", Code: "invalid_format", Message: `Invalid string: must match pattern /^\d{1,15}$/`})
		}
	}
	if values.Has("lid") {
		filters.LID = values.Get("lid")
		issues = append(issues, checkAPIString("lid", filters.LID, apiLID, `Invalid string: must match pattern /^\d+@lid$/`)...)
	}
	if values.Has("jid") {
		filters.JID = values.Get("jid")
		issues = append(issues, checkAPIString("jid", filters.JID, apiJID, `Invalid string: must match pattern /^\d+@(s\.whatsapp\.net|lid)$/`)...)
	}
	return filters, issues
}

func checkAPIString(path, value string, re *regexp.Regexp, message string) []apperr.Issue {
	var issues []apperr.Issue
	if !re.MatchString(value) {
		issues = append(issues, apperr.Issue{Path: path, Code: "invalid_format", Message: message})
	}
	if jsutil.LenUTF16(value) > 128 {
		issues = append(issues, apperr.Issue{Path: path, Code: "too_big", Message: "Too big: expected string to have <=128 characters"})
	}
	return issues
}

func hasAPIMessageFilter(values url.Values) bool {
	return values.Has("conversationId") || values.Has("phoneNumber") || values.Has("lid") || values.Has("jid")
}

// ListAPIMessages returns one ascending page of private messages in the session.
// A filter that matches nothing is an empty page, not a 404.
func (s *Store) ListAPIMessages(ctx context.Context, sessionID, secret string, query APIMessageQuery) (MessageList, error) {
	cursor := query.Before
	forward := false
	if query.Before == "" {
		cursor = query.After
		forward = query.After != ""
	}
	scope := apiMessageScope(sessionID, query.APIMessageFilters)
	cursorID, cursorAt, err := decodeOrderCursor(secret, cursor, scope)
	if err != nil {
		return MessageList{}, err
	}
	args := &sqlArgs{}
	filter, err := apiMessageFilter(args, sessionID, query.APIMessageFilters, "", cursorID, cursorAt, forward)
	if err != nil {
		return MessageList{}, err
	}
	dir := "DESC"
	if forward {
		dir = "ASC"
	}
	sql := `SELECT ` + apiMessageColumns + apiMessageFrom + filter +
		` ORDER BY m.order_at ` + dir + `, m.id ` + dir + ` LIMIT ` + args.add(query.Limit+1)
	rows, err := s.pool.Query(ctx, sql, args.values...)
	if err != nil {
		return MessageList{}, fmt.Errorf("list api messages: %w", err)
	}
	found, err := pgx.CollectRows(rows, scanMessage)
	if err != nil {
		return MessageList{}, fmt.Errorf("list api messages: %w", err)
	}
	hasMore := len(found) > query.Limit
	if hasMore {
		found = found[:query.Limit]
	}
	var edgeID string
	var edgeAt time.Time
	if len(found) > 0 {
		edgeID = found[len(found)-1].ID
		edgeAt = found[len(found)-1].OrderAt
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
	next, err := EncodeCursor(secret, scope, edgeID, timePtr(edgeAt))
	if err != nil {
		return MessageList{}, err
	}
	out.NextCursor = &next
	return out, nil
}

// GetAPIMessage returns one private message by its WhatsApp id.
// Several rows can share that id; this returns one of them, the same way Prisma findFirst does.
func (s *Store) GetAPIMessage(ctx context.Context, sessionID, messageID string, filters APIMessageFilters) (MessageDTO, error) {
	if err := ValidateAPIMessageID(messageID); err != nil {
		return MessageDTO{}, err
	}
	if filters.ConversationID == "" && filters.PhoneNumber == "" && filters.LID == "" && filters.JID == "" {
		return MessageDTO{}, validation([]apperr.Issue{{Path: "", Code: "custom", Message: "At least one conversation filter is required"}})
	}
	args := &sqlArgs{}
	filter, err := apiMessageFilter(args, sessionID, filters, messageID, "", nil, false)
	if err != nil {
		return MessageDTO{}, err
	}
	// No AMBIGUOUS_MESSAGE_ID: a repeated WhatsApp id still yields a single row.
	sql := `SELECT ` + apiMessageColumns + apiMessageFrom + filter + ` ORDER BY m.id ASC LIMIT 1`
	rows, err := s.pool.Query(ctx, sql, args.values...)
	if err != nil {
		return MessageDTO{}, fmt.Errorf("get api message: %w", err)
	}
	found, err := pgx.CollectRows(rows, scanMessage)
	if err != nil {
		return MessageDTO{}, fmt.Errorf("get api message: %w", err)
	}
	if len(found) == 0 {
		return MessageDTO{}, apperr.New(http.StatusNotFound, apperr.CodeMessageNotFound, "Message not found")
	}
	data, err := messageDTOs(ctx, s.pool, sessionID, found)
	if err != nil {
		return MessageDTO{}, err
	}
	return data[0], nil
}

func decodeOrderCursor(secret, cursor string, scope []any) (string, *time.Time, error) {
	cursorID, cursorValue, err := DecodeCursor(secret, cursor, scope)
	if err != nil {
		return "", nil, err
	}
	if cursorID == "" {
		return "", nil, nil
	}
	if cursorValue == nil {
		return "", nil, invalidCursor()
	}
	at, err := time.Parse(dtoTime, *cursorValue)
	if err != nil {
		return "", nil, invalidCursor()
	}
	return cursorID, &at, nil
}

func apiMessageScope(sessionID string, filters APIMessageFilters) []any {
	return []any{
		"session-messages", sessionID,
		nullScope(filters.ConversationID), nullScope(filters.PhoneNumber), nullScope(filters.LID), nullScope(filters.JID),
	}
}

// Unset filters are JSON null so the cursor scope matches the TypeScript array.
func nullScope(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func apiMessageFilter(args *sqlArgs, sessionID string, filters APIMessageFilters, messageID, cursorID string, cursorAt *time.Time, forward bool) (string, error) {
	where := []string{
		"m.session_id = " + args.add(sessionID),
		"c.is_group = false",
	}
	if filters.ConversationID != "" {
		where = append(where, "m.conversation_id = "+args.add(filters.ConversationID))
	}
	if filters.PhoneNumber != "" {
		clause, err := identityClause(args, filters.PhoneNumber+"@s.whatsapp.net")
		if err != nil {
			return "", fmt.Errorf("api message phone: %w", err)
		}
		where = append(where, clause)
	}
	if filters.LID != "" {
		clause, err := identityClause(args, filters.LID)
		if err != nil {
			return "", fmt.Errorf("api message lid: %w", err)
		}
		where = append(where, clause)
	}
	if filters.JID != "" {
		clause, err := identityClause(args, filters.JID)
		if err != nil {
			return "", fmt.Errorf("api message jid: %w", err)
		}
		where = append(where, clause)
	}
	if messageID != "" {
		where = append(where, "m.message_id = "+args.add(messageID))
	}
	if cursorID != "" && cursorAt != nil {
		op := "<"
		if forward {
			op = ">"
		}
		at := args.add(*cursorAt)
		id := args.add(cursorID)
		where = append(where, "(m.order_at "+op+" "+at+" OR (m.order_at = "+at+" AND m.id "+op+" "+id+"))")
	}
	return strings.Join(where, " AND "), nil
}

// Joins match FindRawMessage. Columns are qualified because those tables repeat id and session_id.
const apiMessageFrom = `
FROM wa_messages m
JOIN wa_conversations c ON c.session_id = m.session_id AND c.id = m.conversation_id
LEFT JOIN wa_contacts ct ON ct.session_id = c.session_id AND ct.id = c.contact_id
WHERE `

var apiMessageColumns = prefixColumns("m", messageColumns)

func prefixColumns(alias, columns string) string {
	fields := strings.Split(columns, ", ")
	for i, field := range fields {
		fields[i] = alias + "." + field
	}
	return strings.Join(fields, ", ")
}
