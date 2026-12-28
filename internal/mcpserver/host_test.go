package mcpserver

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/benalexb/zappaz-go/internal/config"
)

func TestCheckHost(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	tests := []struct {
		name       string
		production bool
		host       string
		want       string
	}{
		{name: "missing", host: "", want: "Missing Host header"},
		{name: "unclosed ipv6", host: "[::1", want: "Invalid Host header: [::1"},
		{name: "space", host: "bad host", want: "Invalid Host header: bad host"},
		{name: "bare ipv6", host: "::1", want: "Invalid Host header: ::1"},
		{name: "empty hostname", host: "@", want: "Invalid Host header: @"},
		{name: "disallowed", host: "evil.example", want: "Invalid Host: evil.example"},
		{name: "disallowed case", host: "EVIL.example", want: "Invalid Host: evil.example"},
		{name: "allowed with port", host: "localhost:3001"},
		{name: "allowed case", host: "LocalHost"},
		{name: "allowed ipv4 port", host: "127.0.0.1:9"},
		{name: "ipv6 dev", host: "[::1]"},
		{name: "ipv6 dev port", host: "[::1]:3001"},
		{name: "ipv6 prod", production: true, host: "[::1]", want: "Invalid Host: [::1]"},
		{name: "prod app with port", production: true, host: "app.example:443"},
		{name: "prod localhost", production: true, host: "localhost", want: "Invalid Host: localhost"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "http://localhost/mcp", nil)
			req.Host = tc.host
			rec := serve(CheckHost(mcpConfig(tc.production))(next), req)
			if tc.want == "" {
				requireNext(t, rec)
				return
			}
			requireRPC(t, rec, tc.want)
		})
	}
}

func TestCheckOrigin(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	tests := []struct {
		name       string
		production bool
		set        bool
		origin     string
		want       string
	}{
		{name: "missing"},
		{name: "empty", set: true, origin: ""},
		{name: "null", set: true, origin: "null", want: "Invalid Origin header: null"},
		{name: "bad escape", set: true, origin: "%", want: "Invalid Origin header: %"},
		{name: "empty http host", set: true, origin: "http://", want: "Invalid Origin header: http://"},
		{name: "file empty host", set: true, origin: "file:///", want: "Invalid Origin header: file:///"},
		{name: "not a url", set: true, origin: "not a url", want: "Invalid Origin header: not a url"},
		{name: "disallowed", set: true, origin: "http://evil.example", want: "Invalid Origin: evil.example"},
		{name: "disallowed case", set: true, origin: "http://EVIL.example", want: "Invalid Origin: evil.example"},
		{name: "allowed other port", set: true, origin: "http://localhost:9999"},
		{name: "allowed case", set: true, origin: "http://LocalHost:3001"},
		{name: "ipv6 dev", set: true, origin: "http://[::1]:9"},
		{name: "ipv6 prod", production: true, set: true, origin: "http://[::1]", want: "Invalid Origin: [::1]"},
		{name: "prod app", production: true, set: true, origin: "https://app.example"},
		{name: "prod other scheme and port", production: true, set: true, origin: "http://app.example:444"},
		{name: "prod localhost", production: true, set: true, origin: "http://localhost", want: "Invalid Origin: localhost"},
		{name: "Claude", production: true, set: true, origin: "https://claude.ai"},
		{name: "Claude over http", production: true, set: true, origin: "http://claude.ai", want: "Invalid Origin: claude.ai"},
		{name: "Claude on another port", production: true, set: true, origin: "https://claude.ai:8443", want: "Invalid Origin: claude.ai"},
		{name: "Claude subdomain", production: true, set: true, origin: "https://x.claude.ai", want: "Invalid Origin: x.claude.ai"},
		{name: "Claude as a prefix", production: true, set: true, origin: "https://claude.ai.evil.example", want: "Invalid Origin: claude.ai.evil.example"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "http://localhost/mcp", nil)
			if tc.set {
				req.Header.Set("Origin", tc.origin)
			}
			rec := serve(CheckOrigin(mcpConfig(tc.production))(next), req)
			if tc.want == "" {
				requireNext(t, rec)
				return
			}
			requireRPC(t, rec, tc.want)
		})
	}
}

func mcpConfig(production bool) *config.Config {
	origins := []string{"http://localhost:3001", "http://127.0.0.1:3001"}
	if production {
		origins = []string{"https://app.example"}
	}
	return &config.Config{IsProduction: production, AllowedOrigins: origins, MediaRequestBodyBytes: 1024}
}

func serve(h http.Handler, req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func requireNext(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusNoContent {
		t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
	}
}

func requireRPC(t *testing.T, rec *httptest.ResponseRecorder, message string) {
	t.Helper()
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("content-type %q", ct)
	}
	var body struct {
		JSONRPC string `json:"jsonrpc"`
		Error   struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
		ID json.RawMessage `json:"id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.JSONRPC != "2.0" || body.Error.Code != jsonRPCServerError || body.Error.Message != message || string(body.ID) != "null" {
		t.Fatalf("rpc %s", rec.Body.String())
	}
}

func requireApp(t *testing.T, rec *httptest.ResponseRecorder, status int, code, message string) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Fatalf("content-type %q", ct)
	}
	var body appErrorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.OK || body.Error.Code != code || body.Error.Message != message {
		t.Fatalf("app %s", rec.Body.String())
	}
}
