package auth

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/benalexb/zappaz-go/internal/db/dbq"
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/limits"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

const sessionTTL = 24 * time.Hour

// User is the caller without the password hash.
type User struct {
	ID        string
	Email     string
	FirstName string
	LastName  string
	Phone     *string
	Role      string
	Banned    bool
	CreatedAt time.Time
	UpdatedAt time.Time
}

// APIKeyScope is the key's reach. Kind is "global" or "session".
type APIKeyScope struct {
	Kind      string
	SessionID string
}

// Principal is the authenticated caller. Scope is set only for an API key.
type Principal struct {
	User  User
	Scope *APIKeyScope
}

// WASession is the WhatsApp session a guard loaded.
type WASession struct {
	ID      string
	UserID  *string
	Enabled bool
}

// RealtimeOrigin ties a socket to the user that opened it.
type RealtimeOrigin = events.RealtimeOrigin

type principalKey struct{}
type sessionKey struct{}

// PrincipalFrom returns the caller stored by Authenticate or RequireSessionAuth.
func PrincipalFrom(ctx context.Context) *Principal {
	p, _ := ctx.Value(principalKey{}).(*Principal)
	return p
}

// SessionFrom returns the WhatsApp session stored by RequireSession.
func SessionFrom(ctx context.Context) *WASession {
	s, _ := ctx.Value(sessionKey{}).(*WASession)
	return s
}

// RealtimeFrom returns the socket origin when the request named one.
func RealtimeFrom(ctx context.Context) (RealtimeOrigin, bool) {
	return events.OriginFrom(ctx)
}

// Auth is the session, API key and admin service.
type Auth struct {
	pool      *pgxpool.Pool
	cfg       *config.Config
	writeErr  func(http.ResponseWriter, *http.Request, error)
	windows   *limits.Windows
	Connected func(sessionID string) bool
	remover   SessionRemover
}

// New builds the auth service. writeErr renders application errors.
// The window sweep stops when ctx is cancelled.
func New(pool *pgxpool.Pool, cfg *config.Config, writeErr func(http.ResponseWriter, *http.Request, error), ctx context.Context) *Auth {
	if writeErr == nil {
		writeErr = func(w http.ResponseWriter, _ *http.Request, _ error) {
			http.Error(w, "Internal server error", http.StatusInternalServerError)
		}
	}
	if ctx == nil {
		ctx = context.Background()
	}
	return &Auth{pool: pool, cfg: cfg, writeErr: writeErr, windows: limits.NewWindows(ctx)}
}

// SessionRemover deletes one WhatsApp session, including its media and device.
type SessionRemover interface {
	Remove(ctx context.Context, id string) error
}

// UseRemover makes user deletion run the full session cleanup.
func (a *Auth) UseRemover(r SessionRemover) { a.remover = r }

func (a *Auth) q() *dbq.Queries { return dbq.New(a.pool) }

// ServeHTTP is the /api/auth/* router.
func (a *Auth) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/auth")
	if _, ok := authRoutes[r.Method+" "+path]; !ok {
		writeMsg(w, http.StatusNotFound, apperr.CodeRouteNotFound, "Not found")
		return
	}
	if hasHeader(r, "X-Api-Key") {
		writeMsg(w, http.StatusForbidden, apperr.CodeForbidden, "Login session required")
		return
	}
	if r.Method == http.MethodPost && untrustedAuthOrigin(r, a.cfg) {
		writeMsg(w, http.StatusForbidden, apperr.CodeUntrustedOrigin, "Untrusted request origin")
		return
	}
	if a.cfg.IsProduction && a.authLimited(w, r, path) {
		return
	}
	switch r.Method + " " + path {
	case "GET /get-session":
		a.getSession(w, r)
	case "POST /sign-in/email":
		a.signIn(w, r)
	case "POST /sign-out":
		a.signOut(w, r)
	case "POST /update-user":
		a.updateUser(w, r)
	case "POST /change-email":
		a.changeEmail(w, r)
	case "POST /change-password":
		a.changePassword(w, r)
	case "POST /api-key/create":
		a.createAPIKey(w, r)
	case "GET /api-key/list":
		a.listAPIKeys(w, r)
	case "POST /api-key/delete":
		a.deleteAPIKey(w, r)
	case "GET /oauth/request":
		a.oauthRequest(w, r)
	case "POST /oauth/authorize":
		a.oauthAuthorize(w, r)
	case "GET /oauth/list":
		a.listOAuth(w, r)
	case "POST /oauth/delete":
		a.deleteOAuth(w, r)
	case "GET /admin/list-users":
		a.listUsers(w, r)
	case "POST /admin/create-user":
		a.createUser(w, r)
	case "POST /admin/update-user":
		a.adminUpdateUser(w, r)
	case "POST /admin/set-role":
		a.setRole(w, r)
	case "POST /admin/set-user-password":
		a.setUserPassword(w, r)
	case "POST /admin/remove-user":
		a.removeUser(w, r)
	default:
		writeMsg(w, http.StatusNotFound, apperr.CodeRouteNotFound, "Not found")
	}
}

var authRoutes = map[string]struct{}{
	"GET /get-session":              {},
	"GET /admin/list-users":         {},
	"GET /api-key/list":             {},
	"GET /oauth/list":               {},
	"GET /oauth/request":            {},
	"POST /oauth/authorize":         {},
	"POST /oauth/delete":            {},
	"POST /sign-in/email":           {},
	"POST /sign-out":                {},
	"POST /update-user":             {},
	"POST /change-email":            {},
	"POST /change-password":         {},
	"POST /api-key/create":          {},
	"POST /api-key/delete":          {},
	"POST /admin/create-user":       {},
	"POST /admin/update-user":       {},
	"POST /admin/set-role":          {},
	"POST /admin/set-user-password": {},
	"POST /admin/remove-user":       {},
}

func (a *Auth) authLimited(w http.ResponseWriter, r *http.Request, path string) bool {
	span := 10 * time.Second
	max := 100
	switch path {
	case "/sign-in/email":
		span = 600 * time.Second
		max = 5
	case "/change-password", "/change-email":
		span = 10 * time.Second
		max = 3
	}
	ip := r.Header.Get("X-Zappaz-Client-Ip")
	if ip == "" {
		ip = "unknown"
	}
	hit := a.windows.Hit(ip+" "+path, max, span)
	if !hit.Limited {
		return false
	}
	secs := limits.ResetSeconds(clock.Now(), hit.Reset)
	w.Header().Set("X-Retry-After", itoa(secs))
	writeMsg(w, http.StatusTooManyRequests, apperr.CodeRateLimited, "Too many requests. Please try again later.")
	return true
}

func untrustedAuthOrigin(r *http.Request, cfg *config.Config) bool {
	if hasHeader(r, "Origin") {
		return !contains(cfg.AllowedOrigins, r.Header.Get("Origin"))
	}
	return hasHeader(r, "Cookie")
}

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

// RequestUser resolves an API key or a cookie session.
// A missing or banned cookie user is (nil, nil). API key failures are errors.
// An API key is charged one request against its rate limit.
func (a *Auth) RequestUser(r *http.Request) (*Principal, error) {
	return a.resolveUser(r, true)
}

// RecheckUser is RequestUser without the rate limit: it neither counts a request nor refuses a
// key that is over its limit. It is for checks that the server repeats on a caller RequestUser
// already admitted, such as an open socket.
func (a *Auth) RecheckUser(r *http.Request) (*Principal, error) {
	return a.resolveUser(r, false)
}

func (a *Auth) resolveUser(r *http.Request, charge bool) (*Principal, error) {
	if hasHeader(r, "X-Api-Key") {
		return a.userFromAPIKey(r, charge)
	}
	row, ok, err := a.cookieUser(r)
	if err != nil || !ok || row.Banned {
		return nil, err
	}
	p := principalOf(row)
	return &p, nil
}

func (a *Auth) cookieUser(r *http.Request) (dbq.User, bool, error) {
	return a.cookieUserIn(a.q(), r)
}

func (a *Auth) cookieUserIn(q *dbq.Queries, r *http.Request) (dbq.User, bool, error) {
	token := a.tokenFromCookie(r)
	if token == "" {
		return dbq.User{}, false, nil
	}
	sum := sha256.Sum256([]byte(token))
	session, err := q.GetAuthSessionByHash(r.Context(), sum[:])
	if errors.Is(err, pgx.ErrNoRows) {
		return dbq.User{}, false, nil
	}
	if err != nil {
		return dbq.User{}, false, err
	}
	if !session.ExpiresAt.After(clock.Now()) {
		return dbq.User{}, false, nil
	}
	user, err := q.GetUserByID(r.Context(), session.UserID)
	if errors.Is(err, pgx.ErrNoRows) {
		return dbq.User{}, false, nil
	}
	if err != nil {
		return dbq.User{}, false, err
	}
	return user, true, nil
}

func (a *Auth) userFromAPIKey(r *http.Request, charge bool) (*Principal, error) {
	raw := r.Header.Get("X-Api-Key")
	if raw == "" || len(raw) > 1024 {
		return nil, apperr.Unauthorized("Invalid API key")
	}
	sum := sha256.Sum256([]byte(raw))
	key, err := a.q().GetAPIKeyByHash(r.Context(), base64.RawURLEncoding.EncodeToString(sum[:]))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, apperr.Unauthorized("Invalid or expired API key")
	}
	if err != nil {
		return nil, err
	}
	if !key.Enabled || (key.ExpiresAt != nil && !key.ExpiresAt.After(clock.Now())) {
		return nil, apperr.Unauthorized("Invalid or expired API key")
	}
	scope, ok := scopeOf(key.Scope, key.ScopeSessionID)
	if !ok {
		return nil, apperr.Unauthorized("Invalid API key scope")
	}
	if charge {
		now := clock.Now()
		_, err = a.q().TouchAPIKey(r.Context(), dbq.TouchAPIKeyParams{Now: &now, ID: key.ID})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, apperr.RateLimited("API key rate limit exceeded")
		}
		if err != nil {
			return nil, err
		}
	}
	user, err := a.q().GetUserByID(r.Context(), key.UserID)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && user.Banned) {
		return nil, apperr.Unauthorized("Access denied")
	}
	if err != nil {
		return nil, err
	}
	p := principalOf(user)
	p.Scope = &scope
	return &p, nil
}

func scopeOf(scope string, sessionID *string) (APIKeyScope, bool) {
	if scope == "global" {
		return APIKeyScope{Kind: "global"}, true
	}
	if scope == "session" && sessionID != nil && *sessionID != "" {
		return APIKeyScope{Kind: "session", SessionID: *sessionID}, true
	}
	return APIKeyScope{}, false
}

func principalOf(row dbq.User) Principal {
	return Principal{User: User{
		ID: row.ID, Email: row.Email, FirstName: row.FirstName, LastName: row.LastName,
		Phone: row.Phone, Role: row.Role, Banned: row.Banned,
		CreatedAt: row.CreatedAt, UpdatedAt: row.UpdatedAt,
	}}
}

func (a *Auth) issueSession(ctx context.Context, w http.ResponseWriter, r *http.Request, userID string) error {
	token, hash, err := newToken()
	if err != nil {
		return err
	}
	id, err := newID()
	if err != nil {
		return err
	}
	now := clock.Now()
	err = a.q().InsertAuthSession(ctx, dbq.InsertAuthSessionParams{
		ID:        id,
		TokenHash: hash,
		UserID:    userID,
		ExpiresAt: now.Add(sessionTTL),
		IpAddress: strPtr(r.Header.Get("X-Zappaz-Client-Ip")),
		UserAgent: strPtr(r.UserAgent()),
		Now:       now,
	})
	if err != nil {
		return err
	}
	a.setCookie(w, token, false)
	return nil
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
