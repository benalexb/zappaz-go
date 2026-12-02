package fixtures_test

import (
	"context"
	"testing"

	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
)

func TestBuilders(t *testing.T) {
	t.Parallel()
	pool := testdb.New(t)
	user := fixtures.User(t, pool, fixtures.UserOpts{Role: "ADMIN"})
	session := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: user.ID, DisplayName: "Desk"})
	conversation := fixtures.Conversation(t, pool, session.ID)
	message := fixtures.Message(t, pool, session.ID, conversation.ID)
	key := fixtures.APIKey(t, pool, user.ID)
	if len(key.Plaintext) != len("zappaz_")+64 || key.Start != key.Plaintext[:12] {
		t.Fatalf("key shape %d %q", len(key.Plaintext), key.Start)
	}
	var n int
	err := pool.QueryRow(context.Background(), `
		SELECT count(*) FROM wa_messages WHERE id = $1 AND session_id = $2 AND conversation_id = $3
	`, message.ID, session.ID, conversation.ID).Scan(&n)
	if err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("messages %d", n)
	}
}
