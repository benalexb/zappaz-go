package chat

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/pgtext"
	"github.com/benalexb/zappaz-go/internal/wa/jidutil"
	"github.com/jackc/pgx/v5"
)

// IsIdentityConflict reports a contact merge the store refused.
func IsIdentityConflict(err error) bool {
	var appErr *apperr.Error
	return errors.As(err, &appErr) && appErr.Code == apperr.CodeContactIdentityConflict
}

func identityConflict() error {
	return apperr.New(409, apperr.CodeContactIdentityConflict, "Conflicting WhatsApp contact identifiers; existing history was preserved")
}

type contactFields struct {
	name, pushName, avatarURL   *string
	hasName, hasPush, hasAvatar bool
}

type contactRow struct {
	ID, SessionID, JID                    string
	Phone, LID, Name, PushName, LocalName *string
	Email, Annotations, AvatarURL         *string
	IsSaved                               bool
	AvatarCheckedAt                       *time.Time
	Revision                              int32
}

type conversationRef struct {
	ID        string
	ContactID *string
}

// ensureContact inserts or merges one private contact. The caller holds the session lock.
// Redundant rows are deleted before the survivor is updated so a shared phone or LID
// is free of the unique constraint. The fields come from WhatsApp and are cleaned here. PostgreSQL refuses a jid that
// it cannot store, and an alias like that is ignored.
func ensureContact(ctx context.Context, tx pgx.Tx, sessionID, jid string, fields contactFields, aliases []string) (contactRow, bool, error) {
	fields.name = pgtext.CleanPtr(fields.name)
	fields.pushName = pgtext.CleanPtr(fields.pushName)
	phone, lid, err := jidutil.ContactIdentifiers(append([]string{jid}, aliases...)...)
	if err != nil {
		return contactRow{}, false, err
	}
	jids := candidateJIDs(jid, aliases)
	contacts, err := loadContacts(ctx, tx, sessionID, jids, phone, lid)
	if err != nil {
		return contactRow{}, false, err
	}
	combinedPhone, combinedLID, err := jidutil.ContactIdentifiers(append(jids, contactIdentifierList(contacts)...)...)
	if err != nil {
		return contactRow{}, false, err
	}
	if len(contacts) == 0 {
		row, err := insertContact(ctx, tx, sessionID, jid, combinedPhone, combinedLID, fields)
		if err != nil {
			return contactRow{}, false, err
		}
		return row, true, nil
	}
	conversations, err := loadIdentityConversations(ctx, tx, sessionID, contactIDs(contacts), identityJIDs(jids, contacts))
	if err != nil {
		return contactRow{}, false, err
	}
	if len(conversations) > 1 {
		return contactRow{}, false, identityConflict()
	}
	existing := pickContact(contacts, conversations)
	redundant := exceptContact(contacts, existing.ID)
	merged, changed := mergeContact(existing, contacts, redundant, fields, combinedPhone, combinedLID)
	if len(redundant) > 0 {
		if err := moveConversations(ctx, tx, sessionID, existing.ID, contactIDs(redundant)); err != nil {
			return contactRow{}, false, err
		}
		if err := deleteContacts(ctx, tx, sessionID, contactIDs(redundant)); err != nil {
			return contactRow{}, false, err
		}
	}
	if !changed {
		return existing, false, nil
	}
	if err := bumpContactConversations(ctx, tx, sessionID, existing.ID); err != nil {
		return contactRow{}, false, err
	}
	saved, err := updateContact(ctx, tx, merged)
	if err != nil {
		return contactRow{}, false, err
	}
	return saved, true, nil
}

// changeNumber moves the contact and the chat of one phone JID to another form of the same number, by which WhatsApp
// knows the account. The answers arrive under that one. Nothing changes when both numbers have a chat, because their
// histories are never merged, or when one of the contacts has another LID. The caller holds the session lock.
func changeNumber(ctx context.Context, tx pgx.Tx, sessionID, from, to, lid string) error {
	oldPhone, _, err := jidutil.ContactIdentifiers(from)
	if err != nil {
		return err
	}
	newPhone, lid, err := jidutil.ContactIdentifiers(to, lid)
	if err != nil {
		return err
	}
	contacts, err := loadContacts(ctx, tx, sessionID, []string{from}, oldPhone, "")
	if err != nil || len(contacts) == 0 {
		return err
	}
	current, err := loadContacts(ctx, tx, sessionID, candidateJIDs(to, []string{lid}), newPhone, lid)
	if err != nil {
		return err
	}
	for _, row := range current {
		if !slices.Contains(contactIDs(contacts), row.ID) {
			contacts = append(contacts, row)
		}
	}
	// A contact of another account, which had one of these numbers before.
	for _, row := range contacts {
		if row.LID != nil && *row.LID != lid {
			return nil
		}
	}
	conversations, err := loadIdentityConversations(ctx, tx, sessionID, contactIDs(contacts), identityJIDs([]string{from, to}, contacts))
	if err != nil || len(conversations) > 1 {
		return err
	}
	existing := pickContact(contacts, conversations)
	redundant := exceptContact(contacts, existing.ID)
	merged, _ := mergeContact(existing, contacts, redundant, contactFields{}, newPhone, lid)
	if merged.AvatarURL == nil {
		merged.AvatarCheckedAt = nil // The old number had no account to ask for a picture.
	}
	if err := moveConversations(ctx, tx, sessionID, existing.ID, contactIDs(redundant)); err != nil {
		return err
	}
	if err := deleteContacts(ctx, tx, sessionID, contactIDs(redundant)); err != nil {
		return err
	}
	if _, err := updateContact(ctx, tx, merged); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE wa_contacts SET jid = $3 WHERE session_id = $1 AND id = $2`, sessionID, existing.ID, to); err != nil {
		return fmt.Errorf("change contact number: %w", err)
	}
	// The history of a deleted chat now comes under the new number, and must not come back.
	if _, err := tx.Exec(ctx, `UPDATE wa_conversation_deletions SET jid = $3 WHERE session_id = $1 AND jid = $2`, sessionID, from, to); err != nil {
		return fmt.Errorf("change deletion receipt number: %w", err)
	}
	if len(conversations) == 0 {
		return nil
	}
	if _, err := tx.Exec(ctx, `
		UPDATE wa_conversations SET jid = $3, contact_id = $4, revision = revision + 1, updated_at = $5
		WHERE session_id = $1 AND id = $2`, sessionID, conversations[0].ID, to, existing.ID, clock.Now()); err != nil {
		return fmt.Errorf("change conversation number: %w", err)
	}
	return nil
}

func candidateJIDs(jid string, aliases []string) []string {
	jids := []string{jidutil.NormalizedUser(jid)}
	if jids[0] == "" {
		jids[0] = jid
	}
	for _, alias := range aliases {
		if id := jidutil.PrivateIdentifier(alias); id != "" {
			jids = append(jids, id)
		}
	}
	return jids
}

func contactIdentifierList(rows []contactRow) []string {
	var out []string
	for _, row := range rows {
		out = append(out, contactJIDs(row)...)
	}
	return out
}

func contactJIDs(row contactRow) []string {
	seen := map[string]struct{}{}
	var out []string
	add := func(value string) {
		if value == "" {
			return
		}
		if _, ok := seen[value]; ok {
			return
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	add(row.JID)
	if row.Phone != nil {
		add(*row.Phone + "@s.whatsapp.net")
	}
	if row.LID != nil {
		add(*row.LID)
	}
	return out
}

func identityJIDs(jids []string, rows []contactRow) []string {
	seen := map[string]struct{}{}
	var out []string
	add := func(value string) {
		if value == "" {
			return
		}
		if _, ok := seen[value]; ok {
			return
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	for _, jid := range jids {
		add(jid)
	}
	for _, row := range rows {
		for _, jid := range contactJIDs(row) {
			add(jid)
		}
	}
	return out
}

func contactIDs(rows []contactRow) []string {
	out := make([]string, len(rows))
	for i, row := range rows {
		out[i] = row.ID
	}
	return out
}

func pickContact(rows []contactRow, conversations []conversationRef) contactRow {
	if len(conversations) == 1 && conversations[0].ContactID != nil {
		for _, row := range rows {
			if row.ID == *conversations[0].ContactID {
				return row
			}
		}
	}
	return rows[0]
}

func exceptContact(rows []contactRow, id string) []contactRow {
	var out []contactRow
	for _, row := range rows {
		if row.ID != id {
			out = append(out, row)
		}
	}
	return out
}

func mergeContact(existing contactRow, all, redundant []contactRow, fields contactFields, phone, lid string) (contactRow, bool) {
	out := existing
	for _, row := range all {
		if row.IsSaved {
			out.IsSaved = true
		}
	}
	saved := firstContact(redundant, func(row contactRow) bool { return row.IsSaved })
	emailDefined := existing.Email != nil || saved != nil
	if existing.Email == nil && saved != nil {
		out.Email = saved.Email
	}
	annotationsDefined := existing.Annotations != nil || saved != nil
	if existing.Annotations == nil && saved != nil {
		out.Annotations = saved.Annotations
	}
	localDefined := existing.LocalName != nil || saved != nil
	if existing.LocalName == nil && saved != nil {
		out.LocalName = saved.LocalName
	}
	named := firstContact(redundant, func(row contactRow) bool { return row.Name != nil })
	nameDefined := existing.Name != nil || named != nil
	if existing.Name == nil && named != nil {
		out.Name = named.Name
	}
	pushed := firstContact(redundant, func(row contactRow) bool { return row.PushName != nil })
	pushDefined := existing.PushName != nil || pushed != nil
	if existing.PushName == nil && pushed != nil {
		out.PushName = pushed.PushName
	}
	avatar := existing
	if avatar.AvatarURL == nil {
		if found := firstContact(redundant, func(row contactRow) bool { return row.AvatarURL != nil }); found != nil {
			avatar = *found
		}
	}
	out.AvatarURL = avatar.AvatarURL
	out.AvatarCheckedAt = avatar.AvatarCheckedAt
	if fields.hasAvatar && !sameString(fields.avatarURL, avatar.AvatarURL) {
		out.AvatarCheckedAt = nil
	}
	if fields.hasName {
		out.Name = fields.name
		nameDefined = true
	}
	if fields.hasPush {
		out.PushName = fields.pushName
		pushDefined = true
	}
	if fields.hasAvatar {
		out.AvatarURL = fields.avatarURL
	}
	phoneDefined := phone != ""
	if phoneDefined {
		out.Phone = &phone
	}
	lidDefined := lid != ""
	if lidDefined {
		out.LID = &lid
	}
	changed := len(redundant) > 0 ||
		out.IsSaved != existing.IsSaved ||
		!sameString(out.AvatarURL, existing.AvatarURL) ||
		!sameTime(out.AvatarCheckedAt, existing.AvatarCheckedAt)
	if emailDefined && !sameString(out.Email, existing.Email) {
		changed = true
	}
	if annotationsDefined && !sameString(out.Annotations, existing.Annotations) {
		changed = true
	}
	if localDefined && !sameString(out.LocalName, existing.LocalName) {
		changed = true
	}
	if nameDefined && !sameString(out.Name, existing.Name) {
		changed = true
	}
	if pushDefined && !sameString(out.PushName, existing.PushName) {
		changed = true
	}
	if phoneDefined && !sameString(out.Phone, existing.Phone) {
		changed = true
	}
	if lidDefined && !sameString(out.LID, existing.LID) {
		changed = true
	}
	return out, changed
}

func firstContact(rows []contactRow, match func(contactRow) bool) *contactRow {
	for i := range rows {
		if match(rows[i]) {
			return &rows[i]
		}
	}
	return nil
}

func sameString(a, b *string) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return *a == *b
}

func sameTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Equal(*b)
}

func loadContacts(ctx context.Context, tx pgx.Tx, sessionID string, jids []string, phone, lid string) ([]contactRow, error) {
	rows, err := tx.Query(ctx, `
		SELECT id, session_id, jid, phone_number, lid, name, push_name, local_name,
		       is_saved, email, annotations, avatar_url, avatar_checked_at, revision
		FROM wa_contacts
		WHERE session_id = $1
		  AND (
		    jid = ANY($2::text[])
		    OR ($3 <> '' AND phone_number = $3)
		    OR ($4 <> '' AND lid = $4)
		  )
		ORDER BY created_at, id`, sessionID, jids, phone, lid)
	if err != nil {
		return nil, fmt.Errorf("load contacts: %w", err)
	}
	defer rows.Close()
	var out []contactRow
	for rows.Next() {
		var row contactRow
		if err := rows.Scan(
			&row.ID, &row.SessionID, &row.JID, &row.Phone, &row.LID, &row.Name, &row.PushName, &row.LocalName,
			&row.IsSaved, &row.Email, &row.Annotations, &row.AvatarURL, &row.AvatarCheckedAt, &row.Revision,
		); err != nil {
			return nil, fmt.Errorf("scan contact: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("load contacts: %w", err)
	}
	return out, nil
}

func loadIdentityConversations(ctx context.Context, tx pgx.Tx, sessionID string, ids, jids []string) ([]conversationRef, error) {
	rows, err := tx.Query(ctx, `
		SELECT id, contact_id
		FROM wa_conversations
		WHERE session_id = $1 AND is_group = false
		  AND (contact_id = ANY($2::text[]) OR jid = ANY($3::text[]))
		ORDER BY created_at, id`, sessionID, ids, jids)
	if err != nil {
		return nil, fmt.Errorf("load contact conversations: %w", err)
	}
	defer rows.Close()
	var out []conversationRef
	for rows.Next() {
		var row conversationRef
		if err := rows.Scan(&row.ID, &row.ContactID); err != nil {
			return nil, fmt.Errorf("scan contact conversation: %w", err)
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("load contact conversations: %w", err)
	}
	return out, nil
}

func insertContact(ctx context.Context, tx pgx.Tx, sessionID, jid, phone, lid string, fields contactFields) (contactRow, error) {
	id, err := newID()
	if err != nil {
		return contactRow{}, err
	}
	now := clock.Now()
	row := contactRow{ID: id, SessionID: sessionID, JID: jid, Revision: 1}
	if phone != "" {
		row.Phone = &phone
	}
	if lid != "" {
		row.LID = &lid
	}
	if fields.hasName {
		row.Name = fields.name
	}
	if fields.hasPush {
		row.PushName = fields.pushName
	}
	if fields.hasAvatar {
		row.AvatarURL = fields.avatarURL
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO wa_contacts (
			id, session_id, jid, phone_number, lid, name, push_name, avatar_url, revision, created_at, updated_at
		) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,1,$9,$9)`,
		row.ID, sessionID, jid, row.Phone, row.LID, row.Name, row.PushName, row.AvatarURL, now)
	if err != nil {
		return contactRow{}, fmt.Errorf("insert contact: %w", err)
	}
	return row, nil
}

func updateContact(ctx context.Context, tx pgx.Tx, row contactRow) (contactRow, error) {
	row.Revision++
	_, err := tx.Exec(ctx, `
		UPDATE wa_contacts SET
			phone_number = $3, lid = $4, name = $5, push_name = $6, local_name = $7, is_saved = $8,
			email = $9, annotations = $10, avatar_url = $11, avatar_checked_at = $12,
			revision = $13, updated_at = $14
		WHERE session_id = $1 AND id = $2`,
		row.SessionID, row.ID, row.Phone, row.LID, row.Name, row.PushName, row.LocalName, row.IsSaved,
		row.Email, row.Annotations, row.AvatarURL, row.AvatarCheckedAt, row.Revision, clock.Now())
	if err != nil {
		return contactRow{}, fmt.Errorf("update contact: %w", err)
	}
	return row, nil
}

func moveConversations(ctx context.Context, tx pgx.Tx, sessionID, contactID string, from []string) error {
	_, err := tx.Exec(ctx, `
		UPDATE wa_conversations
		SET contact_id = $3, revision = revision + 1, updated_at = $4
		WHERE session_id = $1 AND contact_id = ANY($2::text[])`,
		sessionID, from, contactID, clock.Now())
	if err != nil {
		return fmt.Errorf("move contact conversations: %w", err)
	}
	return nil
}

func deleteContacts(ctx context.Context, tx pgx.Tx, sessionID string, ids []string) error {
	_, err := tx.Exec(ctx, `DELETE FROM wa_contacts WHERE session_id = $1 AND id = ANY($2::text[])`, sessionID, ids)
	if err != nil {
		return fmt.Errorf("delete merged contacts: %w", err)
	}
	return nil
}

func bumpContactConversations(ctx context.Context, tx pgx.Tx, sessionID, contactID string) error {
	_, err := tx.Exec(ctx, `
		UPDATE wa_conversations
		SET revision = revision + 1, updated_at = $3
		WHERE session_id = $1 AND contact_id = $2`, sessionID, contactID, clock.Now())
	if err != nil {
		return fmt.Errorf("bump contact conversations: %w", err)
	}
	return nil
}
