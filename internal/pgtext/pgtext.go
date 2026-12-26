// Package pgtext handles text from WhatsApp that PostgreSQL refuses: a NUL character, and bytes that are not UTF-8.
package pgtext

import (
	"bytes"
	"encoding/json"
	"strings"
	"unicode/utf8"
)

// Valid reports whether PostgreSQL stores s unchanged. An identifier that is not valid has to be refused and not
// cleaned, because Clean can make two of them equal.
func Valid(s string) bool {
	return utf8.ValidString(s) && strings.IndexByte(s, 0) < 0
}

// Clean replaces each NUL and each byte that is not UTF-8 with U+FFFD, as encoding/json does with such bytes.
func Clean(s string) string {
	// strings.Map itself turns a byte that is not UTF-8 into U+FFFD.
	return strings.Map(func(r rune) rune {
		if r == 0 {
			return utf8.RuneError
		}
		return r
	}, s)
}

// CleanPtr is Clean for an optional value. It does not change the string that s points to.
func CleanPtr(s *string) *string {
	if s == nil {
		return nil
	}
	out := Clean(*s)
	return &out
}

// CleanJSON does what Clean does in every key and string of a document. raw is the output of encoding/json, which
// has already replaced the bytes that are not UTF-8.
func CleanJSON(raw json.RawMessage) json.RawMessage {
	nul := []byte(`\u0000`)
	if !bytes.Contains(raw, nul) {
		return raw
	}
	out := bytes.Clone(raw)
	for i := 0; i < len(out); i++ {
		if out[i] != '\\' {
			continue
		}
		if bytes.HasPrefix(out[i:], nul) {
			copy(out[i:], `\ufffd`)
		}
		i++ // so that the second backslash of \\ does not start an escape: \\u0000 is the text \u0000
	}
	return out
}
