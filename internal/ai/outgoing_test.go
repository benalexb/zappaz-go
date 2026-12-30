package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
)

func TestTranslateDraft(t *testing.T) {
	provider := &translator{}
	c := newAIChat(t, provider)
	draft := func(text string) (*string, error) {
		return c.svc.TranslateDraft(t.Context(), c.user, DraftInput{Language: "paraguayan spanish", Text: text})
	}
	got, err := draft("Oi @5511999999999, *veja* https://example.com")
	if err != nil {
		t.Fatal(err)
	}
	want(t, *got, "paraguayan spanish:Oi @5511999999999, *veja* https://example.com")
	want(t, provider.take(), [][]string{{"Oi @5511999999999, *veja* https://example.com"}})
	want(t, provider.prompt, "Translate a chat message for the person who gets it.")
	want(t, c.stored(), 0)

	// Nothing to translate, so nothing to pay.
	for _, text := range []string{"👍", "https://example.com/a", "@5511999999999 123"} {
		if got, err := draft(text); err != nil || got != nil {
			t.Fatalf("%s: %v %v", text, got, err)
		}
	}
	want(t, provider.take(), nil)

	for _, tc := range []struct {
		status int
		answer string
		code   apperr.Code // empty: the text can be sent as it is
	}{
		{200, `[{"id":1,"text":null}]`, ""},
		{200, `[{"id":1,"text":"Oi @5511999999999"}]`, ""},
		{200, `[{"id":1,"text":"Hola"}]`, apperr.CodeAIUnavailable}, // without the mention
		{200, `[{"id":1,"text":"Hola @5511999999999 https://evil.example"}]`, apperr.CodeAIUnavailable},
		{200, `[]`, apperr.CodeAIUnavailable},
		{200, `no`, apperr.CodeAIUnavailable},
		{401, ``, apperr.CodeAIKeyRefused},
	} {
		provider.answers(func(string, []string) (int, string) {
			if tc.status != 200 {
				return tc.status, tc.answer
			}
			return 200, string(contentAnswerText(tc.answer))
		})
		got, err := draft("Oi @5511999999999")
		if tc.code != "" {
			wantCode(t, err, tc.code)
		} else if err != nil || got != nil {
			t.Fatalf("%s: %v %v", tc.answer, got, err)
		}
	}

	provider.answers(func(string, []string) (int, string) {
		return 200, string(contentAnswerText(`[{"id":1,"text":"Ho\u0000la"}]`))
	})
	if got, err = draft("Oi"); err != nil {
		t.Fatal(err)
	}
	want(t, *got, "Ho\ufffdla")

	other := fixtures.User(t, c.pool, fixtures.UserOpts{Email: "eve@example.com"}).ID
	_, err = c.svc.TranslateDraft(t.Context(), other, DraftInput{Language: "es", Text: "Oi"})
	wantCode(t, err, apperr.CodeAINotConnected)
}

// A draft does not wait for the received messages that are being translated, and has a limit of its own.
func TestTranslateDraftBesideMessages(t *testing.T) {
	hold := newGate()
	c := newAIChat(t, hold)
	ids := make([]string, maxTranslationsAtOnce)
	for i := range ids {
		ids[i] = c.message(fmt.Sprint("sender", i), "olá")
	}
	ctx, cancel := context.WithCancel(t.Context())
	received := make(chan struct{})
	go func() {
		defer close(received)
		c.translate("en", ids...)
	}()
	for range ids {
		<-hold.started
	}
	drafts := make(chan error, maxAtOnce)
	for range maxAtOnce {
		go func() {
			_, err := c.svc.TranslateDraft(ctx, c.user, DraftInput{Language: "es", Text: "oi"})
			drafts <- err
		}()
	}
	for range maxAtOnce {
		<-hold.started
	}
	_, err := c.svc.TranslateDraft(ctx, c.user, DraftInput{Language: "es", Text: "oi"})
	wantCode(t, err, apperr.CodeAIBusy)
	_, err = c.svc.SuggestLanguage(ctx, c.user, c.session, c.c)
	wantCode(t, err, apperr.CodeAIBusy)
	// The person has left, so nobody waits for the drafts.
	cancel()
	for range maxAtOnce {
		wantCode(t, <-drafts, apperr.CodeRequestTimeout)
	}
	close(hold.open)
	<-received
	want(t, len(c.svc.running), 0)
}

func TestSuggestLanguage(t *testing.T) {
	provider := &fakeProvider{status: http.StatusOK, answer: chatAnswer("es")}
	c := newAIChat(t, provider)
	suggest := func() string {
		t.Helper()
		got, err := c.svc.SuggestLanguage(t.Context(), c.user, c.session, c.c)
		if err != nil {
			t.Fatal(err)
		}
		if got == nil {
			return ""
		}
		return *got
	}
	// Without words there is nothing to ask.
	c.message("ana", "👍")
	c.exec("UPDATE wa_messages SET from_me = true WHERE id = $1", c.message("me", "Oi, tudo bem?"))
	c.exec("UPDATE wa_messages SET type = 'image' WHERE id = $1", c.message("ana", "a caption"))
	c.exec("UPDATE wa_messages SET deleted_at = now() WHERE id = $1", c.message("ana", "a deleted text"))
	c.exec(`UPDATE wa_messages SET content = '{"interactive":{}}' WHERE id = $1`, c.message("ana", "a menu"))
	// Another chat of the same session.
	elsewhere := c.otherChat()
	c.exec("UPDATE wa_messages SET text = 'elsewhere' WHERE id = $1", fixtures.Message(t, c.pool, c.session, elsewhere).ID)
	want(t, suggest(), "")
	want(t, provider.address, "")

	c.message("ana", "too old")
	for i := range suggestFrom - 1 {
		c.message("ana", fmt.Sprint("hola ", i))
	}
	c.message("ana", strings.Repeat("ñ", maxSuggestChars)+"END")
	want(t, suggest(), "es")
	message, _ := provider.body["messages"].([]any)[0].(map[string]any)
	_, list, _ := strings.Cut(message["content"].(string), "The messages:\n")
	var items []promptMessage
	if err := json.Unmarshal([]byte(list), &items); err != nil {
		t.Fatal(err)
	}
	want(t, len(items), suggestFrom)
	want(t, items[0].Text, "hola 0")
	want(t, items[suggestFrom-1].Text, strings.Repeat("ñ", maxSuggestChars))

	for raw, tag := range map[string]string{
		"pt-br": "pt-BR", " `ES`.\n": "es", `"zh-hans"`: "zh-Hans", "zh-hant-tw": "zh-Hant-TW", "es-419": "es-419", "und": "", "UND": "",
		"Spanish": "", "The language is es": "", "es, pt": "",
	} {
		provider.answer = string(contentAnswerText(raw))
		want(t, suggest(), tag)
	}
	provider.status = http.StatusUnauthorized
	if got, err := c.svc.SuggestLanguage(t.Context(), c.user, "another session", c.c); err != nil || got != nil {
		t.Fatalf("%v %v", got, err)
	}
	_, err := c.svc.SuggestLanguage(t.Context(), c.user, c.session, c.c)
	wantCode(t, err, apperr.CodeAIKeyRefused)

	c.exec("ALTER TABLE wa_messages RENAME TO away")
	if _, err := c.svc.SuggestLanguage(t.Context(), c.user, c.session, c.c); err == nil {
		t.Fatal("no error without the messages")
	}
}

func TestOriginals(t *testing.T) {
	c := newAIChat(t, &translator{})
	sent, received := c.message("me", "hola"), c.message("ana", "hola")
	c.exec("UPDATE wa_messages SET from_me = true WHERE id = $1", sent)
	keep := func(id, text string) (Original, error) {
		return c.svc.KeepOriginal(t.Context(), c.user, c.session, c.c, id, text)
	}
	listIn := func(user, session, chat string, ids ...string) []Original {
		t.Helper()
		out, err := c.svc.Originals(t.Context(), user, session, chat, ids)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	list := func(user string) []Original { t.Helper(); return listIn(user, c.session, c.c, sent, received) }
	hasIn := func(user, chat string) bool {
		t.Helper()
		out, err := c.svc.SettingsOf(t.Context(), user, chat)
		if err != nil {
			t.Fatal(err)
		}
		return out.HasOriginals
	}
	has := func() bool { t.Helper(); return hasIn(c.user, c.c) }
	want(t, has(), false)
	want(t, list(c.user), []Original{})

	var got []events.ChatChange
	defer events.Default().SubscribeChat(func(change events.ChatChange) {
		if change.SessionID == c.session && change.ForUser != nil {
			got = append(got, change)
		}
	})()
	for _, text := range []string{"oi", "olá\x00"} { // PostgreSQL has no place for a NUL
		if _, err := keep(sent, text); err != nil {
			t.Fatal(err)
		}
	}
	original := Original{MessageID: sent, Sent: "hola", Text: "olá\ufffd"}
	want(t, list(c.user), []Original{original})
	want(t, has(), true)
	want(t, len(got), 2)
	want(t, got[1], events.ChatChange{SessionID: c.session, ForUser: &events.ForUser{
		UserID: c.user, Event: "chat.translation.original", Data: map[string]any{"conversationId": c.c, "original": original},
	}})
	// What a person typed is only for that person.
	other := fixtures.User(t, c.pool, fixtures.UserOpts{Email: "eve@example.com"}).ID
	want(t, list(other), []Original{})
	want(t, hasIn(other, c.c), false)

	otherChat := c.otherChat()
	want(t, hasIn(c.user, otherChat), false)
	want(t, listIn(c.user, c.session, otherChat, sent), []Original{})
	want(t, listIn(c.user, "another session", c.c, sent), []Original{})
	want(t, listIn(c.user, c.session, c.c, received), []Original{})
	_, err := c.svc.KeepOriginal(t.Context(), c.user, c.session, otherChat, sent, "oi")
	wantCode(t, err, apperr.CodeMessageNotFound)
	_, err = c.svc.KeepOriginal(t.Context(), c.user, "another session", c.c, sent, "oi")
	wantCode(t, err, apperr.CodeMessageNotFound)
	c.exec("UPDATE wa_messages SET type = 'image' WHERE id = $1", sent)
	_, err = keep(sent, "oi")
	wantCode(t, err, apperr.CodeMessageNotFound)
	c.exec("UPDATE wa_messages SET type = 'text' WHERE id = $1", sent)
	_, err = keep(received, "oi")
	wantCode(t, err, apperr.CodeMessageNotFound)

	// Another text of the message is not a translation of what the person typed.
	c.exec("UPDATE wa_messages SET text = 'adiós' WHERE id = $1", sent)
	want(t, list(c.user), []Original{})
	want(t, has(), false)
	if _, err := keep(sent, "tchau"); err != nil {
		t.Fatal(err)
	}
	c.exec("UPDATE wa_messages SET text = 'chao', edited_at = now() WHERE id = $1", sent)
	_, err = keep(sent, "tchau") // too late: it would belong to the text before the edit
	wantCode(t, err, apperr.CodeMessageNotFound)
	c.exec("UPDATE wa_messages SET edited_at = NULL WHERE id = $1", sent)
	if _, err := keep(sent, "tchau"); err != nil {
		t.Fatal(err)
	}
	c.exec("UPDATE wa_messages SET deleted_at = now() WHERE id = $1", sent)
	want(t, list(c.user), []Original{})
	_, err = keep(sent, "tchau")
	wantCode(t, err, apperr.CodeMessageNotFound)

	c.exec("ALTER TABLE ai_originals RENAME TO away")
	if _, err := keep(sent, "tchau"); err == nil {
		t.Fatal("no error without the table")
	}
	if _, err := c.svc.Originals(t.Context(), c.user, c.session, c.c, []string{sent}); err == nil {
		t.Fatal("no error without the table")
	}
	if _, err := c.svc.SettingsOf(t.Context(), c.user, c.c); err == nil {
		t.Fatal("no error without the table")
	}
}

func TestOriginalWaitsForAnEdit(t *testing.T) {
	c := newAIChat(t, &translator{})
	id := c.message("me", "hola")
	c.exec("UPDATE wa_messages SET from_me = true WHERE id = $1", id)
	var err error
	c.duringEdit("InsertAIOriginal", id, func() {
		_, err = c.svc.KeepOriginal(context.WithoutCancel(t.Context()), c.user, c.session, c.c, id, "oi")
	})
	wantCode(t, err, apperr.CodeMessageNotFound)
}

// otherChat stores another chat of the same session. The fixture has one address for all.
func (c *aiChat) otherChat() string {
	c.Helper()
	c.exec("UPDATE wa_conversations SET jid = 'first' WHERE id = $1", c.c)
	return fixtures.Conversation(c, c.pool, c.session).ID
}
