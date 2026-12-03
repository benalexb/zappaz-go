package normalize

import (
	"net/url"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Unicode whitespace from §13.1. Go's \s is ASCII-only; the TypeScript \s is not.
const spaceClass = `\t\n\v\f\r \x{00a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}`

var tokenPattern = regexp.MustCompile(`(?i)` +
	"```((?s:.+?))```" +
	"|`([^`\r\n]+)`" +
	`|\*([^` + spaceClass + `*](?:[^*]*[^` + spaceClass + `*])?)\*` +
	`|_([^` + spaceClass + `_](?:[^_]*[^` + spaceClass + `_])?)_` +
	`|~([^` + spaceClass + `~](?:[^~]*[^` + spaceClass + `~])?)~` +
	`|https?://[^` + spaceClass + "<>\"'`]+")

// part is one formatted span. Only kind and children matter for link detection.
type part struct {
	kind     string
	children []part
}

// HasWhatsAppLink reports a parseable http(s) URL outside code spans.
// Bold, italic and strike are searched. A URL with user info is not a link.
func HasWhatsAppLink(text string) bool {
	if text == "" {
		return false
	}
	return containsLink(parseWhatsAppText(text))
}

func containsLink(parts []part) bool {
	for _, item := range parts {
		if item.kind == "link" || containsLink(item.children) {
			return true
		}
	}
	return false
}

func parseWhatsAppText(text string) []part {
	var parts []part
	cursor := 0
	for _, loc := range tokenPattern.FindAllStringSubmatchIndex(text, -1) {
		offset := loc[0]
		if offset < cursor {
			continue
		}
		if offset > cursor {
			parts = append(parts, part{kind: "text"})
		}
		raw := text[loc[0]:loc[1]]
		cursor = loc[1]
		if isHTTP(raw) {
			value := linkText(raw)
			if safeHTTP(value) {
				parts = append(parts, part{kind: "link"})
			} else {
				parts = append(parts, part{kind: "text"})
			}
			continue
		}
		marker, _ := utf8.DecodeRuneInString(raw)
		before := runeAt(text, offset, -1)
		after := runeAt(text, cursor, 0)
		code := group(text, loc, 1)
		if code == "" {
			code = group(text, loc, 2)
		}
		valid := code != "" && before != '`' && after != '`'
		if code == "" {
			valid = !wordRune(before) && !wordRune(after) && before != marker && after != marker
		}
		if !valid {
			parts = append(parts, part{kind: "text"})
			continue
		}
		if code != "" {
			parts = append(parts, part{kind: "code"})
			continue
		}
		inner := group(text, loc, 3)
		if inner == "" {
			inner = group(text, loc, 4)
		}
		if inner == "" {
			inner = group(text, loc, 5)
		}
		parts = append(parts, part{kind: "style", children: parseWhatsAppText(inner)})
	}
	if cursor < len(text) {
		parts = append(parts, part{kind: "text"})
	}
	return parts
}

func group(text string, loc []int, n int) string {
	start, end := loc[n*2], loc[n*2+1]
	if start < 0 || end < 0 {
		return ""
	}
	return text[start:end]
}

func runeAt(text string, bytePos, dir int) rune {
	if dir < 0 {
		if bytePos == 0 {
			return 0
		}
		r, _ := utf8.DecodeLastRuneInString(text[:bytePos])
		return r
	}
	if bytePos >= len(text) {
		return 0
	}
	r, _ := utf8.DecodeRuneInString(text[bytePos:])
	return r
}

func wordRune(r rune) bool {
	if r == 0 {
		return false
	}
	return unicode.IsLetter(r) || unicode.IsNumber(r)
}

func isHTTP(raw string) bool {
	return strings.HasPrefix(strings.ToLower(raw), "http://") || strings.HasPrefix(strings.ToLower(raw), "https://")
}

func safeHTTP(value string) bool {
	parsed, err := url.Parse(value)
	if err != nil || parsed.Host == "" || parsed.User != nil {
		return false
	}
	return strings.EqualFold(parsed.Scheme, "http") || strings.EqualFold(parsed.Scheme, "https")
}

// linkText drops trailing punctuation and unmatched closing brackets.
func linkText(raw string) string {
	closing := map[rune]rune{'(': ')', '[': ']', '{': '}'}
	excess := map[rune]int{')': 0, ']': 0, '}': 0}
	for _, character := range raw {
		if end, ok := closing[character]; ok {
			excess[end]--
			continue
		}
		if _, ok := excess[character]; ok {
			excess[character]++
		}
	}
	runes := []rune(raw)
	end := len(runes)
	for end > 0 {
		character := runes[end-1]
		if strings.ContainsRune(".,!?;:", character) {
			end--
			continue
		}
		if excess[character] > 0 {
			excess[character]--
			end--
			continue
		}
		break
	}
	return string(runes[:end])
}
