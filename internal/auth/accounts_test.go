package auth_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
)

// fakeNow is a settable clock for one test. clock.Set is process-wide, so these tests do not run in parallel.
type fakeNow struct {
	mu  sync.Mutex
	now time.Time
}

func useFakeClock(t *testing.T, start time.Time) *fakeNow {
	t.Helper()
	f := &fakeNow{now: start}
	clock.Set(t, func() time.Time {
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.now
	})
	return f
}

func (f *fakeNow) advance(d time.Duration) {
	f.mu.Lock()
	f.now = f.now.Add(d)
	f.mu.Unlock()
}

type listedKey struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	Key       *string `json:"key"`
	ExpiresAt *string `json:"expiresAt"`
	CreatedAt string  `json:"createdAt"`
}

func listKeys(t *testing.T, srv http.Handler, query string, cookie *http.Cookie) ([]listedKey, int) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/auth/api-key/list"+query, nil)
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("list %s: %d %s", query, rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), `"key":`) {
		t.Fatalf("list returned a plaintext key: %s", rec.Body)
	}
	var body struct {
		APIKeys []listedKey `json:"apiKeys"`
		Total   int         `json:"total"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	return body.APIKeys, body.Total
}

func keyNames(keys []listedKey) string {
	names := make([]string, len(keys))
	for i, k := range keys {
		names[i] = k.Name
	}
	return strings.Join(names, ",")
}

func createKey(t *testing.T, srv http.Handler, cookie *http.Cookie, body string) (id, plaintext string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/auth/api-key/create", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", "http://localhost:3001")
	req.AddCookie(cookie)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)
	var created struct {
		ID  string `json:"id"`
		Key string `json:"key"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &created) != nil || created.Key == "" {
		t.Fatalf("create key %s: %d %s", body, rec.Code, rec.Body)
	}
	return created.ID, created.Key
}

func keyCall(h http.Handler, key string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/api/v1/session", nil)
	req.Header.Set("X-Api-Key", key)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// TestAPIKeyListDeleteAndExpiry covers §9.3 and the §9.4 list and delete rows.
func TestAPIKeyListDeleteAndExpiry(t *testing.T) {
	pool := testdb.New(t)
	srv := newServer(t, pool, false)
	api := apiRouter(t, pool)
	insertLogin(t, pool, "ada@example.com", "password1", "USER", false)
	insertLogin(t, pool, "bob@example.com", "password1", "USER", false)
	start := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	now := useFakeClock(t, start)
	ada := signIn(t, srv, "ada@example.com", "password1")
	bob := signIn(t, srv, "bob@example.com", "password1")

	firstID, _ := createKey(t, srv, ada, `{"name":"first","metadata":{"scope":"global"}}`)
	now.advance(time.Second)
	_, second := createKey(t, srv, ada, `{"name":"second","metadata":{"scope":"global"}}`)
	now.advance(time.Second)
	_, short := createKey(t, srv, ada, `{"name":"short","metadata":{"scope":"global"},"expiresIn":3600}`)
	bobID, _ := createKey(t, srv, bob, `{"name":"bob","metadata":{"scope":"global"}}`)

	keys, total := listKeys(t, srv, "", ada)
	if total != 3 || keyNames(keys) != "short,second,first" {
		t.Fatalf("default order %s total %d", keyNames(keys), total)
	}
	if keys[0].ExpiresAt == nil || *keys[0].ExpiresAt != "2026-06-01T13:00:02.000Z" || keys[1].ExpiresAt != nil {
		t.Fatalf("expiresAt %v %v", keys[0].ExpiresAt, keys[1].ExpiresAt)
	}
	if keys, _ := listKeys(t, srv, "?sortBy=createdAt&sortDirection=asc", ada); keyNames(keys) != "first,second,short" {
		t.Fatalf("asc order %s", keyNames(keys))
	}
	if keys, _ := listKeys(t, srv, "?sortBy=createdAt&sortDirection=sideways", ada); keyNames(keys) != "short,second,first" {
		t.Fatalf("invalid direction %s", keyNames(keys))
	}
	if keys, total := listKeys(t, srv, "", bob); total != 1 || keyNames(keys) != "bob" {
		t.Fatalf("bob sees %s", keyNames(keys))
	}

	// Expiry is driven by the clock: one millisecond before, the key works; at expiresAt it does not.
	if res := keyCall(api, short); res.Code != http.StatusOK {
		t.Fatalf("fresh key %d %s", res.Code, res.Body)
	}
	now.advance(time.Hour - time.Millisecond)
	if res := keyCall(api, short); res.Code != http.StatusOK {
		t.Fatalf("key before expiry %d %s", res.Code, res.Body)
	}
	now.advance(time.Millisecond)
	res := keyCall(api, short)
	if res.Code != http.StatusUnauthorized || !strings.Contains(res.Body.String(), "Invalid or expired API key") {
		t.Fatalf("expired key %d %s", res.Code, res.Body)
	}
	if res := keyCall(api, second); res.Code != http.StatusOK {
		t.Fatalf("key without expiry %d %s", res.Code, res.Body)
	}
	// Expired keys stay listed so the UI can show them as expired.
	if _, total := listKeys(t, srv, "", ada); total != 3 {
		t.Fatalf("expired key dropped from the list: total %d", total)
	}

	deleted := post(t, srv, "/api/auth/api-key/delete", `{"keyId":"`+firstID+`"}`, ada)
	if deleted.Code != http.StatusOK || strings.TrimSpace(deleted.Body.String()) != `{"success":true}` {
		t.Fatalf("delete own %d %s", deleted.Code, deleted.Body)
	}
	if keys, total := listKeys(t, srv, "", ada); total != 2 || keyNames(keys) != "short,second" {
		t.Fatalf("after delete %s", keyNames(keys))
	}
	for name, id := range map[string]string{"another user's key": bobID, "a deleted key": firstID, "an unknown key": "missing"} {
		res := post(t, srv, "/api/auth/api-key/delete", `{"keyId":"`+id+`"}`, ada)
		if res.Code != http.StatusNotFound || !strings.Contains(res.Body.String(), `"message":"API Key not found","code":"KEY_NOT_FOUND"`) {
			t.Fatalf("delete %s: %d %s", name, res.Code, res.Body)
		}
	}
	if _, total := listKeys(t, srv, "", bob); total != 1 {
		t.Fatal("another user's key was deleted")
	}
	if res := post(t, srv, "/api/auth/api-key/delete", `{"keyId":"x","extra":1}`, ada); res.Code != http.StatusBadRequest {
		t.Fatalf("strict body %d %s", res.Code, res.Body)
	}
}

// TestCookieSessionExpiresThroughClock: the cookie session lives exactly 24 h from sign-in (§9.2).
func TestCookieSessionExpiresThroughClock(t *testing.T) {
	pool := testdb.New(t)
	srv := newServer(t, pool, false)
	insertLogin(t, pool, "ada@example.com", "password1", "USER", false)
	now := useFakeClock(t, time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC))
	cookie := signIn(t, srv, "ada@example.com", "password1")
	session := get(t, srv, "/api/auth/get-session", cookie)
	if !strings.Contains(session.Body.String(), `"expiresAt":"2026-06-02T12:00:00.000Z"`) {
		t.Fatalf("session %s", session.Body)
	}

	now.advance(24*time.Hour - time.Millisecond)
	if !strings.Contains(get(t, srv, "/api/auth/get-session", cookie).Body.String(), `"email":"ada@example.com"`) {
		t.Fatal("session ended early")
	}
	if res := get(t, srv, "/api/v1/media/limits", cookie); res.Code != http.StatusOK {
		t.Fatalf("guarded route before expiry %d %s", res.Code, res.Body)
	}
	// No sliding renewal: a read just before the end does not extend it.
	now.advance(time.Millisecond)
	if body := strings.TrimSpace(get(t, srv, "/api/auth/get-session", cookie).Body.String()); body != "null" {
		t.Fatalf("expired session %s", body)
	}
	if res := post(t, srv, "/api/auth/update-user", `{"name":"Ann"}`, cookie); res.Code != http.StatusUnauthorized {
		t.Fatalf("expired cookie on a write %d %s", res.Code, res.Body)
	}
	if res := get(t, srv, "/api/v1/media/limits", cookie); res.Code != http.StatusUnauthorized || !strings.Contains(res.Body.String(), "Access denied") {
		t.Fatalf("expired cookie on a guarded route %d %s", res.Code, res.Body)
	}
}

// TestProfileUpdateLastNameAndPhone covers the update-user row of §9.4.
func TestProfileUpdateLastNameAndPhone(t *testing.T) {
	pool := testdb.New(t)
	srv := newServer(t, pool, false)
	insertLogin(t, pool, "ada@example.com", "password1", "USER", false)
	cookie := signIn(t, srv, "ada@example.com", "password1")

	ok := post(t, srv, "/api/auth/update-user", `{"lastName":"  Byron ","phone":"5511999999999"}`, cookie)
	if ok.Code != http.StatusOK || strings.TrimSpace(ok.Body.String()) != `{"status":true}` {
		t.Fatalf("update %d %s", ok.Code, ok.Body)
	}
	var session struct {
		User struct {
			Name     string  `json:"name"`
			LastName string  `json:"lastName"`
			Phone    *string `json:"phone"`
		} `json:"user"`
	}
	if err := json.Unmarshal(get(t, srv, "/api/auth/get-session", cookie).Body.Bytes(), &session); err != nil {
		t.Fatal(err)
	}
	if session.User.Name != "Ada" || session.User.LastName != "Byron" || session.User.Phone == nil || *session.User.Phone != "5511999999999" {
		t.Fatalf("user %+v", session.User)
	}
	var lastName string
	var phone *string
	if err := pool.QueryRow(t.Context(), "SELECT last_name, phone FROM users WHERE email = 'ada@example.com'").Scan(&lastName, &phone); err != nil {
		t.Fatal(err)
	}
	if lastName != "Byron" || phone == nil || *phone != "5511999999999" {
		t.Fatalf("row %q %v", lastName, phone)
	}

	for name, body := range map[string]string{
		"short phone":     `{"phone":"123456"}`,
		"long phone":      `{"phone":"1234567890123456"}`,
		"formatted phone": `{"phone":"+55 11 99999-9999"}`,
		"blank last name": `{"lastName":"   "}`,
		"long last name":  `{"lastName":"` + strings.Repeat("a", 101) + `"}`,
		"empty body":      `{}`,
	} {
		res := post(t, srv, "/api/auth/update-user", body, cookie)
		if res.Code != http.StatusBadRequest || !strings.Contains(res.Body.String(), `"message":"Invalid profile input","code":"VALIDATION_ERROR"`) {
			t.Fatalf("%s: %d %s", name, res.Code, res.Body)
		}
	}
	if err := pool.QueryRow(t.Context(), "SELECT last_name, phone FROM users WHERE email = 'ada@example.com'").Scan(&lastName, &phone); err != nil {
		t.Fatal(err)
	}
	if lastName != "Byron" || phone == nil || *phone != "5511999999999" {
		t.Fatalf("rejected input changed the row: %q %v", lastName, phone)
	}
}

// TestAdminSetRoleAndSetPassword covers the successful set-role and set-user-password rows of §9.4.
func TestAdminSetRoleAndSetPassword(t *testing.T) {
	pool := testdb.New(t)
	srv := newServer(t, pool, false)
	api := apiRouter(t, pool)
	insertLogin(t, pool, "admin@example.com", "password1", "ADMIN", false)
	insertLogin(t, pool, "maria@example.com", "password1", "USER", false)
	admin := signIn(t, srv, "admin@example.com", "password1")
	maria := signIn(t, srv, "maria@example.com", "password1")
	mariaID := userID(t, pool, "maria@example.com")
	adminID := userID(t, pool, "admin@example.com")

	promoted := post(t, srv, "/api/auth/admin/set-role", `{"userId":"`+mariaID+`","role":"ADMIN"}`, admin)
	var roleBody struct {
		User struct {
			ID   string `json:"id"`
			Role string `json:"role"`
		} `json:"user"`
	}
	if promoted.Code != http.StatusOK || json.Unmarshal(promoted.Body.Bytes(), &roleBody) != nil || roleBody.User.ID != mariaID || roleBody.User.Role != "ADMIN" {
		t.Fatalf("promote %d %s", promoted.Code, promoted.Body)
	}
	// Maria is an admin now, so the first admin is no longer the last one.
	demoted := post(t, srv, "/api/auth/admin/set-role", `{"userId":"`+adminID+`","role":"USER"}`, maria)
	if demoted.Code != http.StatusOK || !strings.Contains(demoted.Body.String(), `"role":"USER"`) {
		t.Fatalf("demote %d %s", demoted.Code, demoted.Body)
	}
	if res := get(t, srv, "/api/auth/admin/list-users", admin); res.Code != http.StatusForbidden {
		t.Fatalf("demoted admin still has access: %d", res.Code)
	}
	last := post(t, srv, "/api/auth/admin/set-role", `{"userId":"`+mariaID+`","role":"USER"}`, maria)
	if last.Code != http.StatusConflict || !strings.Contains(last.Body.String(), `"code":"LAST_ADMIN"`) {
		t.Fatalf("last admin %d %s", last.Code, last.Body)
	}
	if res := post(t, srv, "/api/auth/admin/set-role", `{"userId":"`+adminID+`","role":"ADMIN"}`, maria); res.Code != http.StatusOK {
		t.Fatalf("restore admin %d %s", res.Code, res.Body)
	}
	if res := post(t, srv, "/api/auth/admin/set-role", `{"userId":"`+mariaID+`","role":"USER"}`, admin); res.Code != http.StatusOK {
		t.Fatalf("restore user %d %s", res.Code, res.Body)
	}

	maria = signIn(t, srv, "maria@example.com", "password1")
	_, mariaKey := createKey(t, srv, maria, `{"name":"cli","metadata":{"scope":"global"}}`)
	adminCookieBefore := admin
	if res := keyCall(api, mariaKey); res.Code != http.StatusOK {
		t.Fatalf("key before reset %d %s", res.Code, res.Body)
	}
	reset := post(t, srv, "/api/auth/admin/set-user-password", `{"userId":"`+mariaID+`","newPassword":"password2"}`, admin)
	if reset.Code != http.StatusOK || strings.TrimSpace(reset.Body.String()) != `{"status":true}` {
		t.Fatalf("set password %d %s", reset.Code, reset.Body)
	}
	if body := strings.TrimSpace(get(t, srv, "/api/auth/get-session", maria).Body.String()); body != "null" {
		t.Fatalf("maria's session survived: %s", body)
	}
	if res := keyCall(api, mariaKey); res.Code != http.StatusUnauthorized || !strings.Contains(res.Body.String(), "Invalid or expired API key") {
		t.Fatalf("maria's key survived: %d %s", res.Code, res.Body)
	}
	var sessions, keys int
	if err := pool.QueryRow(t.Context(), "SELECT (SELECT count(*) FROM auth_sessions WHERE user_id = $1), (SELECT count(*) FROM api_keys WHERE user_id = $1)", mariaID).Scan(&sessions, &keys); err != nil {
		t.Fatal(err)
	}
	if sessions != 0 || keys != 0 {
		t.Fatalf("sessions %d keys %d", sessions, keys)
	}
	if res := postJSON(t, srv, "/api/auth/sign-in/email", `{"email":"maria@example.com","password":"password1"}`, "http://localhost:3001"); res.Code != http.StatusUnauthorized {
		t.Fatalf("old password %d", res.Code)
	}
	signIn(t, srv, "maria@example.com", "password2")
	// The acting admin keeps their own session.
	if !strings.Contains(get(t, srv, "/api/auth/get-session", adminCookieBefore).Body.String(), `"email":"admin@example.com"`) {
		t.Fatal("admin session was revoked")
	}
	short := post(t, srv, "/api/auth/admin/set-user-password", `{"userId":"`+mariaID+`","newPassword":"short"}`, admin)
	if short.Code != http.StatusBadRequest || !strings.Contains(short.Body.String(), "Invalid password input") {
		t.Fatalf("short password %d %s", short.Code, short.Body)
	}
	missing := post(t, srv, "/api/auth/admin/set-user-password", `{"userId":"missing","newPassword":"password3"}`, admin)
	if missing.Code != http.StatusNotFound || !strings.Contains(missing.Body.String(), "USER_NOT_FOUND") {
		t.Fatalf("missing user %d %s", missing.Code, missing.Body)
	}
}
