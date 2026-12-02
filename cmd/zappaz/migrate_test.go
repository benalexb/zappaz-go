package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/jackc/pgx/v5"
)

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

func TestMigrateCommand(t *testing.T) {
	admin := os.Getenv("ZAPPAZ_TEST_DATABASE_URL")
	if admin == "" {
		admin = "postgres://postgres:postgres@localhost:5432/postgres?sslmode=disable"
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, admin)
	if err != nil {
		if os.Getenv("CI") == "true" {
			t.Fatal(err)
		}
		t.Skip("PostgreSQL not available")
	}
	defer func() { _ = conn.Close(ctx) }()
	var buf [6]byte
	if _, err := rand.Read(buf[:]); err != nil {
		t.Fatal(err)
	}
	name := "zappaz_cmd_" + hex.EncodeToString(buf[:])
	ident := pgx.Identifier{name}.Sanitize()
	if err := execSimple(ctx, conn, "CREATE DATABASE "+ident); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c, err := pgx.Connect(context.Background(), admin)
		if err != nil {
			t.Error(err)
			return
		}
		defer func() { _ = c.Close(context.Background()) }()
		if err := execSimple(context.Background(), c, "DROP DATABASE "+ident+" WITH (FORCE)"); err != nil {
			t.Error(err)
		}
	})
	dsn, err := url.Parse(admin)
	if err != nil {
		t.Fatal(err)
	}
	dsn.Path = "/" + name

	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("caller")
	}
	root := filepath.Dir(filepath.Dir(filepath.Dir(file)))
	bin := filepath.Join(t.TempDir(), "zappaz")
	build := exec.Command("go", "build", "-buildvcs=false", "-o", bin, "./cmd/zappaz")
	build.Dir = root
	build.Env = append(os.Environ(), "CGO_ENABLED=0", "GOTOOLCHAIN=local")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	for range 2 {
		cmd := exec.Command(bin, "migrate")
		cmd.Env = []string{
			"APP_ENV=test",
			"DATABASE_URL=" + dsn.String(),
			"CLIENT_SECRET=test-secret",
		}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("migrate: %v\n%s", err, out)
		}
	}
	app, err := pgx.Connect(ctx, dsn.String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = app.Close(ctx) }()
	var users, devices bool
	if err := app.QueryRow(ctx, `SELECT to_regclass('public.users') IS NOT NULL, to_regclass('public.whatsmeow_device') IS NOT NULL`).Scan(&users, &devices); err != nil {
		t.Fatal(err)
	}
	if !users || !devices {
		t.Fatalf("users %v devices %v", users, devices)
	}
}
