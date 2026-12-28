package chat

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"github.com/google/go-cmp/cmp"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

func TestStoreMessageAd(t *testing.T) {
	store, _, sessionID := testStore(t)
	env := textEnv(phoneJID, "ad", "", false, 1700000000, "Ada")
	env.Info.Message = &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
		Text: proto.String("Is it available?"),
		ContextInfo: &waE2E.ContextInfo{ExternalAdReply: &waE2E.ContextInfo_ExternalAdReplyInfo{
			SourceType: proto.String("ad"), SourceID: proto.String("1202"), Title: proto.String("Apart\x00ment"),
		}},
	}}
	for _, message := range []*normalize.Envelope{env, textEnv(phoneJID, "plain", "Hello", false, 1700000001, "Ada")} {
		if _, err := store.StoreMessage(t.Context(), sessionID, message, events.SourceLive, "", ""); err != nil {
			t.Fatal(err)
		}
	}
	read := func(id string) MessageDTO {
		t.Helper()
		message, err := store.GetAPIMessage(t.Context(), sessionID, id, APIMessageFilters{JID: phoneJID})
		if err != nil {
			t.Fatal(err)
		}
		return message
	}
	update := func(change MessageUpdate) {
		t.Helper()
		if err := store.UpdateMessage(t.Context(), sessionID, normalize.Key{RemoteJID: phoneJID, ID: "ad"}, change, ""); err != nil {
			t.Fatal(err)
		}
	}

	want := &normalize.Ad{SourceType: proto.String("ad"), SourceID: proto.String("1202"), Title: proto.String("Apart\uFFFDment")}
	if diff := cmp.Diff(want, read("ad").Ad); diff != "" {
		t.Fatal(diff)
	}
	plain, err := json.Marshal(read("plain"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(plain), `"ad"`) {
		t.Fatalf("a message without an ad has the field: %s", plain)
	}

	update(MessageUpdate{Message: &waE2E.Message{Conversation: proto.String("Is it still available?")}})
	edited := read("ad")
	if *edited.Text != "Is it still available?" {
		t.Fatal(*edited.Text)
	}
	if diff := cmp.Diff(want, edited.Ad); diff != "" {
		t.Fatalf("after an edit: %s", diff)
	}

	update(MessageUpdate{Message: &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
		Text: proto.String("And this one?"),
		ContextInfo: &waE2E.ContextInfo{ExternalAdReply: &waE2E.ContextInfo_ExternalAdReplyInfo{
			SourceType: proto.String("ad"), SourceID: proto.String("1203"),
		}},
	}}})
	if diff := cmp.Diff(&normalize.Ad{SourceType: proto.String("ad"), SourceID: proto.String("1203")}, read("ad").Ad); diff != "" {
		t.Fatalf("after an edit with its own ad: %s", diff)
	}

	update(MessageUpdate{Deleted: true})
	if deleted := read("ad"); deleted.DeletedAt == nil || deleted.Ad != nil {
		t.Fatalf("after a deletion: %+v", deleted.Ad)
	}
}
