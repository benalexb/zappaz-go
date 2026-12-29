package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/auth"
	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
	mcpauth "github.com/modelcontextprotocol/go-sdk/auth"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/oauth2"
)

// TestOAuthFlow signs in with the SDK's own client: 401, discovery, approval, tokens, refresh and a tool.
func TestOAuthFlow(t *testing.T) {
	pool := testdb.New(t)
	hashed, err := auth.Hash(t.Context(), "password1")
	if err != nil {
		t.Fatal(err)
	}
	user := fixtures.User(t, pool, fixtures.UserOpts{Email: "ada@example.com"})
	if _, err := pool.Exec(t.Context(), "UPDATE users SET password_hash = $2 WHERE id = $1", user.ID, hashed); err != nil {
		t.Fatal(err)
	}
	session := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: user.ID})

	var handler http.Handler
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { handler.ServeHTTP(w, r) }))
	t.Cleanup(web.Close)
	srv := New(&config.Config{
		ClientSecret: strings.Repeat("s", 32), AppURL: web.URL, AllowedOrigins: []string{web.URL}, MediaRequestBodyBytes: 8 << 20,
	}, pool, WithMCP(mcpStub{}))
	t.Cleanup(srv.Close)
	handler = srv

	send := func(path, body string, cookies []*http.Cookie) ([]byte, []*http.Cookie) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, web.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Origin", web.URL)
		for _, cookie := range cookies {
			req.AddCookie(cookie)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = res.Body.Close() }()
		out, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != http.StatusOK {
			t.Fatalf("%s: %d %s %v", path, res.StatusCode, out, err)
		}
		return out, res.Cookies()
	}
	_, login := send("/api/auth/sign-in/email", `{"email":"ada@example.com","password":"password1"}`, nil)

	approvals, refreshes := 0, 0
	oauth, err := mcpauth.NewAuthorizationCodeHandler(&mcpauth.AuthorizationCodeHandlerConfig{
		ClientIDMetadataDocumentConfig: &mcpauth.ClientIDMetadataDocumentConfig{URL: "https://claude.ai/oauth/mcp-oauth-client-metadata"},
		RedirectURL:                    "https://claude.ai/api/mcp/auth_callback",
		RequestRefreshToken:            true,
		AuthorizationCodeFetcher: func(_ context.Context, args *mcpauth.AuthorizationArgs) (*mcpauth.AuthorizationResult, error) {
			approvals++
			page, err := url.Parse(args.URL)
			if err != nil {
				return nil, err
			}
			if page.Path != "/oauth/authorize" {
				t.Errorf("page %s", page)
			}
			body, _ := json.Marshal(map[string]any{"query": page.RawQuery, "sessionId": session.ID, "allow": true})
			answer, _ := send("/api/auth/oauth/authorize", string(body), login)
			var out struct {
				RedirectTo string `json:"redirectTo"`
			}
			if err := json.Unmarshal(answer, &out); err != nil {
				return nil, err
			}
			back, err := url.Parse(out.RedirectTo)
			if err != nil {
				return nil, err
			}
			return &mcpauth.AuthorizationResult{Code: back.Query().Get("code"), State: back.Query().Get("state"), Iss: back.Query().Get("iss")}, nil
		},
		// The first token counts as expired, so that the client refreshes it at once.
		NewTokenSource: func(ctx context.Context, cfg *oauth2.Config, token *oauth2.Token) (oauth2.TokenSource, error) {
			refreshes++
			token.Expiry = time.Now().Add(-time.Hour)
			return cfg.TokenSource(ctx, token), nil
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	client, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil).Connect(t.Context(),
		&mcp.StreamableClientTransport{Endpoint: web.URL + "/mcp", OAuthHandler: oauth, DisableStandaloneSSE: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	tools, err := client.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, tool := range tools.Tools {
		names[tool.Name] = true
		if strings.Contains(tool.Name, "webhook") {
			t.Errorf("tool %s is listed", tool.Name)
		}
	}
	if !names["send_text_message"] || !names["list_conversations"] || names["list_sessions"] {
		t.Fatalf("tools %v", names)
	}
	if res, err := client.CallTool(t.Context(), &mcp.CallToolParams{Name: "list_conversations", Arguments: map[string]any{}}); err != nil || res.IsError {
		t.Fatalf("call %+v %v", res, err)
	}
	if res, err := client.CallTool(t.Context(), &mcp.CallToolParams{Name: "get_webhooks", Arguments: map[string]any{}}); err == nil {
		t.Fatalf("webhook tool answered %+v", res)
	}
	var tokens int
	if err := pool.QueryRow(t.Context(), "SELECT count(*) FROM oauth_tokens").Scan(&tokens); err != nil || tokens != 4 {
		t.Fatalf("%d tokens after a refresh: %v", tokens, err)
	}
	if approvals != 1 || refreshes != 1 {
		t.Fatalf("approvals %d refreshes %d", approvals, refreshes)
	}
}

func TestDiscovery(t *testing.T) {
	cfg := sessionTestConfig()
	cfg.AppURL = "https://zappaz.example.com"
	srv := New(cfg, nil)
	t.Cleanup(srv.Close)
	resource := map[string]any{
		"resource": "https://zappaz.example.com/mcp", "authorization_servers": []any{"https://zappaz.example.com"},
		"bearer_methods_supported": []any{"header"}, "resource_name": "Zappaz",
	}
	for path, want := range map[string]map[string]any{
		"/.well-known/oauth-protected-resource":     resource,
		"/.well-known/oauth-protected-resource/mcp": resource,
		"/.well-known/oauth-authorization-server": {
			"issuer": "https://zappaz.example.com", "authorization_endpoint": "https://zappaz.example.com/oauth/authorize",
			"token_endpoint": "https://zappaz.example.com/api/oauth/token", "response_types_supported": []any{"code"},
			"grant_types_supported":            []any{"authorization_code", "refresh_token"},
			"code_challenge_methods_supported": []any{"S256"}, "token_endpoint_auth_methods_supported": []any{"none"},
			"scopes_supported": []any{"offline_access"}, "client_id_metadata_document_supported": true,
			"authorization_response_iss_parameter_supported": true,
		},
	} {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		raw, _ := io.ReadAll(rec.Body)
		var got map[string]any
		if err := json.Unmarshal(raw, &got); err != nil || rec.Code != http.StatusOK || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %d %s", path, rec.Code, raw)
		}
	}
}

// An access token opens /mcp and nothing else.
func TestOAuthTokenRateLimit(t *testing.T) {
	srv := New(sessionTestConfig(), testdb.New(t))
	t.Cleanup(srv.Close)
	call := func() *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "http://localhost:3001/api/oauth/token", strings.NewReader("grant_type=x"))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec
	}
	for i := range 100 {
		if rec := call(); rec.Code != http.StatusBadRequest {
			t.Fatalf("request %d: %d %s", i, rec.Code, rec.Body)
		}
	}
	if rec := call(); rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

func TestOAuthTokenOnlyOpensMCP(t *testing.T) {
	pool := testdb.New(t)
	srv := New(sessionTestConfig(), pool, WithMCP(mcpStub{}))
	t.Cleanup(srv.Close)
	user := fixtures.User(t, pool, fixtures.UserOpts{})
	session := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: user.ID})
	token := fixtures.OAuthToken(t, pool, user.ID, session.ID, "http://localhost:3001/mcp")
	for path, want := range map[string]int{
		"/mcp":                    http.StatusMethodNotAllowed,
		"/api/v1/media/limits":    http.StatusUnauthorized,
		"/openapi.json":           http.StatusUnauthorized,
		"/api/auth/oauth/list":    http.StatusUnauthorized,
		"/api/auth/get-session":   http.StatusOK,
		"/api/auth/api-key/list":  http.StatusUnauthorized,
		"/api/auth/oauth/request": http.StatusBadRequest,
	} {
		req := httptest.NewRequest(http.MethodGet, "http://localhost:3001"+path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Errorf("%s: %d %s", path, rec.Code, rec.Body)
		}
		if path == "/api/auth/get-session" && strings.TrimSpace(rec.Body.String()) != "null" {
			t.Errorf("the token is a login: %s", rec.Body)
		}
	}
}
