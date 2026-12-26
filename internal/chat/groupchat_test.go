package chat

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"google.golang.org/protobuf/proto"
)

const teamJID = "120363000000000001@g.us"

func groupEnv(group, id, text, participant, push string, unix uint64) *normalize.Envelope {
	env := textEnv(group, id, text, false, unix, push)
	env.Info.Key.Participant = proto.String(participant)
	return env
}

func TestGroupChat(t *testing.T) {
	store, pool, sessionID := testStore(t)
	changes := collect(t, sessionID)
	const secret = "test-secret"
	save := func(env *normalize.Envelope) *Ref {
		t.Helper()
		ref, err := store.StoreMessage(t.Context(), sessionID, env, events.SourceLive, "", "")
		if err != nil || ref == nil {
			t.Fatal(err, ref)
		}
		return ref
	}
	save(textEnv(phoneJID, "p1", "private", false, 1700000000, "Ada"))
	first := save(groupEnv(teamJID, "g1", "https://example.com/a", "1001@lid", "Bia", 1700000001))
	second := save(groupEnv(teamJID, "g2", "bye", phoneJID, "Ada", 1700000002))
	save(textEnv("1700000000@broadcast", "b1", "list", false, 1700000003, "Ada"))
	save(textEnv("120363000000000009@newsletter", "n1", "channel", false, 1700000004, "Ada"))
	id := first.ConversationID

	if got := changes(); !slices.Contains(got, events.ChatChange{SessionID: sessionID, ConversationID: id, MessageID: first.ID, Source: events.SourceLive}) || len(got) != 3 {
		t.Fatalf("changes %+v", got)
	}
	list, err := store.ListConversations(t.Context(), sessionID, secret, ConversationQuery{Limit: 50})
	if err != nil || len(list.Data) != 2 {
		t.Fatal(err, idsOf(list.Data))
	}
	group := list.Data[0]
	if group.ID != id || !group.IsGroup || group.JID != teamJID || group.DisplayName != teamJID || group.UnreadCount != 2 || group.Contact != nil {
		t.Fatalf("group %+v", group)
	}
	if group.LastMessage == nil || group.LastMessage.Sender.Name == nil || *group.LastMessage.Sender.Name != "Ada" {
		t.Fatalf("last message %+v", group.LastMessage)
	}

	history, err := store.ListMessages(t.Context(), sessionID, id, secret, MessageQuery{Limit: 10})
	if err != nil || !slices.Equal(idsOfMessages(history.Data), []string{first.ID, second.ID}) {
		t.Fatal(err, idsOfMessages(history.Data))
	}
	if sender := history.Data[0].Sender; sender.JID == nil || *sender.JID != "1001@lid" || sender.Name == nil || *sender.Name != "Bia" {
		t.Fatalf("sender %+v", sender)
	}
	if _, err := store.GetMessage(t.Context(), sessionID, id, first.ID); err != nil {
		t.Fatal(err)
	}
	links, err := store.ListLibrary(t.Context(), sessionID, secret, LibraryQuery{Limit: 10, Kind: "link"})
	if err != nil || links.Count != 1 || links.Data[0].Conversation.DisplayName != teamJID || !links.Data[0].Conversation.IsGroup {
		t.Fatalf("library %+v %v", links, err)
	}

	if err := store.StoreGroupNames(t.Context(), sessionID, []GroupName{{JID: teamJID, Name: "Vendas"}}); err != nil {
		t.Fatal(err)
	}
	links, err = store.ListLibrary(t.Context(), sessionID, secret, LibraryQuery{Limit: 10, Kind: "link", ConversationID: id})
	if err != nil || links.Count != 1 || links.Data[0].Conversation.DisplayName != "Vendas" {
		t.Fatalf("library %+v %v", links, err)
	}
	found, err := store.ListConversations(t.Context(), sessionID, secret, ConversationQuery{Limit: 50, Q: "venda"})
	if err != nil || len(found.Data) != 1 || found.Data[0].DisplayName != "Vendas" {
		t.Fatal(err, found.Data)
	}
	snapshot, err := store.LoadChange(t.Context(), events.ChatChange{SessionID: sessionID, ConversationID: id, MessageID: first.ID})
	if err != nil || snapshot.Conversation == nil || snapshot.Conversation.DisplayName != "Vendas" || snapshot.Message == nil {
		t.Fatalf("snapshot %+v %v", snapshot, err)
	}

	if err := store.ReadConversation(t.Context(), sessionID, id, first.ID); err != nil {
		t.Fatal(err)
	}
	if unread, _ := readState(t, pool, id); unread != 1 {
		t.Fatalf("unread after the first message %d", unread)
	}
	if err := store.SetReadState(t.Context(), sessionID, id, true); err != nil {
		t.Fatal(err)
	}
	if unread, _ := readState(t, pool, id); unread != 0 {
		t.Fatalf("unread %d", unread)
	}

	before := len(changes())
	if err := store.DeleteChatMessages(t.Context(), sessionID, teamJID); err != nil {
		t.Fatal(err)
	}
	if got := changes()[before:]; len(got) != 2 {
		t.Fatalf("changes of a clear %+v", got)
	}
}

// ignoreGroups hides the groups that were stored before it was turned on, or that history brought.
func TestGroupChatIgnored(t *testing.T) {
	store, pool, sessionID := testStore(t)
	ref, err := store.StoreMessage(t.Context(), sessionID, groupEnv(teamJID, "g1", "oi", phoneJID, "Ada", 1700000000), events.SourceHistory, "", "")
	if err != nil || ref == nil {
		t.Fatal(err, ref)
	}
	if _, err := store.StoreMessage(t.Context(), sessionID, textEnv(phoneJID, "p1", "oi", false, 1700000001, "Ada"), events.SourceLive, "", ""); err != nil {
		t.Fatal(err)
	}
	listed := func() int {
		t.Helper()
		page, err := store.ListConversations(t.Context(), sessionID, "secret", ConversationQuery{Limit: 10})
		if err != nil {
			t.Fatal(err)
		}
		return len(page.Data)
	}
	if got := listed(); got != 2 {
		t.Fatalf("listed %d", got)
	}
	if _, err := pool.Exec(t.Context(), `
		INSERT INTO wa_configs (session_id, ignore_groups) VALUES ($1, true)
		ON CONFLICT (session_id) DO UPDATE SET ignore_groups = true`, sessionID); err != nil {
		t.Fatal(err)
	}
	if got := listed(); got != 1 {
		t.Fatalf("listed with ignoreGroups %d", got)
	}
	if _, err := store.GetConversation(t.Context(), sessionID, ref.ConversationID); !isNotFound(err, apperr.CodeConversationNotFound, "Conversation not found") {
		t.Fatal(err)
	}
}

func TestStoreGroupNames(t *testing.T) {
	store, pool, sessionID := testStore(t)
	ref, err := store.StoreMessage(t.Context(), sessionID, groupEnv(teamJID, "g1", "oi", phoneJID, "Ada", 1700000000), events.SourceLive, "", "")
	if err != nil || ref == nil {
		t.Fatal(err, ref)
	}
	changes := collect(t, sessionID)
	const unopened = "120363000000000002@g.us"
	names := []GroupName{
		{JID: teamJID, Name: "Ven\x00das"}, {JID: teamJID, Name: "again"}, {JID: unopened, Name: "Outro"},
		{JID: phoneJID, Name: "private"}, {JID: "120363000000000003@g.us"}, {JID: "\x00@g.us", Name: "bad"},
	}
	if err := store.StoreGroupNames(t.Context(), sessionID, names); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{teamJID: "Ven\ufffddas", unopened: "Outro"}
	stored, err := store.groupNames(t.Context(), sessionID, []string{teamJID, unopened, phoneJID, "120363000000000003@g.us"})
	if err != nil || len(stored) != 2 || stored[teamJID] != want[teamJID] || stored[unopened] != want[unopened] {
		t.Fatal(err, stored)
	}
	if got := changes(); len(got) != 1 || got[0].ConversationID != ref.ConversationID {
		t.Fatalf("changes %+v", got)
	}
	revision := conversationRevision(t, pool, ref.ConversationID)

	// The same names again, and an older name from history, change nothing.
	if err := store.StoreGroupNames(t.Context(), sessionID, names[:3]); err != nil {
		t.Fatal(err)
	}
	if _, err := store.StoreChatSummaries(t.Context(), sessionID, []ChatSummary{{ID: teamJID, Name: "Old"}, {ID: "120363000000000004@g.us", Name: "Left"}, {ID: "120363000000000005@g.us"}}); err != nil {
		t.Fatal(err)
	}
	if got := conversationRevision(t, pool, ref.ConversationID); got != revision || len(changes()) != 1 {
		t.Fatalf("revision %d, want %d; changes %+v", got, revision, changes())
	}
	if count(t, pool, `SELECT count(*) FROM wa_groups WHERE session_id = $1`, sessionID) != 3 {
		t.Fatal("history did not name the group it brought")
	}
	if count(t, pool, `SELECT count(*) FROM wa_conversations WHERE session_id = $1`, sessionID) != 1 {
		t.Fatal("a name created a conversation")
	}

	// Another session keeps its own names, and deleting the conversation keeps this one.
	other := fixtures.Session(t, pool, fixtures.SessionOpts{})
	if got, err := store.groupNames(t.Context(), other.ID, []string{teamJID}); err != nil || len(got) != 0 {
		t.Fatal(err, got)
	}
	if err := store.StoreGroupNames(t.Context(), "missing", names[:1]); err == nil {
		t.Fatal("a name was stored for a session that does not exist")
	}
	if err := errors.Join(store.StoreGroupNames(t.Context(), sessionID, nil), store.StoreGroupNames(t.Context(), sessionID, []GroupName{{JID: teamJID, Name: "Novo"}})); err != nil {
		t.Fatal(err)
	}
	if got, err := store.GetConversation(t.Context(), sessionID, ref.ConversationID); err != nil || got.DisplayName != "Novo" {
		t.Fatal(err, got.DisplayName)
	}
}

func TestSendToGroupWithMentions(t *testing.T) {
	store, _, sessionID := testStore(t)
	fake := &sendFake{connected: true, store: store}
	ref, err := store.StoreMessage(t.Context(), sessionID, groupEnv(teamJID, "g1", "oi", "1001@lid", "Bia", 1700000001), events.SourceLive, "", "")
	if err != nil || ref == nil {
		t.Fatal(err, ref)
	}
	in := SendTextInput{Text: "oi @1001", Mentions: []string{"1001@lid", "5511988887777"}, ClientRequestID: sendClientID}
	if _, err := store.SendChatText(t.Context(), sessionID, ref.ConversationID, in, fake); err != nil {
		t.Fatal(err)
	}
	want := []string{"1001@lid", "5511988887777@s.whatsapp.net"}
	if got := fake.reqs[0]; got.To.String() != teamJID || !slices.Equal(got.Content.GetExtendedTextMessage().GetContextInfo().GetMentionedJID(), want) {
		t.Fatalf("text %+v", got)
	}
	photo := SendMediaInput{Kind: "image", File: png1x1, Caption: "@1001", Mentions: []string{"1001@lid"}, ClientRequestID: sendClientID}
	if _, err := store.SendChatMedia(t.Context(), sessionID, ref.ConversationID, photo, fake, 8<<20, 8); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(fake.media[0].Mentions, []string{"1001@lid"}) {
		t.Fatalf("media %+v", fake.media[0])
	}
	in.Mentions = nil
	if _, err := store.SendChatText(t.Context(), sessionID, ref.ConversationID, in, fake); err != nil {
		t.Fatal(err)
	}
	if got := fake.reqs[2].Content.GetExtendedTextMessage(); got.ContextInfo != nil {
		t.Fatalf("without mentions %+v", got)
	}
	tooMany := make([]any, 101)
	for i := range tooMany {
		tooMany[i] = "1001@lid"
	}
	if _, err := ParseSendText(map[string]any{"text": "oi", "mentions": tooMany, "clientRequestId": sendClientID}); err == nil {
		t.Fatal("accepted 101 mentions")
	}
	if _, err := ParseSendMedia(map[string]string{"kind": "image", "clientRequestId": sendClientID}, []string{strings.Repeat("1", 129)}, "a.png", []byte{1}, true); err == nil {
		t.Fatal("accepted a long mention")
	}
}

// Any member can send an edit or a deletion that names somebody else's message, and the key in it is theirs to choose.
func TestOnlyAuthorsAndAdminsChangeGroupMessages(t *testing.T) {
	store, pool, sessionID := testStore(t)
	const anaPhone = "5511888000009@s.whatsapp.net"
	save := func(env *normalize.Envelope, source events.Source) {
		t.Helper()
		if _, err := store.StoreMessage(t.Context(), sessionID, env, source, "", ""); err != nil {
			t.Fatal(err)
		}
	}
	change := func(chat, sender, id string, kind waE2E.ProtocolMessage_Type) *normalize.Envelope {
		env := groupEnv(chat, "change", "", sender, "", 1700000010)
		env.Info.Message = &waE2E.Message{ProtocolMessage: &waE2E.ProtocolMessage{
			Key:  &waCommon.MessageKey{RemoteJID: proto.String(teamJID), ID: proto.String(id), FromMe: proto.Bool(true), Participant: proto.String("1001@lid")},
			Type: &kind, EditedMessage: &waE2E.Message{Conversation: proto.String("forged")},
		}}
		return env
	}
	text := func(id string) string {
		t.Helper()
		var text *string
		if err := pool.QueryRow(t.Context(), `SELECT text FROM wa_messages WHERE message_id = $1`, id).Scan(&text); err != nil {
			t.Fatal(err)
		}
		return deref(text)
	}
	const edit, revoke = waE2E.ProtocolMessage_MESSAGE_EDIT, waE2E.ProtocolMessage_REVOKE
	save(textEnv(teamJID, "own", "mine", true, 1700000000, ""), events.SourceLive)
	save(groupEnv(teamJID, "ana", "hers", "1001@lid", "Ana", 1700000001), events.SourceLive)

	for _, kind := range []waE2E.ProtocolMessage_Type{edit, revoke} {
		save(change(teamJID, "1002@lid", "own", kind), events.SourceLive)
		save(change(teamJID, "1002@lid", "ana", kind), events.SourceLive)
		// The author too, but from another chat.
		save(change("120363000000000002@g.us", "1001@lid", "ana", kind), events.SourceLive)
	}
	private := change(phoneJID, "", "own", revoke)
	private.Info.Key.Participant = nil
	save(private, events.SourceLive)
	if text("own") != "mine" || text("ana") != "hers" {
		t.Fatalf("changed by another member: %q %q", text("own"), text("ana"))
	}

	// A chat with a bot is no private chat for the store, but only the bot writes in it.
	const bot = "867051314767696@bot"
	save(textEnv(bot, "answer", "Hel", false, 1700000002, ""), events.SourceLive)
	answer := change(bot, "", "answer", edit)
	answer.Info.Key.Participant = nil
	save(answer, events.SourceLive)
	if text("answer") != "forged" {
		t.Fatal("not edited by the bot")
	}

	// An admin deletes the messages of others, but does not edit them.
	byAdmin := change(teamJID, "1002@lid", "own", edit)
	byAdmin.ByGroupAdmin = true
	save(byAdmin, events.SourceLive)
	if text("own") != "mine" {
		t.Fatal("edited by an admin")
	}
	byAdmin = change(teamJID, "1002@lid", "own", revoke)
	byAdmin.ByGroupAdmin = true
	save(byAdmin, events.SourceLive)
	if text("own") != "" {
		t.Fatal("not deleted by an admin")
	}

	// The author can use the phone number after the LID.
	byPhone := change(teamJID, anaPhone, "ana", edit)
	byPhone.ParticipantAlt = "1001@lid"
	save(byPhone, events.SourceLive)
	if text("ana") != "forged" {
		t.Fatal("not edited by the author")
	}
	save(change(teamJID, "1001@lid", "ana", revoke), events.SourceLive)
	if text("ana") != "" {
		t.Fatal("not deleted by the author")
	}
}

// The phone writes the author of a group message beside its key.
func TestGroupHistoryAuthor(t *testing.T) {
	store, _, sessionID := testStore(t)
	env := textEnv(teamJID, "h1", "oi", false, 1700000000, "")
	env.Info.Participant = proto.String("1001@lid")
	ref, err := store.StoreMessage(t.Context(), sessionID, env, events.SourceHistory, "", "")
	if err != nil || ref == nil {
		t.Fatal(err, ref)
	}
	saved, err := store.GetMessage(t.Context(), sessionID, ref.ConversationID, ref.ID)
	if err != nil || deref(saved.Sender.JID) != "1001@lid" {
		t.Fatalf("sender %+v %v", saved.Sender, err)
	}
	notice := textEnv(teamJID, "h2", "", false, 1700000001, "")
	notice.Info.Message = nil
	notice.Info.MessageStubType = waWeb.WebMessageInfo_GROUP_PARTICIPANT_LEAVE.Enum()
	if ref, err := store.StoreMessage(t.Context(), sessionID, notice, events.SourceHistory, "", ""); err != nil || ref != nil {
		t.Fatalf("stored the notice %+v %v", ref, err)
	}
}
