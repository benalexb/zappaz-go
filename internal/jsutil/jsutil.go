// Package jsutil matches the JavaScript string operations the TypeScript server uses on user text.
package jsutil

import "strings"

// LenUTF16 counts UTF-16 code units, matching JavaScript string length and zod `.max`.
func LenUTF16(s string) int {
	n := 0
	for _, r := range s {
		n++
		if r > 0xFFFF {
			n++
		}
	}
	return n
}

// TruncateUTF16 keeps the longest prefix of at most n UTF-16 code units.
// It never emits a lone surrogate, unlike JavaScript's slice.
func TruncateUTF16(s string, n int) string {
	if n <= 0 {
		return ""
	}
	used := 0
	for i, r := range s {
		w := 1
		if r > 0xFFFF {
			w = 2
		}
		if used+w > n {
			return s[:i]
		}
		used += w
	}
	return s
}

// Trim strips the JavaScript `\s` class from both ends.
// strings.TrimSpace is not the same: it removes U+0085 and keeps U+FEFF.
func Trim(s string) string {
	return strings.TrimFunc(s, isJSSpace)
}

func isJSSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ',
		'\u00a0', '\u1680', '\u2028', '\u2029', '\u202f', '\u205f', '\u3000', '\ufeff':
		return true
	default:
		return r >= 0x2000 && r <= 0x200a
	}
}

// EncodeURIComponent percent-encodes UTF-8 bytes the way JavaScript does.
// url.PathEscape and QueryEscape keep a different set of characters.
func EncodeURIComponent(s string) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if isURIUnreserved(c) {
			b.WriteByte(c)
			continue
		}
		b.WriteByte('%')
		b.WriteByte(hex[c>>4])
		b.WriteByte(hex[c&0x0F])
	}
	return b.String()
}

func isURIUnreserved(c byte) bool {
	switch {
	case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		return true
	default:
		switch c {
		case '-', '_', '.', '!', '~', '*', '\'', '(', ')':
			return true
		default:
			return false
		}
	}
}
