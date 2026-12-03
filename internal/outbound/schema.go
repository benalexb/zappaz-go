package outbound

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/benalexb/zappaz-go/internal/jsutil"
)

const outboundURLMax = 2048

// SchemaError is one zod-shaped failure from OutboundURL or MediaSource.
// Path is filled in by the route that owns the field.
type SchemaError struct {
	Code    string
	Message string
}

func (e *SchemaError) Error() string { return e.Message }

func schemaErr(code, message string) error {
	return &SchemaError{Code: code, Message: message}
}

// OutboundURL is the zod OutboundUrlSchema check: absolute URL, at most 2048 UTF-16 units, then ValidateURL.
func OutboundURL(value string) error {
	if !absoluteURL(value) {
		return schemaErr("invalid_format", "Invalid URL")
	}
	if jsutil.LenUTF16(value) > outboundURLMax {
		return schemaErr("too_big", "Too big: expected string to have <=2048 characters")
	}
	if _, err := ValidateURL(value); err != nil {
		return schemaErr("custom", ErrNotPermitted.Error())
	}
	return nil
}

func absoluteURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return false
	}
	return true
}

// MediaSource accepts a bounded base64 payload or a permitted http(s) URL.
// A value that looks like base64 and is too large fails here and is not tried as a URL.
func MediaSource(value string, maxBase64Chars, maxFileBytes int64) error {
	n := jsutil.LenUTF16(value)
	if n < 1 {
		return schemaErr("too_small", "Too small: expected string to have >=1 characters")
	}
	limit := maxBase64Chars + 1024
	if int64(n) > limit {
		return schemaErr("too_big", "Too big: expected string to have <="+strconv.FormatInt(limit, 10)+" characters")
	}
	stripped := mediaSourceDataPrefix.ReplaceAllString(value, "")
	if size, ok := base64PayloadSize(stripped); ok {
		if size > maxFileBytes {
			return schemaErr("custom", msgMediaSource)
		}
		return nil
	}
	if err := OutboundURL(value); err != nil {
		return schemaErr("custom", msgMediaSource)
	}
	return nil
}

const msgMediaSource = "Expected base64 media or a permitted HTTP/HTTPS URL"

var (
	mediaSourceDataPrefix = regexp.MustCompile(`^data:[\w.+/-]+;base64,`)
	decodeDataPrefix      = regexp.MustCompile(`^data:.*;base64,`)
	base64Alphabet        = regexp.MustCompile(`^[A-Za-z0-9+/]+={0,2}$`)
)

func base64PayloadSize(value string) (int64, bool) {
	if value == "" || len(value)%4 != 0 || !base64Alphabet.MatchString(value) {
		return 0, false
	}
	pad := 0
	if strings.HasSuffix(value, "==") {
		pad = 2
	} else if strings.HasSuffix(value, "=") {
		pad = 1
	}
	return int64(len(value)/4)*3 - int64(pad), true
}
