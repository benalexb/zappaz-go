package auth

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"regexp"
	"strings"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/jsutil"
	"github.com/benalexb/zappaz-go/internal/limits"
)

// Same shape as the config parser. Sign-in and admin creation share it.
var emailRE = regexp.MustCompile(`^(?:[A-Za-z0-9_'+\-]+\.)*[A-Za-z0-9_'+\-]*[A-Za-z0-9_+-]@(?:[A-Za-z0-9][A-Za-z0-9\-]*\.)+[A-Za-z]{2,}$`)

var phoneRE = regexp.MustCompile(`^\d{7,15}$`)

func (a *Auth) readObject(w http.ResponseWriter, r *http.Request) (map[string]any, bool) {
	if r.Body == nil || r.ContentLength == 0 {
		return map[string]any{}, true
	}
	dec := json.NewDecoder(r.Body)
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		if errors.Is(err, io.EOF) {
			return map[string]any{}, true
		}
		if a.writeBodyFault(w, r, err) {
			return nil, false
		}
		writeMsg(w, http.StatusBadRequest, apperr.CodeBadRequest, "Invalid JSON")
		return nil, false
	}
	obj, ok := v.(map[string]any)
	if !ok {
		writeMsg(w, http.StatusBadRequest, apperr.CodeBadRequest, "Invalid JSON")
		return nil, false
	}
	return obj, true
}

func (a *Auth) writeBodyFault(w http.ResponseWriter, r *http.Request, err error) bool {
	switch {
	case errors.Is(err, limits.ErrBodyTooLarge):
		a.writeErr(w, r, apperr.New(http.StatusRequestEntityTooLarge, apperr.CodePayloadTooLarge, "Request body exceeds the configured request limit"))
	case errors.Is(err, limits.ErrBodyTimeout):
		a.writeErr(w, r, apperr.New(http.StatusRequestTimeout, apperr.CodeRequestTimeout, "Request body read timed out"))
	case errors.Is(err, limits.ErrCapacity):
		a.writeErr(w, r, apperr.RateLimited("Resource capacity exceeded; retry later"))
	default:
		return false
	}
	return true
}

func strict(obj map[string]any, allowed ...string) bool {
	ok := map[string]struct{}{}
	for _, key := range allowed {
		ok[key] = struct{}{}
	}
	for key := range obj {
		if _, allowed := ok[key]; !allowed {
			return false
		}
	}
	return true
}

func strField(obj map[string]any, key string) (string, bool) {
	raw, ok := obj[key]
	if !ok {
		return "", false
	}
	s, ok := raw.(string)
	return s, ok
}

// optionalName reports a trimmed 1–100 character string.
// A missing key is valid and not present. A present key of the wrong shape is invalid.
func optionalName(obj map[string]any, key string) (value string, present, valid bool) {
	raw, present := obj[key]
	if !present {
		return "", false, true
	}
	s, ok := raw.(string)
	if !ok {
		return "", true, false
	}
	s = jsutil.Trim(s)
	n := jsutil.LenUTF16(s)
	if n < 1 || n > 100 {
		return "", true, false
	}
	return s, true, true
}

func validEmail(s string) bool {
	return emailRE.MatchString(s)
}

func lowerEmail(s string) string {
	return strings.ToLower(s)
}

func jsonInt(v any) (int64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	i, err := n.Int64()
	if err != nil {
		return 0, false
	}
	return i, true
}

func strPtr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
