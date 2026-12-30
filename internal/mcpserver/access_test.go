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

// caller is who fakeGate lets into a session.
var caller = &auth.Principal{User: auth.User{ID: "caller-1", Role: "USER"}}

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
	charged      int
	oauthErr     error
}

func (f *fakeGate) RequestUser(*http.Request) (*auth.Principal, error) {
	f.charged++
	return f.user, f.userErr
}

func (f *fakeGate) LoadSession(_ context.Context, id string) (auth.WASession, bool, error) {
	f.loadedID = id
	return f.session, f.found, f.loadErr
}

func (f *fakeGate) AuthorizeSession(_ *http.Request, session auth.WASession) (*auth.Principal, error) {
	f.charged++
	f.authorizedID = session.ID
	if !f.allowed {
		return nil, f.authErr
	}
	return caller, f.authErr
}

func (f *fakeGate) SessionAllowed(_ *auth.Principal, session auth.WASession) bool {
	f.authorizedID = session.ID
	return f.allowed
}

// OAuthSession knows one token.
func (f *fakeGate) OAuthSession(_ context.Context, accessToken string) (auth.WASession, *auth.Principal, error) {
	if f.oauthErr != nil || accessToken != "good" {
		return auth.WASession{}, nil, f.oauthErr
	}
	return f.session, caller, nil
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
		{name: "no credentials", skipPreset: true, status: http.StatusUnauthorized, code: "UNAUTHORIZED", message: "Access denied"},
		{name: "empty preset", preset: "", status: http.StatusBadRequest, code: "BAD_REQUEST", message: "Invalid MCP preset"},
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
	keyAlone := func(name string, gate *fakeGate, status int, code, message string) rejectCase {
		return rejectCase{name: "key alone: " + name, skipPreset: true, setAPIKey: true, apiKey: "k", gate: gate, status: status, code: code, message: message}
	}
	scoped := func(change func(*fakeGate)) *fakeGate {
		gate := user("USER", sessionScope)
		gate.session, gate.found, gate.allowed = auth.WASession{ID: "sess-1", Enabled: true}, true, true
		change(gate)
		return gate
	}
	const headerHint = "Send x-zappaz-preset, or use an API key restricted to one session"
	tests = append(tests,
		keyAlone("global key", user("ADMIN", &auth.APIKeyScope{Kind: "global"}), http.StatusBadRequest, "BAD_REQUEST", headerHint),
		keyAlone("no scope", user("USER", nil), http.StatusBadRequest, "BAD_REQUEST", headerHint),
		keyAlone("no user", &fakeGate{}, http.StatusUnauthorized, "UNAUTHORIZED", "Access denied"),
		keyAlone("invalid key", &fakeGate{userErr: apperr.Unauthorized("Invalid or expired API key")}, http.StatusUnauthorized, "UNAUTHORIZED", "Invalid or expired API key"),
		keyAlone("rate limit", &fakeGate{userErr: apperr.RateLimited("API key rate limit exceeded")}, http.StatusTooManyRequests, "RATE_LIMITED", "API key rate limit exceeded"),
		keyAlone("deleted session", scoped(func(g *fakeGate) { g.found = false }), http.StatusUnauthorized, "UNAUTHORIZED", "Access denied"),
		keyAlone("session of another user", scoped(func(g *fakeGate) { g.allowed = false }), http.StatusUnauthorized, "UNAUTHORIZED", "Access denied"),
		keyAlone("load error", scoped(func(g *fakeGate) { g.loadErr = errors.New("db down") }), http.StatusInternalServerError, "INTERNAL_SERVER_ERROR", "Internal server error"),
		rejectCase{
			name: "key alone: session in the query", skipPreset: true, setAPIKey: true, apiKey: "k", query: "sessionId=sess-1", gate: scoped(func(*fakeGate) {}),
			status: http.StatusBadRequest, code: "BAD_REQUEST", message: "Use x-zappaz-session-id instead",
		},
		// One of the headers is enough to follow the rules of the presets.
		rejectCase{
			name: "session key with an empty preset", preset: "", setAPIKey: true, apiKey: "k", gate: scoped(func(*fakeGate) {}),
			status: http.StatusBadRequest, code: "BAD_REQUEST", message: "Invalid MCP preset",
		},
		rejectCase{
			name: "session key with only the session header", skipPreset: true, setSession: true, sessionHdr: "sess-1", setAPIKey: true, apiKey: "k", gate: scoped(func(*fakeGate) {}),
			status: http.StatusBadRequest, code: "BAD_REQUEST", message: "Invalid MCP preset",
		},
		rejectCase{
			name: "session key with only the preset", preset: "session", setAPIKey: true, apiKey: "k", gate: scoped(func(*fakeGate) {}),
			status: http.StatusBadRequest, code: "BAD_REQUEST", message: "x-zappaz-session-id is required",
		},
		rejectCase{
			name: "cookie alone", skipPreset: true, setCookie: true, cookie: "zappaz.session_token=abc", setOrigin: true, origin: "http://localhost:3001",
			gate: user("USER", nil), status: http.StatusUnauthorized, code: "UNAUTHORIZED", message: "Access denied",
		},
		rejectCase{
			name: "cookie from Claude's origin", preset: "user", setCookie: true, cookie: "zappaz.session_token=abc", setOrigin: true, origin: claudeOrigin,
			gate: user("USER", nil), status: http.StatusForbidden, code: "UNTRUSTED_ORIGIN", message: "Untrusted request origin",
		},
	)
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
	t.Run("session key alone", func(t *testing.T) {
		gate := &fakeGate{
			user:  &auth.Principal{User: auth.User{ID: "user-1", Role: "USER"}, Scope: &auth.APIKeyScope{Kind: "session", SessionID: "sess-1"}},
			found: true, allowed: true, session: auth.WASession{ID: "sess-1"},
		}
		var got *accessState
		next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			got = accessFrom(r.Context())
			w.WriteHeader(http.StatusNoContent)
		})
		// The cookie of a browser would need a trusted origin. Here the key is the credential.
		req := accessRequest(rejectCase{
			skipPreset: true, setAPIKey: true, apiKey: "k", setOrigin: true, origin: claudeOrigin,
			setCookie: true, cookie: "zappaz.session_token=abc",
		})
		requireNext(t, serve(RequireMcpAccess(cfg, gate)(next), req))
		if got.preset() != presetSession || got.user != gate.user || got.session.ID != "sess-1" {
			t.Fatalf("state %#v", got)
		}
		if gate.charged != 1 || gate.loadedID != "sess-1" || gate.authorizedID != "sess-1" {
			t.Fatalf("charged %d loaded %q authorized %q", gate.charged, gate.loadedID, gate.authorizedID)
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

func TestRequireMcpAccessBearer(t *testing.T) {
	const metadata = `Bearer resource_metadata="https://zappaz.example.com/.well-known/oauth-protected-resource/mcp"`
	cfg := mcpConfig(true)
	cfg.AppURL = "https://zappaz.example.com"
	for _, tc := range []struct {
		name      string
		headers   map[string]string
		oauthErr  error
		status    int
		challenge string
	}{
		{name: "no credentials", status: 401, challenge: metadata},
		{name: "only a cookie", headers: map[string]string{"Cookie": "zappaz.session_token=abc"}, status: 401, challenge: metadata},
		{name: "basic", headers: map[string]string{"Authorization": "Basic good"}, status: 401, challenge: metadata},
		{name: "empty token", headers: map[string]string{"Authorization": "Bearer "}, status: 401, challenge: metadata + `, error="invalid_token"`},
		{name: "refused token", headers: map[string]string{"Authorization": "Bearer bad"}, status: 401, challenge: metadata + `, error="invalid_token"`},
		{name: "database error", headers: map[string]string{"Authorization": "Bearer good"}, oauthErr: errors.New("db down"), status: 500},
		{name: "good", headers: map[string]string{"Authorization": "Bearer good"}, status: 204},
		{name: "scheme in lower case", headers: map[string]string{"Authorization": "bearer good"}, status: 204},
		{name: "good next to a cookie", headers: map[string]string{"Authorization": "Bearer good", "Cookie": "a=b", "Origin": "https://claude.ai"}, status: 204},
		// These take the way of an API key, where Authorization means nothing.
		{name: "session header", headers: map[string]string{"Authorization": "Bearer good", "X-Zappaz-Session-Id": "sess-1"}, status: 400},
		{name: "preset header", headers: map[string]string{"Authorization": "Bearer good", "X-Zappaz-Preset": "user"}, status: 401},
		// The server itself adds this one to every request.
		{name: "client address", headers: map[string]string{"Authorization": "Bearer good", "X-Zappaz-Client-Ip": "192.0.2.1"}, status: 204},
		{name: "API key", headers: map[string]string{"Authorization": "Bearer good", "X-Api-Key": "bad"}, status: 401},
	} {
		t.Run(tc.name, func(t *testing.T) {
			gate := &fakeGate{session: auth.WASession{ID: "sess-1", Enabled: true}, oauthErr: tc.oauthErr}
			var got *accessState
			next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				got = accessFrom(r.Context())
				w.WriteHeader(http.StatusNoContent)
			})
			req := httptest.NewRequest(http.MethodPost, "/mcp", nil)
			for name, value := range tc.headers {
				req.Header.Set(name, value)
			}
			rec := serve(RequireMcpAccess(cfg, gate)(next), req)
			if rec.Code != tc.status || rec.Header().Get("WWW-Authenticate") != tc.challenge {
				t.Fatalf("status %d challenge %q body %s", rec.Code, rec.Header().Get("WWW-Authenticate"), rec.Body)
			}
			if tc.status == http.StatusNoContent && (got.preset() != presetSession || !got.oauth || got.user != caller || got.session.ID != "sess-1") {
				t.Fatalf("state %+v", got)
			}
		})
	}
}
