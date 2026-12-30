package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sort"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/benalexb/zappaz-go/internal/media"
	"github.com/benalexb/zappaz-go/internal/sessions"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
	"github.com/benalexb/zappaz-go/internal/waapi"
	"github.com/go-chi/chi/v5"
)

// guardStack names a §19 guard stack. The stacks differ in which guard answers first.
type guardStack int

const (
	// stackOwn routes run their own checks and have their own tests:
	// /health is public, /api/auth/* is §9.4 (TestAuthHTTP), /api/ws is §11.2
	// (TestRealtimeRejections), /mcp is §20.2 (TestRequireMcpAccessRejects), /api/oauth/token is §9.8
	// (TestOAuthToken), /api/mcp/download and /api/mcp/upload are §20.3 (TestDownloadRoute,
	// TestUploadRoute) and the /.well-known documents are public.
	stackOwn guardStack = iota
	// stackAuthAny is Auth > Role(u,a), with no session in the route.
	stackAuthAny
	// stackLogin is Auth > Role(u,a) > Login, which refuses every API key.
	stackLogin
	// stackAuthAdmin is Auth > Role(a). A Sess after the role does not change the answers checked here.
	stackAuthAdmin
	// stackAuthSess is Auth > Role(u,a) > Sess > SAuth.
	stackAuthSess
	// stackChat is chatGuards: Rate > Sess > SAuth.
	stackChat
	// stackHook is hookGuards: Rate > Sess > SAuth > En.
	stackHook
	// stackWA is waGuards: Rate > Sess > SAuth > En > Conn.
	stackWA
	// stackChatLogin is chatGuards > Login, which refuses every API key.
	stackChatLogin
)

func (s guardStack) sessionFirst() bool {
	return s == stackChat || s == stackHook || s == stackWA || s == stackChatLogin
}

// routeGuards is §19 as one line per mounted route. TestRouteGuards fails when the router
// mounts a route that is missing here, so a new route has to choose its guards.
var routeGuards = map[string]guardStack{
	// §19.1
	"GET /health":                   stackOwn,
	"* /api/auth/*":                 stackOwn,
	"GET /api/ws":                   stackOwn,
	"* /mcp":                        stackOwn,
	"POST /api/oauth/token":         stackOwn,
	"GET /api/mcp/download/{token}": stackOwn,
	"PUT /api/mcp/upload/{token}":   stackOwn,
	"GET /.well-known/oauth-protected-resource":     stackOwn,
	"GET /.well-known/oauth-protected-resource/mcp": stackOwn,
	"GET /.well-known/oauth-authorization-server":   stackOwn,
	"GET /docs":                stackAuthAny,
	"GET /openapi.json":        stackAuthAny,
	"GET /api/v1/media/limits": stackAuthAny,

	"GET /api/ai/connections":                      stackLogin,
	"POST /api/ai/connections":                     stackLogin,
	"PATCH /api/ai/connections/{connectionId}":     stackLogin,
	"DELETE /api/ai/connections/{connectionId}":    stackLogin,
	"POST /api/ai/connections/{connectionId}/test": stackLogin,
	"POST /api/ai/openrouter/start":                stackLogin,
	"POST /api/ai/openrouter/finish":               stackLogin,

	"GET /api/ai/session/{sessionId}/conversations/{conversationId}/settings":                 stackChatLogin,
	"PATCH /api/ai/session/{sessionId}/conversations/{conversationId}/settings":               stackChatLogin,
	"POST /api/ai/session/{sessionId}/conversations/{conversationId}/translations":            stackChatLogin,
	"POST /api/ai/session/{sessionId}/conversations/{conversationId}/draft":                   stackChatLogin,
	"POST /api/ai/session/{sessionId}/conversations/{conversationId}/suggested-language":      stackChatLogin,
	"POST /api/ai/session/{sessionId}/conversations/{conversationId}/originals":               stackChatLogin,
	"PUT /api/ai/session/{sessionId}/conversations/{conversationId}/originals/{messageId}":    stackChatLogin,
	"POST /api/ai/session/{sessionId}/conversations/{conversationId}/transcripts":             stackChatLogin,
	"POST /api/ai/session/{sessionId}/conversations/{conversationId}/transcripts/{messageId}": stackChatLogin,

	// §19.2
	"GET /admin/session":                                   stackAuthAdmin,
	"POST /admin/session":                                  stackAuthAdmin,
	"GET /admin/session/{sessionId}":                       stackAuthAdmin,
	"PUT /admin/session/{sessionId}":                       stackAuthAdmin,
	"DELETE /admin/session/{sessionId}/remove":             stackAuthAdmin,
	"PUT /admin/session/{sessionId}/archive":               stackAuthAdmin,
	"PUT /admin/session/{sessionId}/un-archive":            stackAuthAdmin,
	"GET /admin/session/{sessionId}/send-message-history":  stackAuthAdmin,
	"GET /api/v1/session":                                  stackAuthAny,
	"POST /api/v1/session":                                 stackAuthAny,
	"GET /api/v1/session/{sessionId}":                      stackChat,
	"PUT /api/v1/session/{sessionId}":                      stackAuthSess,
	"DELETE /api/v1/session/{sessionId}/remove":            stackAuthSess,
	"POST /api/v1/session/{sessionId}/connect":             stackHook,
	"PUT /api/v1/session/{sessionId}/logout":               stackHook,
	"GET /api/v1/session/{sessionId}/send-message-history": stackAuthSess,

	// §19.3
	"GET /admin/webhook":                                                      stackAuthAdmin,
	"POST /admin/webhook":                                                     stackAuthAdmin,
	"PUT /admin/webhook/{webhookId}":                                          stackAuthAdmin,
	"DELETE /admin/webhook/{webhookId}":                                       stackAuthAdmin,
	"GET /api/v1/session/{sessionId}/webhook":                                 stackHook,
	"POST /api/v1/session/{sessionId}/webhook":                                stackHook,
	"GET /api/v1/session/{sessionId}/webhook/{webhookId}":                     stackHook,
	"PUT /api/v1/session/{sessionId}/webhook/{webhookId}":                     stackHook,
	"DELETE /api/v1/session/{sessionId}/webhook/{webhookId}":                  stackHook,
	"GET /api/v1/session/{sessionId}/webhook/{webhookId}/logs":                stackHook,
	"GET /api/v1/session/{sessionId}/webhook/{webhookId}/logs/{logId}":        stackHook,
	"POST /api/v1/session/{sessionId}/webhook/{webhookId}/logs/{logId}/retry": stackHook,

	// §19.4
	"GET /api/v1/session/{sessionId}/messages":                         stackChat,
	"GET /api/v1/session/{sessionId}/messages/{messageId}":             stackChat,
	"POST /api/v1/session/{sessionId}/message/text":                    stackWA,
	"POST /api/v1/session/{sessionId}/message/image":                   stackWA,
	"POST /api/v1/session/{sessionId}/message/video":                   stackWA,
	"POST /api/v1/session/{sessionId}/message/audio":                   stackWA,
	"POST /api/v1/session/{sessionId}/message/document":                stackWA,
	"POST /api/v1/session/{sessionId}/message/contact":                 stackWA,
	"POST /api/v1/session/{sessionId}/message/location":                stackWA,
	"PATCH /api/v1/session/{sessionId}/message/{messageId}":            stackWA,
	"DELETE /api/v1/session/{sessionId}/message/{messageId}":           stackWA,
	"PUT /api/v1/session/{sessionId}/message/{messageId}/reaction":     stackWA,
	"GET /api/v1/session/{sessionId}/message/{messageId}/media/base64": stackChat,
	"GET /api/v1/session/{sessionId}/message/{messageId}/media/binary": stackChat,

	// §19.5
	"GET /api/v1/session/{sessionId}/display-picture":                   stackWA,
	"PUT /api/v1/session/{sessionId}/display-picture":                   stackWA,
	"PUT /api/v1/session/{sessionId}/update-profile-status":             stackWA,
	"PUT /api/v1/session/{sessionId}/update-profile-name":               stackWA,
	"GET /api/v1/session/{sessionId}/is-on-whatsapp/{jid}":              stackWA,
	"GET /api/v1/session/{sessionId}/get-about/{jid}":                   stackWA,
	"PUT /api/v1/session/{sessionId}/block-contact/{jid}":               stackWA,
	"PUT /api/v1/session/{sessionId}/unblock-contact/{jid}":             stackWA,
	"GET /api/v1/session/{sessionId}/group":                             stackWA,
	"POST /api/v1/session/{sessionId}/group":                            stackWA,
	"PUT /api/v1/session/{sessionId}/group/{jid}":                       stackWA,
	"GET /api/v1/session/{sessionId}/group/{jid}/messages":              stackChat,
	"POST /api/v1/session/{sessionId}/group/{jid}/send-invite":          stackWA,
	"POST /api/v1/session/{sessionId}/group/{jid}/add":                  stackWA,
	"POST /api/v1/session/{sessionId}/group/{jid}/remove":               stackWA,
	"POST /api/v1/session/{sessionId}/group/{jid}/promote":              stackWA,
	"POST /api/v1/session/{sessionId}/group/{jid}/demote":               stackWA,
	"POST /api/v1/session/{sessionId}/group/{jid}/invite-code":          stackWA,
	"POST /api/v1/session/{sessionId}/group/{jid}/invite-code-revoke":   stackWA,
	"POST /api/v1/session/{sessionId}/group/{jid}/leave":                stackWA,
	"GET /api/v1/session/{sessionId}/privacy":                           stackWA,
	"PUT /api/v1/session/{sessionId}/privacy/last-seen":                 stackWA,
	"PUT /api/v1/session/{sessionId}/privacy/online":                    stackWA,
	"PUT /api/v1/session/{sessionId}/privacy/profile-picture":           stackWA,
	"PUT /api/v1/session/{sessionId}/privacy/status":                    stackWA,
	"PUT /api/v1/session/{sessionId}/privacy/read-receipts":             stackWA,
	"PUT /api/v1/session/{sessionId}/privacy/groups-add":                stackWA,
	"PUT /api/v1/session/{sessionId}/privacy/default-disappearing-mode": stackWA,

	// §19.6
	"GET /api/v1/session/{sessionId}/library":                                                      stackChat,
	"GET /api/v1/session/{sessionId}/contacts":                                                     stackChat,
	"POST /api/v1/session/{sessionId}/contacts":                                                    stackChat,
	"PUT /api/v1/session/{sessionId}/contacts/{contactId}":                                         stackChat,
	"PATCH /api/v1/session/{sessionId}/contacts/{contactId}":                                       stackChat,
	"DELETE /api/v1/session/{sessionId}/contacts/{contactId}":                                      stackChat,
	"POST /api/v1/session/{sessionId}/contacts/{contactId}/avatar":                                 stackChat,
	"GET /api/v1/session/{sessionId}/conversation-labels":                                          stackChat,
	"POST /api/v1/session/{sessionId}/conversation-labels":                                         stackChat,
	"PATCH /api/v1/session/{sessionId}/conversation-labels/{labelId}":                              stackChat,
	"DELETE /api/v1/session/{sessionId}/conversation-labels/{labelId}":                             stackChat,
	"PUT /api/v1/session/{sessionId}/conversations/{conversationId}/labels":                        stackChat,
	"GET /api/v1/session/{sessionId}/conversations":                                                stackChat,
	"POST /api/v1/session/{sessionId}/conversations":                                               stackChat,
	"GET /api/v1/session/{sessionId}/conversations/{conversationId}":                               stackChat,
	"DELETE /api/v1/session/{sessionId}/conversations/{conversationId}":                            stackChat,
	"POST /api/v1/session/{sessionId}/conversations/{conversationId}/read":                         stackChat,
	"PATCH /api/v1/session/{sessionId}/conversations/{conversationId}/read-state":                  stackChat,
	"GET /api/v1/session/{sessionId}/conversations/{conversationId}/messages":                      stackChat,
	"POST /api/v1/session/{sessionId}/conversations/{conversationId}/messages/text":                stackChat,
	"POST /api/v1/session/{sessionId}/conversations/{conversationId}/messages/older":               stackChat,
	"POST /api/v1/session/{sessionId}/conversations/{conversationId}/messages/media":               stackChat,
	"GET /api/v1/session/{sessionId}/conversations/{conversationId}/messages/{messageRecordId}":    stackChat,
	"PATCH /api/v1/session/{sessionId}/conversations/{conversationId}/messages/{messageRecordId}":  stackChat,
	"DELETE /api/v1/session/{sessionId}/conversations/{conversationId}/messages/{messageRecordId}": stackChat,
	"GET /api/v1/session/{sessionId}/conversations/{conversationId}/media":                         stackChat,
	"GET /api/v1/session/{sessionId}/conversations/{conversationId}/media/{mediaId}/content":       stackChat,
	"HEAD /api/v1/session/{sessionId}/conversations/{conversationId}/media/{mediaId}/content":      stackChat,
	"GET /api/v1/session/{sessionId}/conversations/{conversationId}/members":                       stackChat,
	"GET /api/v1/session/{sessionId}/quick-messages":                                               stackChat,
	"POST /api/v1/session/{sessionId}/quick-messages":                                              stackChat,
	"PATCH /api/v1/session/{sessionId}/quick-messages/{quickMessageId}":                            stackChat,
	"DELETE /api/v1/session/{sessionId}/quick-messages/{quickMessageId}":                           stackChat,
}

// TestRouteGuards walks the mounted router and checks every route against routeGuards (§9.6, §19).
// A route mounted outside its guards is an auth bypass; this is the test that catches it.
func TestRouteGuards(t *testing.T) {
	pool := testdb.New(t)
	cfg := sessionTestConfig()
	store := chat.New(pool)
	svc := sessions.New(pool, cfg.MediaStorage, 20, newRouteEngine(), nil)
	srv := New(cfg, pool,
		WithSessions(svc),
		WithChat(store),
		WithSender(&chatSendFake{store: store}),
		WithMessages(waapi.Handler{}),
		WithWebhooks(&webhookFake{}, &webhookFake{}),
		WithActions(&actionFake{}),
		WithMCP(mcpStub{}),
		WithMedia(&media.Service{}),
		WithAI(newAI(t, pool, nil)),
		WithUploads(media.NewUploads(1)),
		WithPictures(parityPictures{}),
		WithRealtime(parityEngine{}),
		// Connected so a guard failure can never hide behind "Session not connected".
		WithConnected(func(string) bool { return true }),
	)
	t.Cleanup(srv.Close)

	insertAccount(t, pool, "guard-admin@example.com", "password1", "ADMIN")
	insertAccount(t, pool, "guard-owner@example.com", "password1", "USER")
	insertAccount(t, pool, "guard-other@example.com", "password1", "USER")
	own := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: accountID(t, pool, "guard-owner@example.com")})
	foreign := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: accountID(t, pool, "guard-other@example.com")})
	adminCookie := guardSignIn(t, srv, "guard-admin@example.com")
	ownerCookie := guardSignIn(t, srv, "guard-owner@example.com")
	// An admin's key: the admin may open every session, so a refusal on foreign comes from the scope alone.
	var scopedKey string
	globalKey := fixtures.APIKey(t, pool, accountID(t, pool, "guard-admin@example.com")).Plaintext

	routes := map[string]guardStack{}
	err := chi.Walk(srv.routes, func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		route = strings.TrimSuffix(route, "/")
		key := method + " " + route
		if _, ok := routeGuards[key]; !ok {
			if _, own := routeGuards["* "+route]; own {
				return nil
			}
		}
		stack, ok := routeGuards[key]
		if !ok {
			return fmt.Errorf("mounted route %s has no entry in routeGuards; add it with its §19 guards", key)
		}
		routes[key] = stack
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for key := range routeGuards {
		if strings.HasPrefix(key, "* ") {
			continue
		}
		if _, ok := routes[key]; !ok {
			t.Errorf("routeGuards lists %s, which the router does not mount", key)
		}
	}
	keys := make([]string, 0, len(routes))
	for key := range routes {
		keys = append(keys, key)
	}
	sort.Strings(keys)

	checked := 0
	for _, key := range keys {
		stack := routes[key]
		if stack == stackOwn {
			continue
		}
		method, pattern, _ := strings.Cut(key, " ")
		at := func(sessionID string) string { return guardPath(pattern, sessionID) }
		t.Run(key, func(t *testing.T) {
			if checked%100 == 0 { // a key can make 120 requests in a minute
				scopedKey = guardScopedKey(t, srv, adminCookie, own.ID)
			}
			checked++
			// Anonymous: Sess-first stacks answer "Unknown session" before they look at the caller.
			res := guardCall(srv, method, at(own.ID), nil, "", true)
			guardWant(t, "anonymous", res, http.StatusUnauthorized, "Access denied")
			if strings.Contains(pattern, "{sessionId}") {
				res = guardCall(srv, method, at("00000000-0000-7000-8000-000000000000"), nil, "", true)
				if stack.sessionFirst() {
					guardWant(t, "anonymous, unknown session", res, http.StatusUnauthorized, "Unknown session")
				} else {
					guardWant(t, "anonymous, unknown session", res, http.StatusUnauthorized, "Access denied")
				}
			}

			// Wrong role: a USER on an admin route, or on a session that belongs to someone else.
			switch stack {
			case stackAuthAdmin:
				res = guardCall(srv, method, at(own.ID), ownerCookie, "", true)
				guardWant(t, "user on admin route", res, http.StatusForbidden, "Access denied")
			case stackAuthSess, stackChat, stackHook, stackWA, stackChatLogin:
				res = guardCall(srv, method, at(foreign.ID), ownerCookie, "", true)
				guardWant(t, "user on another user's session", res, http.StatusUnauthorized, "Access denied")
			}

			// Session-scoped key on another session. Authenticate refuses it with 403;
			// RequireSessionAuth refuses it through canAccessSession with 401 (§9.6).
			listing := method == http.MethodGet && pattern == "/api/v1/session"
			switch {
			case listing:
				res = guardCall(srv, method, at(foreign.ID), nil, scopedKey, true)
				if res.Code != http.StatusOK {
					t.Errorf("scoped key listing sessions: %d %s", res.Code, res.Body)
				}
			case stack.sessionFirst():
				res = guardCall(srv, method, at(foreign.ID), nil, scopedKey, true)
				guardWant(t, "scoped key on another session", res, http.StatusUnauthorized, "Access denied")
			default:
				res = guardCall(srv, method, at(foreign.ID), nil, scopedKey, true)
				guardWant(t, "scoped key on another session", res, http.StatusForbidden, "API key is restricted to one session")
			}

			if stack == stackLogin || stack == stackChatLogin {
				res = guardCall(srv, method, at(own.ID), nil, globalKey, true)
				guardWant(t, "API key where a login is needed", res, http.StatusForbidden, "This needs a login; an API key does not work here")
			}

			// A cookie write without a trusted Origin, by a caller who may otherwise do it.
			if method != http.MethodGet && method != http.MethodHead {
				res = guardCall(srv, method, at(own.ID), adminCookie, "", false)
				guardWant(t, "cookie without Origin", res, http.StatusForbidden, "Untrusted request origin")
				res = guardCallOrigin(srv, method, at(own.ID), adminCookie, "", "http://evil.example")
				guardWant(t, "cookie with untrusted Origin", res, http.StatusForbidden, "Untrusted request origin")
			}
		})
	}
	if checked < 100 {
		t.Fatalf("checked %d routes; the walk lost routes", checked)
	}
}

// guardPath fills the route parameters. Only sessionId matters to the guards.
func guardPath(pattern, sessionID string) string {
	return routeParam.ReplaceAllStringFunc(pattern, func(param string) string {
		if param == "{sessionId}" {
			return sessionID
		}
		return "00000000-0000-7000-8000-000000000001"
	})
}

var guardIP atomic.Int64

// guardCall gives each request its own client IP so the §8.9 limiter never answers first.
func guardCall(srv *Server, method, path string, cookie *http.Cookie, apiKey string, origin bool) *httptest.ResponseRecorder {
	if origin {
		return guardCallOrigin(srv, method, path, cookie, apiKey, "http://localhost:3001")
	}
	return guardCallOrigin(srv, method, path, cookie, apiKey, "")
}

func guardCallOrigin(srv *Server, method, path string, cookie *http.Cookie, apiKey, origin string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	n := guardIP.Add(1)
	req.RemoteAddr = fmt.Sprintf("10.%d.%d.%d:1234", n>>16&255, n>>8&255, n&255)
	if origin != "" && method != http.MethodGet && method != http.MethodHead {
		req.Header.Set("Origin", origin)
	}
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if apiKey != "" {
		req.Header.Set("X-Api-Key", apiKey)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

func guardWant(t *testing.T, label string, res *httptest.ResponseRecorder, status int, message string) {
	t.Helper()
	if res.Code != status {
		t.Errorf("%s: status %d, want %d: %s", label, res.Code, status, res.Body)
		return
	}
	var body struct {
		OK    *bool `json:"ok"`
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal(res.Body.Bytes(), &body); err != nil {
		t.Errorf("%s: body %q: %v", label, res.Body, err)
		return
	}
	if body.Error.Message != message || body.OK == nil || *body.OK {
		t.Errorf("%s: body %s, want message %q", label, res.Body, message)
	}
}

func guardSignIn(t *testing.T, srv *Server, email string) *http.Cookie {
	t.Helper()
	body := `{"email":"` + email + `","password":"password1"}`
	req := httptest.NewRequest(http.MethodPost, "/api/auth/sign-in/email", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "http://localhost:3001")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || len(rec.Result().Cookies()) == 0 {
		t.Fatalf("sign-in %s: %d %s", email, rec.Code, rec.Body)
	}
	return rec.Result().Cookies()[0]
}

func guardScopedKey(t *testing.T, srv *Server, cookie *http.Cookie, sessionID string) string {
	t.Helper()
	body := `{"name":"scoped","metadata":{"scope":"session","sessionId":"` + sessionID + `"}}`
	req := httptest.NewRequest(http.MethodPost, "/api/auth/api-key/create", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "http://localhost:3001")
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	var key struct {
		Key string `json:"key"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &key) != nil || key.Key == "" {
		t.Fatalf("create scoped key: %d %s", rec.Code, rec.Body)
	}
	return key.Key
}
