package app

import (
	"slices"
	"testing"
	"time"

	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

// A document in a group comes after an event with the same ID that has only the key of the sender (#105).
func TestGroupDocumentAfterSenderKey(t *testing.T) {
	cli, _, pool := storingEngine(t)
	group, ada := types.NewJID("120363000000000001", types.GroupServer), types.NewJID("5511888000001", types.DefaultUserServer)
	for _, content := range []*waE2E.Message{
		{
			SenderKeyDistributionMessage: &waE2E.SenderKeyDistributionMessage{GroupID: proto.String(group.String())},
			MessageContextInfo:           &waE2E.MessageContextInfo{},
		},
		{DocumentMessage: &waE2E.DocumentMessage{
			FileName: proto.String("report.pdf"), Mimetype: proto.String("application/pdf"), Caption: proto.String("here"),
			DirectPath: proto.String("/v/report"), MediaKey: []byte("key"),
		}},
	} {
		if !cli.emit(&events.Message{
			Info: types.MessageInfo{
				MessageSource: types.MessageSource{Chat: group, Sender: ada, IsGroup: true}, ID: "m1", Timestamp: time.Unix(1_700_000_000, 0),
			},
			Message: content, RawMessage: content,
		}) {
			t.Fatal("not acknowledged")
		}
	}
	got := list(t, pool, `
		SELECT concat_ws(' ', m.type, m.text, a.file_name) FROM wa_messages m LEFT JOIN wa_message_media a ON a.message_id = m.id`)
	if !slices.Equal(got, []string{"document here report.pdf"}) {
		t.Fatalf("stored %q", got)
	}
}
