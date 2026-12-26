package chat

import (
	"encoding/base64"
	"fmt"
	"testing"

	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"google.golang.org/protobuf/proto"
)

const (
	badText   = "a\x00b\xffc\\u0000"     // a NUL, a byte that is not UTF-8, and a written escape
	cleanText = "a\uFFFDb\uFFFDc\\u0000" // what is stored for it
)

// Each place where a message has text from WhatsApp. PostgreSQL refuses the whole row for one bad character in it.
func TestStoreMessageUnstorableText(t *testing.T) {
	bad := proto.String(badText)
	key := []byte{0, 1, 0xff}
	quoted := &waE2E.ContextInfo{
		StanzaID: proto.String("q"), Participant: proto.String(phoneJID), MentionedJID: []string{badText},
		QuotedMessage: &waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{Caption: bad, FileName: bad, Mimetype: bad}},
	}
	tests := map[string]struct {
		message *waE2E.Message
		text    *string
		content map[string]string // the wanted value of a path in content
	}{
		"text": {&waE2E.Message{Conversation: bad}, proto.String(cleanText), map[string]string{"{text}": cleanText, "{sender,name}": cleanText}},
		"reply": {
			&waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("ok"), ContextInfo: quoted}}, proto.String("ok"),
			map[string]string{"{replyTo,text}": cleanText, "{replyTo,id}": "q", "{replyTo,media,fileName}": cleanText, "{mentions,0}": cleanText},
		},
		"link preview": {
			&waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
				Text: proto.String("https://example.com"), MatchedText: proto.String("https://example.com"), Title: bad, Description: bad,
			}}, proto.String("https://example.com"), map[string]string{"{linkPreview,title}": cleanText},
		},
		"image": {&waE2E.Message{ImageMessage: &waE2E.ImageMessage{Caption: bad, Mimetype: bad, MediaKey: key, FileSHA256: key}}, proto.String(cleanText), nil},
		"document": {
			&waE2E.Message{DocumentMessage: &waE2E.DocumentMessage{FileName: bad, Mimetype: bad, MediaKey: key}}, nil,
			map[string]string{"{media,fileName}": cleanText},
		},
		"location": {&waE2E.Message{LocationMessage: &waE2E.LocationMessage{Name: bad, Address: bad}}, nil, map[string]string{"{location,address}": cleanText}},
		"contact":  {&waE2E.Message{ContactMessage: &waE2E.ContactMessage{DisplayName: bad, Vcard: proto.String("BEGIN:VCARD\nFN:" + badText + "\nEND:VCARD")}}, nil, nil},
		"list": {
			&waE2E.Message{ListMessage: &waE2E.ListMessage{Title: bad, ButtonText: bad, Sections: []*waE2E.ListMessage_Section{{
				Title: bad, Rows: []*waE2E.ListMessage_Row{{Title: bad, Description: bad, RowID: bad}},
			}}}}, nil, map[string]string{"{interactive,list,buttonText}": cleanText},
		},
	}
	for name, tt := range tests {
		for _, source := range []events.Source{events.SourceLive, events.SourceHistory} {
			t.Run(name+" "+string(source), func(t *testing.T) {
				store, pool, sessionID := testStore(t)
				env := textEnv(phoneJID, "m1", "", false, 1700000000, badText)
				env.Info.Message = tt.message
				before := proto.Clone(env.Info)
				ref, err := store.StoreMessage(t.Context(), sessionID, env, source, "", "")
				if err != nil || ref == nil {
					t.Fatal(ref, err)
				}
				if !proto.Equal(env.Info, before) {
					t.Error("the caller's message was changed")
				}
				var text, sender *string
				if err := pool.QueryRow(t.Context(), `SELECT text, sender_name FROM wa_messages WHERE id = $1`, ref.ID).Scan(&text, &sender); err != nil {
					t.Fatal(err)
				}
				if tt.text != nil && (text == nil || *text != *tt.text) || deref(sender) != cleanText {
					t.Errorf("text %q, sender %q", deref(text), deref(sender))
				}
				for path, want := range tt.content {
					if got := contentAt(t, pool, ref.ID, path); got != want {
						t.Errorf("content %s = %q, want %q", path, got, want)
					}
				}
				if got := column(t, pool, `SELECT push_name FROM wa_contacts WHERE session_id = $1`, sessionID); got != cleanText {
					t.Errorf("push name %q", got)
				}
				if name == "image" || name == "document" {
					var mime, file *string
					if err := pool.QueryRow(t.Context(), `SELECT mime_type, file_name FROM wa_message_media WHERE message_id = $1`, ref.ID).Scan(&mime, &file); err != nil {
						t.Fatal(err)
					}
					if deref(mime) != cleanText || name == "document" && deref(file) != cleanText {
						t.Errorf("mime %q, file name %q", deref(mime), deref(file))
					}
				}
				// Downloads, quotes and retries read the original.
				found, err := store.FindRawMessage(t.Context(), sessionID, "m1", phoneJID)
				if err != nil || found == nil || !proto.Equal(found.Envelope.Info, before) {
					t.Errorf("raw content is not the original: %+v, %v", found, err)
				}
				again, err := store.StoreMessage(t.Context(), sessionID, env, source, "", "")
				if err != nil || again == nil || again.ID != ref.ID {
					t.Errorf("stored again as %+v, %v", again, err)
				}
			})
		}
	}
}

func TestUpdateUnstorableText(t *testing.T) {
	store, pool, sessionID := testStore(t)
	storeOne := func(env *normalize.Envelope) *Ref {
		t.Helper()
		ref, err := store.StoreMessage(t.Context(), sessionID, env, events.SourceLive, "", "")
		if err != nil {
			t.Fatal(err)
		}
		return ref
	}
	ref := storeOne(textEnv(phoneJID, "m1", "oi", false, 1700000000, "Ada"))

	reaction := textEnv(phoneJID, "r1", "", false, 1700000001, "")
	reaction.Info.Message = &waE2E.Message{ReactionMessage: &waE2E.ReactionMessage{
		Key: &waCommon.MessageKey{ID: proto.String("m1"), Participant: proto.String(badText)}, Text: proto.String("\x00\xff"),
	}}
	storeOne(reaction)
	if got := contentAt(t, pool, ref.ID, "{reactions,0,emoji}"); got != "\uFFFD\uFFFD" {
		t.Errorf("reaction %q", got)
	}

	// The sender of the edit writes the key in it too.
	edit := textEnv(phoneJID, "e1", "", false, 1700000002, "")
	edited := &waE2E.Message{Conversation: proto.String(badText)}
	edit.Info.Message = &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
		Key:  &waCommon.MessageKey{ID: proto.String("m1"), Participant: proto.String(badText)},
		Type: waE2E.ProtocolMessage_MESSAGE_EDIT.Enum(), EditedMessage: edited,
	}}
	storeOne(edit)
	if text, content := column(t, pool, `SELECT text FROM wa_messages WHERE id = $1`, ref.ID), contentAt(t, pool, ref.ID, "{text}"); text != cleanText || content != cleanText {
		t.Errorf("edited text %q, content %q", text, content)
	}
	found, err := store.FindRawMessage(t.Context(), sessionID, "m1", phoneJID)
	if err != nil || !proto.Equal(found.Envelope.Info.Message, edited) {
		t.Errorf("raw content of the edit: %+v, %v", found, err)
	}

	// A vote names an option by the hash of the name that WhatsApp sent.
	poll := textEnv(phoneJID, "p1", "", false, 1700000003, "")
	poll.Info.Message = &waE2E.Message{PollCreationMessage: &waE2E.PollCreationMessage{
		Name: proto.String(badText), Options: []*waE2E.PollCreationMessage_Option{{OptionName: proto.String(badText)}, {OptionName: proto.String(cleanText)}},
	}}
	pollRef := storeOne(poll)
	vote := func(voter string) *waWeb.PollUpdate {
		return &waWeb.PollUpdate{
			PollUpdateMessageKey: &waCommon.MessageKey{RemoteJID: proto.String(phoneJID), Participant: proto.String(voter)},
			Vote:                 &waE2E.PollVoteMessage{SelectedOptions: [][]byte{hashOption(badText)}}, SenderTimestampMS: proto.Int64(1700000004000),
		}
	}
	err = store.UpdateMessage(t.Context(), sessionID, poll.Key(), MessageUpdate{PollUpdates: []*waWeb.PollUpdate{vote(phoneJID), vote("1\x00@lid"), vote("1\xff@lid")}}, "")
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		"{poll,name}": cleanText, "{poll,options,0,name}": cleanText, "{poll,options,0,hash}": base64.StdEncoding.EncodeToString(hashOption(badText)),
		"{poll,options,0,votes}": "1", "{poll,options,1,votes}": "0", "{poll,votes,0,voterId}": phoneJID, "{poll,votes,1}": "",
	} {
		if got := contentAt(t, pool, pollRef.ID, path); got != want {
			t.Errorf("%s = %q, want %q", path, got, want)
		}
	}

	revoke := normalize.Key{RemoteJID: phoneJID, ID: "m1", Participant: badText}
	if err := store.UpdateMessage(t.Context(), sessionID, revoke, MessageUpdate{Deleted: true}, ""); err != nil {
		t.Fatal(err)
	}
	if count(t, pool, `SELECT count(*) FROM wa_messages WHERE id = $1 AND deleted_at IS NOT NULL`, ref.ID) != 1 {
		t.Error("the message was not deleted")
	}
}

func TestStoreContactsUnstorableName(t *testing.T) {
	store, pool, sessionID := testStore(t)
	name, push := badText, "\x00"
	for range 2 {
		saved, err := store.StoreContacts(t.Context(), sessionID, []ContactInput{{ID: phoneJID, Name: &name, Notify: &push, LID: badText}})
		if err != nil || saved.Processed != 1 {
			t.Fatal(saved, err)
		}
	}
	const other = "5511888000002@s.whatsapp.net"
	chats, err := store.StoreChatSummaries(t.Context(), sessionID, []ChatSummary{{ID: other, Name: badText}})
	if err != nil || chats.Processed != 1 {
		t.Fatal(chats, err)
	}
	const query = `SELECT count(*) FROM wa_contacts WHERE session_id = $1 AND jid = $2 AND name = $3 AND coalesce(push_name, '') = $4 AND revision = 1`
	if count(t, pool, query, sessionID, phoneJID, cleanText, "\uFFFD") != 1 || count(t, pool, query, sessionID, other, cleanText, "") != 1 {
		t.Error("a name is missing, or the same name counted as a change")
	}
	if name != badText || push != "\x00" {
		t.Error("the caller's name was changed")
	}
}

// An ID is refused and not cleaned: a cleaned one could be the ID of another message or person, and a later receipt
// would not find it.
func TestUnstorableIdentifiers(t *testing.T) {
	store, pool, sessionID := testStore(t)
	valid := textEnv(phoneJID, "A\uFFFD", "oi", false, 1700000000, "Ada")
	if _, err := store.StoreMessage(t.Context(), sessionID, valid, events.SourceLive, "", ""); err != nil {
		t.Fatal(err)
	}
	const group = "120363000000000001@g.us"
	for name, change := range map[string]func(env *normalize.Envelope){
		"id with NUL":          func(env *normalize.Envelope) { env.Info.Key.ID = proto.String("A\x00") },
		"id that is not UTF-8": func(env *normalize.Envelope) { env.Info.Key.ID = proto.String("A\xff") },
		"chat with NUL":        func(env *normalize.Envelope) { env.Info.Key.RemoteJID = proto.String("55\x00@s.whatsapp.net") },
		"chat not UTF-8":       func(env *normalize.Envelope) { env.Info.Key.RemoteJID = proto.String("55\xff@g.us") },
		"sender with NUL": func(env *normalize.Envelope) {
			env.Info.Key.RemoteJID, env.Info.Key.Participant = proto.String(group), proto.String("1\x00@lid")
		},
		"own sender not UTF-8": func(env *normalize.Envelope) {
			env.Info.Key.FromMe, env.Info.Key.Participant = proto.Bool(true), proto.String("1\xff@lid")
		},
	} {
		env := textEnv(phoneJID, "new", "x", false, 1700000001, "Ada")
		change(env)
		for _, source := range []events.Source{events.SourceLive, events.SourceHistory} {
			if ref, err := store.StoreMessage(t.Context(), sessionID, env, source, phoneJID, ""); err == nil || ref != nil {
				t.Errorf("%s: stored as %+v", name, ref)
			}
		}
	}
	for _, id := range []string{"55\x00@s.whatsapp.net", "1\xff@lid"} {
		if saved, err := store.StoreContacts(t.Context(), sessionID, []ContactInput{{ID: id}}); err == nil {
			t.Errorf("contact %q: %+v", id, saved)
		}
	}
	// A key with such an ID names no stored message.
	for _, id := range []string{"A\x00", "A\xff"} {
		key := normalize.Key{RemoteJID: phoneJID, ID: id}
		if err := store.UpdateMessage(t.Context(), sessionID, key, MessageUpdate{Deleted: true}, ""); err != nil {
			t.Error(err)
		}
		if err := store.StoreReaction(t.Context(), sessionID, key, Reaction{SenderJID: phoneJID, Emoji: "x"}); err != nil {
			t.Error(err)
		}
	}
	if err := store.StoreReaction(t.Context(), sessionID, valid.Key(), Reaction{SenderJID: "1\x00@lid", Emoji: "x"}); err == nil {
		t.Error("a reaction was stored for a sender that cannot be stored")
	}
	const untouched = `SELECT count(*) FROM wa_messages WHERE session_id = $1 AND message_id = $2 AND revision = 1 AND deleted_at IS NULL`
	if count(t, pool, untouched, sessionID, valid.Key().ID) != 1 || count(t, pool, `SELECT count(*) FROM wa_messages WHERE session_id = $1`, sessionID) != 1 ||
		count(t, pool, `SELECT count(*) FROM wa_contacts WHERE session_id = $1`, sessionID) != 1 {
		t.Error("something else was stored or changed")
	}

	reply := textEnv(phoneJID, "reply", "", false, 1700000002, "Ada")
	reply.Info.Message = &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{Text: proto.String("x"), ContextInfo: &waE2E.ContextInfo{
		StanzaID: proto.String("A\x00"), QuotedMessage: &waE2E.Message{Conversation: proto.String("quoted")},
	}}}
	reply.Info.Reactions = []*waWeb.Reaction{
		{Key: &waCommon.MessageKey{Participant: proto.String("1\x00@lid")}, Text: proto.String("x")},
		{Key: &waCommon.MessageKey{Participant: proto.String("1\xff@lid")}, Text: proto.String("x")},
		{Key: &waCommon.MessageKey{Participant: proto.String(lidJID)}, Text: proto.String("y")},
	}
	ref, err := store.StoreMessage(t.Context(), sessionID, reply, events.SourceHistory, "", "")
	if err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		"{replyTo,id}": "", "{replyTo,text}": "quoted", "{reactions,0,senderJid}": lidJID, "{reactions,1}": "", "{reactionVersions}": `{"1001@lid": null}`,
	} {
		if got := contentAt(t, pool, ref.ID, path); got != want {
			t.Errorf("%s = %q, want %q", path, got, want)
		}
	}
}

// The other JIDs of a message only help to find its contact, so a bad one does not cost the message.
func TestStoreMessageUnstorableHints(t *testing.T) {
	store, pool, sessionID := testStore(t)
	for i, bad := range []string{"1\x00@lid", "1\xff@lid"} {
		env := textEnv(phoneJID, fmt.Sprintf("m%d", i), "oi", false, 1700000000, "Ada")
		env.RemoteJIDAlt, env.ParticipantAlt, env.AddressingMode = bad, bad, "\x00\xff"
		for _, source := range []events.Source{events.SourceLive, events.SourceHistory} {
			if ref, err := store.StoreMessage(t.Context(), sessionID, env, source, phoneJID, ""); err != nil || ref == nil {
				t.Fatalf("%q: %+v, %v", bad, ref, err)
			}
		}
		if env.RemoteJIDAlt != bad || env.ParticipantAlt != bad {
			t.Error("the caller's envelope was changed")
		}
		found, err := store.FindRawMessage(t.Context(), sessionID, env.Key().ID, phoneJID)
		if err != nil || found == nil || !proto.Equal(found.Envelope.Info, env.Info) || found.Envelope.RemoteJIDAlt+found.Envelope.ParticipantAlt+found.Envelope.AddressingMode != "" {
			t.Errorf("raw content: %+v, %v", found, err)
		}
	}
	if got := column(t, pool, `SELECT string_agg(concat_ws(' ', jid, lid), ',') FROM wa_contacts WHERE session_id = $1`, sessionID); got != phoneJID {
		t.Errorf("contacts %q", got)
	}
}

func contentAt(t *testing.T, pool *pgxpool.Pool, id, path string) string {
	t.Helper()
	return column(t, pool, `SELECT content #>> $2::text[] FROM wa_messages WHERE id = $1`, id, path)
}

// column returns one text value, or "" for NULL.
func column(t *testing.T, pool *pgxpool.Pool, query string, args ...any) string {
	t.Helper()
	var value *string
	if err := pool.QueryRow(t.Context(), query, args...).Scan(&value); err != nil {
		t.Fatal(err)
	}
	return deref(value)
}
