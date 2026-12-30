package logging

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestSanitizeText(t *testing.T) {
	t.Parallel()
	pem := "before -----BEGIN PRIVATE KEY-----\nline\n-----END PRIVATE KEY----- after"
	if got := SanitizeText(pem); got != "before [REDACTED] after" {
		t.Fatalf("pem: %q", got)
	}
	msg := "Bearer synthetic-bearer zappaz_synthetic_key password=synthetic-inline https://user:pass@example.com/private?secret=synthetic-query"
	got := SanitizeText(msg)
	for _, secret := range []string{"synthetic-bearer", "synthetic_key", "synthetic-inline", "user:pass", "private", "synthetic-query"} {
		if strings.Contains(got, secret) {
			t.Fatalf("leaked %s in %s", secret, got)
		}
	}
	if !strings.Contains(got, "https://example.com/[REDACTED]") || !strings.Contains(got, "password=[REDACTED]") {
		t.Fatalf("%s", got)
	}
	for _, key := range []string{"sk-ant-api03-Ab_9-zZ0", "sk-or-v1-0123456789abcdef", "sk-proj-AbCdEfGh1234"} {
		if got := SanitizeText("Incorrect API key provided: " + key + ". See the page"); got != "Incorrect API key provided: [REDACTED]. See the page" {
			t.Fatalf("provider key: %s", got)
		}
	}
	if got := SanitizeText("task-0123456789 failed"); got != "task-0123456789 failed" {
		t.Fatalf("not a key: %s", got)
	}
	if got := SanitizeText("see https://Example.COM:8443/a and http://localhost:80/x"); got != "see https://example.com:8443/[REDACTED] and http://localhost/[REDACTED]" {
		t.Fatalf("origins: %s", got)
	}
	if got := SanitizeText("see http://[::1]:8080/secret"); got != "see http://[::1]:8080/[REDACTED]" {
		t.Fatalf("ipv6: %s", got)
	}
	long := strings.Repeat("a", 2047) + "😀"
	if got := SanitizeText(long); got != strings.Repeat("a", 2047) {
		t.Fatalf("truncate len %d", len([]rune(got)))
	}
	if n := len([]rune(SanitizeText(strings.Repeat("é", 3000)))); n != 2048 {
		t.Fatalf("utf16 cap produced %d runes", n)
	}
}

func TestRedactsKeysPayloadsAndURLs(t *testing.T) {
	buf := Capture(t)
	logger := slog.Default()
	child := logger.With(
		slog.String("cookie", "synthetic-cookie"),
		slog.String("apiKey", "synthetic-api-key"),
	)
	err := fmt.Errorf("load device: %w", &pgconn.PgError{Code: "P2002", Message: "duplicate"})
	child.Info("Operation failed",
		slog.String("sessionId", "session-test"),
		slog.Any("err", err),
		slog.Any("extra", map[string]any{
			"password": "synthetic-password",
			"token":    "synthetic-token",
			"qrCode":   "synthetic-qr",
			"creds":    map[string]any{"noiseKey": "synthetic-noise"},
			"data":     "synthetic-payload",
			"binary":   []byte("synthetic-binary"),
			"url":      "https://user:synthetic-url-pass@example.com/private-secret?key=synthetic-query#synthetic-fragment",
			"nested": []any{map[string]any{
				"headers": map[string]any{"x-api-key": "synthetic-header"},
				"error":   "synthetic-error-string",
			}},
		}),
	)
	child.Error("Error without details", slog.Any("error", err))
	child.Info("Bearer synthetic-bearer zappaz_synthetic_key password=synthetic-inline https://user:pass@example.com/private?secret=synthetic-query")
	out := buf.String()
	for _, secret := range []string{
		"synthetic-cookie", "synthetic-api-key", "synthetic-password", "synthetic-token", "synthetic-qr",
		"synthetic-noise", "synthetic-payload", "synthetic-binary", "synthetic-url-pass", "private-secret",
		"synthetic-query", "synthetic-header", "synthetic-error-string", "synthetic-bearer", "synthetic_key",
		"synthetic-inline", "user:pass",
	} {
		if strings.Contains(out, secret) {
			t.Fatalf("leaked %s\n%s", secret, out)
		}
	}
	for _, keep := range []string{"session-test", "P2002", "Operation failed", "[REDACTED]", "[BINARY]", "https://example.com/[REDACTED]"} {
		if !strings.Contains(out, keep) {
			t.Fatalf("missing %s\n%s", keep, out)
		}
	}
}

func TestSensitiveKeyNames(t *testing.T) {
	buf := Capture(t)
	keys := []string{
		"password", "secret", "token", "apiKey", "x-api-key", "authorization", "cookie", "credential",
		"registrationId", "signalIdentities", "pairingCode", "routingInfo", "qrCode", "qrCodeBase64",
		"noiseKey", "body", "payload", "raw", "rawContent", "content", "data", "message", "stack",
		"config", "creds", "qr", "error", "err", "cause",
	}
	attrs := make([]any, 0, len(keys)*2+4)
	for _, key := range keys {
		attrs = append(attrs, key, "synthetic-value")
	}
	attrs = append(attrs, "sessionId", "keep-session", "messageId", "keep-message")
	slog.Default().Info("keys", attrs...)
	out := buf.String()
	if strings.Contains(out, "synthetic-value") {
		t.Fatal(out)
	}
	if !strings.Contains(out, "keep-session") || !strings.Contains(out, "keep-message") {
		t.Fatal(out)
	}
}

func TestErrorAttributeShape(t *testing.T) {
	buf := Capture(t)
	root := apperr.BadRequest("bad https://user:synthetic-pass@example.com/secret")
	err := fmt.Errorf("load device: %w", root)
	slog.Default().Error("failed", slog.Any("error", err))
	var line map[string]any
	if err := json.Unmarshal([]byte(buf.String()), &line); err != nil {
		t.Fatal(err, buf.String())
	}
	obj, _ := line["error"].(map[string]any)
	if obj["type"] != "*apperr.Error" || obj["code"] != "BAD_REQUEST" {
		t.Fatalf("%#v", obj)
	}
	msg, _ := obj["message"].(string)
	if !strings.Contains(msg, "load device:") || !strings.Contains(msg, "https://example.com/[REDACTED]") || strings.Contains(msg, "synthetic-pass") {
		t.Fatalf("message %q", msg)
	}
}

func TestLimits(t *testing.T) {
	buf := Capture(t)
	slog.Default().Info("deep", slog.Any("root", nest(8)))
	slog.Default().Info("shallow", slog.Any("root", nest(7)))
	items := make([]any, 101)
	for i := 0; i < 100; i++ {
		items[i] = fmt.Sprintf("item-%d", i)
	}
	items[100] = "synthetic-overflow"
	slog.Default().Info("slice", slog.Any("items", items))
	wide := map[string]any{"zzz": "synthetic-map-tail"}
	for i := 0; i < 100; i++ {
		wide[fmt.Sprintf("a%02d", i)] = "kept"
	}
	slog.Default().Info("map", slog.Any("wide", wide))
	out := buf.String()
	if strings.Contains(out, "synthetic-bottom") && strings.Count(out, "synthetic-bottom") != 1 {
		t.Fatalf("depth:\n%s", out)
	}
	if !strings.Contains(out, "synthetic-bottom") {
		t.Fatal("shallow value was dropped")
	}
	if strings.Contains(out, "synthetic-overflow") || strings.Contains(out, "synthetic-map-tail") {
		t.Fatalf("cap leaked:\n%s", out)
	}
}

func nest(n int) map[string]any {
	m := map[string]any{"note": "synthetic-bottom"}
	for i := 0; i < n; i++ {
		m = map[string]any{"child": m}
	}
	return m
}

func TestTimeAndStruct(t *testing.T) {
	buf := Capture(t)
	when := time.Date(2026, 12, 2, 15, 4, 5, 123456789, time.FixedZone("X", 3600))
	slog.Default().Info("box",
		slog.Time("when", when),
		slog.Any("box", struct {
			Token string `json:"token"`
			Name  string `json:"name"`
		}{Token: "synthetic-token", Name: "visible-name"}),
	)
	out := buf.String()
	if strings.Contains(out, "synthetic-token") || !strings.Contains(out, "visible-name") {
		t.Fatal(out)
	}
	if !strings.Contains(out, "2026-12-02T14:04:05.123Z") {
		t.Fatal(out)
	}
}

type countingStringer struct{ n int }

func (c *countingStringer) String() string { c.n++; return "formatted" }

func TestWhatsmeowLevelFloor(t *testing.T) {
	forwardWarn.Store(false)
	t.Cleanup(func() { forwardWarn.Store(true) })
	prod := WhatsmeowLogger("sess")
	var dropped countingStringer
	prod.Infof("%s", &dropped)
	prod.Debugf("%s", &dropped)
	prod.Warnf("%s", &dropped)
	if dropped.n != 0 {
		t.Fatalf("production formatted %d dropped calls", dropped.n)
	}
	var logged countingStringer
	prod.Errorf("%s", &logged)
	if logged.n != 1 {
		t.Fatalf("error formatted %d", logged.n)
	}

	forwardWarn.Store(true)
	dev := WhatsmeowLogger("")
	var devCount countingStringer
	dev.Infof("%s", &devCount)
	dev.Debugf("%s", &devCount)
	if devCount.n != 0 {
		t.Fatalf("dev info/debug formatted %d", devCount.n)
	}
	dev.Warnf("%s", &devCount)
	if devCount.n != 1 {
		t.Fatalf("dev warn formatted %d", devCount.n)
	}
}

func TestWhatsmeowAttributesAndRedaction(t *testing.T) {
	buf := Capture(t)
	logger := WhatsmeowLogger("sess").Sub("Client").Sub("Send")
	logger.Errorf("media %s", "https://user:synthetic-token@example.com/a")
	out := buf.String()
	if strings.Contains(out, "synthetic-token") || !strings.Contains(out, "https://example.com/[REDACTED]") {
		t.Fatal(out)
	}
	if !strings.Contains(out, `"source":"whatsmeow"`) || !strings.Contains(out, `"module":"Client.Send"`) || !strings.Contains(out, `"sessionId":"sess"`) {
		t.Fatal(out)
	}
	buf.Reset()
	WhatsmeowLogger("").Errorf("store ready")
	if strings.Contains(buf.String(), "sessionId") {
		t.Fatal(buf.String())
	}
}

func TestNewHandlers(t *testing.T) {
	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	stderrR, stderrW, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	oldOut, oldErr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = stdoutW, stderrW
	t.Cleanup(func() {
		os.Stdout, os.Stderr = oldOut, oldErr
	})
	New(&config.Config{IsProduction: true}).Info("prod-line", slog.String("apiKey", "synthetic-api-key"))
	New(&config.Config{}).Debug("dev-line")
	_ = stdoutW.Close()
	_ = stderrW.Close()
	out, err := io.ReadAll(stdoutR)
	if err != nil {
		t.Fatal(err)
	}
	errOut, err := io.ReadAll(stderrR)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "synthetic-api-key") || !strings.Contains(string(out), `"msg":"prod-line"`) || !strings.Contains(string(out), `"level":"INFO"`) {
		t.Fatalf("stdout %s", out)
	}
	if !strings.Contains(string(errOut), "dev-line") || !strings.Contains(string(errOut), "DEBUG") {
		t.Fatalf("stderr %s", errOut)
	}
	t.Cleanup(func() { forwardWarn.Store(true) })
}
