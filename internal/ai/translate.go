package ai

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/db/dbq"
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/pgtext"
	"github.com/jackc/pgx/v5"
)

const (
	maxMessages           = 20 // in one call
	maxTranslationsAtOnce = 3  // for one user
	// maxBatchText is in characters. The answer to a longer request takes too long to wait for.
	maxBatchText = 4000
	// maxText keeps the answer below anthropicMaxTokens and requestTimeout. WhatsApp allows 65,536 characters.
	maxText = 12000
)

// Settings is what a user chose for one chat.
type Settings struct {
	TranslateIncoming bool    `json:"translateIncoming"`
	ReadingLanguage   *string `json:"readingLanguage"` // null: the language of the interface
	TranslateOutgoing bool    `json:"translateOutgoing"`
	WritingLanguage   *string `json:"writingLanguage"` // null: not chosen yet
	HasOriginals      bool    `json:"hasOriginals"`    // KeepOriginal stored something for this chat
	HasTranscripts    bool    `json:"hasTranscripts"`  // so did Transcribe
}

// Translated is one message. A null text means that the reader can read the message as it is. Source is the text that
// was translated, because the message can change in the meantime.
type Translated struct {
	MessageID string  `json:"messageId"`
	Source    string  `json:"source"`
	Text      *string `json:"text"`
}

// Failure is a message that has no translation, with the reason.
type Failure struct {
	MessageID string      `json:"messageId"`
	Code      apperr.Code `json:"code"`
}

// Translations is the answer to one call. A message that has nothing to translate is in neither list: only received
// text messages, and voice messages after Transcribe, have a text for it.
type Translations struct {
	Translations []Translated `json:"translations"`
	Failures     []Failure    `json:"failures"`
}

// SettingsOf returns the defaults for a chat that the user has not set up.
func (s *Service) SettingsOf(ctx context.Context, userID, conversationID string) (Settings, error) {
	row, err := dbq.New(s.pool).GetAIConversationSettings(ctx, dbq.GetAIConversationSettingsParams{ConversationID: conversationID, UserID: userID})
	if err != nil {
		return Settings{}, fmt.Errorf("load translation settings: %w", err)
	}
	return Settings(row), nil
}

// ChangeSettings stores the changes and tells the other tabs of the user.
func (s *Service) ChangeSettings(ctx context.Context, userID, sessionID, conversationID string, in SettingsChanges) (Settings, error) {
	err := dbq.New(s.pool).UpdateAIConversationSettings(ctx, dbq.UpdateAIConversationSettingsParams{
		ConversationID: conversationID, UserID: userID, TranslateIncoming: in.TranslateIncoming,
		SetReadingLanguage: in.SetReadingLanguage, ReadingLanguage: in.ReadingLanguage, TranslateOutgoing: in.TranslateOutgoing,
		SetWritingLanguage: in.SetWritingLanguage, WritingLanguage: in.WritingLanguage, Now: clock.Now(),
	})
	if err != nil {
		return Settings{}, fmt.Errorf("store translation settings: %w", err)
	}
	stored, err := s.SettingsOf(ctx, userID, conversationID)
	if err != nil {
		return Settings{}, err
	}
	events.PublishChat(events.ChatChange{SessionID: sessionID, ForUser: &events.ForUser{
		UserID: userID, Event: "chat.translation.settings",
		Data: map[string]any{"conversationId": conversationID, "settings": stored},
	}})
	return stored, nil
}

// Translate returns what is stored and asks the provider for the rest. What the provider answers is stored and sent to
// the tabs of the user, batch by batch. When ctx ends, the requests that already run go on, because they are paid.
//
// The caller has checked that the user can see the chat.
func (s *Service) Translate(ctx context.Context, userID, sessionID, conversationID string, in TranslateInput) (Translations, error) {
	job := &translation{
		svc: s, userID: userID, sessionID: sessionID, conversationID: conversationID, language: in.Language,
		out: Translations{Translations: []Translated{}, Failures: []Failure{}},
	}
	waiting := in.MessageIDs
	for len(waiting) > 0 {
		mine, others := s.flights.claim(userID, in.Language, waiting)
		if err := job.run(ctx, mine); err != nil {
			return Translations{}, err
		}
		waiting = nil
		for id, item := range others {
			select {
			case <-item.done:
			case <-ctx.Done():
			}
			if ctx.Err() != nil {
				return Translations{}, cancelled()
			}
			if item.code != "" {
				job.add(id, nil, item.code)
				continue
			}
			// It is stored now, unless the message has changed or the other tab has left.
			waiting = append(waiting, id)
		}
	}
	return job.out, nil
}

type translation struct {
	svc                                         *Service
	userID, sessionID, conversationID, language string

	mu      sync.Mutex
	flights map[string]*flight
	stop    apperr.Code // a failure that the other batches would meet too
	silent  string      // the sender for whom the provider did not answer
	out     Translations
}

// run ends all flights, whatever happens.
func (j *translation) run(ctx context.Context, mine map[string]*flight) error {
	j.flights = mine
	defer func() {
		for id := range j.flights {
			j.land(id, "")
		}
	}()
	ids := make([]string, 0, len(mine))
	for id := range mine {
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return nil
	}
	rows, err := dbq.New(j.svc.pool).ListMessagesToTranslate(ctx, dbq.ListMessagesToTranslateParams{
		UserID: j.userID, Language: j.language, SessionID: j.sessionID, ConversationID: j.conversationID, Ids: ids,
	})
	if err != nil {
		return fmt.Errorf("load the messages to translate: %w", err)
	}
	var todo []dbq.ListMessagesToTranslateRow
	for _, row := range rows {
		switch {
		case row.Done:
			j.end(row.ID, &Translated{MessageID: row.ID, Source: row.Source, Text: row.Translation}, "")
		case !hasWords(row.Source):
			j.end(row.ID, &Translated{MessageID: row.ID, Source: row.Source}, "")
		case utf8.RuneCountInString(row.Source) > maxText:
			j.end(row.ID, nil, apperr.CodeAITextTooLong)
		default:
			todo = append(todo, row)
		}
		ids = slices.DeleteFunc(ids, func(id string) bool { return id == row.ID })
	}
	for _, id := range ids { // deleted in the meantime, or not a message to translate
		j.end(id, nil, "")
	}
	if len(todo) == 0 {
		return nil
	}
	to, err := j.svc.translator(ctx, j.userID)
	if err != nil {
		var known *apperr.Error
		if !errors.As(err, &known) {
			return err
		}
		j.fail(todo, err)
		return nil
	}
	return j.runBatches(ctx, to, batches(todo))
}

func (j *translation) runBatches(ctx context.Context, to target, list [][]dbq.ListMessagesToTranslateRow) error {
	var wg sync.WaitGroup
	defer wg.Wait()
	for _, batch := range list {
		release, err := j.svc.turns.wait(ctx, j.userID)
		if err != nil || ctx.Err() != nil {
			if release != nil {
				release()
			}
			return cancelled()
		}
		wg.Go(func() {
			defer release()
			j.runBatch(context.WithoutCancel(ctx), to, batch)
		})
	}
	return nil
}

func (j *translation) runBatch(ctx context.Context, to target, batch []dbq.ListMessagesToTranslateRow) {
	if code := j.stopped(); code != "" {
		for _, row := range batch {
			j.end(row.ID, nil, code)
		}
		return
	}
	texts := make([]string, len(batch))
	for i, row := range batch {
		texts[i] = row.Source
	}
	results, err := j.svc.translateTexts(ctx, to, readPrompt, j.language, texts)
	if err != nil {
		j.fail(batch, err)
		return
	}
	var done []Translated
	for i, row := range batch {
		if !results[i].usable {
			j.end(row.ID, nil, apperr.CodeAIUnavailable)
			continue
		}
		item := Translated{MessageID: row.ID, Source: row.Source, Text: pgtext.CleanPtr(results[i].text)}
		err := dbq.New(j.svc.pool).InsertAITranslation(ctx, dbq.InsertAITranslationParams{
			MessageID: row.ID, UserID: j.userID, Language: j.language, Source: row.Source, Translation: item.Text, Now: clock.Now(),
		})
		if err != nil { // the reader still gets what is paid
			slog.Error("Failed to store a translation", "err", err)
		}
		done = append(done, item)
	}
	if len(done) > 0 {
		events.PublishChat(events.ChatChange{SessionID: j.sessionID, ForUser: &events.ForUser{
			UserID: j.userID, Event: "chat.translation.updated",
			Data: map[string]any{"conversationId": j.conversationID, "language": j.language, "translations": done},
		}})
	}
	for _, item := range done {
		j.end(item.MessageID, &item, "")
	}
}

func (s *Service) translateTexts(ctx context.Context, to target, format, language string, texts []string) ([]answered, error) {
	prompt, err := newTranslatePrompt(format, language, texts)
	if err != nil {
		return nil, err
	}
	answer, err := s.ask(ctx, to, prompt)
	if err != nil {
		return nil, err
	}
	return readTranslations(answer, texts)
}

// senderOf is the message itself when it is not known who wrote it.
func senderOf(row dbq.ListMessagesToTranslateRow) string {
	if row.SenderJid == nil || strings.HasSuffix(*row.SenderJid, "@g.us") {
		return row.ID
	}
	return *row.SenderJid
}

// batches has the newest messages first, because the reader looks at them. A batch has the messages of one person: a
// message can talk the model into changing the others, and nobody should be able to change what somebody else said.
func batches(rows []dbq.ListMessagesToTranslateRow) [][]dbq.ListMessagesToTranslateRow {
	var out [][]dbq.ListMessagesToTranslateRow
	open := map[string]int{} // the batch of each sender that takes more
	size := map[int]int{}
	for _, row := range slices.Backward(rows) {
		sender := senderOf(row)
		length := utf8.RuneCountInString(row.Source)
		i, ok := open[sender]
		if !ok || size[i]+length > maxBatchText {
			i = len(out)
			out = append(out, nil)
			open[sender] = i
		}
		size[i] += length
		out[i] = append(out[i], row)
	}
	for _, batch := range out {
		slices.Reverse(batch)
	}
	return out
}

func (j *translation) stopped() apperr.Code {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.stop
}

func (j *translation) fail(batch []dbq.ListMessagesToTranslateRow, err error) {
	code := apperr.CodeInternalServerError
	var known *apperr.Error
	if errors.As(err, &known) {
		code = known.Code
	}
	slog.Warn("Translation failed", "code", code, "err", errors.Unwrap(err))
	// A refusal and an answer that makes no sense can be about these texts only. One person must not be able to stop the
	// translation of what the others write.
	if code != apperr.CodeAIRequestRefused && !errors.Is(err, errUnusable) {
		j.mu.Lock()
		// Long messages can keep a model busy past the minute, so no answer counts only when two people had none.
		sender := senderOf(batch[0])
		if code != apperr.CodeAIUnavailable || j.silent != "" && j.silent != sender {
			j.stop = code
		}
		j.silent = sender
		j.mu.Unlock()
	}
	for _, row := range batch {
		j.end(row.ID, nil, code)
	}
}

// end is the outcome of one message, for this call and for the others that wait for it.
func (j *translation) end(id string, result *Translated, code apperr.Code) {
	j.land(id, code)
	j.add(id, result, code)
}

func (j *translation) land(id string, code apperr.Code) {
	j.mu.Lock()
	item := j.flights[id]
	delete(j.flights, id)
	j.mu.Unlock()
	j.svc.flights.land(j.userID, j.language, id, item, code)
}

func (j *translation) add(id string, result *Translated, code apperr.Code) {
	j.mu.Lock()
	defer j.mu.Unlock()
	switch {
	case result != nil:
		j.out.Translations = append(j.out.Translations, *result)
	case code != "":
		j.out.Failures = append(j.out.Failures, Failure{MessageID: id, Code: code})
	}
}

// translator is the connection that the user chose for translation.
func (s *Service) translator(ctx context.Context, userID string) (target, error) {
	row, err := dbq.New(s.pool).GetAITranslator(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return target{}, apperr.New(http.StatusConflict, apperr.CodeAINotConnected, "No AI provider is set up for translation")
	}
	if err != nil {
		return target{}, fmt.Errorf("load the AI connection that translates: %w", err)
	}
	return s.targetOf(row)
}
