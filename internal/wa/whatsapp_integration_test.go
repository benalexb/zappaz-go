//go:build whatsapp

package wa_test

import (
	"context"
	"crypto/rand"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/app"
	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
	"github.com/benalexb/zappaz-go/internal/wa"
	"github.com/benalexb/zappaz-go/internal/wa/jidutil"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/skip2/go-qrcode"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"google.golang.org/protobuf/proto"
)

const (
	liveWait = 2 * time.Minute
	livePoll = 500 * time.Millisecond
)

// TestWhatsApp pairs a fresh session with a real phone, exchanges a message and a poll vote
// with a second account, and logs out (§12.17, §26.6 step 8). It never runs in CI.
//
//	ZAPPAZ_TEST_DATABASE_URL=… ZAPPAZ_WA_PEER=5511… go test -tags whatsapp -run TestWhatsApp -v -timeout 10m ./internal/wa
//
// Use test accounts only. The peer is the phone number of the second account; a person replies from it.
func TestWhatsApp(t *testing.T) {
	if os.Getenv("ZAPPAZ_TEST_DATABASE_URL") == "" {
		t.Skip("ZAPPAZ_TEST_DATABASE_URL is not set")
	}
	peerNumber := os.Getenv("ZAPPAZ_WA_PEER")
	if peerNumber == "" {
		t.Skip("ZAPPAZ_WA_PEER is not set")
	}
	peer, err := types.ParseJID(jidutil.CreateJID(peerNumber))
	if err != nil {
		t.Fatalf("ZAPPAZ_WA_PEER: %v", err)
	}

	pool := testdb.New(t)
	sqlDB := stdlib.OpenDBFromPool(pool)
	t.Cleanup(func() { _ = sqlDB.Close() })
	session := fixtures.Session(t, pool, fixtures.SessionOpts{DisplayName: "zappaz whatsapp test"})
	// wa.Open is the serve wiring: the real meowOpener on the whatsmeow device store.
	eng := wa.Open(sqlDB, wa.NewStore(pool), app.EngineSink(chat.New(pool)))
	t.Cleanup(func() { eng.Stop(context.Background()) })

	ctx := t.Context()
	if err := eng.Connect(ctx, session.ID); err != nil {
		t.Fatalf("connect: %v", err)
	}
	deviceJID := pair(t, pool, eng, session.ID)
	loggedOut := false
	// The database is dropped at the end, so a run that fails after pairing would leave a linked device
	// on the test phone that nothing can log out. Cleanups run last-in first-out, so this runs before Stop.
	t.Cleanup(func() {
		if loggedOut {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := eng.Logout(ctx, session.ID); err != nil {
			t.Logf("logout after a failed run: %v. Remove the linked device from the test phone.", err)
		}
	})

	var since time.Time
	if err := pool.QueryRow(ctx, `SELECT now()`).Scan(&since); err != nil {
		t.Fatal(err)
	}
	text, err := eng.Send(ctx, session.ID, wa.SendRequest{
		To:       peer,
		Content:  &waE2E.Message{Conversation: proto.String("Teste do zappaz: responda a esta mensagem e vote na enquete.")},
		Type:     "text",
		Presence: types.ChatPresenceMediaText,
	})
	if err != nil {
		t.Fatalf("send text: %v", err)
	}
	if text.Ref == nil {
		t.Fatal("sent text was not stored")
	}
	poll, err := eng.Send(ctx, session.ID, wa.SendRequest{
		To:      peer,
		Content: pollMessage(t),
		// No send route offers polls, so wa_send_message_history rejects the type and Send logs a warning.
		Type:     "poll",
		Presence: types.ChatPresenceMediaText,
	})
	if err != nil {
		t.Fatalf("send poll: %v", err)
	}
	if poll.Ref == nil {
		t.Fatal("sent poll was not stored")
	}
	t.Logf("Sent a text and a poll to the peer. Reply to the text and vote on the poll from the peer phone within %s.", liveWait)

	waitFor(t, "a reply from the peer", func() (bool, error) {
		var n int
		err := pool.QueryRow(ctx, `
			SELECT count(*) FROM wa_messages
			WHERE session_id = $1 AND conversation_id = $2 AND NOT from_me AND created_at >= $3`,
			session.ID, text.Ref.ConversationID, since).Scan(&n)
		return n > 0, err
	})
	// A vote is only readable after DecryptPollVote, which is what #2 missed.
	waitFor(t, "a decrypted vote on the poll", func() (bool, error) {
		var n int
		err := pool.QueryRow(ctx, `
			SELECT COALESCE(jsonb_array_length(content->'poll'->'votes'), 0) FROM wa_messages
			WHERE id = $1`, poll.Ref.ID).Scan(&n)
		return n > 0, err
	})

	if err := eng.Logout(ctx, session.ID); err != nil {
		t.Fatalf("logout: %v", err)
	}
	loggedOut = true
	var devices int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM whatsmeow_device WHERE jid = $1`, deviceJID).Scan(&devices); err != nil {
		t.Fatal(err)
	}
	if devices != 0 {
		t.Fatalf("whatsmeow_device still has %d row(s) for the session after logout", devices)
	}
	if status, _ := eng.Status(session.ID); status != "close" {
		t.Fatalf("status after logout %q, want close", status)
	}
}

// pair prints each QR as text and as a PNG until the phone scans one, then returns the stored device JID.
func pair(t *testing.T, pool *pgxpool.Pool, eng *wa.Engine, sessionID string) string {
	t.Helper()
	png := filepath.Join(t.TempDir(), "qr.png")
	var shown, deviceJID string
	waitFor(t, "pairing", func() (bool, error) {
		info, ok := eng.Info(sessionID)
		if !ok {
			t.Fatal("session runtime is gone")
		}
		if info.QR != "" && info.QR != shown {
			shown = info.QR
			if err := qrcode.WriteFile(shown, qrcode.Medium, 512, png); err != nil {
				return false, err
			}
			t.Logf("Scan with the test phone (Linked devices). QR: %s", shown)
			t.Logf("QR PNG: %s", png)
		}
		// A failed dial reports close and then reconnects, so close is not treated as the end.
		if info.Status != "open" {
			return false, nil
		}
		var stored *string
		if err := pool.QueryRow(t.Context(), `SELECT device_jid FROM wa_sessions WHERE id = $1`, sessionID).Scan(&stored); err != nil {
			return false, err
		}
		if stored == nil {
			return false, nil
		}
		deviceJID = *stored
		return true, nil
	})
	return deviceJID
}

func pollMessage(t *testing.T) *waE2E.Message {
	t.Helper()
	// whatsmeow keeps this secret when the poll is sent. Votes are encrypted with it.
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		t.Fatal(err)
	}
	return &waE2E.Message{
		PollCreationMessage: &waE2E.PollCreationMessage{
			Name: proto.String("Teste do zappaz"),
			Options: []*waE2E.PollCreationMessage_Option{
				{OptionName: proto.String("Sim")},
				{OptionName: proto.String("Não")},
			},
			SelectableOptionsCount: proto.Uint32(1),
		},
		MessageContextInfo: &waE2E.MessageContextInfo{MessageSecret: secret},
	}
}

// waitFor polls done every half second for up to liveWait.
func waitFor(t *testing.T, what string, done func() (bool, error)) {
	t.Helper()
	deadline := time.Now().Add(liveWait)
	for {
		ok, err := done()
		if err != nil {
			t.Fatalf("waiting for %s: %v", what, err)
		}
		if ok {
			t.Logf("Got %s.", what)
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("no %s within %s", what, liveWait)
		}
		select {
		case <-t.Context().Done():
			t.Fatalf("waiting for %s: %v", what, t.Context().Err())
		case <-time.After(livePoll):
		}
	}
}
