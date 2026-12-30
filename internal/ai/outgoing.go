package ai

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/db/dbq"
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/pgtext"
	"github.com/jackc/pgx/v5"
)

const (
	maxDraft     = 4096 // as for a message that the interface sends
	maxOriginals = 100  // in one call

	suggestFrom     = 10   // messages
	maxSuggestChars = 1000 // of each message
)

// Original is what a user typed for a message that they sent as a translation. Sent is the text that the other person
// got, because a message can be edited later.
type Original struct {
	MessageID string `json:"messageId"`
	Sent      string `json:"sent"`
	Text      string `json:"text"`
}

// TranslateDraft translates what a user typed. Nil means that the text can be sent as it is. Nothing is stored.
func (s *Service) TranslateDraft(ctx context.Context, userID string, in DraftInput) (*string, error) {
	if !hasWords(in.Text) {
		return nil, nil
	}
	to, done, err := s.beginTranslator(ctx, userID)
	if err != nil {
		return nil, err
	}
	defer done()
	results, err := s.translateTexts(ctx, to, writePrompt, in.Language, []string{in.Text})
	if err != nil {
		return nil, err
	}
	if !results[0].usable {
		return nil, unusable("a translation of the draft that is not usable")
	}
	return pgtext.CleanPtr(results[0].text), nil
}

// tagRE is a language with an optional script and region.
var tagRE = regexp.MustCompile(`^([A-Za-z]{2,3})(?:-([A-Za-z]{4}))?(?:-([A-Za-z]{2}|\d{3}))?$`)

// SuggestLanguage names the language of the latest received messages. Nil means that they do not show one. The caller
// has checked that the user can see the chat.
func (s *Service) SuggestLanguage(ctx context.Context, userID, sessionID, conversationID string) (*string, error) {
	rows, err := dbq.New(s.pool).ListLatestReceivedTexts(ctx, dbq.ListLatestReceivedTextsParams{
		SessionID: sessionID, ConversationID: conversationID, MaxRows: suggestFrom,
	})
	if err != nil {
		return nil, fmt.Errorf("load the latest messages: %w", err)
	}
	var texts []string
	for _, text := range slices.Backward(rows) {
		if chars := []rune(text); len(chars) > maxSuggestChars {
			text = string(chars[:maxSuggestChars])
		}
		if hasWords(text) {
			texts = append(texts, text)
		}
	}
	if len(texts) == 0 {
		return nil, nil
	}
	data, err := plainJSON(promptMessages(texts))
	if err != nil {
		return nil, err
	}
	to, done, err := s.beginTranslator(ctx, userID)
	if err != nil {
		return nil, err
	}
	defer done()
	answer, err := s.ask(ctx, to, fmt.Sprintf(suggestPrompt, data))
	if err != nil {
		return nil, err
	}
	parts := tagRE.FindStringSubmatch(strings.Trim(strings.TrimSpace(answer), "\"'`."))
	if parts == nil || strings.EqualFold(parts[1], "und") {
		return nil, nil
	}
	tag := strings.ToLower(parts[1])
	if parts[2] != "" {
		tag += "-" + strings.ToUpper(parts[2][:1]) + strings.ToLower(parts[2][1:])
	}
	if parts[3] != "" {
		tag += "-" + strings.ToUpper(parts[3])
	}
	return &tag, nil
}

// beginTranslator does not wait for the received messages: the person sits in front of the message box.
func (s *Service) beginTranslator(ctx context.Context, userID string) (target, func(), error) {
	to, err := s.translator(ctx, userID)
	if err != nil {
		return target{}, nil, err
	}
	done, ok := s.begin(userID)
	if !ok {
		return target{}, nil, busy()
	}
	return to, done, nil
}

// KeepOriginal stores what the user typed for a message that was sent, and tells the other tabs of the user.
func (s *Service) KeepOriginal(ctx context.Context, userID, sessionID, conversationID, messageID, text string) (Original, error) {
	sent, err := dbq.New(s.pool).InsertAIOriginal(ctx, dbq.InsertAIOriginalParams{
		MessageID: messageID, SessionID: sessionID, ConversationID: conversationID, UserID: userID,
		Text: pgtext.Clean(text), Now: clock.Now(),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return Original{}, apperr.New(http.StatusNotFound, apperr.CodeMessageNotFound, "Message not found")
	}
	if err != nil {
		return Original{}, fmt.Errorf("store the original of a message: %w", err)
	}
	out := Original{MessageID: messageID, Sent: sent, Text: pgtext.Clean(text)}
	events.PublishChat(events.ChatChange{SessionID: sessionID, ForUser: &events.ForUser{
		UserID: userID, Event: "chat.translation.original",
		Data: map[string]any{"conversationId": conversationID, "original": out},
	}})
	return out, nil
}

// Originals returns what the user typed for those of the messages that they sent as a translation.
func (s *Service) Originals(ctx context.Context, userID, sessionID, conversationID string, ids []string) ([]Original, error) {
	rows, err := dbq.New(s.pool).ListAIOriginals(ctx, dbq.ListAIOriginalsParams{
		UserID: userID, SessionID: sessionID, ConversationID: conversationID, Ids: ids,
	})
	if err != nil {
		return nil, fmt.Errorf("load the originals of messages: %w", err)
	}
	out := make([]Original, len(rows))
	for i, row := range rows {
		out[i] = Original(row)
	}
	return out, nil
}
