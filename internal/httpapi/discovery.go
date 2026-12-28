package httpapi

import (
	"net/http"

	"github.com/go-chi/chi/v5"
)

// mountDiscovery serves the public documents that tell an app how to sign in to /mcp: RFC 9728 names the
// authorization server of the resource, and RFC 8414 describes that server. They are the same for everybody.
func mountDiscovery(r chi.Router, appURL string) {
	resource := document(map[string]any{
		"resource":                 appURL + "/mcp",
		"authorization_servers":    []string{appURL},
		"bearer_methods_supported": []string{"header"},
		"resource_name":            "Zappaz",
	})
	r.Get("/.well-known/oauth-protected-resource", resource)
	r.Get("/.well-known/oauth-protected-resource/mcp", resource)
	r.Get("/.well-known/oauth-authorization-server", document(map[string]any{
		"issuer":                                         appURL,
		"authorization_endpoint":                         appURL + "/oauth/authorize",
		"token_endpoint":                                 appURL + "/api/oauth/token",
		"response_types_supported":                       []string{"code"},
		"grant_types_supported":                          []string{"authorization_code", "refresh_token"},
		"code_challenge_methods_supported":               []string{"S256"},
		"token_endpoint_auth_methods_supported":          []string{"none"},
		"scopes_supported":                               []string{"offline_access"},
		"client_id_metadata_document_supported":          true,
		"authorization_response_iss_parameter_supported": true,
	}))
}

func document(body map[string]any) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, http.StatusOK, body) }
}
