package db

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"embed"
	"encoding/hex"
	"fmt"
	"io/fs"
	"log/slog"
	"sort"

	"github.com/pressly/goose/v3"
	"go.mau.fi/whatsmeow/store/sqlstore"
	waLog "go.mau.fi/whatsmeow/util/log"
)

//go:embed migrations/*.sql
var migrationFiles embed.FS

// Migrate applies goose migrations and the whatsmeow schema. Both are idempotent.
func Migrate(ctx context.Context, sqlDB *sql.DB, log waLog.Logger) error {
	if err := Up(ctx, sqlDB); err != nil {
		return err
	}
	if log == nil {
		log = waLog.Noop
	}
	container := sqlstore.NewWithDB(sqlDB, "postgres", log)
	if err := container.Upgrade(ctx); err != nil {
		return fmt.Errorf("upgrade whatsmeow schema: %w", err)
	}
	return nil
}

// Up applies every goose migration that is not yet recorded.
func Up(ctx context.Context, sqlDB *sql.DB) error {
	p, err := provider(sqlDB)
	if err != nil {
		return err
	}
	if _, err := p.Up(ctx); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}
	return nil
}

// DownTo rolls goose migrations back to version. Zero removes the app schema.
func DownTo(ctx context.Context, sqlDB *sql.DB, version int64) error {
	p, err := provider(sqlDB)
	if err != nil {
		return err
	}
	if _, err := p.DownTo(ctx, version); err != nil {
		return fmt.Errorf("migrate down to %d: %w", version, err)
	}
	return nil
}

func provider(sqlDB *sql.DB) (*goose.Provider, error) {
	sub, err := fs.Sub(migrationFiles, "migrations")
	if err != nil {
		return nil, fmt.Errorf("migration files: %w", err)
	}
	p, err := goose.NewProvider(goose.DialectPostgres, sqlDB, sub, goose.WithSlog(slog.Default()))
	if err != nil {
		return nil, fmt.Errorf("migration provider: %w", err)
	}
	return p, nil
}

// MigrationHash is the first 16 hex characters of the embedded migration files.
// The test template database name includes it, so a changed migration is never reused.
func MigrationHash() (string, error) {
	sub, err := fs.Sub(migrationFiles, "migrations")
	if err != nil {
		return "", err
	}
	names, err := fs.Glob(sub, "*.sql")
	if err != nil {
		return "", err
	}
	sort.Strings(names)
	sum := sha256.New()
	for _, name := range names {
		b, err := fs.ReadFile(sub, name)
		if err != nil {
			return "", err
		}
		if _, err := sum.Write(b); err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(sum.Sum(nil))[:16], nil
}
