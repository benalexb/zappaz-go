package chat

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestEnrichContactPhones(t *testing.T) {
	store, pool, sessionID := testStore(t)
	lid := seedContact(t, pool, sessionID, lidJID, "", lidJID, time.Unix(1, 0).UTC())
	conv := seedConversation(t, pool, sessionID, lid, lidJID)
	other := seedContact(t, pool, sessionID, "1002@lid", "", "1002@lid", time.Unix(2, 0).UTC())
	skipped := seedContact(t, pool, sessionID, "1004@lid", "", "1004@lid", time.Unix(3, 0).UTC())

	err := store.EnrichContactPhones(t.Context(), sessionID, func(_ context.Context, id string) (string, error) {
		if id == lidJID {
			return "5511999000001@s.whatsapp.net", nil
		}
		if id == "1002@lid" {
			return "not-a-jid", nil
		}
		return phoneJID, nil
	}, []string{lidJID, "1002@lid"})
	if err != nil {
		t.Fatal(err)
	}
	if phone, rev := contactPhone(t, pool, lid); phone != "5511999000001" || rev != 2 {
		t.Fatalf("phone %q revision %d", phone, rev)
	}
	if rev := conversationRevision(t, pool, conv); rev != 2 {
		t.Fatalf("conversation revision %d", rev)
	}
	if phone, _ := contactPhone(t, pool, other); phone != "" {
		t.Fatalf("invalid phone stored %q", phone)
	}
	if phone, rev := contactPhone(t, pool, skipped); phone != "" || rev != 1 {
		t.Fatalf("skipped phone %q revision %d", phone, rev)
	}

	owner := seedContact(t, pool, sessionID, phoneJID, "5511888000001", "", time.Unix(5, 0).UTC())
	taken := seedContact(t, pool, sessionID, "1003@lid", "", "1003@lid", time.Unix(4, 0).UTC())
	err = store.EnrichContactPhones(t.Context(), sessionID, func(context.Context, string) (string, error) {
		return phoneJID, nil
	}, []string{"1003@lid"})
	if err != nil {
		t.Fatal(err)
	}
	if phone, rev := contactPhone(t, pool, taken); phone != "" || rev != 1 {
		t.Fatalf("conflict phone %q revision %d", phone, rev)
	}
	if phone, rev := contactPhone(t, pool, owner); phone != "5511888000001" || rev != 1 {
		t.Fatalf("owner changed phone %q revision %d", phone, rev)
	}
}

func contactPhone(t *testing.T, pool *pgxpool.Pool, id string) (string, int) {
	t.Helper()
	var phone *string
	var rev int
	err := pool.QueryRow(t.Context(), `SELECT phone_number, revision FROM wa_contacts WHERE id = $1`, id).Scan(&phone, &rev)
	if err != nil {
		t.Fatal(err)
	}
	if phone == nil {
		return "", rev
	}
	return *phone, rev
}

func conversationRevision(t *testing.T, pool *pgxpool.Pool, id string) int {
	t.Helper()
	var rev int
	if err := pool.QueryRow(t.Context(), `SELECT revision FROM wa_conversations WHERE id = $1`, id).Scan(&rev); err != nil {
		t.Fatal(err)
	}
	return rev
}
