package wa

import (
	"slices"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

func TestMentionContext(t *testing.T) {
	if got := MentionContext([]string{}); got != nil {
		t.Fatal(got)
	}
	want := &waE2E.ContextInfo{MentionedJID: []string{"1@s.whatsapp.net", "2@lid"}}
	if got := MentionContext([]string{"1@s.whatsapp.net", "2@lid"}); !proto.Equal(got, want) {
		t.Fatal(got)
	}
}

// The webhook of a send and a quoted reply read the mentions from the same content that WhatsApp gets.
func TestSendMediaWithMentions(t *testing.T) {
	jids := []string{"5511977776666@s.whatsapp.net", "123456789@lid"}
	for _, kind := range []string{"image", "video", "audio", "document"} {
		t.Run(kind, func(t *testing.T) {
			isolateTemp(t)
			in := MediaInput{Kind: kind, Data: []byte("nope"), Mimetype: "application/pdf", FileName: "a.pdf", Mentions: jids}
			content, err := BuildMedia(t.Context(), newUpload(nil), in)
			if err != nil {
				t.Fatal(err)
			}
			cli := &sendClient{id: "MID"}
			fwd := &sendForward{}
			sink := &sendSink{}
			sink.raw = func(waID, chat string) (*normalize.Envelope, error) {
				return sentEnvelope(chat, textMessage("before"), waID, time.Unix(1_700_000_000, 0), true, ""), nil
			}
			eng := sendEngine(t, "open", cli, sink, nil, fwd)
			if _, err := eng.Send(t.Context(), "s", SendRequest{
				To: phoneJID("5511888000001"), Content: content, Type: MessageType(kind), QuotedID: "Q1",
			}); err != nil {
				t.Fatal(err)
			}
			if len(cli.sent) != 1 {
				t.Fatal(cli.sent)
			}
			ctx := normalize.MessageContext(cli.sent[0].msg)
			if !slices.Equal(ctx.GetMentionedJID(), jids) || ctx.GetStanzaID() != "Q1" {
				t.Errorf("sent %v", ctx)
			}
			if got, _ := forwardMessage(t, fwd)["mentions"].([]any); len(got) != 2 || got[0] != jids[0] || got[1] != jids[1] {
				t.Errorf("webhook %v", forwardMessage(t, fwd)["mentions"])
			}

			in.Mentions = nil
			content, err = BuildMedia(t.Context(), newUpload(nil), in)
			if err != nil || normalize.MessageContext(content) != nil {
				t.Errorf("without mentions: %v %v", err, content)
			}
		})
	}
}
