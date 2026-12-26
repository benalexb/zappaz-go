package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/db/dbq"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
)

// Open returns a pool and a database/sql handle that share it.
// whatsmeow and goose use the handle; the application uses the pool.
func Open(ctx context.Context, databaseURL string) (*pgxpool.Pool, *sql.DB, error) {
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, nil, fmt.Errorf("parse database url: %w", err)
	}
	cfg.MaxConns = 20
	cfg.MinConns = 2
	cfg.MaxConnIdleTime = 5 * time.Minute
	cfg.HealthCheckPeriod = 30 * time.Second
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, nil, fmt.Errorf("open database pool: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, nil, fmt.Errorf("ping database: %w", err)
	}
	return pool, stdlib.OpenDBFromPool(pool), nil
}

// ErrCommit is in the error of InTx when the commit failed. The changes can be stored even so, because the
// connection can break after the database has committed. Any other error means that nothing was stored.
var ErrCommit = errors.New("commit")

// InTx runs fn in a read-committed transaction. A nil error commits.
// An error or a panic rolls back, and a panic is raised again.
func InTx(ctx context.Context, pool *pgxpool.Pool, fn func(q *dbq.Queries, tx pgx.Tx) error) (err error) {
	tx, err := pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer func() {
		if p := recover(); p != nil {
			_ = tx.Rollback(ctx)
			panic(p)
		}
	}()
	if err = fn(dbq.New(tx), tx); err != nil {
		if rbErr := tx.Rollback(ctx); rbErr != nil && !errors.Is(rbErr, pgx.ErrTxClosed) {
			return fmt.Errorf("%w; rollback: %w", err, rbErr)
		}
		return err
	}
	if err = tx.Commit(ctx); err != nil {
		return fmt.Errorf("%w: %w", ErrCommit, err)
	}
	return nil
}

// MapError turns a unique violation and the last-admin guard into conflicts.
// pgx.ErrNoRows becomes not-found. Anything else is returned unchanged.
func MapError(err error) error {
	if err == nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	var appErr *apperr.Error
	if errors.As(err, &appErr) {
		return err
	}
	if errors.Is(err, pgx.ErrNoRows) {
		mapped := apperr.NotFound("")
		mapped.Cause = err
		return mapped
	}
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) {
		return err
	}
	var mapped *apperr.Error
	switch {
	case pgErr.Code == "23505":
		mapped = apperr.Conflict("A resource with the same unique fields already exists")
	case pgErr.Code == "23514" && pgErr.ConstraintName == "users_last_admin":
		mapped = apperr.New(http.StatusConflict, apperr.CodeLastAdmin, "The last administrator cannot be removed.")
	default:
		return err
	}
	mapped.Cause = err
	return mapped
}
