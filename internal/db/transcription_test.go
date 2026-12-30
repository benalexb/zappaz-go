package db_test

import (
	"fmt"
	"os"
	"testing"

	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

// Connections from before the transcription of voice messages can be used for it at once.
func TestTranscriptionMigration(t *testing.T) {
	t.Parallel()
	pool := testdb.New(t)
	sqlDB := stdlib.OpenDBFromPool(pool)
	t.Cleanup(func() { _ = sqlDB.Close() })
	migrations, err := goose.NewProvider(goose.DialectPostgres, sqlDB, os.DirFS("migrations"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := migrations.DownTo(t.Context(), 11); err != nil {
		t.Fatal(err)
	}
	connect := func(user, id, provider string, translates bool) {
		t.Helper()
		_, err := pool.Exec(t.Context(), `INSERT INTO ai_connections (id, user_id, provider, base_url, encrypted_key, key_hint, model, translates, created_at)
			VALUES ($1::text, $2, $3::text, CASE WHEN $3::text = 'compatible' THEN 'https://ai.example.com' END, 'x', '', 'm', $4, now() + $1::text::int * interval '1 minute')`, id, user, provider, translates)
		if err != nil {
			t.Fatal(err)
		}
	}
	ada := fixtures.User(t, pool, fixtures.UserOpts{Email: "ada@example.com"}).ID
	eve := fixtures.User(t, pool, fixtures.UserOpts{Email: "eve@example.com"}).ID
	connect(ada, "1", "openai", false)
	connect(ada, "2", "openrouter", true)
	connect(eve, "3", "anthropic", true)
	connect(eve, "4", "compatible", false)
	connect(eve, "5", "openrouter", false)
	connect(eve, "6", "openai", false)
	if _, err := migrations.Up(t.Context()); err != nil {
		t.Fatal(err)
	}
	rows, err := pool.Query(t.Context(), "SELECT id, coalesce(transcription_model, '-'), transcribes FROM ai_connections ORDER BY id")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := ""
	for rows.Next() {
		var id, model string
		var transcribes bool
		if err := rows.Scan(&id, &model, &transcribes); err != nil {
			t.Fatal(err)
		}
		got += fmt.Sprintln(id, model, transcribes)
	}
	want := `1 gpt-transcribe false
2 openai/gpt-transcribe true
3 - false
4 - false
5 openai/gpt-transcribe true
6 gpt-transcribe false
`
	if got != want || rows.Err() != nil {
		t.Fatalf("%s %v", got, rows.Err())
	}
}
