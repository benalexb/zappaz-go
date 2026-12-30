package ai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"sync"
	"testing"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/outbound"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
)

// ear answers the requests for transcriptions, and leaves the others to translator.
type ear struct {
	translator
	mu     sync.Mutex
	heard  []map[string]string
	answer func() (int, string) // nil: "bom dia"
}

func (e *ear) Do(ctx context.Context, req *http.Request, maxBody int64) (*outbound.Response, error) {
	kind, params, _ := mime.ParseMediaType(req.Header.Get("Content-Type"))
	if kind != "multipart/form-data" {
		return e.translator.Do(ctx, req, maxBody)
	}
	got := map[string]string{"address": req.Method + " " + req.URL.String(), "key": req.Header.Get("Authorization")}
	form := multipart.NewReader(req.Body, params["boundary"])
	for {
		part, err := form.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, err
		}
		value, err := io.ReadAll(part)
		if err != nil {
			return nil, err
		}
		got[part.FormName()] = string(value)
		if part.FileName() != "" {
			got["name"], got["type"] = part.FileName(), part.Header.Get("Content-Type")
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.heard = append(e.heard, got)
	status, out := http.StatusOK, `{"text":" bom dia\n","languages":[{"code":"pt"}]}`
	if e.answer != nil {
		status, out = e.answer()
	}
	return &outbound.Response{Status: status, Body: []byte(out)}, nil
}

func (e *ear) take() []map[string]string {
	e.mu.Lock()
	defer e.mu.Unlock()
	out := e.heard
	e.heard = nil
	return out
}

func (e *ear) says(status int, answer string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.answer = func() (int, string) { return status, answer }
}

// newVoiceChat is a chat of a user whose only connection also transcribes.
func newVoiceChat(t *testing.T, doer Doer) *aiChat {
	t.Helper()
	c := newAIChat(t, doer)
	c.exec("UPDATE ai_connections SET transcription_model = 'listener', transcribes = true")
	return c
}

// voice stores a voice message, whose recording has the id of the message.
func (c *aiChat) voice(sender string) string {
	c.Helper()
	id := c.message(sender, "")
	c.exec("UPDATE wa_messages SET type = 'audio', text = NULL WHERE id = $1", id)
	c.exec("INSERT INTO wa_message_media (id, session_id, conversation_id, message_id, kind) VALUES ($1, $2, $3, $1, 'audio')", id, c.session, c.c)
	return id
}

func (c *aiChat) transcribe(id string) (string, error) {
	out, err := c.svc.Transcribe(c.Context(), c.user, c.session, c.c, id)
	if err == nil && out.MessageID != id {
		c.Errorf("the text of %s", out.MessageID)
	}
	return out.Text, err
}

func (c *aiChat) transcripts(user, session, chat string, ids ...string) []Transcript {
	c.Helper()
	out, err := c.svc.Transcripts(c.Context(), user, session, chat, ids)
	if err != nil {
		c.Fatal(err)
	}
	return out
}

func TestTranscribe(t *testing.T) {
	provider := &ear{}
	c := newVoiceChat(t, provider)
	var opened []string
	c.svc.speech = func(_ context.Context, session, chat, media string) ([]byte, error) {
		opened = append(opened, session+chat+media)
		return []byte("the recording"), nil
	}
	received, sent := c.voice("ana"), c.voice("me")
	c.exec("UPDATE wa_messages SET from_me = true WHERE id = $1", sent)
	has := func(user, chat string) bool {
		t.Helper()
		out, err := c.svc.SettingsOf(t.Context(), user, chat)
		if err != nil {
			t.Fatal(err)
		}
		return out.HasTranscripts
	}
	want(t, has(c.user, c.c), false)
	want(t, c.transcripts(c.user, c.session, c.c, received), []Transcript{})

	var got []events.ChatChange
	defer events.Default().SubscribeChat(func(change events.ChatChange) {
		if change.SessionID == c.session && change.ForUser != nil {
			got = append(got, change)
		}
	})()
	// The second time costs nothing.
	for range 2 {
		text, err := c.transcribe(received)
		if err != nil {
			t.Fatal(err)
		}
		want(t, text, "bom dia")
	}
	want(t, opened, []string{c.session + c.c + received})
	want(t, provider.take(), []map[string]string{{
		"address": "POST https://api.openai.com/v1/audio/transcriptions", "key": "Bearer " + testKey,
		"model": "listener", "response_format": "json", "file": "the recording", "name": "audio.mp3", "type": "audio/mpeg",
	}})
	want(t, got, []events.ChatChange{{SessionID: c.session, ForUser: &events.ForUser{
		UserID: c.user, Event: "chat.translation.transcript",
		Data: map[string]any{"conversationId": c.c, "transcript": Transcript{MessageID: received, Text: "bom dia"}},
	}}})

	// PostgreSQL has no place for a NUL. A message that this person sent works too.
	provider.says(200, `{"text":"a\u0000b"}`)
	text, err := c.transcribe(sent)
	if err != nil {
		t.Fatal(err)
	}
	want(t, text, "a\ufffdb")
	want(t, has(c.user, c.c), true)
	want(t, len(c.transcripts(c.user, c.session, c.c, received, sent)), 2)

	// Only for the person who paid, and only in this chat.
	other := fixtures.User(t, c.pool, fixtures.UserOpts{Email: "eve@example.com"}).ID
	otherChat := c.otherChat()
	want(t, has(other, c.c), false)
	want(t, has(c.user, otherChat), false)
	want(t, c.transcripts(other, c.session, c.c, received), []Transcript{})
	want(t, c.transcripts(c.user, c.session, otherChat, received), []Transcript{})
	want(t, c.transcripts(c.user, "another session", c.c, received), []Transcript{})
	_, err = c.svc.Transcribe(t.Context(), other, c.session, c.c, received)
	wantCode(t, err, apperr.CodeAINoTranscription)
	_, err = c.svc.Transcribe(t.Context(), c.user, c.session, otherChat, received)
	wantCode(t, err, apperr.CodeMessageNotFound)
	_, err = c.svc.Transcribe(t.Context(), c.user, "another session", c.c, received)
	wantCode(t, err, apperr.CodeMessageNotFound)
	_, err = c.transcribe(c.message("ana", "a text"))
	wantCode(t, err, apperr.CodeMessageNotFound)
	want(t, len(opened), 2)

	// The text goes away with the message.
	c.exec("UPDATE wa_messages SET deleted_at = now() WHERE id = $1", received)
	want(t, c.transcripts(c.user, c.session, c.c, received), []Transcript{})
	_, err = c.transcribe(received)
	wantCode(t, err, apperr.CodeMessageNotFound)
	c.exec("DELETE FROM wa_conversations WHERE id = $1", c.c)
	var left int
	if err := c.pool.QueryRow(t.Context(), "SELECT count(*) FROM ai_transcripts").Scan(&left); err != nil {
		t.Fatal(err)
	}
	want(t, left, 0)
}

func TestTranscribeSilence(t *testing.T) {
	provider := &ear{}
	provider.says(200, `{"text":" \n"}`)
	c := newVoiceChat(t, provider)
	id := c.voice("ana")
	for range 2 {
		text, err := c.transcribe(id)
		if err != nil || text != "" {
			t.Fatalf("%q %v", text, err)
		}
	}
	want(t, len(provider.take()), 1)
	want(t, c.transcripts(c.user, c.session, c.c, id), []Transcript{{MessageID: id}})
	// There is nothing to translate, and nothing to pay.
	out := c.translate("en", id)
	want(t, len(out.Translations)+len(out.Failures), 0)
	want(t, provider.translator.take(), nil)
}

func TestTranscribeFailures(t *testing.T) {
	provider := &ear{}
	c := newVoiceChat(t, provider)
	id := c.voice("ana")
	for _, tc := range []struct {
		status int
		answer string
		code   apperr.Code
	}{
		{401, ``, apperr.CodeAIKeyRefused},
		{404, ``, apperr.CodeAIModelNotFound},
		{400, `{"error":{"message":"audio too short"}}`, apperr.CodeAIRequestRefused},
		{413, ``, apperr.CodeAIRequestRefused},
		{504, ``, apperr.CodeAIUnavailable},
		{200, `{"error":{"code":402,"message":"no credit"}}`, apperr.CodeAINoCredit},
		{200, `{"text":null}`, apperr.CodeAIUnavailable},
		{200, `{}`, apperr.CodeAIUnavailable},
		{200, `bom dia`, apperr.CodeAIUnavailable},
	} {
		provider.says(tc.status, tc.answer)
		_, err := c.transcribe(id)
		wantCode(t, err, tc.code)
	}
	want(t, len(provider.take()), 9)
	provider.says(200, `{"error":null,"text":"bom dia"}`)

	// What is wrong with the file is told as it is, and costs nothing.
	usual := c.svc.speech
	c.svc.speech = func(context.Context, string, string, string) ([]byte, error) {
		return nil, apperr.New(http.StatusNotFound, apperr.CodeMediaUnavailable, "gone")
	}
	_, err := c.transcribe(id)
	wantCode(t, err, apperr.CodeMediaUnavailable)
	want(t, len(provider.take()), 0)

	// Without a provider, the file is not even opened.
	c.exec("UPDATE ai_connections SET transcribes = false")
	_, err = c.transcribe(id)
	wantCode(t, err, apperr.CodeAINoTranscription)
	c.exec("UPDATE ai_connections SET transcribes = true, encrypted_key = 'x'")
	_, err = c.transcribe(id)
	wantCode(t, err, apperr.CodeAIKeyUnreadable)
	want(t, c.transcripts(c.user, c.session, c.c, id), []Transcript{})

	// The table is missed when the text is stored, and not only when it is looked for.
	c.svc.speech = usual
	if _, err := c.svc.Update(t.Context(), c.user, c.connection(), Changes{APIKey: testKey}); err != nil {
		t.Fatal(err)
	}
	c.svc.speech = func(context.Context, string, string, string) ([]byte, error) {
		c.exec("ALTER TABLE ai_transcripts RENAME TO away")
		return []byte("audio"), nil
	}
	if _, err := c.transcribe(id); err == nil {
		t.Fatal("no error without the table")
	}
	if _, err := c.transcribe(id); err == nil {
		t.Fatal("no error without the table")
	}
	if _, err := c.svc.Transcripts(t.Context(), c.user, c.session, c.c, []string{id}); err == nil {
		t.Fatal("no error without the table")
	}
}

func (c *aiChat) connection() string {
	c.Helper()
	list, err := c.svc.List(c.Context(), c.user)
	if err != nil || len(list) != 1 {
		c.Fatal(list, err)
	}
	return list[0].ID
}

func TestTranscribeDeletedMeanwhile(t *testing.T) {
	c := newVoiceChat(t, &ear{})
	id := c.voice("ana")
	c.svc.speech = func(context.Context, string, string, string) ([]byte, error) {
		c.exec("UPDATE wa_messages SET deleted_at = now() WHERE id = $1", id)
		return []byte("audio"), nil
	}
	_, err := c.transcribe(id)
	wantCode(t, err, apperr.CodeMessageNotFound)
	var stored int
	if err := c.pool.QueryRow(t.Context(), "SELECT count(*) FROM ai_transcripts").Scan(&stored); err != nil {
		t.Fatal(err)
	}
	want(t, stored, 0)
}

func TestTranslateTranscripts(t *testing.T) {
	provider := &ear{}
	c := newVoiceChat(t, provider)
	received, sent, text := c.voice("ana"), c.voice("me"), c.message("ana", "olá")
	c.exec("UPDATE wa_messages SET from_me = true WHERE id = $1", sent)
	// Before the click there is nothing to translate.
	want(t, c.translate("en", received, sent, text).texts(), map[string]string{text: "en:olá"})
	for _, id := range []string{received, sent} {
		if _, err := c.transcribe(id); err != nil {
			t.Fatal(err)
		}
	}
	out := c.translate("en", received, sent)
	want(t, out.texts(), map[string]string{received: "en:bom dia", sent: "en:bom dia"})
	want(t, out.Translations[0].Source, "bom dia")
	want(t, c.stored(), 3)
	provider.translator.take()
	want(t, c.translate("en", received, sent).texts(), out.texts())
	want(t, len(provider.translator.take()), 0)

	// Another person of the session has no text of it, so there is nothing to translate for them.
	other := fixtures.User(t, c.pool, fixtures.UserOpts{Email: "eve@example.com", Role: "ADMIN"}).ID
	if _, err := c.svc.Create(t.Context(), other, openAIConnection(testKey)); err != nil {
		t.Fatal(err)
	}
	theirs, err := c.svc.Translate(t.Context(), other, c.session, c.c, TranslateInput{Language: "en", MessageIDs: []string{received}})
	if err != nil {
		t.Fatal(err)
	}
	want(t, len(theirs.Translations)+len(theirs.Failures), 0)
	c.exec("UPDATE wa_messages SET deleted_at = now()")
	want(t, c.stored(), 0)
}

// heldEar tells when a request is there, and answers when it is let go.
type heldEar struct {
	ear
	started chan struct{}
	open    chan struct{}
}

func newHeldEar() *heldEar {
	return &heldEar{started: make(chan struct{}, 100), open: make(chan struct{})}
}

func (e *heldEar) Do(ctx context.Context, req *http.Request, maxBody int64) (*outbound.Response, error) {
	e.started <- struct{}{}
	select {
	case <-e.open:
		return e.ear.Do(ctx, req, maxBody)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func TestTranscribeTwoTabsAndOneLeaves(t *testing.T) {
	provider := newHeldEar()
	c := newVoiceChat(t, provider)
	id := c.voice("ana")
	ctx, leave := context.WithCancel(t.Context())
	first := make(chan error)
	go func() {
		_, err := c.svc.Transcribe(ctx, c.user, c.session, c.c, id)
		first <- err
	}()
	<-provider.started
	second := make(chan string)
	go func() {
		text, err := c.transcribe(id)
		if err != nil {
			t.Error(err)
		}
		second <- text
	}()
	// The request goes on without the tab that started it.
	leave()
	wantCode(t, <-first, apperr.CodeRequestTimeout)
	close(provider.open)
	want(t, <-second, "bom dia")
	want(t, len(provider.take()), 1)
}

func TestTranscribeTakesTurns(t *testing.T) {
	provider := newHeldEar()
	c := newVoiceChat(t, provider)
	texts := make(chan string)
	for range maxTranscriptionsAtOnce + 1 {
		id := c.voice("ana")
		go func() {
			text, err := c.transcribe(id)
			if err != nil {
				t.Error(err)
			}
			texts <- text
		}()
	}
	for range maxTranscriptionsAtOnce {
		<-provider.started
	}
	select {
	case <-provider.started:
		t.Fatal("too many at once")
	default:
	}
	// A draft does not wait behind them.
	drafted := make(chan error)
	go func() {
		_, err := c.svc.TranslateDraft(t.Context(), c.user, DraftInput{Language: "es", Text: "oi"})
		drafted <- err
	}()
	<-provider.started
	close(provider.open)
	if err := <-drafted; err != nil {
		t.Fatal(err)
	}
	for range maxTranscriptionsAtOnce + 1 {
		want(t, <-texts, "bom dia")
	}
}

func TestTranscribeEndsWithTheServer(t *testing.T) {
	provider := newHeldEar()
	c := newVoiceChat(t, provider)
	serving, stop := context.WithCancel(t.Context())
	c.svc.StopWith(serving)
	id := c.voice("ana")
	done := make(chan error)
	go func() {
		_, err := c.transcribe(id)
		done <- err
	}()
	<-provider.started
	stop()
	wantCode(t, <-done, apperr.CodeRequestTimeout)
}

func TestSpeechAddress(t *testing.T) {
	t.Parallel()
	for want, to := range map[string]target{
		"https://openrouter.ai/api/v1/audio/transcriptions": {provider: OpenRouter},
		"https://ai.example.com/v1/audio/transcriptions":    {provider: Compatible, baseURL: "https://ai.example.com/v1"},
		"https://api.openai.com/v1/audio/transcriptions":    {provider: OpenAI},
	} {
		req, err := newSpeechRequest(t.Context(), to, nil)
		if err != nil || req.URL.String() != want {
			t.Errorf("%v %v", req, err)
		}
	}
	if _, err := newSpeechRequest(t.Context(), target{provider: Anthropic}, nil); err == nil {
		t.Error("Anthropic has no such address")
	}
}

func TestTranscribingConnection(t *testing.T) {
	c := newAIChat(t, &ear{}) // its connection has no model for transcription
	list := func() string {
		t.Helper()
		connections, err := c.svc.List(t.Context(), c.user)
		if err != nil {
			t.Fatal(err)
		}
		out := ""
		for _, item := range connections {
			switch {
			case item.Transcribes:
				out += "*" + *item.TranscriptionModel + " "
			case item.TranscriptionModel != nil:
				out += *item.TranscriptionModel + " "
			default:
				out += "- "
			}
		}
		return out
	}
	create := func(in NewConnection) string {
		t.Helper()
		out, err := c.svc.Create(t.Context(), c.user, in)
		if err != nil {
			t.Fatal(err)
		}
		return out.ID
	}
	update := func(id string, in Changes) Connection {
		t.Helper()
		out, err := c.svc.Update(t.Context(), c.user, id, in)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	first := c.connection()
	want(t, list(), "- ")
	_, err := c.svc.Update(t.Context(), c.user, first, Changes{Transcribes: true})
	wantCode(t, err, apperr.CodeAINoTranscription)

	anthropic := create(NewConnection{Provider: Anthropic, APIKey: testKey, Model: "m"})
	_, err = c.svc.Update(t.Context(), c.user, anthropic, Changes{SetTranscriptionModel: true, TranscriptionModel: new("x")})
	wantCode(t, err, apperr.CodeAINoTranscription)
	// The first one that can is chosen, and no other after it.
	second := create(NewConnection{Provider: OpenRouter, APIKey: testKey, Model: "m", TranscriptionModel: new("a")})
	want(t, list(), "- - *a ")
	update(first, Changes{SetTranscriptionModel: true, TranscriptionModel: new("b")})
	want(t, list(), "b - *a ")
	update(first, Changes{Transcribes: true})
	want(t, list(), "*b - a ")
	update(first, Changes{SetTranscriptionModel: true, TranscriptionModel: new("c")})
	want(t, list(), "*c - a ")
	if got := update(first, Changes{Model: "n"}); !got.Transcribes || *got.TranscriptionModel != "c" || !got.Translates {
		t.Fatalf("%+v", got)
	}
	// Without the model, or without the connection, the person chooses again.
	update(first, Changes{SetTranscriptionModel: true})
	want(t, list(), "- - a ")
	update(second, Changes{Transcribes: true})
	want(t, list(), "- - *a ")
	update(first, Changes{SetTranscriptionModel: true, TranscriptionModel: new("d")})
	if err := c.svc.Delete(t.Context(), c.user, second); err != nil {
		t.Fatal(err)
	}
	want(t, list(), "d - ")
	update(first, Changes{SetTranscriptionModel: true})
	update(first, Changes{SetTranscriptionModel: true, TranscriptionModel: new("e")})
	want(t, list(), "*e - ")

	raw, err := json.Marshal(update(first, Changes{Transcribes: true}))
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	want(t, fields["transcribes"], any(true))
	want(t, fields["transcriptionModel"], any("e"))
}
