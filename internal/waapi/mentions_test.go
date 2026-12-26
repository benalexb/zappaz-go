package waapi

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"testing"

	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/benalexb/zappaz-go/internal/wa"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"google.golang.org/protobuf/proto"
)

// echoSender answers with what it was given, as the engine does.
type echoSender struct{ captureSender }

func (e *echoSender) Send(ctx context.Context, sessionID string, req wa.SendRequest) (*wa.SendResult, error) {
	if _, err := e.captureSender.Send(ctx, sessionID, req); err != nil {
		return nil, err
	}
	return &wa.SendResult{Env: &normalize.Envelope{Info: &waWeb.WebMessageInfo{
		Key:     &waCommon.MessageKey{RemoteJID: proto.String(req.To.String()), FromMe: proto.Bool(true), ID: proto.String("3EB0")},
		Message: req.Content,
	}}}, nil
}

func TestEverySendRouteKeepsMentions(t *testing.T) {
	const group = `"number":"120363000000000000@g.us"`
	routes := []struct{ kind, content, field string }{
		{"text", `"message":"oi @551188887777"`, "extendedTextMessage"},
		{"image", `"source":"YQ==","caption":"oi @551188887777"`, "imageMessage"},
		{"video", `"source":"YQ==","caption":"oi @551188887777"`, "videoMessage"},
		{"document", `"source":"YQ==","caption":"oi @551188887777"`, "documentMessage"},
		{"audio", `"source":"YQ=="`, "audioMessage"},
		{"contact", `"contact":{"firstName":"Ana","lastName":"Silva","phoneNumber":"5511999999999"}`, "contactMessage"},
		{"location", `"location":{"degreesLatitude":1.5,"degreesLongitude":-2,"comment":"oi @551188887777"}`, "locationMessage"},
	}
	for _, route := range routes {
		t.Run(route.kind, func(t *testing.T) {
			sender := &echoSender{}
			decoded := false
			h := Handler{
				Sender:     sender,
				Signatures: func(context.Context, string) (chat.SignatureConfig, error) { return chat.SignatureConfig{}, nil },
				Limits:     testLimits,
				Decode: func(context.Context, string, string) ([]byte, string, error) {
					decoded = true
					return []byte("bytes"), "application/pdf", nil
				},
				PrepareUpload: func(string) wa.MediaUploader { return memUpload{} },
			}
			path := "/api/v1/session/sess/message/" + route.kind
			// contextInfo sends the route's body and reads the field from the answer.
			contextInfo := func(mentions string) map[string]any {
				t.Helper()
				rec := serve(h, http.MethodPost, path, "{"+group+","+route.content+mentions+"}")
				if rec.Code != http.StatusOK {
					t.Fatal(rec.Code, rec.Body.String())
				}
				var answer struct {
					Message struct {
						Message map[string]struct {
							ContextInfo map[string]any `json:"contextInfo"`
						} `json:"message"`
					} `json:"message"`
				}
				if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil {
					t.Fatal(err)
				}
				content, ok := answer.Message.Message[route.field]
				if !ok {
					t.Fatalf("no %s in %s", route.field, rec.Body.String())
				}
				return content.ContextInfo
			}

			got := contextInfo(`,"mentions":["+55 (11) 8888-7777","5511977776666:3@s.whatsapp.net","123456789@lid","867051314767696@bot"]`)
			want := map[string]any{"mentionedJid": []any{mustJID(t, "551188887777"), "5511977776666@s.whatsapp.net", "123456789@lid", "867051314767696@bot"}}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("context info %v, want %v", got, want)
			}
			if sent := normalize.MessageContext(sender.req.Content).GetMentionedJID(); len(sent) != 4 {
				t.Errorf("sent %v", sent)
			}

			for _, none := range []string{"", `,"mentions":[]`} {
				if got := contextInfo(none); got != nil {
					t.Errorf("%q: context info %v", none, got)
				}
			}

			for _, invalid := range []string{
				"", "abc", "@lid", "abc@lid", "1.2.3@s.whatsapp.net", "+551188887777@s.whatsapp.net", "551188887777@s.whatsapp.net ",
				"120363000000000000@g.us", "551188887777, 5511977776666",
			} {
				sender.called, decoded = false, false
				rec := serve(h, http.MethodPost, path, "{"+group+","+route.content+`,"mentions":["551188887777","`+invalid+`"]}`)
				requireHTTPError(t, rec, http.StatusBadRequest, "BAD_REQUEST", "Invalid JID")
				if sender.called || decoded {
					t.Errorf("%q did not stop the send", invalid)
				}
			}
		})
	}
}
