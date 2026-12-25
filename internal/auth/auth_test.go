package auth_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/auth"
	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/benalexb/zappaz-go/internal/db/dbq"
	"github.com/benalexb/zappaz-go/internal/httpapi"
	"github.com/benalexb/zappaz-go/internal/logging"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestPasswordRoundTrip(t *testing.T) {
	ctx := context.Background()
	hashed, err := auth.Hash(ctx, "password1")
	if err != nil {
		t.Fatal(err)
	}
	ok, err := auth.Verify(ctx, "password1", hashed)
	if err != nil || !ok {
		t.Fatalf("verify %v %v", ok, err)
	}
	ok, err = auth.Verify(ctx, "password2", hashed)
	if err != nil || ok {
		t.Fatalf("mismatch %v %v", ok, err)
	}
	ok, err = auth.Verify(ctx, "password1", "fixture-password-hash")
	if err != nil || ok {
		t.Fatalf("malformed %v %v", ok, err)
	}
}

func TestAuthHTTP(t *testing.T) {
	pool := testdb.New(t)
	srv := newServer(t, pool, false)
	insertLogin(t, pool, "ada@example.com", "password1", "USER", false)

	bad := postJSON(t, srv, "/api/auth/sign-in/email", `{"email":"nope","password":"password1"}`, "")
	if bad.Code != http.StatusBadRequest || !strings.Contains(bad.Body.String(), `"INVALID_EMAIL"`) {
		t.Fatalf("bad email %d %s", bad.Code, bad.Body)
	}
	unknown := postJSON(t, srv, "/api/auth/sign-in/email", `{"email":"missing@example.com","password":"password1"}`, "")
	if unknown.Code != http.StatusUnauthorized || !strings.Contains(unknown.Body.String(), `"INVALID_EMAIL_OR_PASSWORD"`) {
		t.Fatalf("unknown %d %s", unknown.Code, unknown.Body)
	}
	wrong := postJSON(t, srv, "/api/auth/sign-in/email", `{"email":"ada@example.com","password":"wrongpass"}`, "")
	if wrong.Code != http.StatusUnauthorized {
		t.Fatalf("wrong %d %s", wrong.Code, wrong.Body)
	}

	insertLogin(t, pool, "banned@example.com", "password1", "USER", true)
	banned := postJSON(t, srv, "/api/auth/sign-in/email", `{"email":"banned@example.com","password":"password1"}`, "")
	if banned.Code != http.StatusForbidden || !strings.Contains(banned.Body.String(), `"BANNED_USER"`) {
		t.Fatalf("banned %d %s", banned.Code, banned.Body)
	}

	evil := postJSON(t, srv, "/api/auth/sign-in/email", `{"email":"ada@example.com","password":"password1"}`, "http://evil.example")
	if evil.Code != http.StatusForbidden || evil.Body.String() != `{"message":"Untrusted request origin","code":"UNTRUSTED_ORIGIN"}` {
		t.Fatalf("origin %d %s", evil.Code, evil.Body)
	}
	withCookie := httptest.NewRequest(http.MethodPost, "/api/auth/sign-in/email", strings.NewReader(`{"email":"ada@example.com","password":"password1"}`))
	withCookie.Header.Set("Content-Type", "application/json")
	withCookie.Header.Set("Cookie", "foo=bar")
	cookieOrigin := httptest.NewRecorder()
	srv.ServeHTTP(cookieOrigin, withCookie)
	if cookieOrigin.Code != http.StatusForbidden {
		t.Fatalf("cookie without origin %d", cookieOrigin.Code)
	}
	keyed := postJSON(t, srv, "/api/auth/sign-in/email", `{"email":"ada@example.com","password":"password1"}`, "http://localhost:3001")
	keyed.Result().Header.Set("X-Api-Key", "zappaz_abc")
	req := httptest.NewRequest(http.MethodPost, "/api/auth/sign-in/email", strings.NewReader(`{"email":"ada@example.com","password":"password1"}`))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "http://localhost:3001")
	req.Header.Set("X-Api-Key", "zappaz_abc")
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "Login session required") {
		t.Fatalf("api key %d %s", rec.Code, rec.Body)
	}

	ok := postJSON(t, srv, "/api/auth/sign-in/email", `{"email":"Ada@Example.com","password":"password1","rememberMe":true}`, "http://localhost:3001")
	if ok.Code != http.StatusOK {
		t.Fatalf("sign-in %d %s", ok.Code, ok.Body)
	}
	var signed map[string]any
	if err := json.Unmarshal(ok.Body.Bytes(), &signed); err != nil {
		t.Fatal(err)
	}
	if signed["redirect"] != false {
		t.Fatalf("redirect %#v", signed["redirect"])
	}
	if _, exists := signed["token"]; exists {
		t.Fatal("token leaked")
	}
	setCookie := ok.Header().Get("Set-Cookie")
	for _, want := range []string{"zappaz.session_token=", "Max-Age=86400", "Path=/", "HttpOnly", "SameSite=Lax"} {
		if !strings.Contains(setCookie, want) {
			t.Fatalf("cookie %q missing %s", setCookie, want)
		}
	}
	if strings.Contains(setCookie, "; Secure") {
		t.Fatalf("dev cookie secure %s", setCookie)
	}
	cookie := ok.Result().Cookies()[0]
	session := get(t, srv, "/api/auth/get-session", cookie)
	if session.Code != http.StatusOK || !strings.Contains(session.Body.String(), `"email":"ada@example.com"`) {
		t.Fatalf("session %d %s", session.Code, session.Body)
	}
	none := get(t, srv, "/api/auth/get-session", nil)
	if strings.TrimSpace(none.Body.String()) != "null" {
		t.Fatalf("anonymous %s", none.Body)
	}

	tampered := *cookie
	tampered.Value = cookie.Value + "x"
	if body := strings.TrimSpace(get(t, srv, "/api/auth/get-session", &tampered).Body.String()); body != "null" {
		t.Fatalf("tampered %s", body)
	}

	noAuth := post(t, srv, "/api/auth/update-user", `{"name":"Ann"}`, nil)
	if noAuth.Code != http.StatusUnauthorized || noAuth.Body.String() != `{"message":"Unauthorized","code":"UNAUTHORIZED"}` || noAuth.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("401 %d %q %s", noAuth.Code, noAuth.Body.String(), noAuth.Header().Get("Content-Type"))
	}
	badProfile := post(t, srv, "/api/auth/update-user", `{"name":"Ann","extra":1}`, cookie)
	if badProfile.Code != http.StatusBadRequest || !strings.Contains(badProfile.Body.String(), "Invalid profile input") {
		t.Fatalf("profile %d %s", badProfile.Code, badProfile.Body)
	}
	renamed := post(t, srv, "/api/auth/update-user", `{"name":" Ann "}`, cookie)
	if renamed.Code != http.StatusOK {
		t.Fatalf("rename %d %s", renamed.Code, renamed.Body)
	}
	if !strings.Contains(get(t, srv, "/api/auth/get-session", cookie).Body.String(), `"name":"Ann"`) {
		t.Fatal("name not updated")
	}

	same := post(t, srv, "/api/auth/change-email", `{"newEmail":"ada@example.com"}`, cookie)
	if same.Code != http.StatusBadRequest || !strings.Contains(same.Body.String(), "Email is the same") {
		t.Fatalf("same email %d %s", same.Code, same.Body)
	}
	insertLogin(t, pool, "taken@example.com", "password1", "USER", false)
	taken := post(t, srv, "/api/auth/change-email", `{"newEmail":"taken@example.com"}`, cookie)
	if taken.Code != http.StatusOK || !strings.Contains(taken.Body.String(), `"status":true`) {
		t.Fatalf("taken %d %s", taken.Code, taken.Body)
	}
	if !strings.Contains(get(t, srv, "/api/auth/get-session", cookie).Body.String(), `"email":"ada@example.com"`) {
		t.Fatal("email changed despite collision")
	}
	changed := post(t, srv, "/api/auth/change-email", `{"newEmail":"ada2@example.com"}`, cookie)
	if changed.Code != http.StatusOK {
		t.Fatalf("change email %d %s", changed.Code, changed.Body)
	}

	missing := get(t, srv, "/api/auth/nope", nil)
	if missing.Code != http.StatusNotFound || !strings.Contains(missing.Body.String(), "Not found") {
		t.Fatalf("missing %d %s", missing.Code, missing.Body)
	}
}

func TestSessionCookieProductionAndPassword(t *testing.T) {
	pool := testdb.New(t)
	prod := newServer(t, pool, true)
	insertLogin(t, pool, "ada@example.com", "password1", "ADMIN", false)
	signed := postJSON(t, prod, "/api/auth/sign-in/email", `{"email":"ada@example.com","password":"password1"}`, "")
	if signed.Code != http.StatusOK {
		t.Fatalf("prod sign-in %d %s", signed.Code, signed.Body)
	}
	raw := signed.Header().Get("Set-Cookie")
	if !strings.Contains(raw, "__Secure-zappaz.session_token=") || !strings.Contains(raw, "; Secure") {
		t.Fatalf("prod cookie %s", raw)
	}
	cookie := signed.Result().Cookies()[0]
	key := fixtures.APIKey(t, pool, userID(t, pool, "ada@example.com"))
	created := post(t, prod, "/api/auth/api-key/create", `{"name":"cli","metadata":{"scope":"global"}}`, cookie)
	if created.Code != http.StatusOK || !strings.Contains(created.Body.String(), `"key":"zappaz_`) {
		t.Fatalf("create key %d %s", created.Code, created.Body)
	}
	changed := post(t, prod, "/api/auth/change-password", `{"currentPassword":"password1","newPassword":"password2","revokeOtherSessions":false}`, cookie)
	if changed.Code != http.StatusOK || !strings.Contains(changed.Body.String(), `"email":"ada@example.com"`) {
		t.Fatalf("change password %d %s", changed.Code, changed.Body)
	}
	next := changed.Result().Cookies()
	if len(next) == 0 {
		t.Fatal("no replacement cookie")
	}
	if strings.TrimSpace(get(t, prod, "/api/auth/get-session", cookie).Body.String()) != "null" {
		t.Fatal("old session survived")
	}
	if !strings.Contains(get(t, prod, "/api/auth/get-session", next[0]).Body.String(), `"email":"ada@example.com"`) {
		t.Fatal("new session missing")
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/session", nil)
	req.Header.Set("X-Api-Key", key.Plaintext)
	apiRouter(t, pool).ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("revoked key %d %s", rec.Code, rec.Body)
	}

	out := post(t, prod, "/api/auth/sign-out", "", next[0])
	if out.Code != http.StatusOK || !strings.Contains(out.Header().Get("Set-Cookie"), "Max-Age=0") {
		t.Fatalf("sign-out %d %s", out.Code, out.Header().Get("Set-Cookie"))
	}
}

func TestAdminUsers(t *testing.T) {
	pool := testdb.New(t)
	srv := newServer(t, pool, false)
	cfg := testConfig(false)
	cfg.AdminEmail = "admin@example.com"
	cfg.AdminPassword = "password1"
	if err := auth.Bootstrap(context.Background(), pool, cfg); err != nil {
		t.Fatal(err)
	}
	cookie := signIn(t, srv, "admin@example.com", "password1")
	created := post(t, srv, "/api/auth/admin/create-user", `{"email":"maria@example.com","password":"password1","name":"Maria","data":{"lastName":"Silva","phone":"5511999999999"}}`, cookie)
	if created.Code != http.StatusOK || !strings.Contains(created.Body.String(), `"role":"USER"`) || !strings.Contains(created.Body.String(), `"lastName":"Silva"`) {
		t.Fatalf("create %d %s", created.Code, created.Body)
	}
	dup := post(t, srv, "/api/auth/admin/create-user", `{"email":"maria@example.com","password":"password1","name":"Maria","data":{"lastName":"Silva"}}`, cookie)
	if dup.Code != http.StatusBadRequest || !strings.Contains(dup.Body.String(), "USER_ALREADY_EXISTS_USE_ANOTHER_EMAIL") {
		t.Fatalf("dup %d %s", dup.Code, dup.Body)
	}
	list := get(t, srv, "/api/auth/admin/list-users?limit=10&offset=0", cookie)
	var listed struct {
		Users []struct {
			Email string `json:"email"`
		} `json:"users"`
		Total  int  `json:"total"`
		Limit  int  `json:"limit"`
		Offset *int `json:"offset"`
	}
	if err := json.Unmarshal(list.Body.Bytes(), &listed); err != nil {
		t.Fatal(err)
	}
	if listed.Total != 2 || listed.Limit != 10 || listed.Offset != nil || listed.Users[0].Email != "admin@example.com" || listed.Users[1].Email != "maria@example.com" {
		t.Fatalf("list %#v", listed)
	}
	onlyUser := get(t, srv, "/api/auth/admin/list-users?filterField=role&filterOperator=eq&filterValue=USER", cookie)
	if strings.Contains(onlyUser.Body.String(), "admin@example.com") || !strings.Contains(onlyUser.Body.String(), "maria@example.com") {
		t.Fatalf("filter %s", onlyUser.Body)
	}
	userCookie := signIn(t, srv, "maria@example.com", "password1")
	forbidden := get(t, srv, "/api/auth/admin/list-users", userCookie)
	if forbidden.Code != http.StatusForbidden || forbidden.Body.String() != `{"message":"Forbidden","code":"FORBIDDEN"}` {
		t.Fatalf("forbidden %d %q", forbidden.Code, forbidden.Body.String())
	}
	maria := userID(t, pool, "maria@example.com")
	updated := post(t, srv, "/api/auth/admin/update-user", `{"userId":"`+maria+`","data":{"name":"Maria"}}`, cookie)
	if updated.Code != http.StatusOK || strings.Contains(updated.Body.String(), `"user"`) {
		t.Fatalf("update %d %s", updated.Code, updated.Body)
	}
	missingUser := post(t, srv, "/api/auth/admin/set-role", `{"userId":"missing","role":"USER"}`, cookie)
	if missingUser.Code != http.StatusNotFound || !strings.Contains(missingUser.Body.String(), `"code":"USER_NOT_FOUND"`) {
		t.Fatalf("set-role missing %d %s", missingUser.Code, missingUser.Body)
	}
	self := post(t, srv, "/api/auth/admin/remove-user", `{"userId":"`+userID(t, pool, "admin@example.com")+`"}`, cookie)
	if self.Code != http.StatusConflict || self.Body.String() != `{"message":"The last administrator cannot be removed.","code":"LAST_ADMIN"}` {
		t.Fatalf("last admin %d %s", self.Code, self.Body)
	}
	second := post(t, srv, "/api/auth/admin/create-user", `{"email":"boss@example.com","password":"password1","name":"Boss","role":"ADMIN","data":{"lastName":"Z"}}`, cookie)
	if second.Code != http.StatusOK {
		t.Fatalf("second admin %d %s", second.Code, second.Body)
	}
	bossCookie := signIn(t, srv, "boss@example.com", "password1")
	own := post(t, srv, "/api/auth/admin/remove-user", `{"userId":"`+userID(t, pool, "boss@example.com")+`"}`, bossCookie)
	if own.Code != http.StatusBadRequest || own.Body.String() != `{"message":"You cannot delete your own account.","code":"SELF_DELETE"}` {
		t.Fatalf("self %d %s", own.Code, own.Body)
	}
	session := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: maria})
	removed := post(t, srv, "/api/auth/admin/remove-user", `{"userId":"`+maria+`"}`, cookie)
	if removed.Code != http.StatusOK {
		t.Fatalf("remove %d %s", removed.Code, removed.Body)
	}
	var left int
	if err := pool.QueryRow(context.Background(), "SELECT count(*) FROM wa_sessions WHERE id = $1", session.ID).Scan(&left); err != nil {
		t.Fatal(err)
	}
	if left != 0 {
		t.Fatal("session row survived user removal")
	}
}

// TestRecheckUser: a recheck neither counts nor is refused by the rate limit, and it refuses
// the same keys as RequestUser.
func TestRecheckUser(t *testing.T) {
	pool := testdb.New(t)
	user := fixtures.User(t, pool, fixtures.UserOpts{})
	key := fixtures.APIKey(t, pool, user.ID)
	a := auth.New(pool, &config.Config{ClientSecret: strings.Repeat("s", 32)}, nil, context.Background())
	req := httptest.NewRequest(http.MethodGet, "/api/ws", nil)
	req.Header.Set("X-Api-Key", key.Plaintext)
	set := func(keyID, assignments string) {
		t.Helper()
		if _, err := pool.Exec(context.Background(), "UPDATE api_keys SET "+assignments+" WHERE id = $1", keyID); err != nil {
			t.Fatal(err)
		}
	}
	code := func(err error) apperr.Code {
		var app *apperr.Error
		if errors.As(err, &app) {
			return app.Code
		}
		return ""
	}

	set(key.ID, "request_count = rate_limit_max - 1, last_request = now()")
	for range 3 {
		p, err := a.RecheckUser(req)
		if err != nil || p == nil || p.User.ID != user.ID || p.Scope == nil || p.Scope.Kind != "global" {
			t.Fatalf("recheck %+v %v", p, err)
		}
	}
	// The rechecks left the last request of the window for RequestUser.
	if _, err := a.RequestUser(req); err != nil {
		t.Fatal(err)
	}
	if _, err := a.RequestUser(req); code(err) != apperr.CodeRateLimited {
		t.Fatalf("over the limit: %v", err)
	}
	if _, err := a.RecheckUser(req); err != nil {
		t.Fatalf("recheck over the limit: %v", err)
	}

	for name, assignments := range map[string]string{
		"disabled": "enabled = false",
		"expired":  "expires_at = now() - interval '1 second'",
	} {
		// A key of its own, so that no case is refused because of another one.
		key := fixtures.APIKey(t, pool, user.ID)
		req.Header.Set("X-Api-Key", key.Plaintext)
		if _, err := a.RecheckUser(req); err != nil {
			t.Fatalf("%s, before: %v", name, err)
		}
		set(key.ID, assignments)
		if _, err := a.RecheckUser(req); code(err) != apperr.CodeUnauthorized {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

func TestAPIKeyRateLimit(t *testing.T) {
	pool := testdb.New(t)
	user := fixtures.User(t, pool, fixtures.UserOpts{})
	key := fixtures.APIKey(t, pool, user.ID)
	h := apiRouter(t, pool)
	var okN, limited, other atomic.Int32
	var sample string
	var mu sync.Mutex
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < 200; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodGet, "/api/v1/session", nil)
			req.Header.Set("X-Api-Key", key.Plaintext)
			h.ServeHTTP(rec, req)
			switch rec.Code {
			case http.StatusOK:
				okN.Add(1)
			case http.StatusTooManyRequests:
				limited.Add(1)
				mu.Lock()
				if sample == "" {
					sample = rec.Body.String()
				}
				mu.Unlock()
			default:
				other.Add(1)
				mu.Lock()
				sample = rec.Body.String()
				mu.Unlock()
			}
		}()
	}
	close(start)
	wg.Wait()
	if okN.Load() != 120 || limited.Load() != 80 || other.Load() != 0 {
		t.Fatalf("ok %d limited %d other %d sample %s", okN.Load(), limited.Load(), other.Load(), sample)
	}
	if !strings.Contains(sample, "API key rate limit exceeded") {
		t.Fatalf("sample %s", sample)
	}

	if _, err := pool.Exec(context.Background(), "UPDATE api_keys SET enabled = false, request_count = 0, last_request = NULL WHERE id = $1", key.ID); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/session", nil)
	req.Header.Set("X-Api-Key", key.Plaintext)
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "Invalid or expired API key") {
		t.Fatalf("disabled %d %s", rec.Code, rec.Body)
	}
	var count int
	if err := pool.QueryRow(context.Background(), "SELECT request_count FROM api_keys WHERE id = $1", key.ID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("disabled key counted %d", count)
	}
}

func TestAuthProductionLimiter(t *testing.T) {
	pool := testdb.New(t)
	srv := newServer(t, pool, true)
	insertLogin(t, pool, "ada@example.com", "password1", "USER", false)
	for i := 0; i < 5; i++ {
		res := postJSON(t, srv, "/api/auth/sign-in/email", `{"email":"ada@example.com","password":"password1"}`, "")
		if res.Code != http.StatusOK {
			t.Fatalf("sign-in %d: %d %s", i, res.Code, res.Body)
		}
	}
	blocked := postJSON(t, srv, "/api/auth/sign-in/email", `{"email":"ada@example.com","password":"password1"}`, "")
	if blocked.Code != http.StatusTooManyRequests || blocked.Header().Get("X-Retry-After") == "" || !strings.Contains(blocked.Body.String(), `"code":"RATE_LIMITED"`) {
		t.Fatalf("limited %d %s retry %q", blocked.Code, blocked.Body, blocked.Header().Get("X-Retry-After"))
	}
}

func TestGuards(t *testing.T) {
	pool := testdb.New(t)
	srv := newServer(t, pool, false)
	insertLogin(t, pool, "admin@example.com", "password1", "ADMIN", false)
	insertLogin(t, pool, "ada@example.com", "password1", "USER", false)
	adminCookie := signIn(t, srv, "admin@example.com", "password1")
	userCookie := signIn(t, srv, "ada@example.com", "password1")
	owned := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: userID(t, pool, "ada@example.com")})
	if _, err := pool.Exec(context.Background(), "UPDATE wa_sessions SET enabled = false WHERE id = $1", owned.ID); err != nil {
		t.Fatal(err)
	}
	other := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: userID(t, pool, "admin@example.com")})
	h := guardRouter(t, pool, srv, other.ID)

	unknown := hit(t, h, http.MethodGet, "/api/v1/session/missing", nil, "")
	if unknown.Code != http.StatusUnauthorized || !strings.Contains(unknown.Body.String(), `"code":"SESSION_NOT_FOUND","message":"Unknown session"`) {
		t.Fatalf("unknown %d %s", unknown.Code, unknown.Body)
	}
	noAuth := hit(t, h, http.MethodGet, "/api/v1/session/"+owned.ID, nil, "")
	if noAuth.Code != http.StatusUnauthorized || !strings.Contains(noAuth.Body.String(), "Access denied") {
		t.Fatalf("no auth %d %s", noAuth.Code, noAuth.Body)
	}
	disabled := hit(t, h, http.MethodGet, "/api/v1/session/"+owned.ID, userCookie, "")
	if disabled.Code != http.StatusBadRequest || !strings.Contains(disabled.Body.String(), `"code":"SESSION_NOT_ENABLED","message":"Session not enabled"`) {
		t.Fatalf("disabled %d %s", disabled.Code, disabled.Body)
	}
	if _, err := pool.Exec(context.Background(), "UPDATE wa_sessions SET enabled = true WHERE id = $1", owned.ID); err != nil {
		t.Fatal(err)
	}
	offline := hit(t, h, http.MethodGet, "/api/v1/session/"+owned.ID, userCookie, "")
	if offline.Code != http.StatusBadRequest || !strings.Contains(offline.Body.String(), `"code":"SESSION_NOT_CONNECTED","message":"Session not connected"`) {
		t.Fatalf("offline %d %s", offline.Code, offline.Body)
	}
	online := hit(t, h, http.MethodGet, "/api/v1/session/"+other.ID, adminCookie, "")
	if online.Code != http.StatusNoContent {
		t.Fatalf("online %d %s", online.Code, online.Body)
	}
	role := hit(t, h, http.MethodGet, "/admin/session", userCookie, "")
	if role.Code != http.StatusForbidden || !strings.Contains(role.Body.String(), "Access denied") {
		t.Fatalf("role %d %s", role.Code, role.Body)
	}
	adminOK := hit(t, h, http.MethodGet, "/admin/session", adminCookie, "")
	if adminOK.Code != http.StatusNoContent {
		t.Fatalf("admin %d %s", adminOK.Code, adminOK.Body)
	}
	untrusted := hit(t, h, http.MethodPost, "/api/v1/session/"+other.ID+"/message/text", adminCookie, "")
	if untrusted.Code != http.StatusForbidden || !strings.Contains(untrusted.Body.String(), "Untrusted request origin") {
		t.Fatalf("origin %d %s", untrusted.Code, untrusted.Body)
	}

	key := fixtures.APIKey(t, pool, userID(t, pool, "ada@example.com"))
	scoped := post(t, srv, "/api/auth/api-key/create", `{"name":"one","metadata":{"scope":"session","sessionId":"`+owned.ID+`"}}`, userCookie)
	if scoped.Code != http.StatusOK {
		t.Fatalf("scoped %d %s", scoped.Code, scoped.Body)
	}
	var created struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal(scoped.Body.Bytes(), &created); err != nil {
		t.Fatal(err)
	}
	list := hit(t, h, http.MethodGet, "/api/v1/session", nil, created.Key)
	if list.Code != http.StatusNoContent {
		t.Fatalf("list %d %s", list.Code, list.Body)
	}
	foreign := hit(t, h, http.MethodGet, "/api/v1/session/"+other.ID+"/profile", nil, created.Key)
	if foreign.Code != http.StatusForbidden || !strings.Contains(foreign.Body.String(), "restricted to one session") {
		t.Fatalf("foreign %d %s", foreign.Code, foreign.Body)
	}
	own := hit(t, h, http.MethodGet, "/api/v1/session/"+owned.ID+"/profile", nil, created.Key)
	if own.Code != http.StatusNoContent {
		t.Fatalf("own %d %s", own.Code, own.Body)
	}
	global := hit(t, h, http.MethodGet, "/api/v1/session/"+owned.ID+"/profile", nil, key.Plaintext)
	if global.Code != http.StatusNoContent {
		t.Fatalf("global %d %s", global.Code, global.Body)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/v1/session", nil)
	req.Header.Set("X-Api-Key", "")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized || !strings.Contains(rec.Body.String(), "Invalid API key") {
		t.Fatalf("empty key %d %s", rec.Code, rec.Body)
	}
	if _, err := pool.Exec(context.Background(), "UPDATE users SET banned = true WHERE email = 'ada@example.com'"); err != nil {
		t.Fatal(err)
	}
	banned := hit(t, h, http.MethodGet, "/admin/session", userCookie, "")
	if banned.Code != http.StatusUnauthorized || !strings.Contains(banned.Body.String(), "Access denied") {
		t.Fatalf("banned cookie %d %s", banned.Code, banned.Body)
	}
	bannedKey := hit(t, h, http.MethodGet, "/api/v1/session", nil, key.Plaintext)
	if bannedKey.Code != http.StatusUnauthorized || !strings.Contains(bannedKey.Body.String(), "Access denied") {
		t.Fatalf("banned key %d %s", bannedKey.Code, bannedKey.Body)
	}
}

func TestBootstrap(t *testing.T) {
	buf := logging.Capture(t)
	pool := testdb.New(t)
	cfg := testConfig(false)
	cfg.AdminEmail = "admin@example.com"
	cfg.AdminPassword = "password1"
	if err := auth.Bootstrap(context.Background(), pool, cfg); err != nil {
		t.Fatal(err)
	}
	if err := auth.Bootstrap(context.Background(), pool, cfg); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := pool.QueryRow(context.Background(), "SELECT count(*) FROM users").Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 1 {
		t.Fatalf("users %d", n)
	}
	if !strings.Contains(buf.String(), "Initial administrator created") {
		t.Fatalf("create log %s", buf.String())
	}
	ok, err := auth.Verify(context.Background(), "password1", passwordHash(t, pool, "admin@example.com"))
	if err != nil || !ok {
		t.Fatalf("bootstrap password %v %v", ok, err)
	}
	cfg.AdminResetPassword = true
	cfg.AdminEmail = "nope@example.com"
	if err := auth.Bootstrap(context.Background(), pool, cfg); err == nil || !strings.Contains(err.Error(), "existing administrator") {
		t.Fatalf("bad reset %v", err)
	}
	cfg.AdminEmail = "admin@example.com"
	cfg.AdminPassword = "password2"
	srv := newServer(t, pool, false)
	cookie := signIn(t, srv, "admin@example.com", "password1")
	if err := auth.Bootstrap(context.Background(), pool, cfg); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), "Administrator password reset. Remove ADMIN_RESET_PASSWORD before the next restart.") {
		t.Fatalf("reset log %s", buf.String())
	}
	if strings.TrimSpace(get(t, srv, "/api/auth/get-session", cookie).Body.String()) != "null" {
		t.Fatal("reset left the session")
	}
	ok, err = auth.Verify(context.Background(), "password2", passwordHash(t, pool, "admin@example.com"))
	if err != nil || !ok {
		t.Fatalf("reset password %v %v", ok, err)
	}
}

func newServer(t *testing.T, pool *pgxpool.Pool, production bool) *httpapi.Server {
	t.Helper()
	srv := httpapi.New(testConfig(production), pool)
	t.Cleanup(srv.Close)
	return srv
}

func testConfig(production bool) *config.Config {
	return &config.Config{
		ClientSecret:          strings.Repeat("s", 32),
		AppURL:                "http://localhost:3001",
		AllowedOrigins:        []string{"http://localhost:3001"},
		IsProduction:          production,
		MediaRequestBodyBytes: 8 << 20,
		Port:                  3001,
	}
}

func insertLogin(t *testing.T, pool *pgxpool.Pool, email, password, role string, banned bool) {
	t.Helper()
	hashed, err := auth.Hash(context.Background(), password)
	if err != nil {
		t.Fatal(err)
	}
	id, err := uuid.NewV7()
	if err != nil {
		t.Fatal(err)
	}
	err = dbq.New(pool).InsertUser(context.Background(), dbq.InsertUserParams{
		ID: id.String(), Email: email, FirstName: "Ada", LastName: "Lovelace",
		PasswordHash: hashed, Role: role, Banned: banned, Now: clock.Now(),
	})
	if err != nil {
		t.Fatal(err)
	}
}

func signIn(t *testing.T, srv *httpapi.Server, email, password string) *http.Cookie {
	t.Helper()
	res := postJSON(t, srv, "/api/auth/sign-in/email", `{"email":"`+email+`","password":"`+password+`"}`, "http://localhost:3001")
	if res.Code != http.StatusOK {
		t.Fatalf("sign-in %s %d %s", email, res.Code, res.Body)
	}
	cookies := res.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatal("no cookie")
	}
	return cookies[0]
}

func postJSON(t *testing.T, srv *httpapi.Server, path, body, origin string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

func post(t *testing.T, srv *httpapi.Server, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "http://localhost:3001")
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

func get(t *testing.T, srv *httpapi.Server, path string, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, path, nil)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	return rec
}

func userID(t *testing.T, pool *pgxpool.Pool, email string) string {
	t.Helper()
	var id string
	if err := pool.QueryRow(context.Background(), "SELECT id FROM users WHERE email = $1", email).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func passwordHash(t *testing.T, pool *pgxpool.Pool, email string) string {
	t.Helper()
	var hash string
	if err := pool.QueryRow(context.Background(), "SELECT password_hash FROM users WHERE email = $1", email).Scan(&hash); err != nil {
		t.Fatal(err)
	}
	return hash
}

func apiRouter(t *testing.T, pool *pgxpool.Pool) http.Handler {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	a := auth.New(pool, testConfig(false), httpapi.WriteError, ctx)
	r := chi.NewRouter()
	r.With(a.Authenticate).Get("/api/v1/session", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	return r
}

func guardRouter(t *testing.T, pool *pgxpool.Pool, srv *httpapi.Server, connectedID string) http.Handler {
	t.Helper()
	_ = srv
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	a := auth.New(pool, testConfig(false), httpapi.WriteError, ctx)
	a.Connected = func(id string) bool { return id == connectedID }
	r := chi.NewRouter()
	r.With(a.RequireSession, a.RequireSessionAuth, a.RequireEnabledSession, a.RequireConnectedSession).Get("/api/v1/session/{sessionId}", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	r.With(a.Authenticate, a.RequireRole("ADMIN")).Get("/admin/session", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	r.With(a.Authenticate).Post("/api/v1/session/{sessionId}/message/text", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	r.With(a.Authenticate).Get("/api/v1/session", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	})
	r.With(a.Authenticate).Get("/api/v1/session/{sessionId}/profile", func(w http.ResponseWriter, r *http.Request) {
		if auth.SessionFrom(r.Context()) != nil {
			t.Fatal("authenticate stored a whatsapp session")
		}
		w.WriteHeader(http.StatusNoContent)
	})
	return r
}

func hit(t *testing.T, h http.Handler, method, path string, cookie *http.Cookie, apiKey string) *httptest.ResponseRecorder {
	t.Helper()
	var body io.Reader
	if method == http.MethodPost {
		body = bytes.NewReader([]byte("{}"))
	}
	req := httptest.NewRequest(method, path, body)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	if apiKey != "" {
		req.Header.Set("X-Api-Key", apiKey)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestCreateAdminRejectsDuplicate(t *testing.T) {
	pool := testdb.New(t)
	cfg := testConfig(false)
	cfg.AdminEmail = "admin@example.com"
	cfg.AdminPassword = "password1"
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := auth.CreateAdmin(ctx, pool, cfg); err != nil {
		t.Fatal(err)
	}
	if err := auth.CreateAdmin(ctx, pool, cfg); err == nil {
		t.Fatal("duplicate admin created")
	}
	if !strings.Contains(auth.AdminFailure(), "ADMIN_EMAIL") {
		t.Fatal(auth.AdminFailure())
	}
}

func TestLoadSession(t *testing.T) {
	pool := testdb.New(t)
	user := fixtures.User(t, pool, fixtures.UserOpts{})
	session := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: user.ID})
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	a := auth.New(pool, testConfig(false), httpapi.WriteError, ctx)
	got, found, err := a.LoadSession(context.Background(), session.ID)
	if err != nil || !found || got.ID != session.ID || got.UserID == nil || *got.UserID != user.ID || !got.Enabled {
		t.Fatalf("got %+v found %v err %v", got, found, err)
	}
	_, found, err = a.LoadSession(context.Background(), "missing")
	if err != nil || found {
		t.Fatalf("missing found %v err %v", found, err)
	}
}
