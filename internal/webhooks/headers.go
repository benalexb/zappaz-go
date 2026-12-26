package webhooks

import (
	"regexp"
	"strings"
	"unicode/utf16"
)

// SecretHeader is the header that carries the webhook secret.
const SecretHeader = "X-Zappaz-Webhook-Secret" //nolint:gosec // G101: header name, not a credential value.

const (
	headerKeyMax   = 100
	headerValueMax = 2048
	headerMaxKeys  = 20
	secretMax      = 2048
)

var headerName = regexp.MustCompile(`^[!#$%&'*+.^_` + "`" + `|~0-9A-Za-z-]+$`)

var forbiddenHeader = map[string]struct{}{
	"host": {}, "connection": {}, "content-length": {}, "transfer-encoding": {},
	"proxy-authorization": {}, "upgrade": {}, "x-zappaz-webhook-secret": {},
}

// ValidateSecret accepts nil. A string must be 1..2048 visible ASCII characters.
func ValidateSecret(secret *string) error {
	if secret == nil {
		return nil
	}
	if *secret == "" || utf16Len(*secret) > secretMax || !visibleASCII(*secret) {
		return errSecret
	}
	return nil
}

// ValidateHeaders checks user-supplied headers. The secret header is not allowed here.
func ValidateHeaders(headers map[string]string) error {
	if err := ValidateHeaderCount(len(headers)); err != nil {
		return err
	}
	for key, value := range headers {
		if _, banned := forbiddenHeader[strings.ToLower(key)]; banned {
			return errHeaderLimit
		}
		if err := ValidateHeader(key, value); err != nil {
			return err
		}
	}
	return nil
}

// ValidateHeaderCount lets a caller refuse too many headers before it checks each one.
func ValidateHeaderCount(n int) error {
	if n > headerMaxKeys {
		return errHeaderLimit
	}
	return nil
}

// ValidateHeader checks the syntax of one header, so that a caller can tell which one is wrong.
func ValidateHeader(key, value string) error {
	if !headerName.MatchString(key) || utf16Len(key) > headerKeyMax {
		return errHeaderName
	}
	if utf16Len(value) > headerValueMax || strings.ContainsAny(value, "\r\n") {
		return errHeaderValue
	}
	return nil
}

// MergeSecret adds the secret header when secret is non-empty.
// An empty secret leaves headers unchanged, including a secret key already present.
func MergeSecret(headers map[string]string, secret string) map[string]string {
	out := make(map[string]string, len(headers)+1)
	for key, value := range headers {
		out[key] = value
	}
	if secret != "" {
		out[SecretHeader] = secret
	}
	return out
}

// SplitSecret removes the canonical secret header and returns its value.
func SplitSecret(headers map[string]string) (map[string]string, *string) {
	out := make(map[string]string, len(headers))
	var secret *string
	for key, value := range headers {
		if key == SecretHeader {
			if value != "" {
				copied := value
				secret = &copied
			}
			continue
		}
		out[key] = value
	}
	return out, secret
}

func visibleASCII(value string) bool {
	for _, r := range value {
		if r < 0x21 || r > 0x7e {
			return false
		}
	}
	return true
}

func utf16Len(value string) int {
	return len(utf16.Encode([]rune(value)))
}
