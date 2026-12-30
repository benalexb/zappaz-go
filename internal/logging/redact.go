package logging

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/jsutil"
)

const (
	redacted = "[REDACTED]"
	maxDepth = 8
	maxItems = 100
)

var (
	pemRE    = regexp.MustCompile(`(?s)-----BEGIN [^\n]*?-----.*?-----END [^-]+-----`)
	bearerRE = regexp.MustCompile(`(?i)\b(?:Bearer|Basic)\s+[^\s,;"']+`)
	// The keys of Zappaz, and those of the AI providers, such as sk-ant-… and sk-or-….
	apiKeyRE     = regexp.MustCompile(`\bzappaz_[A-Za-z0-9_-]+|\bsk-[A-Za-z0-9_-]{8,}`)
	urlRE        = regexp.MustCompile(`(?i)https?://[^\s<>"']+`)
	secretPairRE = regexp.MustCompile(`(?i)\b(password|secret|token|api[-_]?key|authorization|cookie)\s*[:=]\s*[^\s,;]+`)
	sensitiveKey = regexp.MustCompile(`(?:password|secret|token|apikey|authorization|cookie|credential|key$|registrationid|signalidentities|pairingcode|routinginfo|qrcode)`)
	payloadKeys  = map[string]struct{}{
		"body": {}, "payload": {}, "raw": {}, "rawcontent": {}, "content": {},
		"data": {}, "message": {}, "stack": {}, "config": {}, "creds": {}, "qr": {},
	}
)

// SanitizeText applies the log-sanitizer.ts replacements, then caps the result at 2,048 UTF-16 units.
func SanitizeText(s string) string {
	s = pemRE.ReplaceAllString(s, redacted)
	s = bearerRE.ReplaceAllString(s, redacted)
	s = apiKeyRE.ReplaceAllString(s, redacted)
	s = urlRE.ReplaceAllStringFunc(s, redactURL)
	s = secretPairRE.ReplaceAllString(s, "$1="+redacted)
	return jsutil.TruncateUTF16(s, 2048)
}

func redactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Hostname() == "" {
		return redacted
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return redacted
	}
	host := strings.ToLower(u.Hostname())
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	origin := scheme + "://" + host
	if port := u.Port(); port != "" && !defaultHTTPPort(scheme, port) {
		origin += ":" + port
	}
	return origin + "/" + redacted
}

// Redacting wraps next so every message and attribute is sanitized, including With attrs.
func Redacting(next slog.Handler) slog.Handler {
	return &redactingHandler{next: next}
}

type redactingHandler struct{ next slog.Handler }

func (h *redactingHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.next.Enabled(ctx, level)
}

func (h *redactingHandler) Handle(ctx context.Context, r slog.Record) error {
	nr := slog.NewRecord(r.Time, r.Level, SanitizeText(r.Message), r.PC)
	r.Attrs(func(a slog.Attr) bool {
		nr.AddAttrs(sanitizeAttr(a, 0))
		return true
	})
	return h.next.Handle(ctx, nr)
}

func (h *redactingHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	clean := make([]slog.Attr, len(attrs))
	for i, attr := range attrs {
		clean[i] = sanitizeAttr(attr, 0)
	}
	return &redactingHandler{next: h.next.WithAttrs(clean)}
}

func (h *redactingHandler) WithGroup(name string) slog.Handler {
	return &redactingHandler{next: h.next.WithGroup(name)}
}

func sanitizeAttr(a slog.Attr, depth int) slog.Attr {
	a.Value = a.Value.Resolve()
	if keySensitive(a.Key, a.Value) {
		return slog.String(a.Key, redacted)
	}
	return slog.Attr{Key: a.Key, Value: sanitizeSlog(a.Value, depth)}
}

func keySensitive(key string, v slog.Value) bool {
	normalized := normalizeKey(key)
	if sensitiveKey.MatchString(normalized) {
		return true
	}
	if _, ok := payloadKeys[normalized]; ok {
		return true
	}
	return stringlyErrorKey(normalized) && v.Kind() == slog.KindString
}

func stringlyErrorKey(normalized string) bool {
	return normalized == "error" || normalized == "err" || normalized == "cause"
}

func normalizeKey(key string) string {
	var b strings.Builder
	for _, r := range key {
		switch {
		case r >= 'A' && r <= 'Z':
			b.WriteByte(byte(r - 'A' + 'a'))
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		}
	}
	return b.String()
}

func sanitizeSlog(v slog.Value, depth int) slog.Value {
	switch v.Kind() {
	case slog.KindString:
		return slog.StringValue(SanitizeText(v.String()))
	case slog.KindTime:
		return slog.StringValue(formatTime(v.Time()))
	case slog.KindGroup:
		if depth >= maxDepth {
			return slog.StringValue(redacted)
		}
		gs := v.Group()
		if len(gs) > maxItems {
			gs = gs[:maxItems]
		}
		out := make([]slog.Attr, len(gs))
		for i, g := range gs {
			out[i] = sanitizeAttr(g, depth+1)
		}
		return slog.GroupValue(out...)
	case slog.KindAny:
		return slog.AnyValue(sanitizeDecoded(v.Any(), depth))
	default:
		return v
	}
}

func sanitizeDecoded(val any, depth int) any {
	switch x := val.(type) {
	case nil:
		return nil
	case string:
		return SanitizeText(x)
	case []byte:
		return "[BINARY]"
	case time.Time:
		return formatTime(x)
	case error:
		return errorObject(x)
	case map[string]any:
		if depth >= maxDepth {
			return redacted
		}
		return sanitizeRecord(x, depth+1)
	case []any:
		if depth >= maxDepth {
			return redacted
		}
		if len(x) > maxItems {
			x = x[:maxItems]
		}
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = sanitizeDecoded(item, depth+1)
		}
		return out
	case bool, float64, int, int64, uint64, json.Number:
		return x
	default:
		raw, err := json.Marshal(x)
		if err != nil {
			return redacted
		}
		var decoded any
		if err := json.Unmarshal(raw, &decoded); err != nil {
			return redacted
		}
		return sanitizeDecoded(decoded, depth)
	}
}

func sanitizeRecord(m map[string]any, depth int) map[string]any {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	if len(keys) > maxItems {
		keys = keys[:maxItems]
	}
	out := make(map[string]any, len(keys))
	for _, key := range keys {
		val := m[key]
		if mapKeySensitive(key, val) {
			out[key] = redacted
			continue
		}
		out[key] = sanitizeDecoded(val, depth)
	}
	return out
}

func mapKeySensitive(key string, val any) bool {
	normalized := normalizeKey(key)
	if sensitiveKey.MatchString(normalized) {
		return true
	}
	if _, ok := payloadKeys[normalized]; ok {
		return true
	}
	_, isString := val.(string)
	return stringlyErrorKey(normalized) && isString
}

func errorObject(err error) map[string]any {
	innermost := err
	for {
		next := errors.Unwrap(innermost)
		if next == nil {
			break
		}
		innermost = next
	}
	out := map[string]any{
		"type":    fmt.Sprintf("%T", innermost),
		"message": SanitizeText(err.Error()),
	}
	if code := errorCode(err); code != "" {
		out["code"] = code
	}
	return out
}

func errorCode(err error) string {
	var appErr *apperr.Error
	if errors.As(err, &appErr) && appErr.Code != "" {
		return string(appErr.Code)
	}
	var state interface{ SQLState() string }
	if errors.As(err, &state) && state != nil && state.SQLState() != "" {
		return state.SQLState()
	}
	return ""
}

func defaultHTTPPort(scheme, port string) bool {
	if scheme == "https" && port == "443" {
		return true
	}
	return scheme == "http" && port == "80"
}

func formatTime(t time.Time) string {
	return t.UTC().Truncate(time.Millisecond).Format("2006-01-02T15:04:05.000Z")
}
