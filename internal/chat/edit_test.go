package chat

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/logging"
	"github.com/benalexb/zappaz-go/internal/wa"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"github.com/google/go-cmp/cmp"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.mau.fi/whatsmeow/proto/waE2E"
)

// The live engine is the editor the HTTP layer will pass in.
var _ MessageEditor = (*wa.Engine)(nil)

func TestParseEditMessage(t *testing.T) {
	got, err := ParseEditMessage(map[string]any{"text": "  a  "})
	if err != nil || got.Text != "  a  " || got.Mentions != nil {
		t.Fatal(got, err)
	}
	got, err = ParseEditMessage(map[string]any{"text": strings.Repeat("a", 65536)})
	if err != nil || len(got.Text) != 65536 {
		t.Fatal(len(got.Text), err)
	}
	_, err = ParseEditMessage(map[string]any{"text": ""})
	requireIssues(t, err, []apperr.Issue{
		{Path: "text", Code: "too_small", Message: "Enter the message text"},
		{Path: "text", Code: "custom", Message: "Enter the message text"},
	})
	_, err = ParseEditMessage(map[string]any{"text": "   "})
	requireIssues(t, err, []apperr.Issue{{Path: "text", Code: "custom", Message: "Enter the message text"}})
	_, err = ParseEditMessage(map[string]any{"text": strings.Repeat("a", 65537)})
	requireIssues(t, err, []apperr.Issue{{Path: "text", Code: "too_big", Message: "Use at most 65,536 characters"}})
	_, err = ParseEditMessage(map[string]any{"text": strings.Repeat(" ", 65537)})
	requireIssues(t, err, []apperr.Issue{
		{Path: "text", Code: "too_big", Message: "Use at most 65,536 characters"},
		{Path: "text", Code: "custom", Message: "Enter the message text"},
	})
	_, err = ParseEditMessage(map[string]any{})
	requireIssues(t, err, []apperr.Issue{{Path: "text", Code: "invalid_type", Message: "Invalid input: expected string, received undefined"}})
	_, err = ParseEditMessage(map[string]any{"text": nil})
	requireIssues(t, err, []apperr.Issue{{Path: "text", Code: "invalid_type", Message: "Invalid input: expected string, received null"}})
	_, err = ParseEditMessage(map[string]any{"text": 1})
	requireIssues(t, err, []apperr.Issue{{Path: "text", Code: "invalid_type", Message: "Invalid input: expected string, received number"}})
	_, err = ParseEditMessage(map[string]any{"extra": true})
	requireIssues(t, err, []apperr.Issue{
		{Path: "text", Code: "invalid_type", Message: "Invalid input: expected string, received undefined"},
		{Path: "", Code: "unrecognized_keys", Message: `Unrecognized key: "extra"`},
	})
	_, err = ParseEditMessage(map[string]any{"text": "", "extra": true})
	requireIssues(t, err, []apperr.Issue{
		{Path: "text", Code: "too_small", Message: "Enter the message text"},
		{Path: "text", Code: "custom", Message: "Enter the message text"},
		{Path: "", Code: "unrecognized_keys", Message: `Unrecognized key: "extra"`},
	})
}

func TestParseEditMessageMentions(t *testing.T) {
	got, err := ParseEditMessage(map[string]any{"text": "a", "mentions": []any{"5511988887777", "+55 (31) 98888-7777", "5511988887777:4@s.whatsapp.net", "123@lid", "867051314767696@bot"}})
	want := MessageEdit{Text: "a", Mentions: []string{"5511988887777@s.whatsapp.net", "553188887777@s.whatsapp.net", "5511988887777@s.whatsapp.net", "123@lid", "867051314767696@bot"}}
	if diff := cmp.Diff(want, got); err != nil || diff != "" {
		t.Fatal(err, diff)
	}
	got, err = ParseEditMessage(map[string]any{"text": "a", "mentions": []any{}})
	if err != nil || got.Mentions == nil || len(got.Mentions) != 0 {
		t.Fatalf("an empty list has to differ from a missing one: %#v %v", got, err)
	}
	many := slices.Repeat([]any{"5511988887777"}, 101)
	if got, err = ParseEditMessage(map[string]any{"text": "a", "mentions": many[1:]}); err != nil || len(got.Mentions) != 100 {
		t.Fatal(len(got.Mentions), err)
	}
	_, err = ParseEditMessage(map[string]any{"text": "a", "mentions": many})
	requireIssues(t, err, []apperr.Issue{{Path: "mentions", Code: "too_big", Message: "Too big: expected array to have <=100 items"}})
	_, err = ParseEditMessage(map[string]any{"text": "a", "mentions": nil})
	requireIssues(t, err, []apperr.Issue{{Path: "mentions", Code: "invalid_type", Message: "Invalid input: expected array, received null"}})
	_, err = ParseEditMessage(map[string]any{"text": " ", "mentions": []any{"1", 2}, "extra": true})
	requireIssues(t, err, []apperr.Issue{
		{Path: "text", Code: "custom", Message: "Enter the message text"},
		{Path: "mentions.1", Code: "invalid_type", Message: "Invalid input: expected string, received number"},
		{Path: "", Code: "unrecognized_keys", Message: `Unrecognized key: "extra"`},
	})
	for _, bad := range []string{"", "Ana", "@lid", "ana@lid", "@bot", "120363000000000001@g.us", "status@broadcast", "5511988887777@s.whatsapp.net,5511977776666@s.whatsapp.net"} {
		if got, err := ParseEditMessage(map[string]any{"text": "a", "mentions": []any{"5511988887777", bad}}); !isCode(err, 400, apperr.CodeBadRequest, "Invalid JID") {
			t.Fatalf("%q: %v %v", bad, got, err)
		}
	}
}

func TestEditMessageMentions(t *testing.T) {
	const (
		ana    = "5511988887777@s.whatsapp.net"
		bia    = "553188887777@s.whatsapp.net" // sent as 5531988887777, which CreateJID shortens
		lid    = "98765432101234@lid"
		device = "5521966665555:4@s.whatsapp.net"
		silent = "5511977776666@s.whatsapp.net"
	)
	const text = "@5511988887777 @5531988887777 @98765432101234 @5521966665555 oi"
	all := []string{ana, bia, lid, device, silent}
	store, pool, sessionID := testStore(t)
	for i, tc := range []struct {
		name     string
		text     string
		mentions []string
		want     []string
		unsent   bool
	}{
		{name: "other text", text: text + " novo", want: all},
		{name: "one removed from the text", text: "@5511988887777 @98765432101234 @5521966665555 oi", want: []string{ana, lid, device, silent}},
		{name: "number that only starts the same", text: "@55119888877770 @553188887777", want: []string{bia, silent}},
		{name: "number without the @", text: "5511988887777 @98765432101234 5521966665555", want: []string{lid, silent}},
		{name: "all removed from the text", text: "oi", want: []string{silent}},
		{name: "replaced", text: text, mentions: []string{lid}, want: []string{lid}},
		{name: "not in the text", text: "oi", mentions: []string{ana}, want: []string{ana}},
		{name: "cleared", text: text, mentions: []string{}, want: []string{}},
		{name: "nothing sent", text: text, want: all, unsent: true},
		{name: "the same list", text: text, mentions: all, want: all, unsent: true},
		{name: "the same people", text: text, mentions: []string{silent, bia, ana, ana, lid, "5521966665555@s.whatsapp.net"}, want: all, unsent: true},
		{name: "one person less", text: text, mentions: []string{ana, bia, lid, device}, want: []string{ana, bia, lid, device}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			waID := fmt.Sprintf("mentions-%d", i)
			env := textEnv("120363000000000001@g.us", waID, text, true, 1700000000, "")
			env.Info.Message = wa.BuildEditContent(text, all)
			ref, err := store.StoreMessage(t.Context(), sessionID, env, events.SourceSend, "", "")
			if err != nil {
				t.Fatal(err)
			}
			editor := &editFake{connected: true}
			dto, err := store.EditMessage(t.Context(), sessionID, ref.ConversationID, ref.ID, MessageEdit{Text: tc.text, Mentions: tc.mentions}, editor)
			if err != nil || dto.Text == nil || *dto.Text != tc.text || !slices.Equal(dto.Mentions, tc.want) {
				t.Fatalf("%v %+v", err, dto)
			}
			if tc.unsent {
				if len(editor.edits) != 0 || dto.EditedAt != nil {
					t.Fatalf("sent %+v", editor.edits)
				}
				return
			}
			if len(editor.edits) != 1 || editor.edits[0].text != tc.text || !slices.Equal(editor.edits[0].mentions, tc.want) || dto.EditedAt == nil {
				t.Fatalf("sent %+v", editor.edits)
			}
			var stored []string
			if err := pool.QueryRow(t.Context(), `SELECT ARRAY(SELECT jsonb_array_elements_text(content->'mentions')) FROM wa_messages WHERE id = $1`, ref.ID).Scan(&stored); err != nil || !slices.Equal(stored, tc.want) {
				t.Fatal(err, stored)
			}
		})
	}
}

func TestEditMessageOutlivesTheRequest(t *testing.T) {
	store, pool, sessionID := testStore(t)
	const mentioned = "5511988887777@s.whatsapp.net"
	env := textEnv("120363000000000001@g.us", "cut-off", "oi", true, 1700000000, "")
	env.Info.Message = wa.BuildEditContent("@5511988887777 oi", []string{mentioned})
	ref, err := store.StoreMessage(t.Context(), sessionID, env, events.SourceSend, "", "")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	editor := &editFake{connected: true, onEdit: cancel}
	dto, err := store.EditMessage(ctx, sessionID, ref.ConversationID, ref.ID, MessageEdit{Text: "@5511988887777 novo", Mentions: []string{}}, editor)
	if err != nil || ctx.Err() == nil || dto.Text == nil || *dto.Text != "@5511988887777 novo" || len(dto.Mentions) != 0 {
		t.Fatalf("%v %+v", err, dto)
	}
	if text, _, edited := messageState(t, pool, ref.ID); !edited || text == nil || *text != "@5511988887777 novo" {
		t.Fatalf("text %v edited %v", text, edited)
	}
}

func TestEditMessage(t *testing.T) {
	logs := logging.Capture(t)
	store, pool, sessionID := testStore(t)
	editor := &editFake{connected: true}

	if _, err := store.EditMessage(t.Context(), sessionID, "01900000-0000-7000-8000-0000000000a1", "01900000-0000-7000-8000-0000000000a2", MessageEdit{Text: "novo"}, editor); !isNotFound(err, apperr.CodeMessageNotFound, "Message not found") {
		t.Fatal(err)
	}
	foreign := seedText(t, store, sessionID, "5511888000101@s.whatsapp.net", "foreign", "deles", false)
	if _, err := store.EditMessage(t.Context(), sessionID, foreign.ConversationID, foreign.ID, MessageEdit{Text: "novo"}, editor); !isCode(err, 403, apperr.CodeForbidden, "Only your own messages can be edited") {
		t.Fatal(err)
	}
	image := seedText(t, store, sessionID, "5511888000102@s.whatsapp.net", "image", "foto", true)
	if _, err := pool.Exec(t.Context(), `UPDATE wa_messages SET type = 'image' WHERE id = $1`, image.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.EditMessage(t.Context(), sessionID, image.ConversationID, image.ID, MessageEdit{Text: "novo"}, editor); !isCode(err, 409, apperr.CodeMessageNotEditable, "Only existing text messages and text replies can be edited") {
		t.Fatal(err)
	}
	gone := seedText(t, store, sessionID, "5511888000103@s.whatsapp.net", "gone", "oi", true)
	if _, err := pool.Exec(t.Context(), `UPDATE wa_messages SET deleted_at = '2026-01-02T00:00:00Z' WHERE id = $1`, gone.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.EditMessage(t.Context(), sessionID, gone.ConversationID, gone.ID, MessageEdit{Text: "novo"}, editor); !isCode(err, 409, apperr.CodeMessageNotEditable, "Only existing text messages and text replies can be edited") {
		t.Fatal(err)
	}
	buttons := seedText(t, store, sessionID, "5511888000104@s.whatsapp.net", "buttons", "oi", true)
	if _, err := pool.Exec(t.Context(), `UPDATE wa_messages SET content = '{"interactive":{}}'::jsonb WHERE id = $1`, buttons.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.EditMessage(t.Context(), sessionID, buttons.ConversationID, buttons.ID, MessageEdit{Text: "novo"}, editor); !isCode(err, 409, apperr.CodeMessageNotEditable, "Only existing text messages and text replies can be edited") {
		t.Fatal(err)
	}
	if len(editor.edits) != 0 {
		t.Fatalf("editor called %d times", len(editor.edits))
	}

	disabled := seedText(t, store, sessionID, "5511888000105@s.whatsapp.net", "disabled", "oi", true)
	if _, err := pool.Exec(t.Context(), `UPDATE wa_sessions SET enabled = false WHERE id = $1`, sessionID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.EditMessage(t.Context(), sessionID, disabled.ConversationID, disabled.ID, MessageEdit{Text: "novo"}, nil); !isCode(err, 409, apperr.CodeSessionNotEnabled, "Session is disabled") {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE wa_sessions SET enabled = true WHERE id = $1`, sessionID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.EditMessage(t.Context(), sessionID, disabled.ConversationID, disabled.ID, MessageEdit{Text: "novo"}, nil); !isCode(err, 409, apperr.CodeSessionNotConnected, "Session is disconnected") {
		t.Fatal(err)
	}
	offline := &editFake{}
	if _, err := store.EditMessage(t.Context(), sessionID, disabled.ConversationID, disabled.ID, MessageEdit{Text: "novo"}, offline); !isCode(err, 409, apperr.CodeSessionNotConnected, "Session is disconnected") {
		t.Fatal(err)
	}
	if len(offline.edits) != 0 {
		t.Fatal(offline.edits)
	}

	same := seedText(t, store, sessionID, "5511888000106@s.whatsapp.net", "same", "igual", true)
	dto, err := store.EditMessage(t.Context(), sessionID, same.ConversationID, same.ID, MessageEdit{Text: "igual"}, editor)
	if err != nil || dto.Text == nil || *dto.Text != "igual" || len(editor.edits) != 0 {
		t.Fatal(err, dto.Text, editor.edits)
	}

	failing := &editFake{connected: true, editErr: errors.New("edit-socket-down")}
	_, err = store.EditMessage(t.Context(), sessionID, same.ConversationID, same.ID, MessageEdit{Text: "NAO-LOGAR-TEXTO"}, failing)
	if !isCode(err, 502, apperr.CodeMessageEditFailed, "WhatsApp edit could not be confirmed; do not retry automatically") {
		t.Fatal(err)
	}
	var cause *apperr.Error
	if !errors.As(err, &cause) || cause.Cause == nil || cause.Cause.Error() != "edit-socket-down" {
		t.Fatal(err)
	}
	if text, deleted, edited := messageState(t, pool, same.ID); deleted || edited || text == nil || *text != "igual" {
		t.Fatalf("text %v deleted %v edited %v", text, deleted, edited)
	}
	if strings.Contains(logs.String(), "NAO-LOGAR-TEXTO") || strings.Contains(logs.String(), "5511888000106") || !strings.Contains(logs.String(), "edit-socket-down") {
		t.Fatal(logs.String())
	}

	if _, err := pool.Exec(t.Context(), `UPDATE wa_messages SET content = jsonb_set(content, '{replyTo}', '{"id":"quoted","type":"text","text":"antes"}'::jsonb) WHERE id = $1`, same.ID); err != nil {
		t.Fatal(err)
	}
	okEditor := &editFake{connected: true}
	dto, err = store.EditMessage(t.Context(), sessionID, same.ConversationID, same.ID, MessageEdit{Text: "novo"}, okEditor)
	if err != nil || dto.Text == nil || *dto.Text != "novo" || dto.EditedAt == nil {
		t.Fatal(err, dto.Text, dto.EditedAt)
	}
	if len(okEditor.edits) != 1 || okEditor.edits[0].sessionID != sessionID || okEditor.edits[0].text != "novo" || okEditor.edits[0].key.ID != "same" || !okEditor.edits[0].key.FromMe || okEditor.edits[0].key.RemoteJID != "5511888000106@s.whatsapp.net" {
		t.Fatal(okEditor.edits)
	}
	text, deleted, edited := messageState(t, pool, same.ID)
	if deleted || !edited || text == nil || *text != "novo" {
		t.Fatalf("text %v deleted %v edited %v", text, deleted, edited)
	}
	var reply string
	if err := pool.QueryRow(t.Context(), `SELECT content->'replyTo'->>'id' FROM wa_messages WHERE id = $1`, same.ID).Scan(&reply); err != nil {
		t.Fatal(err)
	}
	if reply != "quoted" {
		t.Fatal(reply)
	}
}

func TestDeleteChatMessage(t *testing.T) {
	store, pool, sessionID := testStore(t)
	editor := &editFake{connected: true}
	listID := "01900000-0000-7000-8000-0000000000b1"
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_conversations (id, session_id, jid, is_group, created_at, updated_at)
		VALUES ($1, $2, '1700000099@broadcast', true, now(), now())`, listID, sessionID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DeleteChatMessage(t.Context(), sessionID, listID, "01900000-0000-7000-8000-0000000000b2", editor); !isNotFound(err, apperr.CodeConversationNotFound, "Conversation not found") {
		t.Fatal(err)
	}
	own := seedText(t, store, sessionID, "5511888000201@s.whatsapp.net", "own", "oi", true)
	if _, err := pool.Exec(t.Context(), `UPDATE wa_sessions SET enabled = false WHERE id = $1`, sessionID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DeleteChatMessage(t.Context(), sessionID, own.ConversationID, "01900000-0000-7000-8000-0000000000b3", editor); !isCode(err, 409, apperr.CodeSessionNotEnabled, "Session is disabled") {
		t.Fatal(err)
	}
	if _, err := pool.Exec(t.Context(), `UPDATE wa_sessions SET enabled = true WHERE id = $1`, sessionID); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DeleteChatMessage(t.Context(), sessionID, own.ConversationID, own.ID, nil); !isCode(err, 409, apperr.CodeSessionNotConnected, "Session is disconnected") {
		t.Fatal(err)
	}
	offline := &editFake{}
	if _, err := store.DeleteChatMessage(t.Context(), sessionID, own.ConversationID, own.ID, offline); !isCode(err, 409, apperr.CodeSessionNotConnected, "Session is disconnected") || len(offline.revokes) != 0 {
		t.Fatal(err, offline.revokes)
	}
	if _, err := store.DeleteChatMessage(t.Context(), sessionID, own.ConversationID, "01900000-0000-7000-8000-0000000000b3", editor); !isNotFound(err, apperr.CodeMessageNotFound, "Message not found") {
		t.Fatal(err)
	}
	foreign := seedText(t, store, sessionID, "5511888000202@s.whatsapp.net", "foreign-del", "deles", false)
	if _, err := store.DeleteChatMessage(t.Context(), sessionID, foreign.ConversationID, foreign.ID, editor); !isCode(err, 403, apperr.CodeForbidden, "Only your own messages can be deleted for everyone") {
		t.Fatal(err)
	}
	already := seedText(t, store, sessionID, "5511888000203@s.whatsapp.net", "already", "oi", true)
	if _, err := pool.Exec(t.Context(), `UPDATE wa_messages SET deleted_at = '2026-01-02T00:00:00Z', text = NULL WHERE id = $1`, already.ID); err != nil {
		t.Fatal(err)
	}
	dto, err := store.DeleteChatMessage(t.Context(), sessionID, already.ConversationID, already.ID, editor)
	if err != nil || dto.DeletedAt == nil || len(editor.revokes) != 0 {
		t.Fatal(err, dto.DeletedAt, editor.revokes)
	}
	failing := &editFake{connected: true, revokeErr: errors.New("revoke-down")}
	_, err = store.DeleteChatMessage(t.Context(), sessionID, own.ConversationID, own.ID, failing)
	if !isCode(err, 502, apperr.CodeInternalServerError, "WhatsApp deletion could not be confirmed") {
		t.Fatal(err)
	}
	var cause *apperr.Error
	if !errors.As(err, &cause) || cause.Cause == nil || cause.Cause.Error() != "revoke-down" {
		t.Fatal(err)
	}
	if text, deleted, _ := messageState(t, pool, own.ID); deleted || text == nil || *text != "oi" {
		t.Fatalf("text %v deleted %v", text, deleted)
	}
	okEditor := &editFake{connected: true}
	dto, err = store.DeleteChatMessage(t.Context(), sessionID, own.ConversationID, own.ID, okEditor)
	if err != nil || dto.DeletedAt == nil || dto.Text != nil {
		t.Fatal(err, dto.DeletedAt, dto.Text)
	}
	if len(okEditor.revokes) != 1 || okEditor.revokes[0].ID != "own" || !okEditor.revokes[0].FromMe || okEditor.revokes[0].RemoteJID != "5511888000201@s.whatsapp.net" {
		t.Fatal(okEditor.revokes)
	}
	text, deleted, _ := messageState(t, pool, own.ID)
	if !deleted || text != nil {
		t.Fatalf("text %v deleted %v", text, deleted)
	}
}

func TestDeleteMessageForEveryone(t *testing.T) {
	logs := logging.Capture(t)
	store, pool, sessionID := testStore(t)
	editor := &editFake{connected: true}
	if result := store.DeleteMessageForEveryone(t.Context(), sessionID, "absent-wa", editor); result.Deleted != nil || !isCode(result.Err, http.StatusNotFound, apperr.CodeMessageNotFound, "Message not found") || len(editor.revokes) != 0 {
		t.Fatal(result, editor.revokes)
	}
	if !strings.Contains(logs.String(), "Could not delete message absent-wa because it was not found") {
		t.Fatal(logs.String())
	}
	left := seedText(t, store, sessionID, "5511888000301@s.whatsapp.net", "dup-wa", "um", true)
	right := seedText(t, store, sessionID, "5511888000302@s.whatsapp.net", "dup-wa", "dois", true)
	if result := store.DeleteMessageForEveryone(t.Context(), sessionID, "dup-wa", editor); result.Deleted != nil || !isCode(result.Err, http.StatusConflict, apperr.CodeAmbiguousMessageID, "AMBIGUOUS_MESSAGE_ID: specify the conversation") || len(editor.revokes) != 0 {
		t.Fatal(result, editor.revokes)
	}
	if !strings.Contains(logs.String(), "Could not delete message dup-wa because it was not found") || strings.Contains(logs.String(), "@s.whatsapp.net") {
		t.Fatal(logs.String())
	}
	if _, deleted, _ := messageState(t, pool, left.ID); deleted {
		t.Fatal("left tombstoned")
	}
	if _, deleted, _ := messageState(t, pool, right.ID); deleted {
		t.Fatal("right tombstoned")
	}
	kept := seedText(t, store, sessionID, "5511888000303@s.whatsapp.net", "keep-wa", "fica", true)
	if result := store.DeleteMessageForEveryone(t.Context(), sessionID, "keep-wa", nil); result.Deleted != nil || result.Err == nil {
		t.Fatal(result)
	}
	failing := &editFake{revokeErr: errors.New("revoke-down")}
	if result := store.DeleteMessageForEveryone(t.Context(), sessionID, "keep-wa", failing); result.Deleted != nil || !errors.Is(result.Err, failing.revokeErr) || !isCode(result.Err, http.StatusBadGateway, apperr.CodeInternalServerError, "WhatsApp deletion could not be confirmed") {
		t.Fatal(result)
	}
	if text, deleted, _ := messageState(t, pool, kept.ID); deleted || text == nil || *text != "fica" {
		t.Fatalf("text %v deleted %v", text, deleted)
	}
	if !strings.Contains(logs.String(), "Could not delete message keep-wa because it was not found") {
		t.Fatal(logs.String())
	}
	other := seedText(t, store, sessionID, "5511888000304@s.whatsapp.net", "other-wa", "deles", false)
	otherEditor := &editFake{}
	result := store.DeleteMessageForEveryone(t.Context(), sessionID, "other-wa", otherEditor)
	if result.Err != nil || result.Deleted == nil || result.Deleted.MessageID != "other-wa" || len(otherEditor.revokes) != 1 || otherEditor.revokes[0].FromMe || otherEditor.revokes[0].ID != "other-wa" {
		t.Fatal(result, otherEditor.revokes)
	}
	if _, deleted, _ := messageState(t, pool, other.ID); !deleted {
		t.Fatal("other not tombstoned")
	}
	stale := seedText(t, store, sessionID, "5511888000305@s.whatsapp.net", "stale-wa", "ainda", true)
	if _, err := pool.Exec(t.Context(), `ALTER TABLE wa_messages ADD CONSTRAINT refuse_tombstone CHECK (deleted_at IS NULL) NOT VALID`); err != nil {
		t.Fatal(err)
	}
	result = store.DeleteMessageForEveryone(t.Context(), sessionID, "stale-wa", &editFake{})
	if result.Err != nil || result.Deleted == nil || result.Deleted.MessageID != "stale-wa" {
		t.Fatal(result)
	}
	if text, deleted, _ := messageState(t, pool, stale.ID); deleted || text == nil || *text != "ainda" {
		t.Fatalf("text %v deleted %v", text, deleted)
	}
	if !strings.Contains(logs.String(), "chat row was not updated") || strings.Contains(logs.String(), "5511888000305") || strings.Contains(logs.String(), "ainda") {
		t.Fatal(logs.String())
	}
	if _, err := pool.Exec(t.Context(), `ALTER TABLE wa_messages DROP CONSTRAINT refuse_tombstone`); err != nil {
		t.Fatal(err)
	}
	okEditor := &editFake{}
	mine := seedText(t, store, sessionID, "5511888000306@s.whatsapp.net", "mine-wa", "meu", true)
	result = store.DeleteMessageForEveryone(t.Context(), sessionID, "mine-wa", okEditor)
	if result.Err != nil || result.Deleted == nil || result.Deleted.MessageID != "mine-wa" || len(okEditor.revokes) != 1 || !okEditor.revokes[0].FromMe || okEditor.revokes[0].RemoteJID != "5511888000306@s.whatsapp.net" {
		t.Fatal(result, okEditor.revokes)
	}
	text, deleted, _ := messageState(t, pool, mine.ID)
	if !deleted || text != nil {
		t.Fatalf("text %v deleted %v", text, deleted)
	}
}

func TestDeleteOutlivesTheRequest(t *testing.T) {
	store, pool, sessionID := testStore(t)
	for name, remove := range map[string]func(context.Context, *Ref, MessageEditor) error{
		"chat": func(ctx context.Context, ref *Ref, editor MessageEditor) error {
			dto, err := store.DeleteChatMessage(ctx, sessionID, ref.ConversationID, ref.ID, editor)
			if err == nil && dto.DeletedAt == nil {
				return errors.New("the answer has no deletion")
			}
			return err
		},
		"api": func(ctx context.Context, _ *Ref, editor MessageEditor) error {
			return store.DeleteMessageForEveryone(ctx, sessionID, "cut-off-api", editor).Err
		},
	} {
		t.Run(name, func(t *testing.T) {
			ref := seedText(t, store, sessionID, "5511888000401@s.whatsapp.net", "cut-off-"+name, "oi", true)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if err := remove(ctx, ref, &editFake{connected: true, onRevoke: cancel}); err != nil || ctx.Err() == nil {
				t.Fatal(err, ctx.Err())
			}
			if text, deleted, _ := messageState(t, pool, ref.ID); !deleted || text != nil {
				t.Fatalf("text %v deleted %v", text, deleted)
			}
		})
	}
}

type editCall struct {
	sessionID string
	key       normalize.Key
	text      string
	mentions  []string
}

type editFake struct {
	connected bool
	editErr   error
	revokeErr error
	edits     []editCall
	revokes   []normalize.Key
	onEdit    func()
	onRevoke  func()
	reactions []reactCall
	reactErr  error
	reactedAt time.Time
}

type reactCall struct {
	key   normalize.Key
	emoji string
}

func (f *editFake) React(_ context.Context, _ string, key normalize.Key, emoji string) (time.Time, error) {
	f.reactions = append(f.reactions, reactCall{key: key, emoji: emoji})
	return f.reactedAt, f.reactErr
}

func (f *editFake) Connected(string) bool { return f != nil && f.connected }

func (f *editFake) EditText(_ context.Context, sessionID string, key normalize.Key, text string, mentions []string) (*waE2E.Message, error) {
	f.edits = append(f.edits, editCall{sessionID: sessionID, key: key, text: text, mentions: mentions})
	if f.onEdit != nil {
		f.onEdit()
	}
	return nil, f.editErr
}

func (f *editFake) Revoke(_ context.Context, _ string, key normalize.Key) (*normalize.Envelope, error) {
	f.revokes = append(f.revokes, key)
	if f.onRevoke != nil {
		f.onRevoke()
	}
	return nil, f.revokeErr
}

func seedText(t *testing.T, store *Store, sessionID, jid, waID, text string, fromMe bool) *Ref {
	t.Helper()
	ref, err := store.StoreMessage(t.Context(), sessionID, textEnv(jid, waID, text, fromMe, 1700000000, ""), events.SourceLive, "", "")
	if err != nil || ref == nil {
		t.Fatal(err, ref)
	}
	return ref
}

func messageState(t *testing.T, pool *pgxpool.Pool, id string) (*string, bool, bool) {
	t.Helper()
	var text *string
	var deleted, edited bool
	if err := pool.QueryRow(t.Context(), `SELECT text, deleted_at IS NOT NULL, edited_at IS NOT NULL FROM wa_messages WHERE id = $1`, id).Scan(&text, &deleted, &edited); err != nil {
		t.Fatal(err)
	}
	return text, deleted, edited
}

func isCode(err error, status int, code apperr.Code, message string) bool {
	var app *apperr.Error
	return errors.As(err, &app) && app.Status == status && app.Code == code && app.Message == message
}
