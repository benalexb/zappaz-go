package sessions

import (
	"context"
	"fmt"

	"github.com/benalexb/zappaz-go/internal/db/dbq"
)

// Remove deletes one session. Messages, webhooks and the other dependent rows cascade.
func Remove(ctx context.Context, q *dbq.Queries, id string) error {
	if err := q.DeleteWASession(ctx, id); err != nil {
		return fmt.Errorf("remove session %s: %w", id, err)
	}
	return nil
}
