package chat

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/db"
	"github.com/benalexb/zappaz-go/internal/db/dbq"
	"github.com/benalexb/zappaz-go/internal/jsutil"
	"github.com/benalexb/zappaz-go/internal/wa/jidutil"
	"github.com/jackc/pgx/v5"
)

// LibraryQuery is the library filter after the zod defaults.
type LibraryQuery struct {
	Limit          int
	Cursor         string
	Kind           string
	ConversationID string
}

// LibraryList is one page. Count is the whole filter, not the page.
type LibraryList struct {
	Data       []LibraryEntryDTO
	Count      int
	HasMore    bool
	NextCursor *string
}

const libraryKindMessage = `Invalid option: expected one of "media"|"document"|"link"|"all"`

const libraryMediaExists = `EXISTS (SELECT 1 FROM wa_message_media md WHERE md.session_id = m.session_id AND md.conversation_id = m.conversation_id AND md.message_id = m.id)`

var librarySelect = `SELECT ` + prefixed("m", messageColumns) + `, c.jid, c.contact_id,
	(SELECT g.name FROM wa_groups g WHERE g.session_id = c.session_id AND g.jid = c.jid)`

const libraryFrom = ` FROM wa_messages m
JOIN wa_conversations c ON c.session_id = m.session_id AND c.id = m.conversation_id
WHERE `

// ParseLibraryQuery reads the library query string.
// Kind defaults to media only when the key is absent. conversationId is
// validated first when present, so that issue precedes a bad kind.
func ParseLibraryQuery(values url.Values) (LibraryQuery, error) {
	var issues []apperr.Issue
	query := LibraryQuery{Limit: 50, Kind: "media"}
	if values.Has("conversationId") {
		query.ConversationID = values.Get("conversationId")
		if err := RequireUUID("conversationId", query.ConversationID); err != nil {
			var app *apperr.Error
			if !errors.As(err, &app) || len(app.Issues) == 0 {
				return LibraryQuery{}, err
			}
			issues = append(issues, app.Issues...)
		}
	}
	if values.Has("kind") {
		query.Kind = values.Get("kind")
		switch query.Kind {
		case "media", "document", "link", "all":
		default:
			issues = append(issues, apperr.Issue{Path: "kind", Code: "invalid_value", Message: libraryKindMessage})
		}
	}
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
	if len(issues) > 0 {
		return LibraryQuery{}, &apperr.Error{
			Status: 400, Code: apperr.CodeValidationError, Message: "Invalid request data", Issues: issues,
		}
	}
	return query, nil
}

// ListLibrary returns one newest-first page. A conversation id must be a listed chat.
func (s *Store) ListLibrary(ctx context.Context, sessionID, secret string, query LibraryQuery) (LibraryList, error) {
	if query.Kind == "" {
		query.Kind = "media"
	}
	if query.ConversationID != "" {
		if _, err := s.GetConversation(ctx, sessionID, query.ConversationID); err != nil {
			return LibraryList{}, err
		}
	}
	scope := libraryScope(sessionID, query.ConversationID, query.Kind)
	cursorID, cursorValue, err := DecodeCursor(secret, query.Cursor, scope)
	if err != nil {
		return LibraryList{}, err
	}
	cursorAt, err := libraryCursorAt(cursorID, cursorValue)
	if err != nil {
		return LibraryList{}, err
	}
	var out LibraryList
	err = db.InTx(ctx, s.pool, func(_ *dbq.Queries, tx pgx.Tx) error {
		where, args := libraryWhere(sessionID, query.ConversationID, query.Kind, "", nil)
		if err := tx.QueryRow(ctx, `SELECT count(*)`+libraryFrom+where, args.values...).Scan(&out.Count); err != nil {
			return fmt.Errorf("count library: %w", err)
		}
		where, args = libraryWhere(sessionID, query.ConversationID, query.Kind, cursorID, cursorAt)
		limit := args.add(query.Limit + 1)
		rows, err := tx.Query(ctx, librarySelect+libraryFrom+where+
			` ORDER BY m.order_at DESC, m.id DESC LIMIT `+limit, args.values...)
		if err != nil {
			return fmt.Errorf("list library: %w", err)
		}
		found, err := pgx.CollectRows(rows, scanLibraryRow)
		if err != nil {
			return fmt.Errorf("list library: %w", err)
		}
		out.HasMore = len(found) > query.Limit
		if out.HasMore {
			found = found[:query.Limit]
		}
		if out.Data, err = libraryEntries(ctx, tx, sessionID, found); err != nil {
			return err
		}
		if !out.HasMore {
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

// libraryScope binds a cursor to this filter. A missing conversation is a nil
// interface so the JSON scope is null, matching conversationId ?? null.
func libraryScope(sessionID, conversationID, kind string) []any {
	var conversation any
	if conversationID != "" {
		conversation = conversationID
	}
	return []any{"library", sessionID, conversation, kind}
}

func libraryCursorAt(id string, value *string) (*time.Time, error) {
	if id == "" {
		return nil, nil
	}
	if value == nil {
		return nil, invalidCursor()
	}
	at, err := time.Parse(dtoTime, *value)
	if err != nil {
		return nil, invalidCursor()
	}
	return &at, nil
}

func libraryWhere(sessionID, conversationID, kind, cursorID string, cursorAt *time.Time) (string, *sqlArgs) {
	args := &sqlArgs{}
	where := []string{
		"m.session_id = " + args.add(sessionID),
		db.ListedChat,
		"m.deleted_at IS NULL",
	}
	if conversationID != "" {
		where = append(where, "m.conversation_id = "+args.add(conversationID))
	}
	where = append(where, libraryKindWhere(kind, conversationID))
	if cursorID != "" && cursorAt != nil {
		at := args.add(*cursorAt)
		id := args.add(cursorID)
		where = append(where, "(m.order_at < "+at+" OR (m.order_at = "+at+" AND m.id < "+id+"))")
	}
	return strings.Join(where, " AND "), args
}

// Audio is media only when the page is one conversation. all still includes
// every audio row that has a media attachment.
func libraryKindWhere(kind, conversationID string) string {
	switch kind {
	case "link":
		return "m.has_link = true"
	case "document":
		return "m.type = 'document' AND " + libraryMediaExists
	case "all":
		return "(m.has_link = true OR (m.type IN ('image', 'video', 'audio', 'document') AND " + libraryMediaExists + "))"
	default:
		clause := "m.type IN ('image', 'video')"
		if conversationID != "" {
			clause = "m.type IN ('image', 'video', 'audio')"
		}
		return clause + " AND " + libraryMediaExists
	}
}

type libraryRow struct {
	message   dbq.WaMessage
	jid       string
	contactID *string
	groupName *string
}

func scanLibraryRow(row pgx.CollectableRow) (libraryRow, error) {
	var item libraryRow
	err := row.Scan(
		&item.message.ID, &item.message.SessionID, &item.message.ConversationID, &item.message.MessageID, &item.message.FromMe,
		&item.message.SenderJid, &item.message.SenderName, &item.message.Type, &item.message.Text, &item.message.HasLink,
		&item.message.SentAt, &item.message.OrderAt, &item.message.Revision, &item.message.EditedAt, &item.message.DeletedAt,
		&item.message.ClientRequestID, &item.message.Status, &item.message.Content, &item.message.RawContent,
		&item.message.CreatedAt, &item.message.UpdatedAt,
		&item.jid, &item.contactID, &item.groupName,
	)
	return item, err
}

// libraryEntries adds the attachment and the name of the chat to each row.
func libraryEntries(ctx context.Context, tx pgx.Tx, sessionID string, rows []libraryRow) ([]LibraryEntryDTO, error) {
	messageIDs, contactIDs := libraryIDs(rows)
	media, err := libraryMedia(ctx, tx, sessionID, messageIDs)
	if err != nil {
		return nil, err
	}
	contacts, err := libraryContacts(ctx, tx, sessionID, contactIDs)
	if err != nil {
		return nil, err
	}
	out := make([]LibraryEntryDTO, len(rows))
	for i, row := range rows {
		var contact *dbq.WaContact
		if row.contactID != nil {
			if item, ok := contacts[*row.contactID]; ok {
				contact = &item
			}
		}
		var attached *dbq.WaMessageMedium
		if item, ok := media[row.message.ID]; ok {
			attached = &item
		}
		out[i] = libraryEntry(sessionID, row, contact, attached)
	}
	return out, nil
}

func libraryIDs(rows []libraryRow) (messages []string, contacts []string) {
	messages = make([]string, len(rows))
	seen := map[string]struct{}{}
	for i, row := range rows {
		messages[i] = row.message.ID
		if row.contactID == nil {
			continue
		}
		if _, ok := seen[*row.contactID]; ok {
			continue
		}
		seen[*row.contactID] = struct{}{}
		contacts = append(contacts, *row.contactID)
	}
	return messages, contacts
}

func libraryMedia(ctx context.Context, tx pgx.Tx, sessionID string, messageIDs []string) (map[string]dbq.WaMessageMedium, error) {
	out := map[string]dbq.WaMessageMedium{}
	if len(messageIDs) == 0 {
		return out, nil
	}
	rows, err := tx.Query(ctx, `SELECT `+mediumColumns+` FROM wa_message_media WHERE session_id = $1 AND message_id = ANY($2::text[])`, sessionID, messageIDs)
	if err != nil {
		return nil, fmt.Errorf("list library media: %w", err)
	}
	items, err := pgx.CollectRows(rows, scanMedium)
	if err != nil {
		return nil, fmt.Errorf("list library media: %w", err)
	}
	for _, item := range items {
		out[item.MessageID] = item
	}
	return out, nil
}

func libraryContacts(ctx context.Context, tx pgx.Tx, sessionID string, ids []string) (map[string]dbq.WaContact, error) {
	out := map[string]dbq.WaContact{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := tx.Query(ctx, `
		SELECT id, session_id, jid, phone_number, lid, name, push_name, local_name, is_saved, email, annotations,
			avatar_url, avatar_checked_at, revision, created_at, updated_at
		FROM wa_contacts WHERE session_id = $1 AND id = ANY($2::text[])`, sessionID, ids)
	if err != nil {
		return nil, fmt.Errorf("list library contacts: %w", err)
	}
	items, err := pgx.CollectRows(rows, scanContact)
	if err != nil {
		return nil, fmt.Errorf("list library contacts: %w", err)
	}
	for _, item := range items {
		out[item.ID] = item
	}
	return out, nil
}

func libraryEntry(sessionID string, row libraryRow, contact *dbq.WaContact, media *dbq.WaMessageMedium) LibraryEntryDTO {
	header := LibraryConversationDTO{ID: row.message.ConversationID, SessionID: sessionID, DisplayName: row.jid, IsGroup: jidutil.IsGroup(row.jid)}
	if row.groupName != nil {
		header.DisplayName = *row.groupName
	}
	if contact != nil {
		mapped := ContactDTOOf(*contact)
		header.DisplayName = mapped.DisplayName
		header.AvatarURL = mapped.AvatarURL
	}
	return LibraryEntryOf(MessageDTOOf(row.message, media), header)
}
