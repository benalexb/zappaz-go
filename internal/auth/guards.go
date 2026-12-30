package auth

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
)

// Authenticate requires a user, enforces a session-scoped key, then the origin check.
func (a *Auth) Authenticate(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, err := a.RequestUser(r)
		if err != nil {
			a.writeErr(w, r, err)
			return
		}
		if p == nil {
			a.writeErr(w, r, apperr.Unauthorized("Access denied"))
			return
		}
		if p.Scope != nil && p.Scope.Kind == "session" {
			listing := r.Method == http.MethodGet && r.URL.Path == "/api/v1/session"
			if !listing && (strings.HasPrefix(r.URL.Path, "/admin/") || chi.URLParam(r, "sessionId") != p.Scope.SessionID) {
				a.writeErr(w, r, apperr.Forbidden("API key is restricted to one session"))
				return
			}
		}
		if !a.allowOrigin(w, r) {
			return
		}
		ctx := withPrincipal(r.Context(), p)
		if socketID := r.Header.Get("X-Realtime-Socket-Id"); socketID != "" {
			ctx = events.WithOrigin(ctx, events.RealtimeOrigin{SocketID: socketID, UserID: p.User.ID})
		}
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// LoadSession reads one WhatsApp session for the MCP session preset.
// found is false when the id does not exist. A database failure is returned.
func (a *Auth) LoadSession(ctx context.Context, id string) (WASession, bool, error) {
	row, err := a.q().GetWASession(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return WASession{}, false, nil
	}
	if err != nil {
		return WASession{}, false, fmt.Errorf("load session: %w", err)
	}
	return WASession{ID: row.ID, UserID: row.UserID, Enabled: row.Enabled}, true, nil
}

// RequireSession loads the WhatsApp session named by the route. It runs before authentication.
func (a *Auth) RequireSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		row, err := a.q().GetWASession(r.Context(), chi.URLParam(r, "sessionId"))
		if errors.Is(err, pgx.ErrNoRows) {
			a.writeErr(w, r, apperr.New(http.StatusUnauthorized, apperr.CodeSessionNotFound, "Unknown session"))
			return
		}
		if err != nil {
			a.writeErr(w, r, err)
			return
		}
		session := &WASession{ID: row.ID, UserID: row.UserID, Enabled: row.Enabled}
		next.ServeHTTP(w, r.WithContext(withSession(r.Context(), session)))
	})
}

// RequireSessionAuth allows the caller through when they can access the loaded session.
func (a *Auth) RequireSessionAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		session := SessionFrom(r.Context())
		if session == nil {
			a.writeErr(w, r, apperr.New(http.StatusUnauthorized, apperr.CodeSessionNotFound, "Unknown session"))
			return
		}
		p, err := a.RequestUser(r)
		if err != nil {
			a.writeErr(w, r, err)
			return
		}
		if p == nil || !canAccess(p, *session) {
			a.writeErr(w, r, apperr.Unauthorized("Access denied"))
			return
		}
		if !a.allowOrigin(w, r) {
			return
		}
		ctx := withPrincipal(r.Context(), p)
		if socketID := r.Header.Get("X-Realtime-Socket-Id"); socketID != "" {
			ctx = events.WithOrigin(ctx, events.RealtimeOrigin{SocketID: socketID, UserID: p.User.ID})
		}
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// RequireRole rejects a missing caller with 401 and the wrong role with 403.
func (a *Auth) RequireRole(roles ...string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p := PrincipalFrom(r.Context())
			if p == nil {
				a.writeErr(w, r, apperr.Unauthorized("Access denied"))
				return
			}
			for _, role := range roles {
				if strings.EqualFold(role, p.User.Role) {
					next.ServeHTTP(w, r)
					return
				}
			}
			a.writeErr(w, r, apperr.Forbidden("Access denied"))
		})
	}
}

// RequireLogin refuses an API key. It is for what belongs to the person, and not to an integration. It runs after
// Authenticate.
func (a *Auth) RequireLogin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p := PrincipalFrom(r.Context()); p == nil || p.Scope != nil {
			a.writeErr(w, r, apperr.Forbidden("This needs a login; an API key does not work here"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// RequireEnabledSession rejects a missing or disabled session.
func (a *Auth) RequireEnabledSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		session := SessionFrom(r.Context())
		if session == nil || !session.Enabled {
			a.writeErr(w, r, apperr.New(http.StatusBadRequest, apperr.CodeSessionNotEnabled, "Session not enabled"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// RequireConnectedSession asks the engine. A nil checker means nothing is connected.
func (a *Auth) RequireConnectedSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		session := SessionFrom(r.Context())
		connected := session != nil && a.Connected != nil && a.Connected(session.ID)
		if !connected {
			a.writeErr(w, r, apperr.New(http.StatusBadRequest, apperr.CodeSessionNotConnected, "Session not connected"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (a *Auth) allowOrigin(w http.ResponseWriter, r *http.Request) bool {
	if hasHeader(r, "X-Api-Key") || r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodOptions {
		return true
	}
	if hasHeader(r, "Origin") && contains(a.cfg.AllowedOrigins, r.Header.Get("Origin")) {
		return true
	}
	a.writeErr(w, r, apperr.New(http.StatusForbidden, apperr.CodeUntrustedOrigin, "Untrusted request origin"))
	return false
}

func canAccess(p *Principal, session WASession) bool {
	if p == nil || p.User.Banned {
		return false
	}
	if p.User.Role != "ADMIN" && (session.UserID == nil || *session.UserID != p.User.ID) {
		return false
	}
	if p.Scope != nil && p.Scope.Kind == "session" && p.Scope.SessionID != session.ID {
		return false
	}
	return true
}

// SessionAllowed reports whether the caller may see the session.
func (a *Auth) SessionAllowed(p *Principal, session WASession) bool {
	return canAccess(p, session)
}

// AuthorizeSession resolves the caller from the request and applies SessionAllowed. It returns the caller, or nil when
// they may not use the session. A missing user, a 401, or a 429 is (nil, nil). Other failures are returned.
func (a *Auth) AuthorizeSession(r *http.Request, session WASession) (*Principal, error) {
	p, err := a.RequestUser(r)
	if err != nil {
		var app *apperr.Error
		if errors.As(err, &app) && (app.Code == apperr.CodeUnauthorized || app.Code == apperr.CodeRateLimited) {
			return nil, nil
		}
		return nil, err
	}
	if !canAccess(p, session) {
		return nil, nil
	}
	return p, nil
}

func withPrincipal(ctx context.Context, p *Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, p)
}

func withSession(ctx context.Context, session *WASession) context.Context {
	return context.WithValue(ctx, sessionKey{}, session)
}
