// Package testdb gives each test its own migrated PostgreSQL database.
package testdb

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/url"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/db"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	waLog "go.mau.fi/whatsmeow/util/log"
)

const defaultAdminURL = "postgres://postgres:postgres@localhost:5432/postgres?sslmode=disable" //nolint:gosec // G101: local compose password from §26.2, not a secret

var (
	templateOnce sync.Once
	templateName string
	templateErr  error
)

// New returns a pool connected to a fresh, fully migrated database that is dropped when the test ends.
func New(t testing.TB) *pgxpool.Pool {
	t.Helper()
	admin := adminURL()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, admin)
	if err != nil {
		unavailable(t, err)
	}
	defer func() { _ = conn.Close(context.Background()) }()

	templateOnce.Do(func() {
		templateName, templateErr = ensureTemplate(admin)
	})
	if templateErr != nil {
		t.Fatalf("template database: %v", templateErr)
	}

	name, err := randomName("zappaz_test_")
	if err != nil {
		t.Fatal(err)
	}
	// CREATE DATABASE is rejected by the extended protocol, so this uses a simple query.
	if err := execSimple(context.Background(), conn, "CREATE DATABASE "+quote(name)+" TEMPLATE "+quote(templateName)); err != nil {
		t.Fatalf("create test database: %v", err)
	}
	dsn, err := withDatabase(admin, name)
	if err != nil {
		t.Fatal(err)
	}
	pool, err := pgxpool.New(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		pool.Close()
		dropCtx, dropCancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer dropCancel()
		c, err := pgx.Connect(dropCtx, admin)
		if err != nil {
			t.Errorf("drop %s: %v", name, err)
			return
		}
		defer func() { _ = c.Close(dropCtx) }()
		if err := execSimple(dropCtx, c, "DROP DATABASE "+quote(name)+" WITH (FORCE)"); err != nil {
			t.Errorf("drop %s: %v", name, err)
		}
	})
	return pool
}

func ensureTemplate(admin string) (name string, err error) {
	hash, err := db.MigrationHash()
	if err != nil {
		return "", err
	}
	name = "zappaz_test_tpl_" + hash
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, admin)
	if err != nil {
		return "", err
	}
	defer func() { _ = conn.Close(ctx) }()
	if _, err = conn.Exec(ctx, `SELECT pg_advisory_lock(hashtextextended('zappaz:testdb-template', 0))`); err != nil {
		return "", fmt.Errorf("lock template: %w", err)
	}
	defer func() {
		if _, uerr := conn.Exec(ctx, `SELECT pg_advisory_unlock(hashtextextended('zappaz:testdb-template', 0))`); uerr != nil && err == nil {
			err = fmt.Errorf("unlock template: %w", uerr)
		}
	}()

	var exists bool
	if err = conn.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM pg_database WHERE datname = $1)`, name).Scan(&exists); err != nil {
		return "", err
	}
	if exists && !healthy(admin, name) {
		if err = dropDatabase(ctx, conn, name); err != nil {
			return "", err
		}
		exists = false
	}
	if exists {
		return name, nil
	}
	if err = execSimple(ctx, conn, "CREATE DATABASE "+quote(name)); err != nil {
		return "", fmt.Errorf("create template: %w", err)
	}
	if err = migrate(admin, name); err != nil {
		_ = dropDatabase(ctx, conn, name)
		return "", err
	}
	if err = terminate(ctx, conn, name); err != nil {
		return "", err
	}
	return name, nil
}

func migrate(admin, name string) error {
	dsn, err := withDatabase(admin, name)
	if err != nil {
		return err
	}
	ctx := context.Background()
	pool, sqlDB, err := db.Open(ctx, dsn)
	if err != nil {
		return err
	}
	defer pool.Close()
	defer func() { _ = sqlDB.Close() }()
	if err := db.Migrate(ctx, sqlDB, waLog.Noop); err != nil {
		return err
	}
	return nil
}

func healthy(admin, name string) bool {
	dsn, err := withDatabase(admin, name)
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return false
	}
	defer func() { _ = conn.Close(ctx) }()
	var ok bool
	err = conn.QueryRow(ctx, `
		SELECT to_regclass('public.users') IS NOT NULL
		   AND to_regclass('public.whatsmeow_device') IS NOT NULL
	`).Scan(&ok)
	return err == nil && ok
}

func dropDatabase(ctx context.Context, conn *pgx.Conn, name string) error {
	if err := terminate(ctx, conn, name); err != nil {
		return err
	}
	if err := execSimple(ctx, conn, "DROP DATABASE "+quote(name)); err != nil {
		return fmt.Errorf("drop %s: %w", name, err)
	}
	return nil
}

func terminate(ctx context.Context, conn *pgx.Conn, name string) error {
	_, err := conn.Exec(ctx, `
		SELECT pg_terminate_backend(pid) FROM pg_stat_activity
		WHERE datname = $1 AND pid <> pg_backend_pid()
	`, name)
	if err != nil {
		return fmt.Errorf("disconnect %s: %w", name, err)
	}
	return nil
}

func adminURL() string {
	// §26.2 names this variable. Application code reads configuration only through config.Load.
	configured := os.Getenv("ZAPPAZ_TEST_DATABASE_URL") //nolint:forbidigo // test helper, §26.2
	if configured == "" {
		return defaultAdminURL
	}
	return configured
}

func unavailable(t testing.TB, err error) {
	t.Helper()
	if os.Getenv("CI") == "true" { //nolint:forbidigo // §26.2: a missing database fails the CI job
		t.Fatalf("PostgreSQL not available: %v", err)
	}
	t.Skip("PostgreSQL not available")
}

func withDatabase(rawURL, name string) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", fmt.Errorf("parse database url: %w", err)
	}
	u.Path = "/" + name
	return u.String(), nil
}

func quote(name string) string { return pgx.Identifier{name}.Sanitize() }

func execSimple(ctx context.Context, conn *pgx.Conn, sql string) error {
	results, err := conn.PgConn().Exec(ctx, sql).ReadAll()
	if err != nil {
		return err
	}
	for _, result := range results {
		if result.Err != nil {
			return result.Err
		}
	}
	return nil
}

func randomName(prefix string) (string, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return prefix + hex.EncodeToString(b[:]), nil
}
