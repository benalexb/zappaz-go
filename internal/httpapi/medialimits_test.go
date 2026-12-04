package httpapi

import (
	"net/http"
	"strings"
	"testing"

	"github.com/benalexb/zappaz-go/internal/auth"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
	"github.com/go-chi/chi/v5"
)

func TestMediaLimits(t *testing.T) {
	const maxBytes int64 = 1000
	const maxMB = 25
	pool := testdb.New(t)
	cfg := sessionTestConfig()
	accounts := auth.New(pool, cfg, WriteError, t.Context())
	r := chi.NewRouter()
	r.Handle("/api/auth/*", accounts)
	MountMediaLimits(r, accounts, newLimiter(t.Context()), maxBytes, maxMB)

	anon := libraryCall(t, r, http.MethodGet, "/api/v1/media/limits", "", nil)
	if anon.Code != http.StatusUnauthorized {
		t.Fatalf("anon %d %s", anon.Code, anon.Body)
	}

	insertAccount(t, pool, "limits@example.com", "password1", "USER")
	signIn := libraryCall(t, r, http.MethodPost, "/api/auth/sign-in/email", `{"email":"limits@example.com","password":"password1"}`, nil)
	if signIn.Code != http.StatusOK {
		t.Fatalf("sign-in %d %s", signIn.Code, signIn.Body)
	}
	cookies := signIn.Result().Cookies()
	if len(cookies) == 0 {
		t.Fatal("no cookie")
	}
	ok := libraryCall(t, r, http.MethodGet, "/api/v1/media/limits", "", cookies[0])
	want := `{"status":"success","data":{"maxFileSizeBytes":1000,"maxFileSizeMb":25}}`
	if ok.Code != http.StatusOK || strings.TrimSpace(ok.Body.String()) != want {
		t.Fatalf("limits %d %s", ok.Code, ok.Body)
	}
}
