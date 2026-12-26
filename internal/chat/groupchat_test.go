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
	if err != nil || links.Count != 1 || links.Data[0].Conversation.DisplayName != teamJID {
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
