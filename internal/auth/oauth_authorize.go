package auth

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/db"
	"github.com/benalexb/zappaz-go/internal/db/dbq"
	"github.com/benalexb/zappaz-go/internal/pgtext"
	"github.com/jackc/pgx/v5"
)

// oauthApp is an app that can be connected. Its client ID is the address of a document that says the redirect URI.
type oauthApp struct {
	name, host, company, clientID, redirectURI string
}

// oauthApps are compared as whole strings, and their documents are never read. So nobody can make the server call an
// address, or have a code sent to one that is not here.
var oauthApps = []oauthApp{
	{"Claude", "claude.ai", "Anthropic", "https://claude.ai/oauth/mcp-oauth-client-metadata", "https://claude.ai/api/mcp/auth_callback"},
	{"ChatGPT", "chatgpt.com", "OpenAI", "https://chatgpt.com/oauth/client.json", "https://chatgpt.com/connector_platform_oauth_redirect"},
}

func (app oauthApp) body() oauthAppBody { return oauthAppBody{app.name, app.host, app.company} }

var challengeRE = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)

// authorizeRequest is a checked request. refused is an error that goes back to the app.
type authorizeRequest struct {
	app       oauthApp
	challenge string
	state     string
	hasState  bool
	refused   *oauthError
}

// parseAuthorize reads the query with which an app opens the page. False means that the app is unknown or its redirect
// URI is not the one it has: the browser must not be sent there.
func (a *Auth) parseAuthorize(query url.Values) (authorizeRequest, bool) {
	var req authorizeRequest
	for _, app := range oauthApps {
		if one(query, "client_id") == app.clientID && one(query, "redirect_uri") == app.redirectURI {
			req.app = app
		}
	}
	if req.app.name == "" {
		return req, false
	}
	req.state, req.hasState = query.Get("state"), query.Has("state")
	req.challenge = one(query, "code_challenge")
	switch {
	case one(query, "response_type") == "":
		req.refused = &oauthError{"invalid_request", "response_type is required once"}
	case one(query, "response_type") != "code":
		req.refused = &oauthError{"unsupported_response_type", "response_type must be code"}
	case one(query, "code_challenge_method") != "S256" || !challengeRE.MatchString(req.challenge):
		req.refused = &oauthError{"invalid_request", "A PKCE code_challenge with the method S256 is required"}
	case one(query, "resource") != a.oauthResource():
		req.refused = &oauthError{"invalid_target", "resource must be " + a.oauthResource()}
	}
	return req, true
}

// one is the value of a parameter that is there exactly once.
func one(query url.Values, name string) string {
	if values := query[name]; len(values) == 1 {
		return values[0]
	}
	return ""
}

// redirectTo is the address of the app with the answer. iss tells the app which server answered (RFC 9207).
func (a *Auth) redirectTo(req authorizeRequest, answer url.Values) string {
	answer.Set("iss", a.cfg.AppURL)
	if req.hasState {
		answer.Set("state", req.state)
	}
	return req.app.redirectURI + "?" + answer.Encode()
}

func (a *Auth) redirectError(req authorizeRequest, refused *oauthError) redirectBody {
	return redirectBody{a.redirectTo(req, url.Values{"error": {refused.Code}, "error_description": {refused.Description}})}
}

type redirectBody struct {
	RedirectTo string `json:"redirectTo"`
}

type oauthAppBody struct {
	Name string `json:"name"`
	Host string `json:"host"`
	// Company is who receives what the app reads.
	Company string `json:"company"`
}

type oauthSessionBody struct {
	ID          string  `json:"id"`
	DisplayName *string `json:"displayName"`
	JID         *string `json:"jid"`
}

// oauthRequest is GET /oauth/request: what the page shows for the query that it was opened with. It also answers a
// person who is not signed in, so that a wrong link says so before it asks for a password.
func (a *Auth) oauthRequest(w http.ResponseWriter, r *http.Request) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		writeInvalidAuthorize(w)
		return
	}
	req, ok := a.parseAuthorize(query)
	if !ok {
		writeUnknownApp(w)
		return
	}
	if req.refused != nil {
		writeJSON(w, http.StatusOK, a.redirectError(req, req.refused))
		return
	}
	body := struct {
		App      oauthAppBody       `json:"app"`
		User     *userJSON          `json:"user"`
		Sessions []oauthSessionBody `json:"sessions"`
	}{App: req.app.body(), Sessions: []oauthSessionBody{}}
	user, ok, err := a.cookieUser(r)
	if err != nil {
		a.writeErr(w, r, err)
		return
	}
	if ok && !user.Banned {
		view := userView(user)
		body.User = &view
		rows, err := a.q().ListOAuthSessions(r.Context(), user.ID)
		if err != nil {
			a.writeErr(w, r, fmt.Errorf("list sessions for an app: %w", err))
			return
		}
		for _, row := range rows {
			body.Sessions = append(body.Sessions, oauthSessionBody{row.ID, row.DisplayName, row.Jid})
		}
	}
	writeJSON(w, http.StatusOK, body)
}

// oauthAuthorize is POST /oauth/authorize: the person allowed or denied the request. The answer is the address to open,
// because a form that is answered with a redirect to the app would need it in the CSP.
func (a *Auth) oauthAuthorize(w http.ResponseWriter, r *http.Request) {
	user, ok := a.activeUser(w, r)
	if !ok {
		return
	}
	body, ok := a.readObject(w, r)
	if !ok {
		return
	}
	raw, queryOK := strField(body, "query")
	allow, allowOK := body["allow"].(bool)
	sessionID, _ := strField(body, "sessionId")
	query, err := url.ParseQuery(raw)
	if !strict(body, "query", "allow", "sessionId") || !queryOK || !allowOK || allow && sessionID == "" || err != nil {
		writeInvalidAuthorize(w)
		return
	}
	req, ok := a.parseAuthorize(query)
	if !ok {
		writeUnknownApp(w)
		return
	}
	if req.refused == nil && !allow {
		req.refused = &oauthError{"access_denied", "The user denied the request"}
	}
	if req.refused != nil {
		writeJSON(w, http.StatusOK, a.redirectError(req, req.refused))
		return
	}
	code, err := a.issueCode(r, user.ID, sessionID, req)
	if errors.Is(err, errSignedOut) {
		writeMsg(w, http.StatusUnauthorized, apperr.CodeUnauthorized, "Unauthorized")
		return
	}
	if errors.Is(err, errNotOwned) {
		writeMsg(w, http.StatusForbidden, apperr.CodeForbidden, "Forbidden")
		return
	}
	if err != nil {
		a.writeErr(w, r, err)
		return
	}
	slog.Info("OAuth request allowed", "app", req.app.name, "userId", user.ID, "sessionId", sessionID)
	writeJSON(w, http.StatusOK, redirectBody{a.redirectTo(req, url.Values{"code": {code}})})
}

var (
	errSignedOut = errors.New("signed out")
	errNotOwned  = errors.New("not a session of the user")
)

// issueCode stores a code for one of the user's own sessions, also when the user is an administrator.
func (a *Auth) issueCode(r *http.Request, userID, sessionID string, req authorizeRequest) (string, error) {
	code, hash, err := newOAuthToken()
	if err != nil {
		return "", err
	}
	ctx := r.Context()
	return code, db.InTx(ctx, a.pool, func(q *dbq.Queries, _ pgx.Tx) error {
		// A password change ends the login. With the lock, the code is stored before that and deleted by it, or the
		// login is already gone here.
		if _, err := q.LockUserShared(ctx, userID); err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return fmt.Errorf("lock user: %w", err)
		}
		if user, ok, err := a.cookieUserIn(q, r); err != nil || !ok || user.Banned {
			if err != nil {
				return err
			}
			return errSignedOut
		}
		id, err := q.LockOAuthSession(ctx, dbq.LockOAuthSessionParams{ID: pgtext.Clean(sessionID), UserID: userID})
		if errors.Is(err, pgx.ErrNoRows) {
			return errNotOwned
		}
		if err != nil {
			return fmt.Errorf("lock session for an app: %w", err)
		}
		if err := q.InsertOAuthCode(ctx, dbq.InsertOAuthCodeParams{
			CodeHash: hash, UserID: userID, SessionID: id, ClientID: req.app.clientID, RedirectUri: req.app.redirectURI,
			CodeChallenge: req.challenge, Resource: a.oauthResource(), ExpiresAt: clock.Now().Add(codeTTL),
		}); err != nil {
			return fmt.Errorf("store OAuth code: %w", err)
		}
		return nil
	})
}

func writeInvalidAuthorize(w http.ResponseWriter) {
	writeMsg(w, http.StatusBadRequest, apperr.CodeValidationError, "Invalid authorization input")
}

func writeUnknownApp(w http.ResponseWriter) {
	writeMsg(w, http.StatusBadRequest, apperr.CodeOAuthAppUnknown, "This app cannot connect with a sign-in. Use an API key")
}

type oauthConnectionBody struct {
	ID          string       `json:"id"`
	App         oauthAppBody `json:"app"`
	SessionID   string       `json:"sessionId"`
	DisplayName *string      `json:"displayName"`
	JID         *string      `json:"jid"`
	CreatedAt   string       `json:"createdAt"`
	LastUsedAt  string       `json:"lastUsedAt"`
}

func (a *Auth) listOAuth(w http.ResponseWriter, r *http.Request) {
	user, ok := a.activeUser(w, r)
	if !ok {
		return
	}
	rows, err := a.q().ListOAuthConnections(r.Context(), dbq.ListOAuthConnectionsParams{UserID: user.ID, Resource: a.oauthResource()})
	if err != nil {
		a.writeErr(w, r, fmt.Errorf("list OAuth connections: %w", err))
		return
	}
	out := make([]oauthConnectionBody, len(rows))
	for i, row := range rows {
		connection := row.OauthConnection
		out[i] = oauthConnectionBody{
			ID: connection.ID, App: appOf(connection.ClientID), SessionID: connection.SessionID, DisplayName: row.DisplayName, JID: row.Jid,
			CreatedAt: iso(connection.CreatedAt), LastUsedAt: iso(connection.LastUsedAt),
		}
	}
	writeJSON(w, http.StatusOK, struct {
		Connections []oauthConnectionBody `json:"connections"`
	}{out})
}

// appOf names the app of a connection. One that a later version no longer knows keeps its address.
func appOf(clientID string) oauthAppBody {
	for _, app := range oauthApps {
		if app.clientID == clientID {
			return app.body()
		}
	}
	return oauthAppBody{Name: clientID}
}

func (a *Auth) deleteOAuth(w http.ResponseWriter, r *http.Request) {
	user, ok := a.activeUser(w, r)
	if !ok {
		return
	}
	body, ok := a.readObject(w, r)
	if !ok {
		return
	}
	id, isStr := strField(body, "connectionId")
	if !strict(body, "connectionId") || !isStr || id == "" {
		writeMsg(w, http.StatusBadRequest, apperr.CodeValidationError, "Invalid app connection input")
		return
	}
	n, err := a.q().DeleteOAuthConnectionForUser(r.Context(), dbq.DeleteOAuthConnectionForUserParams{ID: pgtext.Clean(id), UserID: user.ID})
	if err != nil {
		a.writeErr(w, r, fmt.Errorf("delete OAuth connection: %w", err))
		return
	}
	if n == 0 {
		writeMsg(w, http.StatusNotFound, apperr.CodeOAuthConnectionNotFound, "App connection not found")
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Success bool `json:"success"`
	}{true})
}
