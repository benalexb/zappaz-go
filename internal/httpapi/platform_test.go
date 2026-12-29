package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/benalexb/zappaz-go/internal/sessions"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
)

// securityHeaderSet is §8.7 without the CSP, which TestSecurityHeaderSet checks in full.
var securityHeaderSet = map[string]string{
	"Cross-Origin-Resource-Policy":      "same-origin",
	"Cross-Origin-Opener-Policy":        "same-origin",
	"Origin-Agent-Cluster":              "?1",
	"Referrer-Policy":                   "strict-origin-when-cross-origin",
	"X-Content-Type-Options":            "nosniff",
	"X-Dns-Prefetch-Control":            "off",
	"X-Download-Options":                "noopen",
	"X-Frame-Options":                   "DENY",
	"X-Permitted-Cross-Domain-Policies": "none",
	"X-Xss-Protection":                  "0",
	"Permissions-Policy":                "camera=(), microphone=(self), geolocation=(), payment=(), usb=()",
}

// Only the page on which a person allows an app keeps the window that opened it.
func TestOpenerPolicy(t *testing.T) {
	srv := New(platformConfig(true), nil)
	t.Cleanup(srv.Close)
	for path, want := range map[string]string{
		"/oauth/authorize?client_id=x": "unsafe-none", "/oauth/authorize/": "unsafe-none",
		"/oauth/authorize/x": "same-origin", "/sign-in": "same-origin", "/api/auth/oauth/request": "same-origin",
	} {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if got := rec.Header().Get("Cross-Origin-Opener-Policy"); got != want {
			t.Errorf("%s: %q", path, got)
		}
	}
}

const cspBase = "default-src 'self'; base-uri 'self'; object-src 'none'; frame-ancestors 'none'; form-action 'self'; " +
	"script-src 'self' 'wasm-unsafe-eval'%s; script-src-attr 'none'; style-src 'self' 'unsafe-inline'; img-src 'self' https: data: blob:; " +
	"media-src 'self' blob: data:; font-src 'self' data:; worker-src 'self' blob:; " +
	"frame-src https://www.youtube.com https://www.youtube-nocookie.com; connect-src 'self' %s"

// TestSecurityHeaderSet asserts the whole §8.7 set, in directive order, on a JSON route,
// on an SPA path and on /docs, in development and production.
func TestSecurityHeaderSet(t *testing.T) {
	for _, tc := range []struct {
		name       string
		production bool
		host       string
		ws         string
	}{
		{"development uses the request host", false, "127.0.0.1:5173", "ws://127.0.0.1:5173"},
		{"production uses APP_URL", true, "internal:3001", "wss://zappaz.example.com"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := platformConfig(tc.production)
			cfg.AppURL = "https://zappaz.example.com"
			srv := New(cfg, nil)
			t.Cleanup(srv.Close)
			for _, path := range []string{"/api/v1/media/limits", "/", "/chat/123", "/docs", "/openapi.json", "/health"} {
				req := httptest.NewRequest(http.MethodGet, path, nil)
				req.Host = tc.host
				req.Header.Set("Accept", "text/html")
				rec := httptest.NewRecorder()
				srv.ServeHTTP(rec, req)
				h := rec.Header()
				for name, want := range securityHeaderSet {
					if got := h.Values(name); len(got) != 1 || got[0] != want {
						t.Errorf("%s %s: %v want %q", path, name, got, want)
					}
				}
				if h.Get("Strict-Transport-Security") != "" {
					t.Errorf("%s: HSTS set", path)
				}
				script := ""
				if path == "/docs" {
					csp := h.Get("Content-Security-Policy")
					at := strings.Index(csp, "'nonce-")
					end := strings.Index(csp[at+1:], "'")
					if at < 0 || end < 0 {
						t.Fatalf("docs csp %s", csp)
					}
					nonce := csp[at+len("'nonce-") : at+1+end]
					if len(nonce) != 24 || !strings.HasSuffix(nonce, "==") {
						t.Errorf("nonce %q is not 16 bytes of padded base64", nonce)
					}
					script = " 'nonce-" + nonce + "' https://cdn.jsdelivr.net"
				}
				want := strings.Replace(strings.Replace(cspBase, "%s", script, 1), "%s", tc.ws, 1)
				if got := h.Get("Content-Security-Policy"); got != want {
					t.Errorf("%s CSP\n got %s\nwant %s", path, got, want)
				}
			}
		})
	}
}

// TestBodyLimits covers §8.5 and the Body(n) column of §19. A body that crosses a limit
// while it is read answers 413 with the limit's message, never "Invalid JSON".
func TestBodyLimits(t *testing.T) {
	pool := testdb.New(t)
	cfg := sessionTestConfig()
	cfg.MediaRequestBodyBytes = 100 << 10
	store := chat.New(pool)
	srv := New(cfg, pool,
		WithSessions(sessions.New(pool, cfg.MediaStorage, 20, newRouteEngine(), nil)),
		WithChat(store),
		WithSender(&chatSendFake{store: store}),
	)
	t.Cleanup(srv.Close)
	insertAccount(t, pool, "limits@example.com", "password1", "ADMIN")
	cookie := sessionSignIn(t, srv, "limits@example.com")
	session := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: accountID(t, pool, "limits@example.com")})
	conv := fixtures.Conversation(t, pool, session.ID)
	msg := fixtures.Message(t, pool, session.ID, conv.ID)
	chatBase := "/api/v1/session/" + session.ID + "/conversations/" + conv.ID + "/messages/"

	// pad builds a JSON object of exactly n bytes.
	pad := func(n int) string {
		const head, tail = `{"displayName":"`, `"}`
		return head + strings.Repeat("a", n-len(head)-len(tail)) + tail
	}
	send := func(method, path, body string, knownLength bool, withCookie bool) *httptest.ResponseRecorder {
		var reader io.Reader = strings.NewReader(body)
		if !knownLength {
			// Hide the length so the cap is enforced while the handler reads.
			reader = io.MultiReader(strings.NewReader(body))
		}
		req := httptest.NewRequest(method, path, reader)
		if !knownLength {
			req.ContentLength = -1
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "http://localhost:3001")
		if withCookie {
			req.AddCookie(cookie)
		}
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}
	want413 := func(t *testing.T, label string, res *httptest.ResponseRecorder, message string) {
		t.Helper()
		var body struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if res.Code != http.StatusRequestEntityTooLarge || json.Unmarshal(res.Body.Bytes(), &body) != nil ||
			body.Error.Code != "PAYLOAD_TOO_LARGE" || body.Error.Message != message {
			t.Fatalf("%s: %d %s", label, res.Code, res.Body)
		}
	}
	const global = "Request body exceeds the configured request limit"
	limit := int(cfg.MediaRequestBodyBytes)

	// A declared length over the cap is refused before authentication runs.
	want413(t, "declared, anonymous", send(http.MethodPost, "/api/v1/session", pad(limit+1), true, false), global)
	// A streamed body is refused when the handler reads past the cap.
	want413(t, "streamed", send(http.MethodPost, "/api/v1/session", pad(limit+1), false, true), global)
	// At the cap the body is read and validated: displayName is too long, so 400, not 413.
	atCap := send(http.MethodPost, "/api/v1/session", pad(limit), false, true)
	if atCap.Code != http.StatusBadRequest || strings.Contains(atCap.Body.String(), "Invalid JSON") {
		t.Fatalf("at the cap %d %s", atCap.Code, atCap.Body)
	}
	want413(t, "auth streamed", send(http.MethodPost, "/api/auth/sign-in/email", pad(16<<10+1), false, false), global)

	// Route limits from §19.6.
	textBody := func(n int) string {
		const head, tail = `{"text":"`, `"}`
		return head + strings.Repeat("a", n-len(head)-len(tail)) + tail
	}
	want413(t, "chat text declared", send(http.MethodPost, chatBase+"text", textBody(32768+1), true, true), "Request body is too large")
	want413(t, "chat text streamed", send(http.MethodPost, chatBase+"text", textBody(32768+1), false, true), "Request body is too large")
	if res := send(http.MethodPost, chatBase+"text", textBody(32768), false, true); res.Code == http.StatusRequestEntityTooLarge {
		t.Fatalf("chat text at the limit %d %s", res.Code, res.Body)
	}
	// The edit route's own 512 KiB limit, on a server whose global cap is larger.
	wide := sessionTestConfig()
	wide.MediaRequestBodyBytes = 8 << 20
	srv = New(wide, pool, WithChat(store), WithSender(&chatSendFake{store: store}))
	t.Cleanup(srv.Close)
	want413(t, "chat edit streamed", send(http.MethodPatch, chatBase+msg.ID, textBody(512<<10+1), false, true), global)
	if res := send(http.MethodPatch, chatBase+msg.ID, textBody(512<<10), false, true); res.Code == http.StatusRequestEntityTooLarge {
		t.Fatalf("chat edit at the limit %d %s", res.Code, res.Body)
	}
}
