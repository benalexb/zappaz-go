package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"strings"
	"unicode/utf8"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/db/dbq"
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/pgtext"
	"github.com/jackc/pgx/v5"
)

const (
	maxTranscriptionsAtOnce  = 2  // for one user
	maxTranscriptionsWaiting = 20 // with those that run. A tab asks for 2 at once.

	// maxTranscript is far more than anyone says in media.MaxSpeech.
	maxTranscript = 50_000
)

// SpeechFunc returns the recording of a message as an MP3 file, as media.Service.Speech does.
type SpeechFunc func(ctx context.Context, sessionID, conversationID, mediaID string) ([]byte, error)

// Transcript is what a voice message says. The text is empty when nobody speaks.
type Transcript struct {
	MessageID string `json:"messageId"`
	Text      string `json:"text"`
}

// Transcribe returns what is stored, or asks the provider, stores the answer and sends it to the tabs of the user. When
// ctx ends, the work goes on: the user has asked for it, and finds the text later. Two tabs share one request.
//
// The caller has checked that the user can see the chat.
func (s *Service) Transcribe(ctx context.Context, userID, sessionID, conversationID, messageID string) (Transcript, error) {
	return s.transcribeOnce(ctx, s.voiceTurns.wait, fmt.Sprintf("At most %d voice messages of one user can run or wait at once; retry later", maxTranscriptionsWaiting),
		userID, sessionID, conversationID, messageID)
}

// TranscribeNow is Transcribe for an agent, whose requests do not wait for their turn. A queue of them would go to the
// provider after the person has disconnected the agent, and would keep the person's own requests waiting.
func (s *Service) TranscribeNow(ctx context.Context, userID, sessionID, conversationID, messageID string) (Transcript, error) {
	return s.transcribeOnce(ctx, s.voiceTurns.now, fmt.Sprintf("%d voice messages of this user are already being transcribed; ask again when one is done", maxTranscriptionsAtOnce),
		userID, sessionID, conversationID, messageID)
}

type takeTurn func(ctx context.Context, userID string) (func(), error)

func (s *Service) transcribeOnce(ctx context.Context, take takeTurn, busy, userID, sessionID, conversationID, messageID string) (Transcript, error) {
	// The message is checked for each caller, because a request that is shared belongs to the one who came first.
	row, err := s.messageToTranscribe(ctx, userID, sessionID, conversationID, messageID)
	if err != nil {
		return Transcript{}, err
	}
	if row.Transcript != nil {
		return Transcript{MessageID: messageID, Text: *row.Transcript}, nil
	}
	result := s.transcripts.DoChan(userID+"/"+messageID, func() (any, error) {
		ctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
		defer cancel()
		defer context.AfterFunc(s.serving, cancel)()
		return s.transcribe(ctx, take, busy, userID, sessionID, conversationID, messageID)
	})
	select {
	case done := <-result:
		if done.Err != nil {
			return Transcript{}, done.Err
		}
		return Transcript{MessageID: messageID, Text: done.Val.(string)}, nil
	case <-ctx.Done():
		go func() { // nobody else tells about it
			if done := <-result; done.Err != nil && s.serving.Err() == nil {
				slog.Warn("A voice message was not transcribed after the browser had left", "err", done.Err, "cause", errors.Unwrap(done.Err))
			}
		}()
		return Transcript{}, cancelled()
	}
}

func (s *Service) messageToTranscribe(ctx context.Context, userID, sessionID, conversationID, messageID string) (dbq.GetMessageToTranscribeRow, error) {
	row, err := dbq.New(s.pool).GetMessageToTranscribe(ctx, dbq.GetMessageToTranscribeParams{
		UserID: userID, MessageID: messageID, SessionID: sessionID, ConversationID: conversationID,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return row, messageNotFound()
	}
	if err != nil {
		return row, fmt.Errorf("load the message to transcribe: %w", err)
	}
	return row, nil
}

func (s *Service) transcribe(ctx context.Context, take takeTurn, busy, userID, sessionID, conversationID, messageID string) (string, error) {
	release, err := take(ctx, userID)
	if errors.Is(err, errTooManyWait) {
		return "", apperr.New(http.StatusTooManyRequests, apperr.CodeAIBusy, busy)
	}
	if err != nil {
		return "", cancelled()
	}
	defer release()
	// The wait can be long: the message or the access can be gone, or another request can have stored the text.
	row, err := s.messageToTranscribe(ctx, userID, sessionID, conversationID, messageID)
	if err != nil {
		return "", err
	}
	if row.Transcript != nil {
		return *row.Transcript, nil
	}
	// Before the file is downloaded, which nobody needs without a provider.
	to, err := s.transcriber(ctx, userID)
	if err != nil {
		return "", err
	}
	audio, err := s.speech(ctx, sessionID, conversationID, row.MediaID)
	if err != nil {
		return "", err
	}
	text, err := hear(ctx, s.doer, to, audio)
	if err != nil {
		if ctx.Err() != nil {
			return "", cancelled()
		}
		return "", err
	}
	text = pgtext.Clean(text)
	n, err := dbq.New(s.pool).InsertAITranscript(ctx, dbq.InsertAITranscriptParams{
		UserID: userID, ConversationID: conversationID, Text: text, Now: clock.Now(), MessageID: messageID, SessionID: sessionID,
	})
	if err != nil { // the person still gets what is paid
		slog.Error("Failed to store the text of a voice message", "err", err)
	} else if n == 0 { // deleted in the meantime
		return "", messageNotFound()
	}
	events.PublishChat(events.ChatChange{SessionID: sessionID, ForUser: &events.ForUser{
		UserID: userID, Event: "chat.translation.transcript",
		Data: map[string]any{"conversationId": conversationID, "transcript": Transcript{MessageID: messageID, Text: text}},
	}})
	return text, nil
}

// Transcripts returns the stored text of those of the messages that have one.
func (s *Service) Transcripts(ctx context.Context, userID, sessionID, conversationID string, ids []string) ([]Transcript, error) {
	rows, err := dbq.New(s.pool).ListAITranscripts(ctx, dbq.ListAITranscriptsParams{
		UserID: userID, SessionID: sessionID, ConversationID: conversationID, Ids: ids,
	})
	if err != nil {
		return nil, fmt.Errorf("load the text of voice messages: %w", err)
	}
	out := make([]Transcript, len(rows))
	for i, row := range rows {
		out[i] = Transcript(row)
	}
	return out, nil
}

// transcriber is the connection that the user chose for voice messages, with its model for them.
func (s *Service) transcriber(ctx context.Context, userID string) (target, error) {
	row, err := dbq.New(s.pool).GetAITranscriber(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return target{}, noTranscription("No AI provider is set up for voice messages")
	}
	if err != nil {
		return target{}, fmt.Errorf("load the AI connection that transcribes: %w", err)
	}
	to, err := s.targetOf(row)
	if err == nil && row.TranscriptionModel != nil {
		to.model = *row.TranscriptionModel
	}
	return to, err
}

// hear asks the model what a recording says. An empty answer means that nobody speaks.
func hear(ctx context.Context, doer Doer, to target, audio []byte) (string, error) {
	req, err := newSpeechRequest(ctx, to, audio)
	if err != nil {
		return "", err
	}
	raw, err := send(ctx, doer, req)
	if err != nil {
		return "", err
	}
	var answer struct {
		Error json.RawMessage `json:"error"`
		Text  *string         `json:"text"`
	}
	if err := json.Unmarshal(raw, &answer); err != nil {
		return "", unusable("not a transcription")
	}
	if len(answer.Error) > 0 && string(answer.Error) != "null" {
		return "", providerError(errorStatus(raw), raw)
	}
	if answer.Text == nil {
		return "", unusable("a transcription without text")
	}
	text := strings.TrimSpace(*answer.Text)
	if utf8.RuneCountInString(text) > maxTranscript {
		return "", unusable("a transcription that is too long")
	}
	return text, nil
}

// newSpeechRequest is the form that OpenAI, OpenRouter and the services like them take.
func newSpeechRequest(ctx context.Context, to target, audio []byte) (*http.Request, error) {
	if to.provider == Anthropic {
		return nil, noTranscription("Anthropic has no models for transcription")
	}
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	err := errors.Join(form.WriteField("model", to.model), form.WriteField("response_format", "json"))
	part, partErr := form.CreatePart(textproto.MIMEHeader{
		"Content-Disposition": {`form-data; name="file"; filename="audio.mp3"`},
		"Content-Type":        {"audio/mpeg"},
	})
	if err = errors.Join(err, partErr); err == nil {
		_, err = part.Write(audio)
	}
	if err = errors.Join(err, form.Close()); err != nil {
		return nil, fmt.Errorf("encode the recording for the AI provider: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, to.address()+"/audio/transcriptions", &body)
	if err != nil {
		return nil, fmt.Errorf("request to the AI provider: %w", err)
	}
	req.Header.Set("Content-Type", form.FormDataContentType())
	req.Header.Set("Authorization", "Bearer "+to.key)
	return req, nil
}

func noTranscription(message string) error {
	return apperr.New(http.StatusConflict, apperr.CodeAINoTranscription, message)
}

func messageNotFound() error {
	return apperr.New(http.StatusNotFound, apperr.CodeMessageNotFound, "Message not found")
}
