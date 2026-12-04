package chat

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/google/uuid"
)

func TestMediaForMessage(t *testing.T) {
	store, pool, sessionID := testStore(t)
	ref, err := store.StoreMessage(t.Context(), sessionID, textEnv(phoneJID, "media-1", "oi", false, 1700000000, ""), events.SourceLive, "", "")
	if err != nil || ref == nil {
		t.Fatal(err, ref)
	}
	mediaID := uuid.NewString()
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_message_media (id, session_id, conversation_id, message_id, kind, mime_type, file_name)
		VALUES ($1, $2, $3, $4, 'document', 'image/png', 'pic.png')`,
		mediaID, sessionID, ref.ConversationID, ref.ID); err != nil {
		t.Fatal(err)
	}
	got, err := store.MediaForMessage(t.Context(), sessionID, ref.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.ID != mediaID || got.MimeType == nil || *got.MimeType != "image/png" || got.FileName == nil || *got.FileName != "pic.png" {
		t.Fatalf("%+v", got)
	}

	bare, err := store.StoreMessage(t.Context(), sessionID, textEnv(phoneJID, "media-2", "x", false, 1700000001, ""), events.SourceLive, "", "")
	if err != nil || bare == nil {
		t.Fatal(err, bare)
	}
	bareID := uuid.NewString()
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_message_media (id, session_id, conversation_id, message_id, kind)
		VALUES ($1, $2, $3, $4, 'document')`,
		bareID, sessionID, bare.ConversationID, bare.ID); err != nil {
		t.Fatal(err)
	}
	got, err = store.MediaForMessage(t.Context(), sessionID, bare.ID)
	if err != nil || got == nil || got.ID != bareID || got.MimeType != nil || got.FileName != nil {
		t.Fatalf("%v %+v", err, got)
	}

	missing, err := store.MediaForMessage(t.Context(), sessionID, uuid.NewString())
	if err != nil || missing != nil {
		t.Fatalf("%v %+v", err, missing)
	}
	other, err := store.MediaForMessage(t.Context(), uuid.NewString(), ref.ID)
	if err != nil || other != nil {
		t.Fatalf("%v %+v", err, other)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = store.MediaForMessage(ctx, sessionID, ref.ID)
	if err == nil || !errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "load message media") {
		t.Fatal(err)
	}
}
