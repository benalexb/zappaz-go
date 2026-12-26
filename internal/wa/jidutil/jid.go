// Package jidutil ports the TypeScript JID helpers. It does not open a WhatsApp socket.
package jidutil

import (
	"regexp"
	"strconv"
	"strings"

	"github.com/benalexb/zappaz-go/internal/apperr"
)

var (
	brPhone  = regexp.MustCompile(`^(\d{2})(\d{2})\d(\d{8})$`)
	mxPhone  = regexp.MustCompile(`^(\d{2})\d(\d{10})$`)
	private  = regexp.MustCompile(`^\d+@(s\.whatsapp\.net|lid)$`)
	jsSpace  = regexp.MustCompile(`[\t\n\v\f\r \x{00a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}]`)
	nonDigit = regexp.MustCompile(`\D`)
	keepDash = regexp.MustCompile(`[^\d-]`)
)

// NormalizedUser ports Baileys jidNormalizedUser. A value with no @ is empty.
func NormalizedUser(s string) string {
	parts := strings.Split(s, "@")
	if len(parts) < 2 {
		return ""
	}
	user, server := parts[0], parts[1]
	if i := strings.IndexByte(user, ':'); i >= 0 {
		user = user[:i]
	}
	if i := strings.IndexByte(user, '_'); i >= 0 {
		user = user[:i]
	}
	if server == "c.us" {
		server = "s.whatsapp.net"
	}
	return user + "@" + server
}

// PrivateIdentifier is a phone or LID user JID. Anything else is empty.
func PrivateIdentifier(s string) string {
	jid := NormalizedUser(s)
	if private.MatchString(jid) {
		return jid
	}
	return ""
}

// ContactIdentifiers collects one phone and one LID. A second distinct value is a conflict.
func ContactIdentifiers(jids ...string) (phone, lid string, err error) {
	for _, value := range jids {
		jid := PrivateIdentifier(value)
		if jid == "" {
			continue
		}
		if strings.HasSuffix(jid, "@lid") {
			if lid != "" && lid != jid {
				return "", "", identityConflict()
			}
			lid = jid
			continue
		}
		user := strings.SplitN(jid, "@", 2)[0]
		if phone != "" && phone != user {
			return "", "", identityConflict()
		}
		phone = user
	}
	return phone, lid, nil
}

// MessageKey is the part of a message key that identifies a private contact.
type MessageKey struct {
	RemoteJID      string
	RemoteJIDAlt   string
	AddressingMode string
}

// MessageContactIdentifiers returns the primary private JID and its alternate.
// An addressing mode that disagrees with the primary is a conflict.
// A missing alternate is an empty string.
func MessageContactIdentifiers(key MessageKey) ([]string, error) {
	primary := PrivateIdentifier(key.RemoteJID)
	if primary == "" {
		return []string{}, nil
	}
	mode := "pn"
	if strings.HasSuffix(primary, "@lid") {
		mode = "lid"
	}
	if key.AddressingMode != "" && key.AddressingMode != mode {
		return nil, identityConflict()
	}
	return []string{primary, PrivateIdentifier(key.RemoteJIDAlt)}, nil
}

// IsStatusBroadcast reports the special status chat.
func IsStatusBroadcast(jid string) bool { return jid == "status@broadcast" }

// IsGroup reports a group JID.
func IsGroup(jid string) bool { return strings.HasSuffix(jid, "@g.us") }

// IsNewsletter reports a newsletter JID.
func IsNewsletter(jid string) bool { return strings.HasSuffix(jid, "@newsletter") }

// IsPrivate reports a phone or LID user JID.
func IsPrivate(jid string) bool {
	return strings.HasSuffix(jid, "@s.whatsapp.net") || strings.HasSuffix(jid, "@lid")
}

// CreateJID ports JidCreator.createJid.
func CreateJID(number string) string {
	if isJID(number) {
		return number
	}
	cleaned := cleanNumber(number)
	if strings.Contains(cleaned, "-") && len(cleaned) >= 24 {
		return keepDash.ReplaceAllString(cleaned, "") + "@g.us"
	}
	if strings.Contains(cleaned, "@broadcast") {
		return keepDash.ReplaceAllString(cleaned, "") + "@g.us"
	}
	digits := nonDigit.ReplaceAllString(cleaned, "")
	if len(digits) >= 18 {
		return digits + "@g.us"
	}
	digits = formatMXOrAR(digits)
	digits = formatBR(digits)
	return digits + "@s.whatsapp.net"
}

// OtherForm returns the other way to write a phone number: the long form of a number that CreateJID shortens, or the
// short one. Both belong to the same subscriber, and WhatsApp can know the account by either. It is empty for a number
// with one form.
func OtherForm(digits string) string {
	for _, country := range []struct{ code, extra string }{{"52", "1"}, {"54", "9"}} {
		if long := country.code + country.extra; len(digits) == 13 && strings.HasPrefix(digits, long) {
			return country.code + digits[3:]
		}
		if len(digits) == 12 && strings.HasPrefix(digits, country.code) {
			return country.code + country.extra + digits[2:]
		}
	}
	if len(digits) == 13 && strings.HasPrefix(digits, "55") && digits[4] == '9' {
		if short := formatBR(digits); short != digits {
			return short
		}
	}
	if len(digits) == 12 && strings.HasPrefix(digits, "55") {
		if long := digits[:4] + "9" + digits[4:]; formatBR(long) == digits {
			return long
		}
	}
	return ""
}

func isJID(number string) bool {
	return strings.Contains(number, "@g.us") ||
		strings.Contains(number, "@s.whatsapp.net") ||
		strings.Contains(number, "@lid") ||
		strings.HasSuffix(number, "@bot") ||
		strings.Contains(number, "@broadcast")
}

func cleanNumber(number string) string {
	number = jsSpace.ReplaceAllString(number, "")
	number = strings.ReplaceAll(number, "+", "")
	number = strings.ReplaceAll(number, "(", "")
	number = strings.ReplaceAll(number, ")", "")
	if i := strings.IndexByte(number, ':'); i >= 0 {
		number = number[:i]
	}
	if i := strings.IndexByte(number, '@'); i >= 0 {
		number = number[:i]
	}
	return number
}

// formatBR drops the digit between the DDD and the subscriber number when the
// TypeScript formatter does. The check uses the first digit of the last eight,
// which is what PhoneNumberFormatter.formatBRNumber implements.
func formatBR(jid string) string {
	match := brPhone.FindStringSubmatch(jid)
	if match == nil || match[1] != "55" {
		return jid
	}
	joker := int(match[3][0] - '0')
	ddd, err := strconv.Atoi(match[2])
	if err != nil || joker < 7 || ddd < 31 {
		return match[0]
	}
	return match[1] + match[2] + match[3]
}

func formatMXOrAR(jid string) string {
	match := mxPhone.FindStringSubmatch(jid)
	if match == nil {
		return jid
	}
	if match[1] == "52" || match[1] == "54" {
		return match[1] + match[2]
	}
	return jid
}

func identityConflict() error {
	return apperr.New(409, apperr.CodeContactIdentityConflict, "Conflicting WhatsApp contact identifiers; existing history was preserved")
}
