package chat

import (
	"context"
	"fmt"

	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/pgtext"
	"github.com/benalexb/zappaz-go/internal/wa/jidutil"
	"github.com/jackc/pgx/v5"
)

// GroupName is the current name of one group.
type GroupName struct {
	JID  string
	Name string
}

// StoreGroupNames saves the names WhatsApp gives now and publishes the conversations whose name changed.
func (s *Store) StoreGroupNames(ctx context.Context, sessionID string, names []GroupName) error {
	return s.saveGroupNames(ctx, sessionID, names, true)
}

// saveGroupNames keeps a name that is already stored when replace is false, because history can be older than it.
func (s *Store) saveGroupNames(ctx context.Context, sessionID string, names []GroupName, replace bool) error {
	var jids, values []string
	seen := map[string]struct{}{}
	for _, group := range names {
		// PostgreSQL refuses an INSERT that updates the same row twice, so the first name of a group wins.
		if _, repeated := seen[group.JID]; repeated || group.Name == "" || !jidutil.IsGroup(group.JID) || !pgtext.Valid(group.JID) {
			continue
		}
		seen[group.JID] = struct{}{}
		jids = append(jids, group.JID)
		values = append(values, pgtext.Clean(group.Name))
	}
	if len(jids) == 0 {
		return nil
	}
	var changed []string
	err := s.tx(ctx, sessionID, func(ctx context.Context, tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			WITH renamed AS (
				INSERT INTO wa_groups (session_id, jid, name, updated_at)
				SELECT $1, given.jid, given.name, $4 FROM unnest($2::text[], $3::text[]) AS given (jid, name)
				ON CONFLICT (session_id, jid) DO UPDATE SET name = EXCLUDED.name, updated_at = EXCLUDED.updated_at
				WHERE $5 AND wa_groups.name <> EXCLUDED.name
				RETURNING jid
			)
			UPDATE wa_conversations SET revision = revision + 1, updated_at = $4
			WHERE session_id = $1 AND jid IN (SELECT jid FROM renamed)
			RETURNING id`, sessionID, jids, values, clock.Now(), replace)
		if err != nil {
			return fmt.Errorf("store group names: %w", err)
		}
		if changed, err = pgx.CollectRows(rows, pgx.RowTo[string]); err != nil {
			return fmt.Errorf("store group names: %w", err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, id := range changed {
		events.PublishChat(events.ChatChange{SessionID: sessionID, ConversationID: id})
	}
	return nil
}

func (s *Store) groupNames(ctx context.Context, sessionID string, jids []string) (map[string]string, error) {
	out := map[string]string{}
	if len(jids) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT jid, name FROM wa_groups WHERE session_id = $1 AND jid = ANY($2::text[])`, sessionID, jids)
	if err != nil {
		return nil, fmt.Errorf("list group names: %w", err)
	}
	found, err := pgx.CollectRows(rows, pgx.RowToStructByPos[GroupName])
	if err != nil {
		return nil, fmt.Errorf("list group names: %w", err)
	}
	for _, group := range found {
		out[group.JID] = group.Name
	}
	return out, nil
}
