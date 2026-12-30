package auth_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/auth"
	"github.com/benalexb/zappaz-go/internal/httpapi"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
	"github.com/jackc/pgx/v5/pgxpool"
)

const (
	claudeID       = "https://claude.ai/oauth/mcp-oauth-client-metadata"
	claudeRedirect = "https://claude.ai/api/mcp/auth_callback"
	chatGPTID      = "https://chatgpt.com/oauth/client.json"
	verifier       = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	resource       = "http://localhost:3001/mcp"
)

// oauthTest is a user with one WhatsApp session, signed in.
type oauthTest struct {
	t         *testing.T
	pool      *pgxpool.Pool
	srv       *httpapi.Server
	auth      *auth.Auth
	now       *fakeNow
	cookie    *http.Cookie
	userID    string
	sessionID string
}

func newOAuthTest(t *testing.T) *oauthTest {
	pool := testdb.New(t)
	o := &oauthTest{
		t: t, pool: pool, srv: newServer(t, pool, false), now: useFakeClock(t, time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)),
		auth: auth.New(pool, testConfig(false), httpapi.WriteError, t.Context()),
	}
	insertLogin(t, pool, "ada@example.com", "password1", "USER", false)
	o.userID = userID(t, pool, "ada@example.com")
	o.sessionID = fixtures.Session(t, pool, fixtures.SessionOpts{UserID: o.userID, DisplayName: "Shop"}).ID
	o.cookie = signIn(t, o.srv, "ada@example.com", "password1")
	return o
}

// params changes a request. An empty value takes the parameter out.
func params(base url.Values, changes ...string) url.Values {
	out := url.Values{}
	for name, values := range base {
		out[name] = values
	}
	for i := 0; i < len(changes); i += 2 {
		if changes[i+1] == "" {
			out.Del(changes[i])
		} else {
			out[changes[i]] = []string{changes[i+1]}
		}
	}
	return out
}

func authorizeQuery(changes ...string) string {
	sum := sha256.Sum256([]byte(verifier))
	return params(url.Values{
		"response_type": {"code"}, "client_id": {claudeID}, "redirect_uri": {claudeRedirect}, "state": {"s t&1"}, "scope": {"offline_access"},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(sum[:])}, "code_challenge_method": {"S256"}, "resource": {resource},
	}, changes...).Encode()
}

func (o *oauthTest) authorize(query, sessionID string, allow bool, cookie *http.Cookie) *httptest.ResponseRecorder {
	o.t.Helper()
	body, err := json.Marshal(map[string]any{"query": query, "sessionId": sessionID, "allow": allow})
	if err != nil {
		o.t.Fatal(err)
	}
	return post(o.t, o.srv, "/api/auth/oauth/authorize", string(body), cookie)
}

// redirect reads the address that the browser has to open.
func redirect(t *testing.T, rec *httptest.ResponseRecorder) (string, url.Values) {
	t.Helper()
	var body struct {
		RedirectTo string `json:"redirectTo"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &body) != nil || body.RedirectTo == "" {
		t.Fatalf("no redirect: %d %s", rec.Code, rec.Body)
	}
	address, query, _ := strings.Cut(body.RedirectTo, "?")
	values, err := url.ParseQuery(query)
	if err != nil {
		t.Fatal(err)
	}
	return address, values
}

func (o *oauthTest) code(changes ...string) string {
	o.t.Helper()
	_, query := redirect(o.t, o.authorize(authorizeQuery(changes...), o.sessionID, true, o.cookie))
	if query.Get("code") == "" {
		o.t.Fatalf("no code: %v", query)
	}
	return query.Get("code")
}

type tokenAnswer struct {
	Status       int
	AccessToken  string `json:"access_token"`
	TokenType    string `json:"token_type"`
	ExpiresIn    int    `json:"expires_in"`
	RefreshToken string `json:"refresh_token"`
	Scope        string `json:"scope"`
	Error        string `json:"error"`
}

func (o *oauthTest) token(form url.Values) tokenAnswer {
	req := httptest.NewRequest(http.MethodPost, "/api/oauth/token", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	o.srv.ServeHTTP(rec, req)
	answer := tokenAnswer{Status: rec.Code}
	if err := json.Unmarshal(rec.Body.Bytes(), &answer); err != nil {
		o.t.Errorf("token answer %d %s", rec.Code, rec.Body)
	}
	if got := rec.Header().Get("Cache-Control"); !strings.Contains(got, "no-store") {
		o.t.Errorf("Cache-Control %q", got)
	}
	return answer
}

func (o *oauthTest) exchange(code string, changes ...string) tokenAnswer {
	return o.token(params(url.Values{
		"grant_type": {"authorization_code"}, "client_id": {claudeID}, "redirect_uri": {claudeRedirect}, "code": {code},
		"code_verifier": {verifier}, "resource": {resource},
	}, changes...))
}

func (o *oauthTest) refresh(token string, changes ...string) tokenAnswer {
	return o.token(params(url.Values{"grant_type": {"refresh_token"}, "client_id": {claudeID}, "refresh_token": {token}, "resource": {resource}}, changes...))
}

// connect returns the tokens of a new connection.
func (o *oauthTest) connect() tokenAnswer {
	o.t.Helper()
	got := o.exchange(o.code())
	if got.Status != http.StatusOK || got.AccessToken == "" || got.RefreshToken == "" {
		o.t.Fatalf("exchange %+v", got)
	}
	return got
}

// works reports whether an access token opens the session.
func (o *oauthTest) works(token string) bool {
	o.t.Helper()
	session, user, err := o.auth.OAuthSession(o.t.Context(), token)
	if err != nil {
		o.t.Fatal(err)
	}
	if user != nil && (session.ID != o.sessionID || user.User.ID != o.userID) {
		o.t.Fatalf("session %+v, user %+v", session, user)
	}
	return user != nil
}

func (o *oauthTest) exec(sql string, args ...any) {
	o.t.Helper()
	if _, err := o.pool.Exec(o.t.Context(), sql, args...); err != nil {
		o.t.Fatal(err)
	}
}

func (o *oauthTest) count(table string) (n int) {
	o.t.Helper()
	if err := o.pool.QueryRow(o.t.Context(), "SELECT count(*) FROM "+table).Scan(&n); err != nil {
		o.t.Fatal(err)
	}
	return n
}

// hold runs a statement in a transaction that stays open until the returned function commits it.
func (o *oauthTest) hold(sql string, args ...any) (release func()) {
	o.t.Helper()
	tx, err := o.pool.Begin(context.Background())
	if err != nil {
		o.t.Fatal(err)
	}
	if _, err := tx.Exec(context.Background(), sql, args...); err != nil {
		o.t.Fatal(err)
	}
	return func() {
		if err := tx.Commit(context.Background()); err != nil {
			o.t.Error(err)
		}
	}
}

// waiting returns when this many statements wait for a lock.
func (o *oauthTest) waiting(want int) {
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		var n int
		if err := o.pool.QueryRow(context.Background(), "SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'").Scan(&n); err != nil {
			o.t.Error(err)
			return
		}
		if n >= want {
			return
		}
	}
	o.t.Errorf("never saw %d statements waiting", want)
}

func TestOAuthToken(t *testing.T) {
	o := newOAuthTest(t)
	for _, tc := range []struct {
		name string
		got  tokenAnswer
		want string
	}{
		{"no grant type", o.token(url.Values{"client_id": {claudeID}}), "invalid_request"},
		{"no client", o.exchange("x", "client_id", ""), "invalid_request"},
		{"other grant type", o.exchange("x", "grant_type", "password"), "unsupported_grant_type"},
		{"no verifier", o.exchange("x", "code_verifier", ""), "invalid_request"},
		{"no refresh token", o.refresh(""), "invalid_request"},
		{"repeated", o.token(url.Values{"grant_type": {"refresh_token", "refresh_token"}}), "invalid_request"},
		{"unknown code", o.exchange("x"), "invalid_grant"},
		{"unknown refresh token", o.refresh("x"), "invalid_grant"},
	} {
		if tc.got.Status != http.StatusBadRequest || tc.got.Error != tc.want {
			t.Errorf("%s: %+v", tc.name, tc.got)
		}
	}

	code := o.code()
	for _, tc := range [][3]string{
		{"client_id", chatGPTID, "invalid_grant"},
		{"redirect_uri", claudeRedirect + "/", "invalid_grant"},
		{"code_verifier", strings.Repeat("a", 43), "invalid_grant"},
		{"code_verifier", "short", "invalid_grant"},
		{"resource", "https://other.example.com/mcp", "invalid_target"},
		{"resource", "", "invalid_target"},
	} {
		if got := o.exchange(code, tc[0], tc[1]); got.Status != http.StatusBadRequest || got.Error != tc[2] {
			t.Errorf("%s %q: %+v", tc[0], tc[1], got)
		}
	}
	first := o.exchange(code)
	if first.Status != http.StatusOK || first.TokenType != "Bearer" || first.ExpiresIn != 3600 || first.Scope != "offline_access" {
		t.Fatalf("a wrong request used up the code: %+v", first)
	}
	if !o.works(first.AccessToken) || o.works(first.RefreshToken) || o.works(code) || o.works("") {
		t.Fatal("only the access token gives access")
	}
	if got := o.refresh(first.AccessToken); got.Error != "invalid_grant" {
		t.Fatalf("refresh with an access token: %+v", got)
	}
	if got := o.refresh(first.RefreshToken, "client_id", chatGPTID); got.Error != "invalid_grant" {
		t.Fatalf("refresh by another client: %+v", got)
	}
	if got := o.refresh(first.RefreshToken, "resource", "https://other.example.com/mcp"); got.Error != "invalid_target" {
		t.Fatalf("refresh for another resource: %+v", got)
	}

	// The resource may be left out of a refresh. The replaced token works for one more minute.
	o.now.advance(30 * time.Minute)
	second := o.refresh(first.RefreshToken, "resource", "")
	if second.Status != http.StatusOK || !o.works(second.AccessToken) || !o.works(first.AccessToken) {
		t.Fatalf("refresh %+v", second)
	}
	o.now.advance(time.Minute)
	if again := o.refresh(first.RefreshToken); again.Status != http.StatusOK {
		t.Fatalf("refresh again within the grace time: %+v", again)
	}
	o.now.advance(29 * time.Minute)
	if o.works(first.AccessToken) || !o.works(second.AccessToken) {
		t.Fatal("an access token must end after one hour")
	}
	// Later, somebody else must have it.
	if got := o.refresh(first.RefreshToken); got.Error != "invalid_grant" || o.works(second.AccessToken) || o.count("oauth_connections") != 0 {
		t.Fatalf("reused refresh token: %+v", got)
	}

	o.now.advance(time.Second)
	code = o.code()
	o.now.advance(time.Minute)
	if got := o.exchange(code); got.Error != "invalid_grant" {
		t.Fatalf("expired code: %+v", got)
	}
	code = o.code()
	third := o.exchange(code)
	if got := o.exchange(code); got.Error != "invalid_grant" || o.works(third.AccessToken) || o.refresh(third.RefreshToken).Error != "invalid_grant" {
		t.Fatalf("a code used twice must end the connection: %+v", got)
	}

	last := o.connect()
	o.now.advance(30 * 24 * time.Hour)
	if got := o.refresh(last.RefreshToken); got.Error != "invalid_grant" {
		t.Fatalf("expired refresh token: %+v", got)
	}
	// The clean-up leaves another minute to a request that is still at work.
	o.now.advance(59 * time.Second)
	if n, err := auth.PruneOAuth(t.Context(), o.pool); err != nil || n != 0 || o.count("oauth_tokens") == 0 {
		t.Fatalf("pruned too early %d %v", n, err)
	}
	o.now.advance(time.Second)
	if n, err := auth.PruneOAuth(t.Context(), o.pool); err != nil || n != 1 || o.count("oauth_tokens") != 0 || o.count("oauth_codes") != 0 {
		t.Fatalf("pruned %d %v", n, err)
	}
}

// The minute in which a replaced refresh token still works begins once. Else a stolen token could be kept alive.
func TestOAuthRefreshGrace(t *testing.T) {
	o := newOAuthTest(t)
	tokens := o.connect()
	for range 3 {
		if got := o.refresh(tokens.RefreshToken); got.Status != http.StatusOK {
			t.Fatalf("refresh %+v", got)
		}
		o.now.advance(25 * time.Second)
	}
	if got := o.refresh(tokens.RefreshToken); got.Error != "invalid_grant" || o.count("oauth_connections") != 0 {
		t.Fatalf("after the minute %+v, %d connections", got, o.count("oauth_connections"))
	}
}

func TestOAuthTokenBodyLimit(t *testing.T) {
	o := newOAuthTest(t)
	req := httptest.NewRequest(http.MethodPost, "/api/oauth/token", strings.NewReader("code="+strings.Repeat("a", 16*1024)))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	o.srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

// Two requests at once must not both get a connection from one code, and two refreshes at once must both succeed.
func TestOAuthTokenAtOnce(t *testing.T) {
	o := newOAuthTest(t)
	twice := func(call func() tokenAnswer) (ok int) {
		var wg sync.WaitGroup
		answers := make([]tokenAnswer, 2)
		for i := range answers {
			wg.Go(func() { answers[i] = call() })
		}
		wg.Wait()
		for _, answer := range answers {
			if answer.Status == http.StatusOK {
				ok++
			}
		}
		return ok
	}
	code := o.code()
	// The first exchange stops at the session row, so the second one meets its code while it is in use.
	release := o.hold("SELECT 1 FROM wa_sessions WHERE id = $1 FOR UPDATE", o.sessionID)
	go func() {
		o.waiting(2)
		release()
	}()
	if ok := twice(func() tokenAnswer { return o.exchange(code) }); ok != 1 || o.count("oauth_connections") != 0 {
		t.Fatalf("%d exchanges, %d connections", ok, o.count("oauth_connections"))
	}
	tokens := o.connect()
	if ok := twice(func() tokenAnswer { return o.refresh(tokens.RefreshToken) }); ok != 2 {
		t.Fatalf("%d refreshes", ok)
	}
}

// An approval waits for a password change that has begun, and is then refused.
func TestOAuthApproveDuringPasswordChange(t *testing.T) {
	o := newOAuthTest(t)
	release := o.hold("UPDATE users SET password_hash = 'x' WHERE id = $1", o.userID)
	done := make(chan int, 1)
	go func() { done <- o.authorize(authorizeQuery(), o.sessionID, true, o.cookie).Code }()
	o.waiting(1)
	o.exec("DELETE FROM auth_sessions WHERE user_id = $1", o.userID)
	release()
	if code := <-done; code != http.StatusUnauthorized || o.count("oauth_codes") != 0 {
		t.Fatalf("approval %d, %d codes", code, o.count("oauth_codes"))
	}
}

// An approval waits for a deletion of the session that has begun, and is then refused.
func TestOAuthApproveDuringSessionDeletion(t *testing.T) {
	o := newOAuthTest(t)
	release := o.hold("DELETE FROM wa_sessions WHERE id = $1", o.sessionID)
	done := make(chan int, 1)
	go func() { done <- o.authorize(authorizeQuery(), o.sessionID, true, o.cookie).Code }()
	o.waiting(1)
	release()
	if code := <-done; code != http.StatusForbidden {
		t.Fatalf("approval %d", code)
	}
}

// A password change ends the connection of an exchange that began before it.
func TestOAuthPasswordChangeDuringExchange(t *testing.T) {
	o := newOAuthTest(t)
	code := o.code()
	release := o.hold("SELECT 1 FROM wa_sessions WHERE id = $1 FOR UPDATE", o.sessionID)
	var wg sync.WaitGroup
	var got tokenAnswer
	wg.Go(func() { got = o.exchange(code) })
	o.waiting(1)
	wg.Go(func() {
		rec := post(t, o.srv, "/api/auth/change-password", `{"currentPassword":"password1","newPassword":"password2","revokeOtherSessions":true}`, o.cookie)
		if rec.Code != http.StatusOK {
			t.Errorf("change %d %s", rec.Code, rec.Body)
		}
	})
	o.waiting(2)
	release()
	wg.Wait()
	if n := o.count("oauth_connections"); got.Status != http.StatusOK || n != 0 || o.works(got.AccessToken) {
		t.Fatalf("exchange %+v, %d connections left", got, n)
	}
}

// A disconnect ends the tokens of a refresh that began before it.
func TestOAuthDisconnectDuringRefresh(t *testing.T) {
	o := newOAuthTest(t)
	tokens := o.connect()
	release := o.hold("SELECT 1 FROM oauth_tokens FOR UPDATE")
	var wg sync.WaitGroup
	var got tokenAnswer
	wg.Go(func() { got = o.refresh(tokens.RefreshToken) })
	o.waiting(1)
	wg.Go(func() {
		if _, err := o.pool.Exec(context.Background(), "DELETE FROM oauth_connections WHERE user_id = $1", o.userID); err != nil {
			t.Error(err)
		}
	})
	o.waiting(2)
	release()
	wg.Wait()
	if n := o.count("oauth_connections") + o.count("oauth_tokens"); got.Status != http.StatusOK || n != 0 {
		t.Fatalf("refresh %+v, %d rows left", got, n)
	}
}

// Everything that ends the logins of a user ends the connected apps, and so does the loss of the session.
func TestOAuthRevocation(t *testing.T) {
	admin := func(o *oauthTest) *http.Cookie {
		insertLogin(o.t, o.pool, "root@example.com", "password1", "ADMIN", false)
		return signIn(o.t, o.srv, "root@example.com", "password1")
	}
	ok := func(o *oauthTest, rec *httptest.ResponseRecorder) {
		o.t.Helper()
		if rec.Code != http.StatusOK {
			o.t.Fatalf("%d %s", rec.Code, rec.Body)
		}
	}
	for name, end := range map[string]func(o *oauthTest){
		"password change": func(o *oauthTest) {
			ok(o, post(o.t, o.srv, "/api/auth/change-password", `{"currentPassword":"password1","newPassword":"password2","revokeOtherSessions":true}`, o.cookie))
		},
		"password set by an administrator": func(o *oauthTest) {
			ok(o, post(o.t, o.srv, "/api/auth/admin/set-user-password", fmt.Sprintf(`{"userId":%q,"newPassword":"password2"}`, o.userID), admin(o)))
		},
		"password reset at the start of the server": func(o *oauthTest) {
			o.exec("UPDATE users SET role = 'ADMIN' WHERE id = $1", o.userID)
			cfg := testConfig(false)
			cfg.AdminEmail, cfg.AdminPassword, cfg.AdminResetPassword = "ada@example.com", "password2", true
			if err := auth.Bootstrap(o.t.Context(), o.pool, cfg); err != nil {
				o.t.Fatal(err)
			}
		},
		// The WhatsApp session cannot be removed, so the user stays, blocked.
		"user removed by an administrator": func(o *oauthTest) {
			breakCleanup(o.t, o.pool, o.sessionID)
			srv, _ := removalServer(o.t, o.pool, nil)
			if rec := post(o.t, srv, "/api/auth/admin/remove-user", fmt.Sprintf(`{"userId":%q}`, o.userID), admin(o)); rec.Code != http.StatusServiceUnavailable {
				o.t.Fatalf("%d %s", rec.Code, rec.Body)
			}
			if n := o.count("users WHERE banned"); n != 1 {
				o.t.Fatalf("%d blocked users", n)
			}
			if n := o.count("oauth_connections") + o.count("oauth_codes"); n != 0 {
				o.t.Errorf("%d connections and codes left", n)
			}
		},
		"user blocked":    func(o *oauthTest) { o.exec("UPDATE users SET banned = true WHERE id = $1", o.userID) },
		"session deleted": func(o *oauthTest) { o.exec("DELETE FROM wa_sessions WHERE id = $1", o.sessionID) },
		"session moved to another user": func(o *oauthTest) {
			o.exec("UPDATE wa_sessions SET user_id = $1", fixtures.User(o.t, o.pool, fixtures.UserOpts{}).ID)
		},
		"another address": func(o *oauthTest) { o.exec("UPDATE oauth_connections SET resource = 'https://old.example.com/mcp'") },
		"disconnected": func(o *oauthTest) {
			var id string
			if err := o.pool.QueryRow(context.Background(), "SELECT id FROM oauth_connections").Scan(&id); err != nil {
				o.t.Fatal(err)
			}
			ok(o, post(o.t, o.srv, "/api/auth/oauth/delete", fmt.Sprintf(`{"connectionId":%q}`, id), o.cookie))
		},
	} {
		t.Run(name, func(t *testing.T) {
			o := newOAuthTest(t)
			tokens, code := o.connect(), o.code()
			if !o.works(tokens.AccessToken) {
				t.Fatal("no access before")
			}
			end(o)
			if o.works(tokens.AccessToken) {
				t.Error("the access token still works")
			}
			if got := o.refresh(tokens.RefreshToken); got.Error != "invalid_grant" {
				t.Errorf("refresh %+v", got)
			}
			if name == "disconnected" || name == "another address" {
				return
			}
			if got := o.exchange(code); got.Error != "invalid_grant" {
				t.Errorf("exchange %+v", got)
			}
		})
	}
}

type oauthPage struct {
	App struct {
		Name    string `json:"name"`
		Host    string `json:"host"`
		Company string `json:"company"`
	} `json:"app"`
	User *struct {
		Email string `json:"email"`
	} `json:"user"`
	Sessions []struct {
		ID          string  `json:"id"`
		DisplayName *string `json:"displayName"`
	} `json:"sessions"`
	RedirectTo string `json:"redirectTo"`
	Code       string `json:"code"`
}

func TestOAuthRequest(t *testing.T) {
	o := newOAuthTest(t)
	fixtures.Session(t, o.pool, fixtures.SessionOpts{UserID: fixtures.User(t, o.pool, fixtures.UserOpts{}).ID})
	archived := fixtures.Session(t, o.pool, fixtures.SessionOpts{UserID: o.userID})
	o.exec("UPDATE wa_sessions SET archived = true WHERE id = $1", archived.ID)
	page := func(query string, cookie *http.Cookie) (int, oauthPage) {
		t.Helper()
		rec := get(t, o.srv, "/api/auth/oauth/request?"+query, cookie)
		var body oauthPage
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
		return rec.Code, body
	}
	status, body := page(authorizeQuery(), nil)
	if status != http.StatusOK || body.App.Name != "Claude" || body.App.Host != "claude.ai" || body.App.Company != "Anthropic" || body.User != nil || body.Sessions == nil || len(body.Sessions) != 0 {
		t.Fatalf("signed out: %d %+v", status, body)
	}
	status, body = page(authorizeQuery("client_id", chatGPTID, "redirect_uri", "https://chatgpt.com/connector_platform_oauth_redirect"), o.cookie)
	if status != http.StatusOK || body.App.Name != "ChatGPT" || body.App.Company != "OpenAI" || body.User == nil || body.User.Email != "ada@example.com" ||
		len(body.Sessions) != 1 || body.Sessions[0].ID != o.sessionID || *body.Sessions[0].DisplayName != "Shop" {
		t.Fatalf("signed in: %d %+v", status, body)
	}

	o.exec("UPDATE users SET banned = true WHERE id = $1", o.userID)
	if status, body := page(authorizeQuery(), o.cookie); status != http.StatusOK || body.User != nil || len(body.Sessions) != 0 {
		t.Fatalf("blocked user: %d %+v", status, body)
	}
	if rec := o.authorize(authorizeQuery(), o.sessionID, true, o.cookie); rec.Code != http.StatusUnauthorized {
		t.Fatalf("blocked user: %d %s", rec.Code, rec.Body)
	}
	o.exec("UPDATE users SET banned = false WHERE id = $1", o.userID)
	if status, body := page(authorizeQuery()+"&state=%zz", o.cookie); status != http.StatusBadRequest || body.Code != "VALIDATION_ERROR" {
		t.Fatalf("broken query: %d %+v", status, body)
	}

	// These stay on the page: the address to go back to is not one of a known app.
	for name, query := range map[string]string{
		"empty":                     "",
		"unknown client":            authorizeQuery("client_id", "https://evil.example.com/client.json"),
		"Claude Code":               authorizeQuery("client_id", "https://claude.ai/oauth/claude-code-client-metadata", "redirect_uri", "http://localhost:4711/callback"),
		"other redirect":            authorizeQuery("redirect_uri", "https://evil.example.com/"),
		"redirect with extra":       authorizeQuery("redirect_uri", claudeRedirect+"?next=https://evil.example.com"),
		"redirect of the other app": authorizeQuery("redirect_uri", "https://chatgpt.com/connector_platform_oauth_redirect"),
		"two redirects":             authorizeQuery() + "&redirect_uri=https%3A%2F%2Fevil.example.com",
	} {
		if status, body := page(query, o.cookie); status != http.StatusBadRequest || body.Code != "OAUTH_APP_UNKNOWN" || body.RedirectTo != "" {
			t.Errorf("%s: %d %+v", name, status, body)
		}
		if rec := o.authorize(query, o.sessionID, true, o.cookie); rec.Code != http.StatusBadRequest || strings.Contains(rec.Body.String(), "redirectTo") {
			t.Errorf("%s: authorize %d %s", name, rec.Code, rec.Body)
		}
	}
	// These go back to the app, before and after the approval.
	for _, tc := range []struct{ query, want string }{
		{authorizeQuery("response_type", "token"), "unsupported_response_type"},
		{authorizeQuery("response_type", ""), "invalid_request"},
		{authorizeQuery("code_challenge", ""), "invalid_request"},
		{authorizeQuery("code_challenge", "short"), "invalid_request"},
		{authorizeQuery("code_challenge_method", "plain"), "invalid_request"},
		{authorizeQuery("code_challenge_method", ""), "invalid_request"},
		{authorizeQuery("resource", "https://other.example.com/mcp"), "invalid_target"},
		{authorizeQuery("resource", ""), "invalid_target"},
	} {
		for name, rec := range map[string]*httptest.ResponseRecorder{
			"request":   get(t, o.srv, "/api/auth/oauth/request?"+tc.query, nil),
			"authorize": o.authorize(tc.query, o.sessionID, true, o.cookie),
		} {
			address, query := redirect(t, rec)
			if address != claudeRedirect || query.Get("error") != tc.want || query.Get("state") != "s t&1" || query.Get("iss") != "http://localhost:3001" || query.Has("code") {
				t.Errorf("%s %s: %s %v", name, tc.want, address, query)
			}
		}
	}
	if n := o.count("oauth_codes"); n != 0 {
		t.Fatalf("%d codes stored", n)
	}
}

func TestOAuthAuthorize(t *testing.T) {
	o := newOAuthTest(t)
	address, query := redirect(t, o.authorize(authorizeQuery(), o.sessionID, true, o.cookie))
	if address != claudeRedirect || query.Get("code") == "" || query.Get("state") != "s t&1" || query.Get("iss") != "http://localhost:3001" || len(query) != 3 {
		t.Fatalf("allow %s %v", address, query)
	}
	if _, query := redirect(t, o.authorize(authorizeQuery("state", ""), o.sessionID, true, o.cookie)); query.Has("state") {
		t.Fatalf("state was not sent: %v", query)
	}
	if _, query := redirect(t, o.authorize(authorizeQuery(), "", false, o.cookie)); query.Get("error") != "access_denied" || query.Has("code") || query.Get("state") != "s t&1" {
		t.Fatalf("deny %v", query)
	}

	stranger := fixtures.Session(t, o.pool, fixtures.SessionOpts{UserID: fixtures.User(t, o.pool, fixtures.UserOpts{}).ID})
	archived := fixtures.Session(t, o.pool, fixtures.SessionOpts{UserID: o.userID})
	o.exec("UPDATE wa_sessions SET archived = true WHERE id = $1", archived.ID)
	insertLogin(t, o.pool, "root@example.com", "password1", "ADMIN", false)
	root := signIn(t, o.srv, "root@example.com", "password1")
	before := o.count("oauth_codes")
	for _, tc := range []struct {
		name      string
		sessionID string
		cookie    *http.Cookie
		want      int
	}{
		{"signed out", o.sessionID, nil, http.StatusUnauthorized},
		{"session of another user", stranger.ID, o.cookie, http.StatusForbidden},
		{"administrator, session of another user", o.sessionID, root, http.StatusForbidden},
		{"archived session", archived.ID, o.cookie, http.StatusForbidden},
		{"unknown session", "nope", o.cookie, http.StatusForbidden},
		{"zero byte", "a\x00", o.cookie, http.StatusForbidden},
		{"no session", "", o.cookie, http.StatusBadRequest},
	} {
		if rec := o.authorize(authorizeQuery(), tc.sessionID, true, tc.cookie); rec.Code != tc.want {
			t.Errorf("%s: %d %s", tc.name, rec.Code, rec.Body)
		}
	}
	for _, body := range []string{`{}`, `{"query":"","sessionId":"x"}`, `{"query":"","allow":"yes"}`, `{"query":"%zz","allow":false}`, `{"query":"","allow":false,"extra":1}`} {
		if rec := post(t, o.srv, "/api/auth/oauth/authorize", body, o.cookie); rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "VALIDATION_ERROR") {
			t.Errorf("%s: %d %s", body, rec.Code, rec.Body)
		}
	}
	// Another website cannot approve with the cookie of the person, and an API key cannot approve at all.
	if rec := postJSON(t, o.srv, "/api/auth/oauth/authorize", `{}`, "https://claude.ai"); rec.Code != http.StatusForbidden {
		t.Errorf("another origin: %d %s", rec.Code, rec.Body)
	}
	_, key := createKey(t, o.srv, o.cookie, `{"name":"key","metadata":{"scope":"global"}}`)
	for _, path := range []string{"/api/auth/oauth/authorize", "/api/auth/oauth/delete", "/api/auth/oauth/list"} {
		method := http.MethodPost
		if strings.HasSuffix(path, "list") {
			method = http.MethodGet
		}
		req := httptest.NewRequest(method, path, strings.NewReader(`{}`))
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", "http://localhost:3001")
		req.Header.Set("X-Api-Key", key)
		rec := httptest.NewRecorder()
		o.srv.ServeHTTP(rec, req)
		if rec.Code != http.StatusForbidden {
			t.Errorf("%s with an API key: %d %s", path, rec.Code, rec.Body)
		}
	}
	if o.works(key) {
		t.Error("an API key is taken for an access token")
	}
	if n := o.count("oauth_codes"); n != before {
		t.Fatalf("%d codes, want %d", n, before)
	}
}

func TestOAuthConnections(t *testing.T) {
	o := newOAuthTest(t)
	insertLogin(t, o.pool, "bob@example.com", "password1", "USER", false)
	bob := signIn(t, o.srv, "bob@example.com", "password1")
	type connection struct {
		ID  string `json:"id"`
		App struct {
			Name string `json:"name"`
			Host string `json:"host"`
		} `json:"app"`
		SessionID   string  `json:"sessionId"`
		DisplayName *string `json:"displayName"`
		CreatedAt   string  `json:"createdAt"`
		LastUsedAt  string  `json:"lastUsedAt"`
	}
	list := func(cookie *http.Cookie) []connection {
		t.Helper()
		rec := get(t, o.srv, "/api/auth/oauth/list", cookie)
		var body struct {
			Connections []connection `json:"connections"`
		}
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &body) != nil || body.Connections == nil {
			t.Fatalf("list %d %s", rec.Code, rec.Body)
		}
		return body.Connections
	}
	if got := list(o.cookie); len(got) != 0 {
		t.Fatalf("list %+v", got)
	}
	first := o.connect()
	o.now.advance(time.Second)
	second := o.connect()
	// The last use is stored once a minute.
	o.now.advance(30 * time.Second)
	o.works(first.AccessToken)
	if got := list(o.cookie)[1].LastUsedAt; got != "2026-06-01T12:00:00.000Z" {
		t.Fatalf("last use %s", got)
	}
	o.now.advance(time.Minute)
	o.works(first.AccessToken)
	got := list(o.cookie)
	if len(got) != 2 || got[1].App.Name != "Claude" || got[1].App.Host != "claude.ai" || got[1].SessionID != o.sessionID || *got[1].DisplayName != "Shop" ||
		got[1].CreatedAt != "2026-06-01T12:00:00.000Z" || got[1].LastUsedAt != "2026-06-01T12:01:31.000Z" {
		t.Fatalf("list %+v", got)
	}
	if len(list(bob)) != 0 {
		t.Fatal("another user sees the connections")
	}
	remove := func(id string, cookie *http.Cookie) int {
		return post(t, o.srv, "/api/auth/oauth/delete", fmt.Sprintf(`{"connectionId":%q}`, id), cookie).Code
	}
	if code := remove(got[1].ID, bob); code != http.StatusNotFound || !o.works(first.AccessToken) {
		t.Fatalf("another user: %d", code)
	}
	if code := remove("", o.cookie); code != http.StatusBadRequest {
		t.Fatalf("no id: %d", code)
	}
	o.now.advance(time.Second)
	if o.refresh(second.RefreshToken); list(o.cookie)[0].LastUsedAt != "2026-06-01T12:01:32.000Z" {
		t.Fatalf("a refresh is a use too: %+v", list(o.cookie)[0])
	}
	if code := remove(got[1].ID, o.cookie); code != http.StatusOK || o.works(first.AccessToken) || len(list(o.cookie)) != 1 {
		t.Fatalf("delete: %d", code)
	}
	if code := remove(got[1].ID, o.cookie); code != http.StatusNotFound {
		t.Fatalf("delete again: %d", code)
	}
	o.exec("UPDATE oauth_connections SET resource = 'https://old.example.com/mcp'")
	if got := list(o.cookie); len(got) != 0 {
		t.Fatalf("a connection of a former address is listed: %+v", got)
	}
}
