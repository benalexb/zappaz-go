package httpapi

import (
	"encoding/json"
	"html"
	"net/http"
	"strings"
	"testing"

	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
)

func TestOpenAPIAndDocsRoutes(t *testing.T) {
	pool := testdb.New(t)
	cfg := sessionTestConfig()
	cfg.MediaMaxFileSizeMB = 25
	srv := New(cfg, pool)
	t.Cleanup(srv.Close)

	for _, path := range []string{"/openapi.json", "/docs"} {
		anon := sessionCall(t, srv, http.MethodGet, path, "", nil, "")
		if anon.Code != http.StatusUnauthorized || !strings.Contains(anon.Body.String(), "Access denied") {
			t.Fatalf("anon %s %d %s", path, anon.Code, anon.Body)
		}
		if strings.Contains(strings.ToLower(anon.Body.String()), "<!doctype") || strings.Contains(anon.Body.String(), "<html") {
			t.Fatalf("anon %s served HTML", path)
		}
	}

	insertAccount(t, pool, "docs@example.com", "password1", "USER")
	cookie := sessionSignIn(t, srv, "docs@example.com")
	spec := sessionCall(t, srv, http.MethodGet, "/openapi.json", "", cookie, "")
	if spec.Code != http.StatusOK || spec.Header().Get("Content-Type") != "application/json" || spec.Header().Get("Cache-Control") != "private, no-store" || !json.Valid(spec.Body.Bytes()) {
		t.Fatalf("spec %d %s", spec.Code, spec.Header().Get("Content-Type"))
	}
	page := sessionCall(t, srv, http.MethodGet, "/docs", "", cookie, "")
	if page.Code != http.StatusOK || page.Header().Get("Content-Type") != "text/html; charset=UTF-8" || page.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("docs %d %v", page.Code, page.Header())
	}
	if !strings.Contains(page.Body.String(), "Zappaz API — Documentação") {
		t.Fatal("title")
	}
	_, after, ok := strings.Cut(page.Header().Get("Content-Security-Policy"), "'nonce-")
	nonce, _, ok2 := strings.Cut(after, "'")
	// html/template encodes '+' in attributes. The decoded value is the CSP nonce.
	if !ok || !ok2 || nonce == "" || strings.Count(html.UnescapeString(page.Body.String()), nonce) != 3 {
		t.Fatalf("nonce %q", nonce)
	}
}
