package mcpserver

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/auth"
)

var _ Gate = (*fakeGate)(nil)

type fakeGate struct {
	user         *auth.Principal
	userErr      error
	session      auth.WASession
	found        bool
	loadErr      error
	allowed      bool
	authErr      error
	loadedID     string
	authorizedID string
}

func (f *fakeGate) RequestUser(*http.Request) (*auth.Principal, error) {
	return f.user, f.userErr
}

func (f *fakeGate) LoadSession(_ context.Context, id string) (auth.WASession, bool, error) {
	f.loadedID = id
	return f.session, f.found, f.loadErr
}

func (f *fakeGate) AuthorizeSession(_ *http.Request, session auth.WASession) (bool, error) {
	f.authorizedID = session.ID
	return f.allowed, f.authErr
}

func TestRequireMcpAccessRejects(t *testing.T) {
	user := func(role string, scope *auth.APIKeyScope) *fakeGate {
		return &fakeGate{user: &auth.Principal{User: auth.User{ID: "user-1", Role: role}, Scope: scope}}
	}
	session := func(found, allowed bool) *fakeGate {
		return &fakeGate{found: found, allowed: allowed, session: auth.WASession{ID: "sess-1", Enabled: true}}
	}
	sessionScope := &auth.APIKeyScope{Kind: "session", SessionID: "sess-1"}
	tests := []rejectCase{
		{name: "missing preset", skipPreset: true, status: http.StatusBadRequest, code: "BAD_REQUEST", message: "Invalid MCP preset"},
		{name: "preset case", preset: "User", status: http.StatusBadRequest, code: "BAD_REQUEST", message: "Invalid MCP preset"},
		{name: "preset before query", preset: "admin", query: "sessionId=1", status: http.StatusBadRequest, code: "BAD_REQUEST", message: "Invalid MCP preset"},
		{name: "query on user", preset: "user", query: "sessionId=1", gate: user("USER", nil), status: http.StatusBadRequest, code: "BAD_REQUEST", message: "Use x-zappaz-session-id instead"},
		{name: "empty query ignored later", preset: "user", query: "sessionId=", gate: user("USER", nil), setAPIKey: true, apiKey: "k", status: http.StatusNoContent},
		{
			name: "user session header before auth", preset: "user", setSession: true, sessionHdr: "sess-1",
			gate:   &fakeGate{userErr: apperr.RateLimited("API key rate limit exceeded")},
			status: http.StatusBadRequest, code: "BAD_REQUEST", message: "Session header is not allowed for user preset",
		},
		{name: "user missing", preset: "user", gate: &fakeGate{}, status: http.StatusUnauthorized, code: "UNAUTHORIZED", message: "Access denied"},
		{
			name: "user api key error", preset: "user",
			gate:   &fakeGate{userErr: apperr.Unauthorized("Invalid or expired API key")},
			status: http.StatusUnauthorized, code: "UNAUTHORIZED", message: "Invalid or expired API key",
		},
		{
			name: "user rate limit", preset: "user",
			gate:   &fakeGate{userErr: apperr.RateLimited("API key rate limit exceeded")},
			status: http.StatusTooManyRequests, code: "RATE_LIMITED", message: "API key rate limit exceeded",
		},
		{
			name: "admin session key", preset: "user", gate: user("ADMIN", sessionScope),
			status: http.StatusForbidden, code: "FORBIDDEN", message: "Use the session MCP preset",
		},
		{
			name: "role before origin", preset: "user", gate: user("MEMBER", nil),
			setCookie: true, cookie: "zappaz.session_token=abc",
			status: http.StatusForbidden, code: "FORBIDDEN", message: "Access denied",
		},
		{
			name: "cookie missing origin", preset: "user", gate: user("USER", nil),
			setCookie: true, cookie: "zappaz.session_token=abc",
			status: http.StatusForbidden, code: "UNTRUSTED_ORIGIN", message: "Untrusted request origin",
		},
		{
			name: "cookie origin is exact", preset: "user", gate: user("USER", nil),
			setCookie: true, cookie: "zappaz.session_token=abc", setOrigin: true, origin: "http://localhost:9999",
			status: http.StatusForbidden, code: "UNTRUSTED_ORIGIN", message: "Untrusted request origin",
		},
		{name: "session id missing", preset: "session", status: http.StatusBadRequest, code: "BAD_REQUEST", message: "x-zappaz-session-id is required"},
		{
			name: "session id blank", preset: "session", setSession: true, sessionHdr: "   ",
			status: http.StatusBadRequest, code: "BAD_REQUEST", message: "x-zappaz-session-id is required",
		},
		{
			name: "credentials before load", preset: "session", setSession: true, sessionHdr: "sess-1",
			gate:   &fakeGate{loadErr: errors.New("db down")},
			status: http.StatusUnauthorized, code: "UNAUTHORIZED", message: "Access denied",
		},
		{
			name: "session missing", preset: "session", setSession: true, sessionHdr: "sess-1", setAPIKey: true, apiKey: "k",
			gate: session(false, true), status: http.StatusUnauthorized, code: "UNAUTHORIZED", message: "Access denied",
		},
		{
			name: "authorize denied", preset: "session", setSession: true, sessionHdr: "sess-1", setAPIKey: true, apiKey: "k",
			gate: session(true, false), status: http.StatusUnauthorized, code: "UNAUTHORIZED", message: "Access denied",
		},
		{
			name: "authorize before origin", preset: "session", setSession: true, sessionHdr: "sess-1",
			setCookie: true, cookie: "zappaz.session_token=abc",
			gate:   session(true, false),
			status: http.StatusUnauthorized, code: "UNAUTHORIZED", message: "Access denied",
		},
		{
			name: "load error", preset: "session", setSession: true, sessionHdr: "sess-1", setAPIKey: true, apiKey: "k",
			gate:   &fakeGate{loadErr: errors.New("db down")},
			status: http.StatusInternalServerError, code: "INTERNAL_SERVER_ERROR", message: "Internal server error",
		},
		{
			name: "authorize error", preset: "session", setSession: true, sessionHdr: "sess-1", setAPIKey: true, apiKey: "k",
			gate:   &fakeGate{found: true, authErr: errors.New("auth store down"), session: auth.WASession{ID: "sess-1"}},
			status: http.StatusInternalServerError, code: "INTERNAL_SERVER_ERROR", message: "Internal server error",
		},
		{
			name: "session cookie origin", preset: "session", setSession: true, sessionHdr: "sess-1",
			setCookie: true, cookie: "zappaz.session_token=abc",
			gate:   session(true, true),
			status: http.StatusForbidden, code: "UNTRUSTED_ORIGIN", message: "Untrusted request origin",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if tc.gate == nil {
				tc.gate = &fakeGate{}
			}
			rec := serve(RequireMcpAccess(mcpConfig(false), tc.gate)(noContent()), accessRequest(tc))
			if tc.status == http.StatusNoContent {
				requireNext(t, rec)
				return
			}
			requireApp(t, rec, tc.status, tc.code, tc.message)
			if tc.message == "Internal server error" && rec.Body.String() != "" && containsLeak(rec.Body.String()) {
				t.Fatalf("leaked cause %s", rec.Body.String())
			}
		})
	}
}

func TestRequireMcpAccessAllows(t *testing.T) {
	cfg := mcpConfig(false)
	nextUser := func(got **auth.Principal) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			state := accessFrom(r.Context())
			if state != nil {
				*got = state.user
			}
			w.WriteHeader(http.StatusNoContent)
		})
	}
	t.Run("user cookie", func(t *testing.T) {
		gate := &fakeGate{user: &auth.Principal{User: auth.User{ID: "user-1", Role: "USER"}}}
		var got *auth.Principal
		req := accessRequest(rejectCase{
			preset: "user", setCookie: true, cookie: "zappaz.session_token=abc",
			setOrigin: true, origin: "http://localhost:3001",
		})
		rec := serve(RequireMcpAccess(cfg, gate)(nextUser(&got)), req)
		requireNext(t, rec)
		if got == nil || got.User.ID != "user-1" || got.User.Role != "USER" {
			t.Fatalf("user %#v", got)
		}
	})
	t.Run("api key with cookie skips origin", func(t *testing.T) {
		gate := &fakeGate{user: &auth.Principal{User: auth.User{ID: "user-1", Role: "USER"}}}
		req := accessRequest(rejectCase{
			preset: "user", setCookie: true, cookie: "zappaz.session_token=abc",
			setAPIKey: true, apiKey: "k", setOrigin: true, origin: "http://evil.example",
		})
		requireNext(t, serve(RequireMcpAccess(cfg, gate)(noContent()), req))
	})
	t.Run("user api key skips origin", func(t *testing.T) {
		gate := &fakeGate{user: &auth.Principal{
			User:  auth.User{ID: "admin-1", Role: "ADMIN"},
			Scope: &auth.APIKeyScope{Kind: "global"},
		}}
		var got *auth.Principal
		req := accessRequest(rejectCase{
			preset: "user", setAPIKey: true, apiKey: "k",
			setOrigin: true, origin: "http://evil.example",
		})
		rec := serve(RequireMcpAccess(cfg, gate)(nextUser(&got)), req)
		requireNext(t, rec)
		if got == nil || got.User.Role != "ADMIN" || got.Scope == nil || got.Scope.Kind != "global" {
			t.Fatalf("user %#v", got)
		}
	})
	t.Run("get cookie skips origin", func(t *testing.T) {
		gate := &fakeGate{user: &auth.Principal{User: auth.User{ID: "user-1", Role: "USER"}}}
		req := accessRequest(rejectCase{
			method: http.MethodGet, preset: "user",
			setCookie: true, cookie: "zappaz.session_token=abc",
		})
		requireNext(t, serve(RequireMcpAccess(cfg, gate)(noContent()), req))
	})
	t.Run("blank session header is absent", func(t *testing.T) {
		gate := &fakeGate{user: &auth.Principal{User: auth.User{ID: "user-1", Role: "USER"}}}
		req := accessRequest(rejectCase{
			preset: "user", setSession: true, sessionHdr: "   ",
			setAPIKey: true, apiKey: "k",
		})
		requireNext(t, serve(RequireMcpAccess(cfg, gate)(noContent()), req))
	})
	t.Run("empty cookie is not a browser credential", func(t *testing.T) {
		gate := &fakeGate{user: &auth.Principal{User: auth.User{ID: "user-1", Role: "USER"}}}
		req := accessRequest(rejectCase{preset: "user", setCookie: true, cookie: ""})
		requireNext(t, serve(RequireMcpAccess(cfg, gate)(noContent()), req))
	})
	t.Run("session api key stores disabled session", func(t *testing.T) {
		gate := &fakeGate{
			found: true, allowed: true,
			session: auth.WASession{ID: "row-id", Enabled: false},
		}
		var got *auth.WASession
		next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			state := accessFrom(r.Context())
			if state != nil {
				got = state.session
			}
			w.WriteHeader(http.StatusNoContent)
		})
		req := accessRequest(rejectCase{
			preset: "session", setSession: true, sessionHdr: "  row-id  ",
			setAPIKey: true, apiKey: "k", setOrigin: true, origin: "http://evil.example",
		})
		rec := serve(RequireMcpAccess(cfg, gate)(next), req)
		requireNext(t, rec)
		if gate.loadedID != "row-id" || gate.authorizedID != "row-id" {
			t.Fatalf("loaded %q authorized %q", gate.loadedID, gate.authorizedID)
		}
		if got == nil || got.ID != "row-id" || got.Enabled {
			t.Fatalf("session %#v", got)
		}
	})
	t.Run("session cookie origin", func(t *testing.T) {
		gate := &fakeGate{found: true, allowed: true, session: auth.WASession{ID: "sess-1", Enabled: true}}
		var got *auth.WASession
		next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			got = accessFrom(r.Context()).session
			w.WriteHeader(http.StatusNoContent)
		})
		req := accessRequest(rejectCase{
			preset: "session", setSession: true, sessionHdr: "sess-1",
			setCookie: true, cookie: "zappaz.session_token=abc",
			setOrigin: true, origin: "http://localhost:3001",
		})
		rec := serve(RequireMcpAccess(cfg, gate)(next), req)
		requireNext(t, rec)
		if got == nil || got.ID != "sess-1" || !got.Enabled {
			t.Fatalf("session %#v", got)
		}
	})
	t.Run("empty cookie counts as a credential", func(t *testing.T) {
		gate := &fakeGate{found: true, allowed: true, session: auth.WASession{ID: "sess-1"}}
		req := accessRequest(rejectCase{
			preset: "session", setSession: true, sessionHdr: "sess-1",
			setCookie: true, cookie: "",
		})
		requireNext(t, serve(RequireMcpAccess(cfg, gate)(noContent()), req))
		if gate.loadedID != "sess-1" {
			t.Fatalf("loaded %q", gate.loadedID)
		}
	})
}

type rejectCase struct {
	name       string
	method     string
	preset     string
	skipPreset bool
	query      string
	setSession bool
	sessionHdr string
	setCookie  bool
	cookie     string
	setAPIKey  bool
	apiKey     string
	setOrigin  bool
	origin     string
	gate       *fakeGate
	status     int
	code       string
	message    string
}

func accessRequest(tc rejectCase) *http.Request {
	method := tc.method
	if method == "" {
		method = http.MethodPost
	}
	target := "/mcp"
	if tc.query != "" {
		target += "?" + tc.query
	}
	req := httptest.NewRequest(method, target, nil)
	if !tc.skipPreset {
		req.Header.Set("X-Zappaz-Preset", tc.preset)
	}
	if tc.setSession {
		req.Header.Set("X-Zappaz-Session-Id", tc.sessionHdr)
	}
	if tc.setCookie {
		req.Header.Set("Cookie", tc.cookie)
	}
	if tc.setAPIKey {
		req.Header.Set("X-Api-Key", tc.apiKey)
	}
	if tc.setOrigin {
		req.Header.Set("Origin", tc.origin)
	}
	return req
}

func noContent() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
}

func containsLeak(body string) bool {
	return strings.Contains(body, "db down") || strings.Contains(body, "auth store down")
}
