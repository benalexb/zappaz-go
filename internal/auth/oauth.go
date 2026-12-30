package auth

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"time"

	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/db"
	"github.com/benalexb/zappaz-go/internal/db/dbq"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// OAuth 2.1 for the apps that cannot send an API key to /mcp, such as ChatGPT. A connection belongs to one user and one
// WhatsApp session. Its tokens are opaque and only their hashes are stored, like API keys and login sessions.

const (
	codeTTL    = time.Minute
	accessTTL  = time.Hour
	refreshTTL = 30 * 24 * time.Hour
	// refreshGrace is how long a replaced refresh token still works, so that a lost answer or two refreshes at once
	// do not end the connection. After it, the token is taken for a stolen one.
	refreshGrace = time.Minute

	oauthScope   = "offline_access"
	tokenAccess  = "access"
	tokenRefresh = "refresh"
	// tokenPrefix lets the log sanitizer recognize a token.
	tokenPrefix = "zappaz_"
)

var verifierRE = regexp.MustCompile(`^[A-Za-z0-9._~-]{43,128}$`)

// oauthError is an error of RFC 6749, section 5.2.
type oauthError struct {
	Code        string `json:"error"`
	Description string `json:"error_description"`
}

func (e *oauthError) Error() string { return e.Code + ": " + e.Description }

// tokenPair is the answer of the token endpoint.
type tokenPair struct {
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
	RefreshToken string `json:"refresh_token"`
	Scope        string `json:"scope"`
}

// oauthResource is the address that the tokens are for, as the user enters it in the app.
func (a *Auth) oauthResource() string { return a.cfg.AppURL + "/mcp" }

// OAuthToken is POST /api/oauth/token. The apps are public clients: PKCE and the exact redirect URI take the place of
// a secret.
func (a *Auth) OAuthToken(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		if !a.writeBodyFault(w, r, err) {
			writeJSON(w, http.StatusBadRequest, &oauthError{"invalid_request", "The body is not a form"})
		}
		return
	}
	pair, err := a.tokensFor(r.Context(), r.PostForm)
	var refused *oauthError
	if errors.As(err, &refused) {
		slog.Warn("OAuth token refused", "err", refused, "clientId", r.PostForm.Get("client_id"))
		writeJSON(w, http.StatusBadRequest, refused)
		return
	}
	if err != nil {
		slog.Error("OAuth token failed", "err", err)
		writeJSON(w, http.StatusInternalServerError, &oauthError{"server_error", "Internal server error"})
		return
	}
	writeJSON(w, http.StatusOK, pair)
}

func (a *Auth) tokensFor(ctx context.Context, form url.Values) (tokenPair, error) {
	for _, name := range []string{"grant_type", "client_id", "code", "redirect_uri", "code_verifier", "refresh_token", "resource"} {
		if len(form[name]) > 1 {
			return tokenPair{}, &oauthError{"invalid_request", name + " is repeated"}
		}
	}
	need := func(names ...string) error {
		for _, name := range names {
			if form.Get(name) == "" {
				return &oauthError{"invalid_request", name + " is required"}
			}
		}
		return nil
	}
	if err := need("grant_type", "client_id"); err != nil {
		return tokenPair{}, err
	}
	switch form.Get("grant_type") {
	case "authorization_code":
		if err := need("code", "redirect_uri", "code_verifier"); err != nil {
			return tokenPair{}, err
		}
		return a.exchangeCode(ctx, form)
	case "refresh_token":
		if err := need("refresh_token"); err != nil {
			return tokenPair{}, err
		}
		return a.refreshTokens(ctx, form)
	default:
		return tokenPair{}, &oauthError{"unsupported_grant_type", "Use authorization_code or refresh_token"}
	}
}

// exchangeCode checks everything before it changes anything, so a wrong request does not use up the code.
func (a *Auth) exchangeCode(ctx context.Context, form url.Values) (pair tokenPair, err error) {
	hash, now := sha256Token(form.Get("code")), clock.Now()
	invalid := &oauthError{"invalid_grant", "The code is not valid. Connect again"}
	reused := false
	err = db.InTx(ctx, a.pool, func(q *dbq.Queries, _ pgx.Tx) error {
		code, err := q.LockOAuthCode(ctx, hash)
		if errors.Is(err, pgx.ErrNoRows) {
			return invalid
		}
		if err != nil {
			return fmt.Errorf("read OAuth code: %w", err)
		}
		if code.ClientID != form.Get("client_id") || code.RedirectUri != form.Get("redirect_uri") || !verifies(form.Get("code_verifier"), code.CodeChallenge) {
			return invalid
		}
		if form.Get("resource") != code.Resource {
			return &oauthError{"invalid_target", "resource must be " + code.Resource}
		}
		if code.ConnectionID != nil {
			// Two parties have the code, and one of them is not the app.
			reused = true
			return q.DeleteOAuthConnection(ctx, *code.ConnectionID)
		}
		if !code.ExpiresAt.After(now) {
			return invalid
		}
		if _, user, err := a.connectionSession(ctx, q, code.UserID, code.SessionID); err != nil || user == nil {
			return orRefused(err, invalid)
		}
		id, err := newID()
		if err != nil {
			return err
		}
		if err := q.InsertOAuthConnection(ctx, dbq.InsertOAuthConnectionParams{
			ID: id, UserID: code.UserID, SessionID: code.SessionID, ClientID: code.ClientID, Resource: code.Resource, Now: now,
		}); err != nil {
			return fmt.Errorf("store OAuth connection: %w", err)
		}
		if err := q.UseOAuthCode(ctx, dbq.UseOAuthCodeParams{ConnectionID: &id, CodeHash: hash}); err != nil {
			return fmt.Errorf("use OAuth code: %w", err)
		}
		pair, err = issueTokens(ctx, q, id, now)
		return err
	})
	if err == nil && reused {
		slog.Warn("OAuth code used twice, connection deleted", "clientId", form.Get("client_id"))
		return tokenPair{}, invalid
	}
	return pair, err
}

func (a *Auth) refreshTokens(ctx context.Context, form url.Values) (pair tokenPair, err error) {
	hash, now := sha256Token(form.Get("refresh_token")), clock.Now()
	invalid := &oauthError{"invalid_grant", "The refresh token is not valid. Connect again"}
	reused := false
	err = db.InTx(ctx, a.pool, func(q *dbq.Queries, _ pgx.Tx) error {
		row, err := q.LockOAuthRefresh(ctx, hash)
		if errors.Is(err, pgx.ErrNoRows) {
			return invalid
		}
		if err != nil {
			return fmt.Errorf("read OAuth refresh token: %w", err)
		}
		token, connection := row.OauthToken, row.OauthConnection
		if connection.ClientID != form.Get("client_id") || !token.ExpiresAt.After(now) || connection.Resource != a.oauthResource() {
			return invalid
		}
		if resource := form.Get("resource"); resource != "" && resource != connection.Resource {
			return &oauthError{"invalid_target", "resource must be " + connection.Resource}
		}
		if token.ReplacedAt != nil && now.After(token.ReplacedAt.Add(refreshGrace)) {
			reused = true
			return q.DeleteOAuthConnection(ctx, connection.ID)
		}
		if _, user, err := a.connectionSession(ctx, q, connection.UserID, connection.SessionID); err != nil || user == nil {
			return orRefused(err, invalid)
		}
		if err := q.ReplaceOAuthRefresh(ctx, dbq.ReplaceOAuthRefreshParams{Now: &now, TokenHash: hash}); err != nil {
			return fmt.Errorf("replace OAuth refresh token: %w", err)
		}
		if err := q.TouchOAuthConnection(ctx, dbq.TouchOAuthConnectionParams{Now: now, ID: connection.ID}); err != nil {
			return fmt.Errorf("touch OAuth connection: %w", err)
		}
		pair, err = issueTokens(ctx, q, connection.ID, now)
		return err
	})
	if err == nil && reused {
		slog.Warn("Replaced OAuth refresh token used, connection deleted", "clientId", form.Get("client_id"))
		return tokenPair{}, invalid
	}
	return pair, err
}

// OAuthSession returns the WhatsApp session of an access token, and the user who connected the app. A nil user means that
// the token gives no access (any more).
func (a *Auth) OAuthSession(ctx context.Context, accessToken string) (WASession, *Principal, error) {
	row, err := a.q().GetOAuthToken(ctx, dbq.GetOAuthTokenParams{TokenHash: sha256Token(accessToken), Kind: tokenAccess})
	if errors.Is(err, pgx.ErrNoRows) {
		return WASession{}, nil, nil
	}
	if err != nil {
		return WASession{}, nil, fmt.Errorf("read OAuth access token: %w", err)
	}
	now, connection := clock.Now(), row.OauthConnection
	if !row.OauthToken.ExpiresAt.After(now) || connection.Resource != a.oauthResource() {
		return WASession{}, nil, nil
	}
	session, user, err := a.connectionSession(ctx, a.q(), connection.UserID, connection.SessionID)
	if err != nil || user == nil {
		return WASession{}, nil, err
	}
	// Once a minute is enough to show when an app was last used.
	if now.Sub(connection.LastUsedAt) >= time.Minute {
		if err := a.q().TouchOAuthConnection(ctx, dbq.TouchOAuthConnectionParams{Now: now, ID: connection.ID}); err != nil {
			return WASession{}, nil, fmt.Errorf("touch OAuth connection: %w", err)
		}
	}
	return session, user, nil
}

// connectionSession reads the session of a connection and its user, or a nil user who can no longer use it.
func (a *Auth) connectionSession(ctx context.Context, q *dbq.Queries, userID, sessionID string) (WASession, *Principal, error) {
	user, err := q.GetUserByID(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return WASession{}, nil, nil
	}
	if err != nil {
		return WASession{}, nil, fmt.Errorf("read user of OAuth connection: %w", err)
	}
	row, err := q.GetWASession(ctx, sessionID)
	if errors.Is(err, pgx.ErrNoRows) {
		return WASession{}, nil, nil
	}
	if err != nil {
		return WASession{}, nil, fmt.Errorf("read session of OAuth connection: %w", err)
	}
	session, principal := WASession{ID: row.ID, UserID: row.UserID, Enabled: row.Enabled}, principalOf(user)
	if !canAccess(&principal, session) {
		return WASession{}, nil, nil
	}
	return session, &principal, nil
}

func orRefused(err error, refused *oauthError) error {
	if err != nil {
		return err
	}
	return refused
}

func issueTokens(ctx context.Context, q *dbq.Queries, connectionID string, now time.Time) (tokenPair, error) {
	pair := tokenPair{TokenType: "Bearer", ExpiresIn: int(accessTTL / time.Second), Scope: oauthScope}
	for _, item := range []struct {
		into *string
		kind string
		ttl  time.Duration
	}{{&pair.AccessToken, tokenAccess, accessTTL}, {&pair.RefreshToken, tokenRefresh, refreshTTL}} {
		token, hash, err := newOAuthToken()
		if err != nil {
			return tokenPair{}, err
		}
		if err := q.InsertOAuthToken(ctx, dbq.InsertOAuthTokenParams{
			TokenHash: hash, ConnectionID: connectionID, Kind: item.kind, ExpiresAt: now.Add(item.ttl),
		}); err != nil {
			return tokenPair{}, fmt.Errorf("store OAuth token: %w", err)
		}
		*item.into = token
	}
	return pair, nil
}

func newOAuthToken() (string, []byte, error) {
	token, _, err := newToken()
	if err != nil {
		return "", nil, err
	}
	token = tokenPrefix + token
	return token, sha256Token(token), nil
}

// verifies checks PKCE with S256.
func verifies(verifier, challenge string) bool {
	sum := sha256.Sum256([]byte(verifier))
	return verifierRE.MatchString(verifier) && subtle.ConstantTimeCompare([]byte(base64.RawURLEncoding.EncodeToString(sum[:])), []byte(challenge)) == 1
}

// revokeOAuth ends every connection of a user. The codes go first: an exchange holds its code until its connection is
// stored, so the second delete finds that one too.
func revokeOAuth(ctx context.Context, q *dbq.Queries, userID string) error {
	if err := q.DeleteUserOAuthCodes(ctx, userID); err != nil {
		return fmt.Errorf("delete OAuth codes: %w", err)
	}
	if err := q.DeleteUserOAuthConnections(ctx, userID); err != nil {
		return fmt.Errorf("delete OAuth connections: %w", err)
	}
	return nil
}

// PruneOAuth deletes the codes and tokens that have expired, and the connections that nothing can refresh any more.
func PruneOAuth(ctx context.Context, pool *pgxpool.Pool) (connections int64, err error) {
	// One minute late: a refresh or an exchange that began in the last moment can still be at work on its row.
	q, cutoff := dbq.New(pool), clock.Now().Add(-time.Minute)
	if _, err := q.DeleteExpiredOAuthCodes(ctx, cutoff); err != nil {
		return 0, fmt.Errorf("delete expired OAuth codes: %w", err)
	}
	if _, err := q.DeleteExpiredOAuthTokens(ctx, cutoff); err != nil {
		return 0, fmt.Errorf("delete expired OAuth tokens: %w", err)
	}
	connections, err = q.DeleteDeadOAuthConnections(ctx, cutoff)
	if err != nil {
		return 0, fmt.Errorf("delete dead OAuth connections: %w", err)
	}
	return connections, nil
}
