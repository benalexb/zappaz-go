package chat

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/jsutil"
	"github.com/benalexb/zappaz-go/internal/validate"
	"github.com/benalexb/zappaz-go/internal/wa/jidutil"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
)

// MaxEmoji is above the longest emoji, a family of four with skin tones, in UTF-16 units.
const MaxEmoji = 40

// ParseReaction reads the strict body of a reaction. An empty emoji takes the reaction back.
func ParseReaction(data map[string]any) (string, error) {
	v := validate.New(data)
	emoji, ok := v.String("emoji").Required().Value()
	v.Strict("emoji")
	if err := v.Err(); err != nil {
		return "", err
	}
	if ok && emoji != "" && !isEmoji(emoji) {
		return "", appendIssue(nil, apperr.Issue{Path: "emoji", Code: "custom", Message: "Send exactly one emoji, or an empty text to remove the reaction"})
	}
	return emoji, nil
}

// ReactToMessage sends the session's reaction to a stored message, and stores it as WhatsApp keeps it: one for each
// person, so it replaces the last one. An empty emoji removes it.
func (s *Store) ReactToMessage(ctx context.Context, sessionID, conversationID, recordID, emoji string, editor MessageEditor) (MessageDTO, error) {
	if err := requireMessageIDs(conversationID, recordID); err != nil {
		return MessageDTO{}, err
	}
	loaded, err := s.loadChatMessage(ctx, sessionID, conversationID, recordID)
	if err != nil {
		return MessageDTO{}, err
	}
	key := normalize.Key{ID: loaded.row.MessageID, RemoteJID: loaded.jid, FromMe: loaded.row.FromMe}
	if jidutil.IsGroup(loaded.jid) && !key.FromMe {
		// The phones of the others find the message by its author, in the form that the message has.
		raw, err := normalize.DecodeRaw(loaded.row.RawContent)
		if err != nil {
			slog.Warn("Stored message could not be decoded", "sessionId", sessionID, "messageId", loaded.row.MessageID, "err", err)
		} else {
			key.Participant = raw.Key().Participant
		}
		if key.Participant == "" {
			key.Participant = deref(loaded.row.SenderJid)
		}
	}
	unknownAuthor := jidutil.IsGroup(loaded.jid) && !key.FromMe && key.Participant == ""
	if loaded.row.DeletedAt != nil || loaded.row.Type == "system" || !listedJID(loaded.jid) || unknownAuthor {
		return MessageDTO{}, apperr.Conflict("WhatsApp does not take a reaction to this message")
	}
	own, err := s.liveSession(ctx, sessionID, editor)
	if err != nil {
		return MessageDTO{}, err
	}
	sent, err := editor.React(ctx, sessionID, key, emoji)
	var refused *apperr.Error
	if errors.As(err, &refused) {
		return MessageDTO{}, refused
	}
	if err != nil {
		slog.Warn("WhatsApp reaction could not be confirmed", "sessionId", sessionID, "err", err)
		failed := apperr.New(http.StatusBadGateway, apperr.CodeInternalServerError, "WhatsApp reaction could not be confirmed")
		failed.Cause = err
		return MessageDTO{}, failed
	}
	ctx, cancel := confirmedStoreContext(ctx)
	defer cancel()
	at := isoTime(sent)
	if err := s.StoreReaction(ctx, sessionID, key, Reaction{SenderJID: own, FromMe: true, Emoji: emoji, Timestamp: &at, Sent: true}); err != nil {
		return MessageDTO{}, err
	}
	saved, err := s.loadChatMessage(ctx, sessionID, conversationID, recordID)
	if err != nil {
		return MessageDTO{}, err
	}
	return saved.dto, nil
}

// isEmoji reports whether the text is one emoji: a symbol, a flag, a keycap, or several symbols that a zero width
// joiner makes one. It knows the blocks of the emoji and not each of them, so that a new one works too.
func isEmoji(text string) bool {
	if jsutil.LenUTF16(text) > MaxEmoji {
		return false
	}
	runes := []rune(text)
	is := func(i int, low, high rune) bool { return i < len(runes) && runes[i] >= low && runes[i] <= high }
	switch {
	case is(0, 0x1F1E6, 0x1F1FF):
		return len(runes) == 2 && is(1, 0x1F1E6, 0x1F1FF)
	case is(0, '0', '9') || is(0, '#', '#') || is(0, '*', '*'):
		return text[1:] == "\ufe0f\u20e3" || text[1:] == "\u20e3"
	}
	for i := 0; i < len(runes); i++ {
		if !emojiSymbol(runes[i]) {
			return false
		}
		if is(i+1, 0x1F3FB, 0x1F3FF) || is(i+1, 0xFE0F, 0xFE0F) { // the skin, or the colored form
			i++
		}
		if runes[i] == 0x1F3F4 && is(i+1, 0xE0020, 0xE007E) { // the flags of England, Scotland and Wales spell their region
			for is(i+1, 0xE0020, 0xE007E) {
				i++
			}
			return i+2 == len(runes) && is(i+1, 0xE007F, 0xE007F)
		}
		if i+1 == len(runes) {
			return true
		}
		if !is(i+1, 0x200D, 0x200D) {
			return false
		}
		i++
	}
	return false // it ended with a joiner, or was empty
}

func emojiSymbol(r rune) bool {
	switch r {
	case 0xA9, 0xAE, 0x203C, 0x2049, 0x2122, 0x2139, 0x24C2, 0x2934, 0x2935, 0x3030, 0x303D, 0x3297, 0x3299:
		return true
	}
	return r >= 0x2194 && r <= 0x21AA || r >= 0x231A && r <= 0x23FF || r >= 0x25AA && r <= 0x27BF ||
		r >= 0x2B05 && r <= 0x2B55 || r >= 0x1F000 && r < 0x1F1E6 || r > 0x1F1FF && r < 0x1F3FB || r > 0x1F3FF && r <= 0x1FAFF
}
