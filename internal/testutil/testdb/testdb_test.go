package testdb

import (
	"context"
	"sync"
	"testing"

	"github.com/benalexb/zappaz-go/internal/db"
	"github.com/jackc/pgx/v5"
	waLog "go.mau.fi/whatsmeow/util/log"
)

func TestParallelDatabases(t *testing.T) {
	var (
		mu    sync.Mutex
		names = map[string]struct{}{}
	)
	for i := 0; i < 10; i++ {
		t.Run(string(rune('a'+i)), func(t *testing.T) {
			t.Parallel()
			pool := New(t)
			var name string
			if err := pool.QueryRow(context.Background(), `SELECT current_database()`).Scan(&name); err != nil {
				t.Fatal(err)
			}
			if !tableExists(t, pool, "users") || !tableExists(t, pool, "whatsmeow_device") {
				t.Fatalf("%s is not migrated", name)
			}
			mu.Lock()
			defer mu.Unlock()
			if _, ok := names[name]; ok {
				t.Fatalf("database %s reused", name)
			}
			names[name] = struct{}{}
		})
	}
}

func TestMigrateTwiceOnEmptyDatabase(t *testing.T) {
	admin := adminURL()
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, admin)
	if err != nil {
		unavailable(t, err)
	}
	defer func() { _ = conn.Close(ctx) }()
	name, err := randomName("zappaz_empty_")
	if err != nil {
		t.Fatal(err)
	}
	if err := execSimple(ctx, conn, "CREATE DATABASE "+quote(name)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c, err := pgx.Connect(context.Background(), admin)
		if err != nil {
			t.Error(err)
			return
		}
		defer func() { _ = c.Close(context.Background()) }()
		if err := execSimple(context.Background(), c, "DROP DATABASE "+quote(name)+" WITH (FORCE)"); err != nil {
			t.Error(err)
		}
	})
	dsn, err := withDatabase(admin, name)
	if err != nil {
		t.Fatal(err)
	}
	pool, sqlDB, err := db.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = sqlDB.Close()
		pool.Close()
	})
	if err := db.Migrate(ctx, sqlDB, waLog.Noop); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx, sqlDB, waLog.Noop); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"users", "wa_messages", "webhook_logs", "whatsmeow_device", "whatsmeow_version"} {
		var ok bool
		if err := pool.QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, "public."+table).Scan(&ok); err != nil {
			t.Fatal(err)
		}
		if !ok {
			t.Fatalf("missing %s", table)
		}
	}
}

func tableExists(t *testing.T, pool interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}, name string) bool {
	t.Helper()
	var ok bool
	if err := pool.QueryRow(context.Background(), `SELECT to_regclass($1) IS NOT NULL`, "public."+name).Scan(&ok); err != nil {
		t.Fatal(err)
	}
	return ok
}
