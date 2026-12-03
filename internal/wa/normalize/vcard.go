package normalize

import (
	"regexp"
	"strings"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/jsutil"
)

// ParsedVCard is the subset of a vCard WhatsApp shares.
type ParsedVCard struct {
	Name         *string      `json:"name"`
	FirstName    *string      `json:"firstName"`
	LastName     *string      `json:"lastName"`
	Phones       []VCardPhone `json:"phones"`
	Emails       []string     `json:"emails"`
	Organization *string      `json:"organization"`
}

// VCardPhone is one TEL line.
type VCardPhone struct {
	Number string   `json:"number"`
	WAID   *string  `json:"waid"`
	Types  []string `json:"types"`
}

// SharedContact is a contact card on a message. VCard is the original text.
type SharedContact struct {
	Name   *string      `json:"name"`
	VCard  *string      `json:"vcard"`
	Parsed *ParsedVCard `json:"parsed"`
}

// VCardInput is the contact sent as a vCard. A nil DisplayName falls back to
// the first and last name; an empty string is kept.
type VCardInput struct {
	FirstName    string
	LastName     string
	WUID         string
	DisplayName  *string
	Organization string
	Email        string
	URL          string
}

var (
	undefinedText = regexp.MustCompile(`(?i)^(undefined|null)$`)
	encodingParam = regexp.MustCompile(`(?i)^ENCODING=`)
	digitsOnly    = regexp.MustCompile(`^\d+$`)
	telPrefix     = regexp.MustCompile(`(?i)^tel:`)
	mailtoPrefix  = regexp.MustCompile(`(?i)^mailto:`)
	quotedParam   = regexp.MustCompile(`^"(.*)"$`)
	phoneWUID     = regexp.MustCompile(`^(\d+)@s\.whatsapp\.net$`)
)

// ParseVCard reads the fields WhatsApp uses. Anything it cannot read returns nil
// and leaves the original text with the caller.
func ParseVCard(vcard string) *ParsedVCard {
	text := jsutil.Trim(vcard)
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	text = unfoldVCard(text)
	lines := strings.Split(text, "\n")
	if len(lines) == 0 || !isCardEdge(lines[0], "BEGIN:VCARD") || !isCardEdge(lines[len(lines)-1], "END:VCARD") {
		return nil
	}
	result := &ParsedVCard{Phones: []VCardPhone{}, Emails: []string{}}
	var structured *string
	recognized := false
	for _, line := range lines[1 : len(lines)-1] {
		header, values := splitHead(line, ":")
		if header == "" || len(values) == 0 {
			continue
		}
		property, parameters := splitHead(header, ";")
		field := lastDot(property)
		if field == "BEGIN" || field == "END" {
			return nil
		}
		if field != "FN" && field != "N" && field != "TEL" && field != "EMAIL" && field != "ORG" {
			continue
		}
		for _, parameter := range parameters {
			if encodingParam.MatchString(parameter) {
				return nil
			}
		}
		rawValue := strings.Join(values, ":")
		value := contactText(unescapeVCard(rawValue))
		if value == nil {
			continue
		}
		recognized = true
		switch field {
		case "FN":
			result.Name = value
		case "N":
			parts := splitVCard(rawValue, ";")
			family := partText(parts, 0)
			given := partText(parts, 1)
			additional := partText(parts, 2)
			prefix := partText(parts, 3)
			suffix := partText(parts, 4)
			result.FirstName = given
			result.LastName = family
			structured = joinNames(prefix, given, additional, family, suffix)
		case "TEL":
			result.Phones = append(result.Phones, phoneFrom(parameters, *value))
		case "EMAIL":
			result.Emails = append(result.Emails, mailtoPrefix.ReplaceAllString(*value, ""))
		case "ORG":
			result.Organization = organizationFrom(rawValue)
		}
	}
	if !recognized {
		return nil
	}
	if result.Name == nil {
		result.Name = structured
	}
	return result
}

// NormalizeVCardContact keeps the original vCard and prefers a real display name.
func NormalizeVCardContact(displayName, vcard *string) SharedContact {
	var card *string
	if vcard != nil {
		card = vcard
	}
	var parsed *ParsedVCard
	if card != nil {
		parsed = ParseVCard(*card)
	}
	name := contactText(deref(displayName))
	if name == nil && parsed != nil {
		name = parsed.Name
	}
	return SharedContact{Name: name, VCard: card, Parsed: parsed}
}

// CreateVCard builds the vCard the send path stores. The URL is copied as given.
func CreateVCard(contact VCardInput) (string, error) {
	match := phoneWUID.FindStringSubmatch(contact.WUID)
	if match == nil {
		return "", apperr.BadRequest("Contact must have a phone-number WhatsApp JID")
	}
	if strings.ContainsAny(contact.URL, "\r\n") {
		return "", apperr.BadRequest("Contact URL must not contain line breaks")
	}
	display := contact.FirstName + " " + contact.LastName
	if contact.DisplayName != nil {
		display = *contact.DisplayName
	}
	waid := match[1]
	var b strings.Builder
	b.WriteString("BEGIN:VCARD\nVERSION:3.0\nN:")
	b.WriteString(escapeVCardText(contact.LastName))
	b.WriteByte(';')
	b.WriteString(escapeVCardText(contact.FirstName))
	b.WriteString(";;;\nFN:")
	b.WriteString(escapeVCardText(display))
	if contact.Organization != "" {
		b.WriteString("\nORG:")
		b.WriteString(escapeVCardText(contact.Organization))
		b.WriteByte(';')
	}
	if contact.Email != "" {
		b.WriteString("\nEMAIL:")
		b.WriteString(escapeVCardText(contact.Email))
	}
	if contact.URL != "" {
		b.WriteString("\nURL:")
		b.WriteString(contact.URL)
	}
	b.WriteString("\nTEL;type=CELL;type=VOICE;waid=")
	b.WriteString(waid)
	b.WriteString(":+")
	b.WriteString(waid)
	b.WriteString("\nEND:VCARD")
	return b.String(), nil
}

func phoneFrom(parameters []string, value string) VCardPhone {
	var types []string
	seen := map[string]struct{}{}
	var waid *string
	for _, parameter := range parameters {
		separator := strings.IndexByte(parameter, '=')
		key := "TYPE"
		parameterValue := parameter
		if separator >= 0 {
			key = strings.ToUpper(parameter[:separator])
			parameterValue = parameter[separator+1:]
		}
		parameterValue = quotedParam.ReplaceAllString(parameterValue, "$1")
		if key == "TYPE" {
			for _, item := range strings.Split(parameterValue, ",") {
				item = strings.ToUpper(jsutil.Trim(item))
				if item == "" {
					continue
				}
				if _, ok := seen[item]; ok {
					continue
				}
				seen[item] = struct{}{}
				types = append(types, item)
			}
		}
		if key == "WAID" && digitsOnly.MatchString(parameterValue) {
			waid = &parameterValue
		}
	}
	if types == nil {
		types = []string{}
	}
	return VCardPhone{Number: telPrefix.ReplaceAllString(value, ""), WAID: waid, Types: types}
}

func organizationFrom(raw string) *string {
	var parts []string
	for _, part := range splitVCard(raw, ";") {
		part = jsutil.Trim(unescapeVCard(part))
		if part == "" {
			continue
		}
		parts = append(parts, part)
	}
	if len(parts) == 0 {
		return nil
	}
	joined := strings.Join(parts, " / ")
	return &joined
}

func joinNames(parts ...*string) *string {
	var kept []string
	for _, part := range parts {
		if part == nil {
			continue
		}
		kept = append(kept, *part)
	}
	if len(kept) == 0 {
		return nil
	}
	joined := strings.Join(kept, " ")
	return &joined
}

func partText(parts []string, index int) *string {
	if index >= len(parts) {
		return nil
	}
	return contactText(unescapeVCard(parts[index]))
}

func contactText(value string) *string {
	text := jsutil.Trim(value)
	if text == "" || undefinedText.MatchString(text) {
		return nil
	}
	return &text
}

func unescapeVCard(value string) string {
	var b strings.Builder
	runes := []rune(value)
	for i := 0; i < len(runes); i++ {
		if runes[i] != '\\' || i+1 >= len(runes) {
			b.WriteRune(runes[i])
			continue
		}
		switch runes[i+1] {
		case 'n', 'N':
			b.WriteByte('\n')
		case ',', ';', '\\':
			b.WriteRune(runes[i+1])
		default:
			b.WriteRune('\\')
			b.WriteRune(runes[i+1])
		}
		i++
	}
	return b.String()
}

func splitVCard(value, delimiter string) []string {
	delim := []rune(delimiter)
	if len(delim) != 1 {
		return []string{value}
	}
	d := delim[0]
	runes := []rune(value)
	var parts []string
	start := 0
	quoted := false
	for i := 0; i < len(runes); i++ {
		if runes[i] == '\\' {
			i++
			continue
		}
		if runes[i] == '"' {
			quoted = !quoted
		}
		if runes[i] != d || quoted {
			continue
		}
		parts = append(parts, string(runes[start:i]))
		start = i + 1
	}
	parts = append(parts, string(runes[start:]))
	return parts
}

func splitHead(value, delimiter string) (string, []string) {
	parts := splitVCard(value, delimiter)
	if len(parts) == 0 {
		return "", nil
	}
	if len(parts) == 1 {
		return parts[0], nil
	}
	return parts[0], parts[1:]
}

func lastDot(property string) string {
	parts := strings.Split(property, ".")
	return strings.ToUpper(parts[len(parts)-1])
}

func isCardEdge(line, want string) bool {
	return strings.EqualFold(jsutil.Trim(line), want)
}

func unfoldVCard(text string) string {
	var b strings.Builder
	runes := []rune(text)
	for i := 0; i < len(runes); i++ {
		if runes[i] == '\n' && i+1 < len(runes) && (runes[i+1] == ' ' || runes[i+1] == '\t') {
			i++
			continue
		}
		b.WriteRune(runes[i])
	}
	return b.String()
}

func escapeVCardText(value string) string {
	value = strings.ReplaceAll(value, `\`, `\\`)
	value = strings.ReplaceAll(value, "\r\n", `\n`)
	value = strings.ReplaceAll(value, "\r", `\n`)
	value = strings.ReplaceAll(value, "\n", `\n`)
	value = strings.ReplaceAll(value, ";", `\;`)
	value = strings.ReplaceAll(value, ",", `\,`)
	return value
}
