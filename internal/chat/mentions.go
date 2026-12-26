package chat

import (
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/validate"
	"github.com/benalexb/zappaz-go/internal/wa/jidutil"
)

var (
	// mentionToken is how WhatsApp writes a mention in the text: the number of the JID after an @.
	mentionToken = regexp.MustCompile(`@(\d+)`)
	botJID       = regexp.MustCompile(`^\d+@bot$`)
)

// TakeMentions reads the optional mentions field of a send or an edit. Nil means that it was not sent.
func TakeMentions(v *validate.V) []string {
	return v.Strings("mentions", 128, 100)
}

// ResolveMentions turns the numbers and JIDs of TakeMentions into JIDs. Nil stays nil.
// Only a person or a bot, such as Meta AI, can be mentioned. A group or "abc" would go out and mention nobody.
func ResolveMentions(mentions []string) ([]string, error) {
	if mentions == nil {
		return nil, nil
	}
	out := make([]string, 0, len(mentions))
	for _, mention := range mentions {
		jid := jidutil.CreateJID(mention)
		if !botJID.MatchString(jid) {
			jid = jidutil.PrivateIdentifier(jid)
		}
		if jid == "" {
			return nil, apperr.BadRequest("Invalid JID")
		}
		out = append(out, jid)
	}
	return out, nil
}

// sameMentions reports whether both lists mention the same people. The order and repeated entries do not matter.
func sameMentions(a, b []string) bool {
	return maps.Equal(mentionSet(a), mentionSet(b))
}

func mentionSet(mentions []string) map[string]bool {
	set := map[string]bool{}
	for _, mention := range mentions {
		set[jidutil.NormalizedUser(mention)] = true
	}
	return set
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
