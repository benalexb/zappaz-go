package chat

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/db"
	"github.com/benalexb/zappaz-go/internal/db/dbq"
	"github.com/benalexb/zappaz-go/internal/limits"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"golang.org/x/text/unicode/norm"
)

// SearchQuery finds messages by their text. Since is inclusive and Until exclusive; a zero time is no limit.
type SearchQuery struct {
	Text           string
	ConversationID string
	Since, Until   time.Time
	FromMe         *bool
	Limit          int
	Cursor         string
}

// SearchHit is one message with its chat. Position is a cursor of ListMessages, to read what is around the message.
type SearchHit struct {
	LibraryEntryDTO
	JID      string
	Position string
}

// SearchList is one page, newest first.
type SearchList struct {
	Data       []SearchHit
	HasMore    bool
	NextCursor *string
}

// searchTimeout ends a search in the database, so that it cannot hold a connection for long. No index helps a search
// for a part of a text, and one without results reads the whole session. Tests shorten it.
var searchTimeout = 10 * time.Second

// searchText is what a person reads in a message m. The text of the last three types was made up by the server.
const searchText = `CASE m.type
	WHEN 'location' THEN concat_ws(' ', m.content->'location'->>'name', m.content->'location'->>'address')
	WHEN 'contact' THEN (SELECT string_agg(x #>> '{}', ' ') FROM jsonb_path_query(m.content, '$.contacts[*].name') x)
	WHEN 'poll' THEN concat_ws(' ', m.text, (SELECT string_agg(x #>> '{}', ' ') FROM jsonb_path_query(m.content, '$.poll.options[*].name') x))
	WHEN 'document' THEN concat_ws(' ', (SELECT md.file_name FROM wa_message_media md WHERE md.message_id = m.id), m.text)
	WHEN 'album' THEN NULL WHEN 'system' THEN NULL WHEN 'unavailable' THEN NULL
	ELSE m.text END`

// SearchMessages returns one page of the messages of the listed chats that contain a text.
func (s *Store) SearchMessages(ctx context.Context, sessionID, secret string, query SearchQuery) (SearchList, error) {
	pattern := searchPattern(query.Text)
	if pattern == "" {
		return SearchList{}, apperr.BadRequest("The text to search is empty")
	}
	if query.ConversationID != "" {
		if _, err := s.GetConversation(ctx, sessionID, query.ConversationID); err != nil {
			return SearchList{}, err
		}
	}
	// The pattern can be longer than a cursor may be.
	scope := []any{"search", sessionID, fmt.Sprintf("%x", sha256.Sum256([]byte(pattern))), query.ConversationID, query.Since.UnixMilli(), query.Until.UnixMilli(), query.FromMe}
	cursorID, cursorAt, err := decodeOrderCursor(secret, query.Cursor, scope)
	if err != nil {
		return SearchList{}, err
	}
	release, ok := limits.AcquireSearch(ctx)
	if !ok {
		return SearchList{}, apperr.RateLimited("Resource capacity exceeded; retry later")
	}
	defer release()
	out := SearchList{Data: []SearchHit{}}
	err = db.InTx(ctx, s.pool, func(_ *dbq.Queries, tx pgx.Tx) error {
		// PostgreSQL cannot know how often a pattern matches, and guesses "almost never". It then reads and sorts every
		// match instead of walking the index until the page is full, which takes seconds for a common word. JIT makes
		// each search slower for the same reason.
		if _, err := tx.Exec(ctx, `SELECT set_config('statement_timeout', $1, true), set_config('enable_sort', 'off', true),
			set_config('jit', 'off', true)`, strconv.FormatInt(searchTimeout.Milliseconds(), 10)); err != nil {
			return fmt.Errorf("search messages: %w", err)
		}
		where, args := searchWhere(sessionID, pattern, query, cursorID, cursorAt)
		rows, err := tx.Query(ctx, librarySelect+libraryFrom+where+
			` ORDER BY m.order_at DESC, m.id DESC LIMIT `+args.add(query.Limit+1), args.values...)
		if err != nil {
			return fmt.Errorf("search messages: %w", err)
		}
		found, err := pgx.CollectRows(rows, scanLibraryRow)
		if err != nil {
			return fmt.Errorf("search messages: %w", err)
		}
		if out.HasMore = len(found) > query.Limit; out.HasMore {
			found = found[:query.Limit]
		}
		entries, err := libraryEntries(ctx, tx, sessionID, found)
		if err != nil {
			return err
		}
		for i, row := range found {
			position, err := EncodeCursor(secret, []any{"messages", sessionID, row.message.ConversationID}, row.message.ID, timePtr(row.message.OrderAt))
			if err != nil {
				return err
			}
			out.Data = append(out.Data, SearchHit{LibraryEntryDTO: entries[i], JID: row.jid, Position: position})
		}
		if !out.HasMore {
			return nil
		}
		last := found[len(found)-1].message
		next, err := EncodeCursor(secret, scope, last.ID, timePtr(last.OrderAt))
		out.NextCursor = &next
		return err
	})
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "57014" { // query_canceled, here by the timeout
		timeout := apperr.New(http.StatusServiceUnavailable, apperr.CodeRequestTimeout, "The search took too long. Search in one chat, or in a shorter time")
		timeout.Cause = err
		return SearchList{}, timeout
	}
	if err != nil {
		return SearchList{}, err
	}
	return out, nil
}

func searchWhere(sessionID, pattern string, query SearchQuery, cursorID string, cursorAt *time.Time) (string, *sqlArgs) {
	args := &sqlArgs{}
	where := []string{"m.session_id = " + args.add(sessionID), db.ListedChat, "m.deleted_at IS NULL"}
	if query.ConversationID != "" {
		where = append(where, "m.conversation_id = "+args.add(query.ConversationID))
	}
	if query.FromMe != nil {
		where = append(where, "m.from_me = "+args.add(*query.FromMe))
	}
	if !query.Since.IsZero() {
		where = append(where, "m.order_at >= "+args.add(query.Since))
	}
	if !query.Until.IsZero() {
		where = append(where, "m.order_at < "+args.add(query.Until))
	}
	if cursorAt != nil {
		at, id := args.add(*cursorAt), args.add(cursorID)
		where = append(where, "(m.order_at < "+at+" OR (m.order_at = "+at+" AND m.id < "+id+"))")
	}
	return strings.Join(append(where, searchText+" ~* "+args.add(pattern)), " AND "), args
}

// searchLetters has, for each letter that can have an accent, the class of all its forms, for the languages of the app.
// The capitals are here too: with the locale C, PostgreSQL ignores the case only in ASCII.
var searchLetters = func() map[rune]string {
	const accents = "\u0300\u0301\u0302\u0303\u0308\u030a\u0327" // from the grave accent to the cedilla
	letters := map[rune]string{}
	for _, base := range []string{"aA", "cC", "eE", "iI", "nN", "oO", "uU"} {
		same := []rune(base)
		for _, letter := range base {
			for _, accent := range accents {
				if whole := []rune(norm.NFC.String(string([]rune{letter, accent}))); len(whole) == 1 {
					same = append(same, whole[0])
				}
			}
		}
		for _, letter := range same {
			letters[letter] = "[" + string(same) + "]" + combining + "*"
		}
	}
	return letters
}()

// anySpace names the spaces that do not break a line, because \s has them only in some locales. Prices use them.
const anySpace = "[\\s\u00a0\u2007\u202f]+"

// combining matches the accents that some keyboards send as a character after the letter.
const combining = "[\u0300-\u036f]"

// searchPattern is a regular expression that finds the text anywhere, without looking at case, accents or the kind of
// space. In half a million messages it takes as long as ILIKE, while removing the accents of every text took 20 times
// that. It is empty for a text without characters.
func searchPattern(text string) string {
	var out strings.Builder
	for i, word := range strings.Fields(norm.NFC.String(text)) {
		if i > 0 {
			out.WriteString(anySpace)
		}
		for _, letter := range word {
			switch class := searchLetters[letter]; {
			case class != "":
				out.WriteString(class)
			case letter < 0x80 && !isWordLetter(letter):
				out.WriteString(`\` + string(letter))
			default:
				out.WriteRune(letter)
			}
		}
	}
	return out.String()
}

func isWordLetter(r rune) bool {
	return r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z'
}
