package chat

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/db"
	"github.com/benalexb/zappaz-go/internal/db/dbq"
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/jsutil"
	"github.com/benalexb/zappaz-go/internal/validate"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// contactEmail is the zod 4 email() pattern. The schema also allows "".
var contactEmail = regexp.MustCompile(`^(?:[A-Za-z0-9_'+\-]+\.)*[A-Za-z0-9_'+\-]*[A-Za-z0-9_+-]@(?:[A-Za-z0-9][A-Za-z0-9\-]*\.)+[A-Za-z]{2,}$`)

var savedPhonePattern = regexp.MustCompile(`^[1-9]\d{6,14}$`)

// contactSortExpr is the display string listContacts orders and searches by.
const contactSortExpr = `COALESCE(NULLIF(local_name, ''), NULLIF(name, ''), NULLIF(push_name, ''), phone_number, jid)`

const contactSelect = `SELECT id, session_id, jid, phone_number, lid, name, push_name, local_name, is_saved, email, annotations, avatar_url, avatar_checked_at, revision, created_at, updated_at FROM wa_contacts`

// ContactQuery is the saved-contact list after the zod defaults.
type ContactQuery struct {
	Limit  int
	Cursor string
	Q      string
}

// ContactList is one page of saved contacts.
type ContactList struct {
	Data       []ContactDTO
	HasMore    bool
	NextCursor *string
}

// SaveContactInput is a validated save body. Nil email and annotations store NULL.
type SaveContactInput struct {
	Name        string
	Email       *string
	Annotations *string
	PhoneNumber string
}

// UpdateContactInput is a validated update body.
// Email and annotations change only when the key was present.
type UpdateContactInput struct {
	Name           string
	Email          *string
	SetEmail       bool
	Annotations    *string
	SetAnnotations bool
}

// ParseContactQuery reads the saved-contact list query string.
func ParseContactQuery(values url.Values) (ContactQuery, error) {
	var issues []apperr.Issue
	query := ContactQuery{Limit: 50}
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
	if len(issues) > 0 {
		return ContactQuery{}, &apperr.Error{
			Status: http.StatusBadRequest, Code: apperr.CodeValidationError, Message: "Invalid request data", Issues: issues,
		}
	}
	return query, nil
}

// ParseSaveContact validates a strict save body. Strings are trimmed before min and max.
func ParseSaveContact(data map[string]any) (SaveContactInput, error) {
	data = trimContactMap(data)
	dropNull(data, "email")
	dropNull(data, "annotations")
	v := validate.New(data)
	name, _ := v.String("name").Required().Min(1).Max(200).Value()
	email := v.String("email").Optional().Max(254)
	if value, ok := email.Value(); ok && value != "" {
		email.Pattern(contactEmail, "Invalid email address")
	}
	annotations := v.String("annotations").Optional().Max(5000)
	phone, phoneOK := v.String("phoneNumber").Required().Max(40).Value()
	v.Strict("name", "email", "annotations", "phoneNumber")
	err := v.Err()
	stripped := ""
	if phoneOK {
		stripped = stripPhone(phone)
		if !savedPhonePattern.MatchString(stripped) {
			err = addIssue(err, apperr.Issue{
				Path: "phoneNumber", Code: "invalid_format", Message: "Enter the phone number with country code and area code",
			})
		}
	}
	if err != nil {
		return SaveContactInput{}, err
	}
	return SaveContactInput{
		Name: name, Email: optionalText(email), Annotations: optionalText(annotations), PhoneNumber: stripped,
	}, nil
}

// ParseUpdateContact validates a strict update body.
// A missing email or annotations key leaves the stored value alone.
func ParseUpdateContact(data map[string]any) (UpdateContactInput, error) {
	data = trimContactMap(data)
	_, emailPresent := data["email"]
	_, annotationsPresent := data["annotations"]
	dropNull(data, "email")
	dropNull(data, "annotations")
	v := validate.New(data)
	name, _ := v.String("name").Required().Min(1).Max(200).Value()
	email := v.String("email").Optional().Max(254)
	if value, ok := email.Value(); ok && value != "" {
		email.Pattern(contactEmail, "Invalid email address")
	}
	annotations := v.String("annotations").Optional().Max(5000)
	v.Strict("name", "email", "annotations")
	if err := v.Err(); err != nil {
		return UpdateContactInput{}, err
	}
	input := UpdateContactInput{Name: name}
	if emailPresent {
		input.SetEmail = true
		input.Email = optionalText(email)
	}
	if annotationsPresent {
		input.SetAnnotations = true
		input.Annotations = optionalText(annotations)
	}
	return input, nil
}

func dropNull(data map[string]any, key string) {
	raw, ok := data[key]
	if ok && raw == nil {
		delete(data, key)
	}
}

func trimContactMap(data map[string]any) map[string]any {
	if data == nil {
		data = map[string]any{}
	}
	for _, key := range []string{"name", "email", "annotations"} {
		raw, ok := data[key]
		if !ok || raw == nil {
			continue
		}
		text, ok := raw.(string)
		if !ok {
			continue
		}
		data[key] = jsutil.Trim(text)
	}
	return data
}

func optionalText(field *validate.StringField) *string {
	value, ok := field.Value()
	if !ok || value == "" {
		return nil
	}
	return &value
}

// stripPhone is the SaveContactSchema transform. Length is checked before this runs.
// The class is JavaScript \s, plus the formatting characters, not Go's \s.
func stripPhone(value string) string {
	var b strings.Builder
	b.Grow(len(value))
	for _, r := range value {
		if r == '+' || r == '(' || r == ')' || r == '-' || jsWhitespace(r) {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func jsWhitespace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ',
		'\u00a0', '\u1680', '\u2028', '\u2029', '\u202f', '\u205f', '\u3000', '\ufeff':
		return true
	default:
		return r >= 0x2000 && r <= 0x200a
	}
}

func addIssue(err error, issue apperr.Issue) error {
	var app *apperr.Error
	if !errors.As(err, &app) {
		return &apperr.Error{
			Status: http.StatusBadRequest, Code: apperr.CodeValidationError, Message: "Invalid request data",
			Issues: []apperr.Issue{issue},
		}
	}
	issues := make([]apperr.Issue, 0, len(app.Issues)+1)
	placed := false
	for _, item := range app.Issues {
		if !placed && item.Code == "unrecognized_keys" {
			issues = append(issues, issue)
			placed = true
		}
		issues = append(issues, item)
	}
	if !placed {
		issues = append(issues, issue)
	}
	app.Issues = issues
	return app
}

// ListContacts returns one keyset page of saved contacts.
// The cursor is bound to the session and the same search text.
func (s *Store) ListContacts(ctx context.Context, sessionID, secret string, query ContactQuery) (ContactList, error) {
	scope := []any{"saved-contacts", sessionID, query.Q}
	cursorID, cursorValue, err := DecodeCursor(secret, query.Cursor, scope)
	if err != nil {
		return ContactList{}, err
	}
	// Empty q is still a predicate. %% matches every jid, and is_saved keeps unsaved rows out.
	sql, args := savedContactPageSQL(sessionID, likeContains(query.Q), query.Limit+1, cursorID, cursorValue)
	rows, err := s.pool.Query(ctx, sql, args...)
	if err != nil {
		return ContactList{}, fmt.Errorf("list contacts: %w", err)
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return ContactList{}, fmt.Errorf("list contacts: %w", err)
	}
	hasMore := len(ids) > query.Limit
	if hasMore {
		ids = ids[:query.Limit]
	}
	out := ContactList{Data: []ContactDTO{}, HasMore: hasMore}
	if len(ids) == 0 {
		return out, nil
	}
	loaded, err := savedContactsByID(ctx, s.pool, sessionID, ids)
	if err != nil {
		return ContactList{}, err
	}
	for _, id := range ids {
		row, ok := loaded[id]
		if !ok {
			continue
		}
		out.Data = append(out.Data, ContactDTOOf(row))
	}
	if !hasMore || len(out.Data) == 0 {
		return out, nil
	}
	last := out.Data[len(out.Data)-1]
	name := last.DisplayName
	encoded, err := EncodeCursor(secret, scope, last.ID, &name)
	if err != nil {
		return ContactList{}, err
	}
	out.NextCursor = &encoded
	return out, nil
}

func savedContactPageSQL(sessionID, pattern string, limit int, cursorID string, cursorValue *string) (string, []any) {
	args := &sqlArgs{}
	pat := args.add(pattern)
	where := []string{
		"session_id = " + args.add(sessionID),
		"is_saved = true",
		"(" + contactSortExpr + " ILIKE " + pat + " ESCAPE '\\' OR jid ILIKE " + pat + " ESCAPE '\\' OR phone_number ILIKE " + pat + " ESCAPE '\\' OR lid ILIKE " + pat + " ESCAPE '\\')",
	}
	if cursorID != "" {
		var value any
		if cursorValue != nil {
			value = *cursorValue
		}
		where = append(where, "("+contactSortExpr+", id) > ("+args.add(value)+", "+args.add(cursorID)+")")
	}
	sql := `SELECT id FROM wa_contacts WHERE ` + strings.Join(where, " AND ") +
		` ORDER BY ` + contactSortExpr + ` ASC, id ASC LIMIT ` + args.add(limit)
	return sql, args.values
}

func savedContactsByID(ctx context.Context, pool *pgxpool.Pool, sessionID string, ids []string) (map[string]dbq.WaContact, error) {
	rows, err := pool.Query(ctx, contactSelect+` WHERE session_id = $1 AND is_saved = true AND id = ANY($2::text[])`, sessionID, ids)
	if err != nil {
		return nil, fmt.Errorf("load saved contacts: %w", err)
	}
	items, err := pgx.CollectRows(rows, scanContact)
	if err != nil {
		return nil, fmt.Errorf("load saved contacts: %w", err)
	}
	out := make(map[string]dbq.WaContact, len(items))
	for _, item := range items {
		out[item.ID] = item
	}
	return out, nil
}

// SaveContact creates or reuses the phone's contact and marks it saved.
func (s *Store) SaveContact(ctx context.Context, sessionID string, input SaveContactInput) (ContactDTO, error) {
	var dto ContactDTO
	err := s.tx(ctx, sessionID, func(ctx context.Context, tx pgx.Tx) error {
		row, _, err := ensureContact(ctx, tx, sessionID, input.PhoneNumber+"@s.whatsapp.net", contactFields{}, nil)
		if err != nil {
			return err
		}
		if row.IsSaved {
			return apperr.New(http.StatusConflict, apperr.CodeContactPhoneTaken, "This phone number is already saved in the contacts of this session")
		}
		if err := bumpContactConversations(ctx, tx, sessionID, row.ID); err != nil {
			return err
		}
		row.IsSaved = true
		row.LocalName = &input.Name
		row.Email = input.Email
		row.Annotations = input.Annotations
		dto, err = writeSavedContact(ctx, tx, row)
		return err
	})
	return s.published(ctx, sessionID, dto.ID, "save contact", dto, err)
}

// UpdateContact changes a saved contact. An unsaved or missing id is not found.
func (s *Store) UpdateContact(ctx context.Context, sessionID, contactID string, input UpdateContactInput) (ContactDTO, error) {
	return s.changeSaved(ctx, sessionID, contactID, "update contact", true, contactSave{
		name: input.Name, email: input.Email, setEmail: input.SetEmail,
		annotations: input.Annotations, setAnnotations: input.SetAnnotations,
	})
}

// SaveExistingContact marks any contact in the session as saved.
func (s *Store) SaveExistingContact(ctx context.Context, sessionID, contactID string, input UpdateContactInput) (ContactDTO, error) {
	return s.changeSaved(ctx, sessionID, contactID, "save existing contact", false, contactSave{
		name: input.Name, markSaved: true, email: input.Email, setEmail: input.SetEmail,
		annotations: input.Annotations, setAnnotations: input.SetAnnotations,
	})
}

// DeleteContact clears the saved flag and the local fields.
func (s *Store) DeleteContact(ctx context.Context, sessionID, contactID string) (ContactDTO, error) {
	return s.changeSaved(ctx, sessionID, contactID, "delete contact", true, contactSave{clear: true})
}

type contactSave struct {
	name           string
	markSaved      bool
	email          *string
	setEmail       bool
	annotations    *string
	setAnnotations bool
	clear          bool
}

func (s *Store) changeSaved(ctx context.Context, sessionID, contactID, op string, requireSaved bool, patch contactSave) (ContactDTO, error) {
	var dto ContactDTO
	err := s.tx(ctx, sessionID, func(ctx context.Context, tx pgx.Tx) error {
		row, ok, err := findContact(ctx, tx, sessionID, contactID, requireSaved)
		if err != nil {
			return err
		}
		if !ok {
			return apperr.New(http.StatusNotFound, apperr.CodeContactNotFound, "Contact not found")
		}
		if err := bumpContactConversations(ctx, tx, sessionID, contactID); err != nil {
			return err
		}
		if patch.clear {
			row.IsSaved = false
			row.LocalName = nil
			row.Email = nil
			row.Annotations = nil
		} else {
			if patch.markSaved {
				row.IsSaved = true
			}
			row.LocalName = &patch.name
			if patch.setEmail {
				row.Email = patch.email
			}
			if patch.setAnnotations {
				row.Annotations = patch.annotations
			}
		}
		dto, err = writeSavedContact(ctx, tx, row)
		return err
	})
	return s.published(ctx, sessionID, contactID, op, dto, err)
}

func (s *Store) published(ctx context.Context, sessionID, contactID, op string, dto ContactDTO, err error) (ContactDTO, error) {
	if err != nil {
		return ContactDTO{}, fmt.Errorf("%s: %w", op, db.MapError(err))
	}
	if err := publishContact(ctx, s.pool, sessionID, contactID); err != nil {
		return ContactDTO{}, fmt.Errorf("%s: %w", op, err)
	}
	return dto, nil
}

func writeSavedContact(ctx context.Context, tx pgx.Tx, row contactRow) (ContactDTO, error) {
	if _, err := updateContact(ctx, tx, row); err != nil {
		return ContactDTO{}, err
	}
	saved, err := reloadContact(ctx, tx, row.SessionID, row.ID)
	if err != nil {
		return ContactDTO{}, err
	}
	return ContactDTOOf(saved), nil
}

func findContact(ctx context.Context, tx pgx.Tx, sessionID, id string, savedOnly bool) (contactRow, bool, error) {
	query := `SELECT id, session_id, jid, phone_number, lid, name, push_name, local_name, is_saved, email, annotations, avatar_url, avatar_checked_at, revision FROM wa_contacts WHERE session_id = $1 AND id = $2`
	if savedOnly {
		query += ` AND is_saved = true`
	}
	var row contactRow
	err := tx.QueryRow(ctx, query, sessionID, id).Scan(
		&row.ID, &row.SessionID, &row.JID, &row.Phone, &row.LID, &row.Name, &row.PushName, &row.LocalName,
		&row.IsSaved, &row.Email, &row.Annotations, &row.AvatarURL, &row.AvatarCheckedAt, &row.Revision,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return contactRow{}, false, nil
	}
	if err != nil {
		return contactRow{}, false, fmt.Errorf("load contact: %w", err)
	}
	return row, true, nil
}

func reloadContact(ctx context.Context, tx pgx.Tx, sessionID, id string) (dbq.WaContact, error) {
	rows, err := tx.Query(ctx, contactSelect+` WHERE session_id = $1 AND id = $2`, sessionID, id)
	if err != nil {
		return dbq.WaContact{}, fmt.Errorf("load contact: %w", err)
	}
	row, err := pgx.CollectOneRow(rows, scanContact)
	if err != nil {
		return dbq.WaContact{}, fmt.Errorf("load contact: %w", err)
	}
	return row, nil
}

// publishContact runs after commit. Groups stay out of the conversation events.
func publishContact(ctx context.Context, pool *pgxpool.Pool, sessionID, contactID string) error {
	events.PublishChat(events.ChatChange{SessionID: sessionID, ContactID: contactID})
	rows, err := pool.Query(ctx, `
		SELECT id FROM wa_conversations
		WHERE session_id = $1 AND contact_id = $2 AND is_group = false
		ORDER BY id`, sessionID, contactID)
	if err != nil {
		return fmt.Errorf("publish contact: %w", err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return fmt.Errorf("publish contact: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("publish contact: %w", err)
	}
	for _, id := range ids {
		events.PublishChat(events.ChatChange{SessionID: sessionID, ConversationID: id})
	}
	return nil
}
