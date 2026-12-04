package mcpserver

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/benalexb/zappaz-go/internal/auth"
	"github.com/benalexb/zappaz-go/internal/limits"
)

func TestRejectBatch(t *testing.T) {
	bodies := []string{"[", "  [", "\n\t[", "\r\n[", " [ 1, 2 ]"}
	for _, body := range bodies {
		t.Run(body, func(t *testing.T) {
			called := false
			next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true })
			req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(body))
			rec := serve(rejectBatch(1024, next), req)
			requireApp(t, rec, http.StatusBadRequest, "BAD_REQUEST", "MCP batches are not supported")
			if called {
				t.Fatal("next called")
			}
		})
	}
}

func TestNonBatchBodyStaysReadable(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{name: "empty", body: ""},
		{name: "exact limit", body: "true"},
		{name: "object with space", body: "  {\"a\":1}"},
		{name: "form feed is not whitespace", body: "\f["},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var got string
			next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				b, err := io.ReadAll(r.Body)
				if err != nil {
					t.Fatal(err)
				}
				got = string(b)
				w.WriteHeader(http.StatusNoContent)
			})
			req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(tc.body))
			rec := serve(rejectBatch(int64(len(tc.body)), next), req)
			requireNext(t, rec)
			if got != tc.body {
				t.Fatalf("got %q", got)
			}
		})
	}
}

func TestRejectBatchIgnoresNonPost(t *testing.T) {
	const raw = "["
	var got string
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			t.Fatal(err)
		}
		got = string(b)
		w.WriteHeader(http.StatusNoContent)
	})
	req := httptest.NewRequest(http.MethodGet, "/mcp", strings.NewReader(raw))
	rec := serve(rejectBatch(8, next), req)
	requireNext(t, rec)
	if got != raw {
		t.Fatalf("got %q", got)
	}
}

func TestRejectBatchNilBody(t *testing.T) {
	called := false
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		called = true
		w.WriteHeader(http.StatusNoContent)
	})
	req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
	req.Body = nil
	rec := serve(rejectBatch(8, next), req)
	requireNext(t, rec)
	if !called {
		t.Fatal("next not called")
	}
}

func TestRejectBatchTooLarge(t *testing.T) {
	called := false
	next := http.HandlerFunc(func(http.ResponseWriter, *http.Request) { called = true })
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader("abcdef"))
	rec := serve(rejectBatch(4, next), req)
	requireApp(t, rec, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "Request body exceeds the configured request limit")
	if called {
		t.Fatal("next called")
	}
}

func TestRejectBatchBodyFaults(t *testing.T) {
	tests := []struct {
		name    string
		err     error
		status  int
		code    string
		message string
	}{
		{name: "too large", err: limits.ErrBodyTooLarge, status: http.StatusRequestEntityTooLarge, code: "PAYLOAD_TOO_LARGE", message: "Request body exceeds the configured request limit"},
		{name: "timeout", err: limits.ErrBodyTimeout, status: http.StatusRequestTimeout, code: "REQUEST_TIMEOUT", message: "Request body read timed out"},
		{name: "capacity", err: limits.ErrCapacity, status: http.StatusTooManyRequests, code: "RATE_LIMITED", message: "Resource capacity exceeded; retry later"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
			req.Body = errReadCloser{err: tc.err}
			rec := serve(rejectBatch(1024, noContent()), req)
			requireApp(t, rec, tc.status, tc.code, tc.message)
		})
	}
}

func TestHandlerRejectsBatchBeforeSDK(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader("[]"))
	req.Header.Set("X-Zappaz-Preset", "user")
	req = req.WithContext(withAccess(req.Context(), &accessState{user: &auth.Principal{}}))
	rec := serve(Handler(1024, nil), req)
	requireApp(t, rec, http.StatusBadRequest, "BAD_REQUEST", "MCP batches are not supported")
}

func TestHandlerPresetBeforeSDK(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader("  {\"jsonrpc\":\"2.0\"}"))
	rec := serve(Handler(1024, nil), req)
	requireApp(t, rec, http.StatusBadRequest, "BAD_REQUEST", "Invalid MCP preset")
}

func TestHandlerMissingStoredCaller(t *testing.T) {
	tests := []struct {
		name   string
		preset string
	}{
		{name: "user", preset: "user"},
		{name: "session", preset: "session"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader("{}"))
			req.Header.Set("X-Zappaz-Preset", tc.preset)
			if tc.preset == "session" {
				req = req.WithContext(withAccess(req.Context(), &accessState{user: &auth.Principal{}}))
			}
			rec := serve(Handler(1024, nil), req)
			requireApp(t, rec, http.StatusUnauthorized, "UNAUTHORIZED", "Access denied")
		})
	}
}

func TestHandlerMethodNotAllowed(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodDelete} {
		t.Run(method, func(t *testing.T) {
			req := httptest.NewRequest(method, "/mcp", nil)
			req.Header.Set("X-Zappaz-Preset", "user")
			req = req.WithContext(withAccess(req.Context(), &accessState{user: &auth.Principal{}}))
			rec := serve(Handler(1024, nil), req)
			if rec.Code != http.StatusMethodNotAllowed {
				t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
			}
			if allow := rec.Header().Get("Allow"); allow != "POST" {
				t.Fatalf("allow %q", allow)
			}
		})
	}
}

func TestGuardsThenHandler(t *testing.T) {
	cfg := mcpConfig(false)
	gate := &fakeGate{user: &auth.Principal{User: auth.User{ID: "user-1", Role: "USER"}}}
	h := CheckHost(cfg)(CheckOrigin(cfg)(RequireMcpAccess(cfg, gate)(Handler(cfg.MediaRequestBodyBytes, nil))))

	ok := httptest.NewRequest(http.MethodGet, "http://localhost:3001/mcp", nil)
	ok.Header.Set("X-Zappaz-Preset", "user")
	ok.Header.Set("X-Api-Key", "k")
	rec := serve(h, ok)
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "POST" {
		t.Fatalf("status %d allow %q body %s", rec.Code, rec.Header().Get("Allow"), rec.Body.String())
	}

	bad := httptest.NewRequest(http.MethodGet, "http://localhost:3001/mcp", nil)
	bad.Host = "evil.example"
	bad.Header.Set("X-Zappaz-Preset", "user")
	requireRPC(t, serve(h, bad), "Invalid Host: evil.example")
}

type errReadCloser struct{ err error }

func (e errReadCloser) Read([]byte) (int, error) { return 0, e.err }

func (e errReadCloser) Close() error { return nil }
