package httpapi

import (
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/benalexb/zappaz-go/internal/limits"
	"github.com/benalexb/zappaz-go/internal/logging"
)

func TestPlatformHeadersAndRoutes(t *testing.T) {
	t.Parallel()
	srv := New(platformConfig(false), nil)
	t.Cleanup(srv.Close)

	health := httptest.NewRecorder()
	srv.ServeHTTP(health, httptest.NewRequest(http.MethodGet, "/health/", nil))
	if health.Code != http.StatusOK || !strings.Contains(health.Body.String(), `"ok":true`) {
		t.Fatalf("health %d %s", health.Code, health.Body)
	}
	csp := health.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "script-src 'self' 'wasm-unsafe-eval'") || strings.Contains(csp, "jsdelivr") {
		t.Fatalf("csp %s", csp)
	}
	if health.Header().Get("Strict-Transport-Security") != "" {
		t.Fatal("hsts set")
	}
	if health.Header().Get("Permissions-Policy") != "camera=(), microphone=(self), geolocation=(), payment=(), usb=()" {
		t.Fatalf("permissions %s", health.Header().Get("Permissions-Policy"))
	}
	if health.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatal("frame")
	}

	docs := httptest.NewRecorder()
	srv.ServeHTTP(docs, httptest.NewRequest(http.MethodGet, "/docs", nil))
	docsCSP := docs.Header().Get("Content-Security-Policy")
	if !strings.Contains(docsCSP, "nonce-") || !strings.Contains(docsCSP, "https://cdn.jsdelivr.net") {
		t.Fatalf("docs csp %s", docsCSP)
	}

	plain := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	srv.ServeHTTP(plain, req)
	if plain.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("origin without request origin")
	}
	if plain.Header().Get("Access-Control-Allow-Credentials") != "true" || plain.Header().Get("Vary") != "Origin" {
		t.Fatalf("cors headers %+v", plain.Header())
	}
	if strings.Contains(plain.Header().Get("Cache-Control"), "private") {
		t.Fatal("health cached private")
	}

	allowed := httptest.NewRecorder()
	originReq := httptest.NewRequest(http.MethodGet, "/health", nil)
	originReq.Header.Set("Origin", "http://localhost:3001")
	srv.ServeHTTP(allowed, originReq)
	if allowed.Header().Get("Access-Control-Allow-Origin") != "http://localhost:3001" {
		t.Fatalf("allow origin %s", allowed.Header().Get("Access-Control-Allow-Origin"))
	}
	denied := httptest.NewRecorder()
	badOrigin := httptest.NewRequest(http.MethodGet, "/health", nil)
	badOrigin.Header.Set("Origin", "http://evil.example")
	srv.ServeHTTP(denied, badOrigin)
	if denied.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("disallowed origin echoed")
	}

	preflight := httptest.NewRecorder()
	opt := httptest.NewRequest(http.MethodOptions, "/api/auth/sign-in/email", nil)
	opt.Header.Set("Origin", "http://localhost:3001")
	opt.Header.Set("Access-Control-Request-Method", "POST")
	srv.ServeHTTP(preflight, opt)
	if preflight.Code != http.StatusNoContent || !strings.Contains(preflight.Header().Get("Access-Control-Allow-Methods"), "PATCH") || preflight.Header().Get("Access-Control-Max-Age") != "600" {
		t.Fatalf("preflight %d %+v", preflight.Code, preflight.Header())
	}

	private := httptest.NewRecorder()
	privReq := httptest.NewRequest(http.MethodGet, "/health", nil)
	privReq.Header.Set("Cookie", "a=b")
	srv.ServeHTTP(private, privReq)
	if private.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("private %s", private.Header().Get("Cache-Control"))
	}

	missing := httptest.NewRecorder()
	srv.ServeHTTP(missing, httptest.NewRequest(http.MethodGet, "/nope", nil))
	if missing.Code != http.StatusNotFound || !strings.Contains(missing.Body.String(), `"ROUTE_NOT_FOUND"`) {
		t.Fatalf("missing %d %s", missing.Code, missing.Body)
	}
	method := httptest.NewRecorder()
	srv.ServeHTTP(method, httptest.NewRequest(http.MethodPost, "/health", nil))
	if method.Code != http.StatusNotFound || !strings.Contains(method.Body.String(), "Route not found") {
		t.Fatalf("method %d %s", method.Code, method.Body)
	}

	tooBig := httptest.NewRecorder()
	big := httptest.NewRequest(http.MethodPost, "/api/auth/sign-in/email", strings.NewReader("x"))
	big.ContentLength = 16*1024 + 1
	srv.ServeHTTP(tooBig, big)
	if tooBig.Code != http.StatusRequestEntityTooLarge || !strings.Contains(tooBig.Body.String(), "Request body exceeds the configured request limit") || !strings.Contains(tooBig.Body.String(), `"PAYLOAD_TOO_LARGE"`) {
		t.Fatalf("413 %d %s", tooBig.Code, tooBig.Body)
	}
}

func TestClientIP(t *testing.T) {
	t.Parallel()
	var got string
	h := clientIP(&config.Config{TrustProxy: true})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("X-Zappaz-Client-Ip")
		w.WriteHeader(http.StatusNoContent)
	}))
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "192.0.2.10:1234"
	req.Header.Set("X-Real-Ip", "198.51.100.20")
	req.Header.Set("X-Forwarded-For", "203.0.113.9")
	req.Header.Set("X-Zappaz-Client-Ip", "spoofed")
	h.ServeHTTP(httptest.NewRecorder(), req)
	if got != "198.51.100.20" {
		t.Fatalf("proxy %s", got)
	}

	h = clientIP(&config.Config{TrustProxy: false})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("X-Zappaz-Client-Ip")
	}))
	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "[2001:db8::1]:80"
	req.Header.Set("X-Real-Ip", "198.51.100.20")
	h.ServeHTTP(httptest.NewRecorder(), req)
	if got != "2001:db8::1" {
		t.Fatalf("direct %s", got)
	}

	h = clientIP(&config.Config{TrustProxy: true})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("X-Zappaz-Client-Ip")
	}))
	req = httptest.NewRequest(http.MethodGet, "/", nil)
	req.RemoteAddr = "192.0.2.10:9"
	req.Header.Set("X-Real-Ip", "not-an-ip")
	h.ServeHTTP(httptest.NewRecorder(), req)
	if got != "192.0.2.10" {
		t.Fatalf("invalid real ip %s", got)
	}
}

func TestRateLimiter(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	lim := newLimiter(ctx)
	h := lim.middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	for i := 0; i < 100; i++ {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/v1/session", nil)
		req.Header.Set("X-Zappaz-Client-Ip", "203.0.113.8")
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusNoContent {
			t.Fatalf("hit %d status %d", i, rec.Code)
		}
		if rec.Header().Get("RateLimit-Policy") != "100;w=5" || rec.Header().Get("RateLimit-Limit") != "100" {
			t.Fatalf("headers %v", rec.Header())
		}
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/session", nil)
	req.Header.Set("X-Zappaz-Client-Ip", "203.0.113.8")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("blocked %d %v", rec.Code, rec.Header())
	}
	if !strings.Contains(rec.Body.String(), "Rate limit exceeded. Blocked until ") || !strings.Contains(rec.Body.String(), ", five seconds.") {
		t.Fatalf("message %s", rec.Body)
	}
	if rec.Header().Get("RateLimit-Remaining") != "0" {
		t.Fatalf("remaining %s", rec.Header().Get("RateLimit-Remaining"))
	}
}

func TestRecoverAndBodyCapacity(t *testing.T) {
	prev := bodyReadTimeout
	bodyReadTimeout = 20 * time.Millisecond
	t.Cleanup(func() { bodyReadTimeout = prev })

	rec := httptest.NewRecorder()
	recoverer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic("secret boom") })).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/x", nil))
	if rec.Code != http.StatusInternalServerError || strings.Contains(rec.Body.String(), "secret boom") || !strings.Contains(rec.Body.String(), "INTERNAL_SERVER_ERROR") {
		t.Fatalf("panic %d %s", rec.Code, rec.Body)
	}

	releases := make([]func(), 0, 4)
	for i := 0; i < 4; i++ {
		release, err := limits.AcquireBody()
		if err != nil {
			t.Fatal(err)
		}
		releases = append(releases, release)
	}
	t.Cleanup(func() {
		for _, release := range releases {
			release()
		}
	})
	srv := New(platformConfig(false), nil)
	t.Cleanup(srv.Close)
	body := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/auth/sign-in/email", strings.NewReader(`{"email":"a@example.com","password":"password1"}`))
	req.ContentLength = int64(len(`{"email":"a@example.com","password":"password1"}`))
	srv.ServeHTTP(body, req)
	if body.Code != http.StatusTooManyRequests || !strings.Contains(body.Body.String(), "Resource capacity exceeded") {
		t.Fatalf("capacity %d %s", body.Code, body.Body)
	}
	for _, release := range releases {
		release()
	}
	releases = nil

	// A real connection, because net/http does not let another goroutine close a body that is being read.
	web := httptest.NewServer(srv)
	t.Cleanup(web.Close)
	if got := stalledRequest(t, web, "POST /api/auth/sign-in/email", `{"email":`, false); !strings.Contains(got, "408 Request Timeout") || !strings.Contains(got, "Request body read timed out") {
		t.Fatal(got)
	}
	release, err := limits.AcquireBody()
	if err != nil {
		t.Fatal("the stalled request keeps its slot")
	}
	release()
}

// stalledRequest sends the start of a body of 100 bytes and returns the answer. The client then waits, or ends the
// connection on its side when closeWrite is set.
func stalledRequest(t *testing.T, web *httptest.Server, line, start string, closeWrite bool) string {
	t.Helper()
	conn, err := (&net.Dialer{}).DialContext(t.Context(), "tcp", web.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if err := conn.SetDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(conn, line+" HTTP/1.1\r\nHost: localhost:3001\r\nContent-Length: 100\r\n\r\n"+start); err != nil {
		t.Fatal(err)
	}
	if closeWrite {
		if err := conn.(*net.TCPConn).CloseWrite(); err != nil {
			t.Fatal(err)
		}
	}
	answer, err := io.ReadAll(conn)
	if err != nil {
		t.Fatalf("%v after %q", err, answer)
	}
	return string(answer)
}

func TestAccessLogSkipsHealth(t *testing.T) {
	buf := logging.Capture(t)
	srv := New(platformConfig(false), nil)
	t.Cleanup(srv.Close)
	srv.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/health", nil))
	srv.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/missing", nil))
	text := buf.String()
	if strings.Contains(text, `"/health"`) {
		t.Fatalf("health logged %s", text)
	}
	if !strings.Contains(text, "HTTP request completed") || !strings.Contains(text, "/missing") {
		t.Fatalf("access %s", text)
	}
}

func platformConfig(production bool) *config.Config {
	return &config.Config{
		ClientSecret:          strings.Repeat("s", 32),
		AppURL:                "http://localhost:3001",
		AllowedOrigins:        []string{"http://localhost:3001"},
		IsProduction:          production,
		MediaRequestBodyBytes: 8 << 20,
	}
}
