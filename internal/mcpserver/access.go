package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/auth"
	"github.com/benalexb/zappaz-go/internal/config"
)

const (
	presetUser    = "user"
	presetSession = "session"
)

// Gate is the auth work RequireMcpAccess needs.
// RequestUser and AuthorizeSession match auth.Auth, so API-key hashing stays there.
// Both count one request against the rate limit of an API key, so a request calls only one of them.
// LoadSession reports found=false when the WhatsApp session id does not exist.
// SessionAllowed applies the rules of AuthorizeSession to a caller that RequestUser returned.
type Gate interface {
	RequestUser(r *http.Request) (*auth.Principal, error)
	LoadSession(ctx context.Context, id string) (auth.WASession, bool, error)
	AuthorizeSession(r *http.Request, session auth.WASession) (bool, error)
	SessionAllowed(p *auth.Principal, session auth.WASession) bool
}

// accessState holds the user of the user preset or the session of the session preset, never both.
type accessState struct {
	user    *auth.Principal
	session *auth.WASession
}

// preset is "" when no guard stored a caller. The header does not tell: a session key needs none.
func (s *accessState) preset() string {
	switch {
	case s == nil:
		return ""
	case s.session != nil:
		return presetSession
	case s.user != nil:
		return presetUser
	default:
		return ""
	}
}

type accessCtxKey struct{}

func withAccess(ctx context.Context, state *accessState) context.Context {
	return context.WithValue(ctx, accessCtxKey{}, state)
}

func accessFrom(ctx context.Context) *accessState {
	state, _ := ctx.Value(accessCtxKey{}).(*accessState)
	return state
}

// RequireMcpAccess is the x-zappaz-preset guard. It stores the user or the WhatsApp session for the handler.
// Without the x-zappaz headers, an API key restricted to one session selects the session preset by itself.
func RequireMcpAccess(cfg *config.Config, gate Gate) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			preset := r.Header.Get("X-Zappaz-Preset")
			keyAlone := hasHeader(r, "X-Api-Key") && !hasHeader(r, "X-Zappaz-Preset") && !hasHeader(r, "X-Zappaz-Session-Id")
			if !keyAlone && preset != presetUser && preset != presetSession {
				writeAppError(w, r, apperr.BadRequest("Invalid MCP preset"))
				return
			}
			if r.URL.Query().Get("sessionId") != "" {
				writeAppError(w, r, apperr.BadRequest("Use x-zappaz-session-id instead"))
				return
			}
			if keyAlone {
				allowSessionKey(gate, w, r, next)
				return
			}
			sessionID := strings.TrimSpace(r.Header.Get("X-Zappaz-Session-Id"))
			if preset == presetUser {
				allowUser(cfg, gate, sessionID, w, r, next)
				return
			}
			allowSession(cfg, gate, sessionID, w, r, next)
		})
	}
}

func allowUser(cfg *config.Config, gate Gate, sessionID string, w http.ResponseWriter, r *http.Request, next http.Handler) {
	if sessionID != "" {
		writeAppError(w, r, apperr.BadRequest("Session header is not allowed for user preset"))
		return
	}
	user, err := gate.RequestUser(r)
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	if user == nil {
		writeAppError(w, r, apperr.Unauthorized("Access denied"))
		return
	}
	if user.Scope != nil && user.Scope.Kind == "session" {
		writeAppError(w, r, apperr.Forbidden("Use the session MCP preset"))
		return
	}
	if user.User.Role != "USER" && user.User.Role != "ADMIN" {
		writeAppError(w, r, apperr.Forbidden("Access denied"))
		return
	}
	if !cookieOriginOK(cfg, r) {
		writeAppError(w, r, apperr.New(http.StatusForbidden, apperr.CodeUntrustedOrigin, "Untrusted request origin"))
		return
	}
	next.ServeHTTP(w, r.WithContext(withAccess(r.Context(), &accessState{user: user})))
}

func allowSession(cfg *config.Config, gate Gate, sessionID string, w http.ResponseWriter, r *http.Request, next http.Handler) {
	if sessionID == "" {
		writeAppError(w, r, apperr.BadRequest("x-zappaz-session-id is required"))
		return
	}
	if !hasHeader(r, "Cookie") && !hasHeader(r, "X-Api-Key") {
		writeAppError(w, r, apperr.Unauthorized("Access denied"))
		return
	}
	session, found, err := gate.LoadSession(r.Context(), sessionID)
	if err != nil {
		writeAppError(w, r, fmt.Errorf("load MCP session: %w", err))
		return
	}
	if !found {
		writeAppError(w, r, apperr.Unauthorized("Access denied"))
		return
	}
	ok, err := gate.AuthorizeSession(r, session)
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	if !ok {
		writeAppError(w, r, apperr.Unauthorized("Access denied"))
		return
	}
	if !cookieOriginOK(cfg, r) {
		writeAppError(w, r, apperr.New(http.StatusForbidden, apperr.CodeUntrustedOrigin, "Untrusted request origin"))
		return
	}
	next.ServeHTTP(w, r.WithContext(withAccess(r.Context(), &accessState{session: &session})))
}

// allowSessionKey serves clients that can send x-api-key but no header of their own choice, such as
// Claude on the web. The key names its session. A browser cookie in the request has no effect,
// because the key is the credential.
func allowSessionKey(gate Gate, w http.ResponseWriter, r *http.Request, next http.Handler) {
	user, err := gate.RequestUser(r)
	if err != nil {
		writeAppError(w, r, err)
		return
	}
	if user == nil {
		writeAppError(w, r, apperr.Unauthorized("Access denied"))
		return
	}
	if user.Scope == nil || user.Scope.Kind != "session" {
		writeAppError(w, r, apperr.BadRequest("Send x-zappaz-preset, or use an API key restricted to one session"))
		return
	}
	session, found, err := gate.LoadSession(r.Context(), user.Scope.SessionID)
	if err != nil {
		writeAppError(w, r, fmt.Errorf("load MCP session: %w", err))
		return
	}
	if !found || !gate.SessionAllowed(user, session) {
		writeAppError(w, r, apperr.Unauthorized("Access denied"))
		return
	}
	next.ServeHTTP(w, r.WithContext(withAccess(r.Context(), &accessState{session: &session})))
}

// cookieOriginOK applies requireTrustedOrigin when a browser cookie is present.
// An empty Cookie does not count: the TS check is truthy on the header value.
// An API key, or GET, HEAD, or OPTIONS, skips the check.
func cookieOriginOK(cfg *config.Config, r *http.Request) bool {
	if r.Header.Get("Cookie") == "" {
		return true
	}
	if hasHeader(r, "X-Api-Key") || r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions {
		return true
	}
	origin := r.Header.Get("Origin")
	return origin != "" && contains(cfg.AllowedOrigins, origin)
}

// hasHeader reports presence. An empty value still counts, matching Headers.has.
func hasHeader(r *http.Request, name string) bool {
	_, ok := r.Header[http.CanonicalHeaderKey(name)]
	return ok
}

func contains(list []string, want string) bool {
	for _, item := range list {
		if item == want {
			return true
		}
	}
	return false
}

type appErrorBody struct {
	OK    bool `json:"ok"`
	Error struct {
		Code    string         `json:"code"`
		Message string         `json:"message"`
		Issues  []apperr.Issue `json:"issues,omitempty"`
	} `json:"error"`
}

func writeAppError(w http.ResponseWriter, r *http.Request, err error) {
	status, body, headers := classifyApp(err)
	for key, values := range headers {
		for _, value := range values {
			w.Header().Add(key, value)
		}
	}
	logAppFailure(r, status, err)
	writeJSON(w, status, body)
}

func classifyApp(err error) (int, appErrorBody, http.Header) {
	var appErr *apperr.Error
	if errors.As(err, &appErr) {
		body := appErrorBody{OK: false}
		body.Error.Code = string(appErr.Code)
		body.Error.Message = appErr.Message
		body.Error.Issues = appErr.Issues
		return appErr.Status, body, appErr.Headers
	}
	body := appErrorBody{OK: false}
	body.Error.Code = string(apperr.CodeInternalServerError)
	body.Error.Message = "Internal server error"
	return http.StatusInternalServerError, body, nil
}

func logAppFailure(r *http.Request, status int, err error) {
	method, path := "", ""
	if r != nil {
		method = r.Method
		path = r.URL.Path
	}
	args := []any{"err", err, "method", method, "path", path, "status", status}
	if status >= 500 {
		slog.Error("HTTP request failed", args...)
		return
	}
	slog.Warn("HTTP request failed", args...)
}
