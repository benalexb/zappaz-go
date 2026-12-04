package chat

import (
	"context"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"google.golang.org/protobuf/proto"
)

func TestPersistRaw(t *testing.T) {
	store, pool, sessionID := testStore(t)
	env := &normalize.Envelope{Info: &waWeb.WebMessageInfo{
		Key: &waCommon.MessageKey{RemoteJID: proto.String(phoneJID), ID: proto.String("m1"), FromMe: proto.Bool(false)},
		Message: &waE2E.Message{ImageMessage: &waE2E.ImageMessage{
			DirectPath: proto.String("/v/old"), Mimetype: proto.String("image/jpeg"), FileLength: proto.Uint64(10),
		}},
		MessageTimestamp: proto.Uint64(1700000000),
	}}
	ref, err := store.StoreMessage(t.Context(), sessionID, env, events.SourceLive, "", "")
	if err != nil || ref == nil {
		t.Fatal(err, ref)
	}
	var fromMe bool
	var content string
	var revision, conversationRevision int
	var mediaMime string
	var mediaSize float64
	if err := pool.QueryRow(t.Context(), `SELECT from_me, content::text, revision FROM wa_messages WHERE id = $1`, ref.ID).Scan(&fromMe, &content, &revision); err != nil {
		t.Fatal(err)
	}
	if fromMe || revision != 1 {
		t.Fatalf("from_me %v revision %d", fromMe, revision)
	}
	if err := pool.QueryRow(t.Context(), `SELECT revision FROM wa_conversations WHERE id = $1`, ref.ConversationID).Scan(&conversationRevision); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(t.Context(), `SELECT mime_type, size FROM wa_message_media WHERE message_id = $1`, ref.ID).Scan(&mediaMime, &mediaSize); err != nil {
		t.Fatal(err)
	}
	env.Info.Message.ImageMessage.DirectPath = proto.String("/v/new")
	raw, err := normalize.EncodeRaw(env)
	if err != nil {
		t.Fatal(err)
	}
	var got []events.ChatChange
	stop := events.Default().SubscribeChat(func(change events.ChatChange) {
		if change.SessionID != sessionID {
			return
		}
		stored, err := normalize.DecodeRaw(rawContent(t, pool, ref.ID))
		if err != nil || stored.Info.GetMessage().GetImageMessage().GetDirectPath() != "/v/new" {
			t.Errorf("publish before commit: %v", err)
		}
		got = append(got, change)
	})
	t.Cleanup(stop)
	if err := store.PersistRaw(t.Context(), sessionID, env.Key(), raw); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Source != events.SourceUpdate || got[0].ConversationID != ref.ConversationID || got[0].MessageID != ref.ID || got[0].ContactID != "" || got[0].MediaID != "" {
		t.Fatalf("%+v", got)
	}
	stored, err := normalize.DecodeRaw(rawContent(t, pool, ref.ID))
	if err != nil || stored.Info.GetMessage().GetImageMessage().GetDirectPath() != "/v/new" {
		t.Fatal(err)
	}
	var contentAfter string
	var revisionAfter int
	var updated time.Time
	if err := pool.QueryRow(t.Context(), `SELECT content::text, revision, updated_at FROM wa_messages WHERE id = $1`, ref.ID).Scan(&contentAfter, &revisionAfter, &updated); err != nil {
		t.Fatal(err)
	}
	if contentAfter != content || revisionAfter != 2 {
		t.Fatalf("content changed or revision %d", revisionAfter)
	}
	if delta := clock.Now().Sub(updated); delta < 0 || delta > 2*time.Second {
		t.Fatal(updated)
	}
	var conversationAfter int
	if err := pool.QueryRow(t.Context(), `SELECT revision FROM wa_conversations WHERE id = $1`, ref.ConversationID).Scan(&conversationAfter); err != nil {
		t.Fatal(err)
	}
	if conversationAfter != conversationRevision {
		t.Fatalf("conversation revision %d want %d", conversationAfter, conversationRevision)
	}
	var mimeAfter string
	var sizeAfter float64
	if err := pool.QueryRow(t.Context(), `SELECT mime_type, size FROM wa_message_media WHERE message_id = $1`, ref.ID).Scan(&mimeAfter, &sizeAfter); err != nil {
		t.Fatal(err)
	}
	if mimeAfter != mediaMime || sizeAfter != mediaSize {
		t.Fatalf("media %s %v", mimeAfter, sizeAfter)
	}
	flipped := env.Key()
	flipped.FromMe = true
	if err := store.PersistRaw(t.Context(), sessionID, flipped, []byte(`{"v":1}`)); err != nil {
		t.Fatal(err)
	}
	if err := store.PersistRaw(t.Context(), sessionID, normalize.Key{RemoteJID: phoneJID, ID: "missing", FromMe: false}, raw); err != nil {
		t.Fatal(err)
	}
	if err := store.PersistRaw(t.Context(), "other-session", env.Key(), raw); err != nil {
		t.Fatal(err)
	}
	if err := store.PersistRaw(t.Context(), sessionID, normalize.Key{}, raw); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || messageRevision(t, pool, ref.ID) != 2 {
		t.Fatal(len(got), messageRevision(t, pool, ref.ID))
	}
	if _, err := pool.Exec(t.Context(), `DELETE FROM wa_messages WHERE id = $1`, ref.ID); err != nil {
		t.Fatal(err)
	}
	if err := store.PersistRaw(t.Context(), sessionID, env.Key(), raw); err != nil || len(got) != 1 {
		t.Fatal(err, len(got))
	}
}

func rawContent(t *testing.T, pool *pgxpool.Pool, id string) []byte {
	t.Helper()
	var raw []byte
	if err := pool.QueryRow(context.Background(), `SELECT raw_content FROM wa_messages WHERE id = $1`, id).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	return raw
}

func messageRevision(t *testing.T, pool *pgxpool.Pool, id string) int {
	t.Helper()
	var revision int
	if err := pool.QueryRow(t.Context(), `SELECT revision FROM wa_messages WHERE id = $1`, id).Scan(&revision); err != nil {
		t.Fatal(err)
	}
	return revision
}
