package wa

import "strings"

// baileysJSONExceptions are proto JSON names the capital-run rule does not
// spell the way Baileys' WAProto.proto does. Values are those Baileys names.
var baileysJSONExceptions = map[string]string{
	"faviconMmsMetadata":  "faviconMMSMetadata",
	"thumbnailCDNURL":     "thumbnailCdnUrl",
	"profilePhotoCDNURL":  "profilePhotoCdnUrl",
	"faviconCDNURL":       "faviconCdnUrl",
	"keyIDs":              "keyIds",
	"imageURLs":           "imageUrls",
	"messageC2STimestamp": "messageC2STimestamp",
	// whatsmeow lengthened Baileys' field 2. The capital-run rule does not shorten it.
	"oldestMessageTimestampInWindow": "oldestMessageTimestamp",
}

// BaileysJSONName turns one protojson object key into the Baileys spelling.
// protojson keeps WhatsApp's acronyms (URL, JPEGThumbnail, SHA256, ID, PTT).
// A leading run of capitals is lower-cased, except its last capital starts the
// next word when a lower-case letter follows. A later run of capitals and digits
// becomes Title case the same way.
func BaileysJSONName(name string) string {
	if alt, ok := baileysJSONExceptions[name]; ok {
		return alt
	}
	return spellBaileysName(name)
}

func spellBaileysName(name string) string {
	var b strings.Builder
	b.Grow(len(name))
	leading := true
	for i := 0; i < len(name); {
		if !isUpperASCII(name[i]) {
			b.WriteByte(name[i])
			if isLowerASCII(name[i]) {
				leading = false
			}
			i++
			continue
		}
		j := i + 1
		for j < len(name) && (isUpperASCII(name[j]) || isDigitASCII(name[j])) {
			j++
		}
		run := name[i:j]
		if j < len(name) && isLowerASCII(name[j]) {
			if last := lastUpperASCII(run); last > 0 {
				b.WriteString(recaseRun(run[:last], leading))
				b.WriteByte(run[last])
				leading = false
				i = j
				continue
			}
		}
		b.WriteString(recaseRun(run, leading))
		leading = false
		i = j
	}
	return b.String()
}

func recaseRun(run string, leading bool) string {
	if run == "" {
		return ""
	}
	if leading {
		return strings.ToLower(run)
	}
	lower := strings.ToLower(run)
	return strings.ToUpper(lower[:1]) + lower[1:]
}

func lastUpperASCII(run string) int {
	last := -1
	for i := 0; i < len(run); i++ {
		if isUpperASCII(run[i]) {
			last = i
		}
	}
	return last
}

func isUpperASCII(c byte) bool { return c >= 'A' && c <= 'Z' }
func isLowerASCII(c byte) bool { return c >= 'a' && c <= 'z' }
func isDigitASCII(c byte) bool { return c >= '0' && c <= '9' }
