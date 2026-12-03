package chat

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/wa/jidutil"
	"github.com/jackc/pgx/v5/pgconn"
)

type phoneContact struct {
	ID  string
	LID string
}

// EnrichContactPhones fills phone_number on LID contacts. lids nil means every
// contact that has a LID and no phone. A unique violation is skipped: the two
// rows are not merged. The session lock is not taken; the conditional update
// keeps a phone learned concurrently, matching the TypeScript pass.
func (s *Store) EnrichContactPhones(ctx context.Context, sessionID string, lookup func(context.Context, string) (string, error), lids []string) error {
	if s == nil || lookup == nil {
		return nil
	}
	cursor := ""
	for {
		page, err := s.phonePage(ctx, sessionID, cursor, lids)
		if err != nil {
			return err
		}
		if len(page) == 0 {
			return nil
		}
		for _, contact := range page {
			cursor = contact.ID
			s.enrichOne(ctx, sessionID, contact, lookup)
		}
		if len(page) < 100 {
			return nil
		}
	}
}

func (s *Store) phonePage(ctx context.Context, sessionID, cursor string, lids []string) ([]phoneContact, error) {
	restricted := lids != nil
	if lids == nil {
		lids = []string{}
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, lid FROM wa_contacts
		WHERE session_id = $1 AND phone_number IS NULL AND lid IS NOT NULL
		  AND ($2::bool = false OR lid = ANY($3::text[]))
		  AND id > $4
		ORDER BY id
		LIMIT 100`, sessionID, restricted, lids, cursor)
	if err != nil {
		return nil, fmt.Errorf("list contacts for phone enrichment: %w", err)
	}
	defer rows.Close()
	var page []phoneContact
	for rows.Next() {
		var contact phoneContact
		if err := rows.Scan(&contact.ID, &contact.LID); err != nil {
			return nil, fmt.Errorf("scan contact for phone enrichment: %w", err)
		}
		page = append(page, contact)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list contacts for phone enrichment: %w", err)
	}
	return page, nil
}

func (s *Store) enrichOne(ctx context.Context, sessionID string, contact phoneContact, lookup func(context.Context, string) (string, error)) {
	if contact.LID == "" {
		return
	}
	pn, err := lookup(ctx, contact.LID)
	if err != nil {
		slog.Error("Post-sync contact phone enrichment failed", "sessionId", sessionID, "contactId", contact.ID, "err", err)
		return
	}
	if pn == "" {
		return
	}
	phone, _, err := jidutil.ContactIdentifiers(pn)
	if err != nil {
		slog.Error("Post-sync contact phone enrichment failed", "sessionId", sessionID, "contactId", contact.ID, "err", err)
		return
	}
	if phone == "" {
		slog.Error("Post-sync contact phone enrichment failed", "sessionId", sessionID, "contactId", contact.ID, "err", "Baileys returned an invalid phone-number JID")
		return
	}
	now := clock.Now()
	tag, err := s.pool.Exec(ctx, `
		UPDATE wa_contacts SET phone_number = $4, revision = revision + 1, updated_at = $5
		WHERE session_id = $1 AND id = $2 AND lid = $3 AND phone_number IS NULL`,
		sessionID, contact.ID, contact.LID, phone, now)
	if uniqueViolation(err) {
		slog.Error("Post-sync contact phone enrichment failed", "sessionId", sessionID, "contactId", contact.ID, "err", "phone already belongs to another contact")
		return
	}
	if err != nil {
		slog.Error("Post-sync contact phone enrichment failed", "sessionId", sessionID, "contactId", contact.ID, "err", err)
		return
	}
	if tag.RowsAffected() == 0 {
		return
	}
	events.PublishChat(events.ChatChange{SessionID: sessionID, ContactID: contact.ID})
	if err := s.bumpEnriched(ctx, sessionID, contact.ID, now); err != nil {
		slog.Error("Post-sync contact phone enrichment failed", "sessionId", sessionID, "contactId", contact.ID, "err", err)
	}
}

func (s *Store) bumpEnriched(ctx context.Context, sessionID, contactID string, now time.Time) error {
	rows, err := s.pool.Query(ctx, `
		UPDATE wa_conversations SET revision = revision + 1, updated_at = $3
		WHERE session_id = $1 AND contact_id = $2
		RETURNING id`, sessionID, contactID, now)
	if err != nil {
		return fmt.Errorf("bump enriched conversations: %w", err)
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return fmt.Errorf("scan enriched conversation: %w", err)
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("bump enriched conversations: %w", err)
	}
	for _, id := range ids {
		events.PublishChat(events.ChatChange{SessionID: sessionID, ConversationID: id})
	}
	return nil
}

func uniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}
