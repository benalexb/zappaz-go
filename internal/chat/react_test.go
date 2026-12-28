package chat

import (
	"errors"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"github.com/google/go-cmp/cmp"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

func TestParseReaction(t *testing.T) {
	for _, emoji := range []string{
		"", "👍", "👍🏽", "❤️", "❤", "🇧🇷", "1️⃣", "#⃣", "👨‍👩‍👧‍👦", "🧑🏿‍❤️‍💋‍🧑🏻", "🏳️‍🌈", "🏴󠁧󠁢󠁥󠁮󠁧󠁿", "☎️", "⭐", "🫩", "©️", "✅", "🥲",
	} {
		if got, err := ParseReaction(map[string]any{"emoji": emoji}); err != nil || got != emoji {
			t.Errorf("%q: %q %v", emoji, got, err)
		}
	}
	for _, bad := range []string{
		"a", "1", "ok", " ", "👍 ", "👍👍", "❤️👍", "🇧", "🇧🇷🇧🇷", "👍\u200d", "\u200d👍", "\ufe0f", "1️⃣2️⃣", "👍a", "🏴󠁧󠁢", "é", "👍\x00", "\U0001f3fd", "👍\U000e0067\U000e007f",
	} {
		if _, err := ParseReaction(map[string]any{"emoji": bad}); !isCode(err, 400, apperr.CodeValidationError, "Invalid request data") {
			t.Errorf("%q: %v", bad, err)
		}
	}
}

func TestReactToMessage(t *testing.T) {
	const group, author = "120363000000000001@g.us", "98765432101234@lid"
	store, pool, sessionID := testStore(t)
	if _, err := pool.Exec(t.Context(), `UPDATE wa_sessions SET jid = '5511000000000@s.whatsapp.net' WHERE id = $1`, sessionID); err != nil {
		t.Fatal(err)
	}
	fromGroup := textEnv(group, "in-group", "oi", false, 1700000000, "Ada")
	fromGroup.Info.Key.Participant = proto.String(author)
	inGroup, err := store.StoreMessage(t.Context(), sessionID, fromGroup, events.SourceLive, "", "")
	if err != nil {
		t.Fatal(err)
	}
	mineEnv := textEnv(group, "mine", "oi", true, 1700000000, "")
	mineEnv.Info.Key.Participant = proto.String("5511000000000@s.whatsapp.net")
	mine, err := store.StoreMessage(t.Context(), sessionID, mineEnv, events.SourceLive, "", "")
	if err != nil {
		t.Fatal(err)
	}
	private := seedText(t, store, sessionID, phoneJID, "private", "oi", false)
	editor := &editFake{connected: true, reactedAt: time.Unix(1700000100, 0)}
	react := func(ref *Ref, emoji string) []normalize.Reaction {
		t.Helper()
		dto, err := store.ReactToMessage(t.Context(), sessionID, ref.ConversationID, ref.ID, emoji, editor)
		if err != nil {
			t.Fatal(err)
		}
		return dto.Reactions
	}
	for _, ref := range []*Ref{inGroup, mine, private} {
		if got := react(ref, "👍"); len(got) != 1 || got[0].Emoji != "👍" || !got[0].FromMe || got[0].SenderJID != "5511000000000@s.whatsapp.net" {
			t.Fatalf("%+v", got)
		}
	}
	want := []reactCall{
		{key: normalize.Key{ID: "in-group", RemoteJID: group, Participant: author}, emoji: "👍"},
		{key: normalize.Key{ID: "mine", RemoteJID: group, FromMe: true}, emoji: "👍"},
		{key: normalize.Key{ID: "private", RemoteJID: phoneJID}, emoji: "👍"},
	}
	if diff := cmp.Diff(want, editor.reactions, cmp.AllowUnexported(reactCall{})); diff != "" {
		t.Fatal(diff)
	}

	// Another one in the same second still replaces the last, and so does one that the phone sends with the LID.
	if got := react(private, "❤️"); len(got) != 1 || got[0].Emoji != "❤️" {
		t.Fatalf("%+v", got)
	}
	phone := textEnv(phoneJID, "r1", "", true, 1700000200, "")
	phone.Info.Message = &waE2E.Message{ReactionMessage: &waE2E.ReactionMessage{
		Key:  &waCommon.MessageKey{RemoteJID: proto.String(phoneJID), ID: proto.String("private"), FromMe: proto.Bool(false)},
		Text: proto.String("😂"),
	}}
	if _, err := store.StoreMessage(t.Context(), sessionID, phone, events.SourceLive, "77777@lid", ""); err != nil {
		t.Fatal(err)
	}
	dto, err := store.GetMessage(t.Context(), sessionID, private.ConversationID, private.ID)
	if err != nil || len(dto.Reactions) != 1 || dto.Reactions[0].Emoji != "😂" {
		t.Fatalf("%v %+v", err, dto.Reactions)
	}
	editor.reactedAt = time.Unix(1700000300, 0)
	if got := react(private, ""); len(got) != 0 {
		t.Fatalf("%+v", got)
	}
	// The answer of WhatsApp can come after a newer reaction from the phone.
	phone.Info.Key.ID, phone.Info.MessageTimestamp = proto.String("r2"), proto.Uint64(1700000500)
	if _, err := store.StoreMessage(t.Context(), sessionID, phone, events.SourceLive, "5511000000000@s.whatsapp.net", ""); err != nil {
		t.Fatal(err)
	}
	if got := react(private, "👍"); len(got) != 1 || got[0].Emoji != "😂" {
		t.Fatalf("%+v", got)
	}
}

func TestReactToMessageRefused(t *testing.T) {
	store, pool, sessionID := testStore(t)
	private := seedText(t, store, sessionID, phoneJID, "private", "oi", false)
	editor := &editFake{connected: true}
	refuse := func(ref Ref, by *editFake, status int, code apperr.Code, message string) {
		t.Helper()
		sent := len(by.reactions)
		_, err := store.ReactToMessage(t.Context(), sessionID, ref.ConversationID, ref.ID, "👍", by)
		if !isCode(err, status, code, message) {
			t.Fatal(err)
		}
		if by.reactErr == nil && len(by.reactions) != sent {
			t.Fatal("a refused reaction was sent")
		}
	}
	refuse(Ref{ConversationID: private.ConversationID, ID: "01900000-0000-7000-8000-0000000000a2"}, editor, 404, apperr.CodeMessageNotFound, "Message not found")
	refuse(*private, &editFake{}, 409, apperr.CodeSessionNotConnected, "Session is disconnected")
	refuse(*private, &editFake{connected: true, reactErr: errors.New("offline")}, 502, apperr.CodeInternalServerError, "WhatsApp reaction could not be confirmed")
	refuse(*private, &editFake{connected: true, reactErr: apperr.Conflict("not here")}, 409, apperr.CodeConflict, "not here")
	if dto, err := store.GetMessage(t.Context(), sessionID, private.ConversationID, private.ID); err != nil || len(dto.Reactions) != 0 {
		t.Fatalf("%v %+v", err, dto.Reactions)
	}
	const refused = "WhatsApp does not take a reaction to this message"
	for _, sql := range []string{`type = 'system'`, `type = 'text', deleted_at = now()`} {
		if _, err := pool.Exec(t.Context(), `UPDATE wa_messages SET `+sql+` WHERE id = $1`, private.ID); err != nil {
			t.Fatal(err)
		}
		refuse(*private, editor, 409, apperr.CodeConflict, refused)
	}
	refuse(*seedText(t, store, sessionID, "120363000000000009@newsletter", "news", "oi", false), editor, 409, apperr.CodeConflict, refused)
}
