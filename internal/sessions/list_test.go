package sessions

import (
	"slices"
	"testing"

	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
)

// Names can repeat, so the id decides the order. Otherwise a session could be on two pages and another on none.
func TestListOrdersRepeatedNamesByID(t *testing.T) {
	pool := testdb.New(t)
	user := fixtures.User(t, pool, fixtures.UserOpts{})
	want := []string{"a", "b", "c", "d", "e", "f"}
	// Inserted from the last id to the first, so the order of the rows in the table is not the expected one.
	for _, id := range slices.Backward(want) {
		if _, err := pool.Exec(t.Context(), `
			INSERT INTO wa_sessions (id, user_id, display_name, created_at, updated_at)
			VALUES ($1, $2, 'Customer', now(), now())`, id, user.ID); err != nil {
			t.Fatal(err)
		}
	}
	svc := New(pool, config.MediaStorage{Driver: "fs", Path: t.TempDir()}, 20, nil, nil)
	var got []string
	for _, page := range []string{"1", "2", "3"} {
		query, err := ParseList(map[string][]string{"page": {page}, "pageSize": {"2"}}, func(key string) bool { return key != "archived" })
		if err != nil {
			t.Fatal(err)
		}
		out, err := svc.List(t.Context(), Caller{UserID: user.ID, Role: "USER"}, query)
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range out.(map[string]any)["data"].([]sessionDTO) {
			got = append(got, row.ID)
		}
	}
	if !slices.Equal(got, want) {
		t.Fatalf("order\n got %v\nwant %v", got, want)
	}
}
