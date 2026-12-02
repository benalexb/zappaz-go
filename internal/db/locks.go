package db

import (
	"context"
	"fmt"

	"github.com/benalexb/zappaz-go/internal/db/dbq"
	"github.com/jackc/pgx/v5"
)

// LockXact takes a transaction-scoped exclusive advisory lock.
func LockXact(ctx context.Context, tx pgx.Tx, key string) error {
	if err := dbq.New(tx).LockXact(ctx, key); err != nil {
		return fmt.Errorf("lock %s: %w", key, err)
	}
	return nil
}

// LockXactShared takes a transaction-scoped shared advisory lock.
func LockXactShared(ctx context.Context, tx pgx.Tx, key string) error {
	if err := dbq.New(tx).LockXactShared(ctx, key); err != nil {
		return fmt.Errorf("shared lock %s: %w", key, err)
	}
	return nil
}
