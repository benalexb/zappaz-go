package chat

import (
	"regexp"
	"slices"
	"strings"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/validate"
	"github.com/benalexb/zappaz-go/internal/wa/jidutil"
	"go.mau.fi/whatsmeow/types"
)

// mentionToken is how WhatsApp writes a mention in the text: the number of the JID after an @.
var mentionToken = regexp.MustCompile(`@(\d+)`)

// TakeMentions reads the optional mentions field of a send or an edit. Nil means that it was not sent.
func TakeMentions(v *validate.V) []string {
	return v.Strings("mentions", 128, 100)
}

// ResolveMentions turns the numbers and identifiers of TakeMentions into JIDs. Nil stays nil.
func ResolveMentions(mentions []string) ([]string, error) {
	if mentions == nil {
		return nil, nil
	}
	out := make([]string, 0, len(mentions))
	for _, mention := range mentions {
		parsed, err := ResolveJID(mention)
		if err != nil {
			return nil, err
		}
		out = append(out, parsed.String())
	}
	return out, nil
}

// ResolveJID is the JID of a number or an identifier that an API client sent.
func ResolveJID(number string) (types.JID, error) {
	parsed, err := types.ParseJID(jidutil.CreateJID(number))
	if err != nil {
		return types.JID{}, apperr.BadRequest("Invalid JID")
	}
	return parsed, nil
}

// keptMentions leaves out the mentions whose @number is in the text before the edit and not in the one after it.
// A mention without an @number notifies the person without showing it, so the texts say nothing about it and it stays.
func keptMentions(mentions []string, before, after string) []string {
	had, has := mentionedIn(before), mentionedIn(after)
	return slices.DeleteFunc(slices.Clone(mentions), func(mention string) bool {
		jid := jidutil.NormalizedUser(mention)
		user, _, _ := strings.Cut(jid, "@")
		return (had[user] || had[jid]) && !has[user] && !has[jid]
	})
}

// mentionedIn collects each @number of the text, and the JID that a send makes of it: CreateJID drops a digit of some
// numbers, so the JID of a mention can differ from the number in the text.
func mentionedIn(text string) map[string]bool {
	found := map[string]bool{}
	for _, token := range mentionToken.FindAllStringSubmatch(text, -1) {
		found[token[1]] = true
		found[jidutil.CreateJID(token[1])] = true
	}
	return found
}
