package chat

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/benalexb/zappaz-go/internal/db"
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"github.com/google/go-cmp/cmp"
	"github.com/jackc/pgx/v5/stdlib"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

// Rows saved before 00003 hold the Portuguese defaults. The migration clears those,
// and keeps the same words when the sender wrote them.
func TestMigrationClearsInventedText(t *testing.T) {
	store, pool, sessionID := testStore(t)
	invite := func(caption, name *string) *waE2E.Message {
		return &waE2E.Message{GroupInviteMessage: &waE2E.GroupInviteMessage{Caption: caption, GroupName: name}}
	}
	list := func(button *string) *waE2E.Message {
		return &waE2E.Message{ListMessage: &waE2E.ListMessage{Description: proto.String("Escolha"), ButtonText: button}}
	}
	callButton := func(text *string) *waE2E.Message {
		return &waE2E.Message{TemplateMessage: &waE2E.TemplateMessage{HydratedTemplate: &waE2E.TemplateMessage_HydratedFourRowTemplate{
			HydratedContentText: proto.String("Oi"),
			HydratedButtons: []*waE2E.HydratedTemplateButton{
				{HydratedButton: &waE2E.HydratedTemplateButton_QuickReplyButton{QuickReplyButton: &waE2E.HydratedTemplateButton_HydratedQuickReplyButton{DisplayText: proto.String("Sim")}}},
				{HydratedButton: &waE2E.HydratedTemplateButton_CallButton{CallButton: &waE2E.HydratedTemplateButton_HydratedCallButton{DisplayText: text}}},
			},
		}}}
	}
	quoting := func(quoted *waE2E.Message) *waE2E.Message {
		return &waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
			Text: proto.String("ok"), ContextInfo: &waE2E.ContextInfo{StanzaID: proto.String("q"), QuotedMessage: quoted},
		}}
	}
	native := &waE2E.Message{InteractiveMessage: &waE2E.InteractiveMessage{
		Body: &waE2E.InteractiveMessage_Body{Text: proto.String("Oi")},
		InteractiveMessage: &waE2E.InteractiveMessage_NativeFlowMessage_{NativeFlowMessage: &waE2E.InteractiveMessage_NativeFlowMessage{
			Buttons: []*waE2E.InteractiveMessage_NativeFlowMessage_NativeFlowButton{{Name: proto.String("cta_url"), ButtonParamsJSON: proto.String("{")}},
		}},
	}}
	live := &waE2E.Message{LiveLocationMessage: &waE2E.LiveLocationMessage{DegreesLatitude: proto.Float64(1)}}
	const (
		caption = "Convite para grupo"
		name    = "Grupo do WhatsApp"
		options = "Ver opções"
		ended   = "Localização em tempo real encerrada"
	)
	cases := []struct {
		id      string
		message *waE2E.Message
		// old holds the defaults that the previous version saved, by path in content. "" is the text column.
		old  map[string]string
		path string
		want any
	}{
		{"live", live, map[string]string{"": ended}, "{location,ended}", true},
		{"invite", invite(nil, nil), map[string]string{"": caption, "{groupInvite,name}": name}, "{groupInvite,name}", nil},
		{"invite-sent", invite(proto.String(caption), proto.String(name)), nil, "{groupInvite,name}", name},
		{"list", list(nil), map[string]string{"{interactive,list,buttonText}": options}, "{interactive,list,buttonText}", nil},
		{"list-sent", list(proto.String(options)), nil, "{interactive,list,buttonText}", options},
		{"call", callButton(nil), map[string]string{"{interactive,buttons,1,text}": "Ligar"}, "{interactive,buttons,1,text}", nil},
		{"call-sent", callButton(proto.String("Ligar")), nil, "{interactive,buttons,1,text}", "Ligar"},
		{"call-order", callButton(nil), map[string]string{"{interactive,buttons,1,text}": "Ligar"}, "{interactive,buttons,0,text}", "Sim"},
		{"native", native, map[string]string{"{interactive,buttons,0,text}": "Ação não suportada"}, "{interactive,buttons,0,text}", nil},
		{"link", callButton(nil), map[string]string{"{interactive,buttons,1,text}": "Abrir link"}, "{interactive,buttons,1,text}", nil},
		// A text message is never a placeholder, whatever the original says.
		{"text", callButton(nil), map[string]string{"": ended}, "{location}", nil},
		{"text-invite", callButton(nil), map[string]string{"": caption}, "{location}", nil},
		{"quote", quoting(invite(nil, nil)), map[string]string{"{replyTo,text}": caption}, "{replyTo,text}", nil},
		{"quote-sent", quoting(invite(proto.String(caption), nil)), nil, "{replyTo,text}", caption},
		{"quote-edited", quoting(invite(proto.String(caption), nil)), nil, "{replyTo,text}", caption},
	}
	for i, tc := range cases {
		env := textEnv(phoneJID, tc.id, "", false, uint64(1700000000+i), "")
		env.Info.Message = tc.message
		if _, err := store.StoreMessage(t.Context(), sessionID, env, events.SourceLive, "", ""); err != nil {
			t.Fatal(tc.id, err)
		}
		for path, text := range tc.old {
			query := `UPDATE wa_messages SET content = jsonb_set(content, $2::text::text[], to_jsonb($3::text)) WHERE message_id = $1`
			if path == "" {
				query = `UPDATE wa_messages SET text = $3 WHERE message_id = $1 AND $2 = ''`
			}
			if _, err := pool.Exec(t.Context(), query, tc.id, path, text); err != nil {
				t.Fatal(tc.id, err)
			}
		}
	}
	edit := MessageUpdate{Message: &waE2E.Message{Conversation: proto.String("ok")}}
	if err := store.UpdateMessage(t.Context(), sessionID, normalize.Key{RemoteJID: phoneJID, ID: "quote-edited"}, edit, ""); err != nil {
		t.Fatal(err)
	}
	sqlDB := stdlib.OpenDBFromPool(pool)
	t.Cleanup(func() { _ = sqlDB.Close() })
	// The second round finds nothing left to clear and must not fail.
	for range 2 {
		if err := db.DownTo(t.Context(), sqlDB, 2); err != nil {
			t.Fatal(err)
		}
		if err := db.Up(t.Context(), sqlDB); err != nil {
			t.Fatal(err)
		}
	}
	texts := map[string]any{"invite-sent": caption, "list": "Escolha", "list-sent": "Escolha", "call": "Oi", "call-sent": "Oi", "call-order": "Oi", "quote": "ok", "quote-sent": "ok", "quote-edited": "ok",
		"native": "Oi", "link": "Oi", "text": ended, "text-invite": caption}
	for _, tc := range cases {
		t.Run(tc.id, func(t *testing.T) {
			var text, value any
			var raw []byte
			if err := pool.QueryRow(t.Context(), `SELECT to_jsonb(text), content #> $2::text::text[] FROM wa_messages WHERE message_id = $1`, tc.id, tc.path).Scan(&text, &raw); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(raw, &value); err != nil {
				t.Fatal(fmt.Errorf("%s %s: %w", tc.path, raw, err))
			}
			if diff := cmp.Diff(texts[tc.id], text); diff != "" {
				t.Error(diff)
			}
			if diff := cmp.Diff(tc.want, value); diff != "" {
				t.Error(diff)
			}
		})
	}
}
