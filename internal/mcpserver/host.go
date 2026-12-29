package mcpserver

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"

	"github.com/benalexb/zappaz-go/internal/config"
)

// jsonRPCServerError is the code the TS host and origin middleware return (-32000).
const jsonRPCServerError = -32000

// Claude and ChatGPT on the web call /mcp for a person. They are not in cfg.AllowedOrigins, which also gives
// CORS access and lets a cookie authenticate a write.
const (
	claudeOrigin  = "https://claude.ai"
	chatGPTOrigin = "https://chatgpt.com"
)

type jsonRPCError struct {
	JSONRPC string       `json:"jsonrpc"`
	Error   jsonRPCInner `json:"error"`
	ID      *int         `json:"id"`
}

type jsonRPCInner struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// CheckHost rejects a Host that is missing, not a URL host, or not allowed.
// Allowed names are the hostnames of cfg.AllowedOrigins, plus [::1] outside production.
// This is the DNS-rebinding guard, so the SDK localhost protection stays off.
func CheckHost(cfg *config.Config) func(http.Handler) http.Handler {
	allowed := allowedHostnames(cfg)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Go promotes the Host header onto Request.Host and drops it from the map.
			if msg := hostError(r.Host, allowed); msg != "" {
				writeJSONRPC(w, msg)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// CheckOrigin allows a missing or empty Origin. Non-browser MCP clients omit it.
// A value that does not parse, or whose hostname is empty (including the literal "null"), is rejected.
// The scheme://* allow-list is not honored. claudeOrigin and chatGPTOrigin are allowed as exact values.
func CheckOrigin(cfg *config.Config) func(http.Handler) http.Handler {
	allowed := allowedHostnames(cfg)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			origin := r.Header.Get("Origin")
			if msg := originError(origin, allowed); msg != "" && origin != claudeOrigin && origin != chatGPTOrigin {
				writeJSONRPC(w, msg)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func allowedHostnames(cfg *config.Config) map[string]struct{} {
	set := make(map[string]struct{}, len(cfg.AllowedOrigins)+1)
	for _, origin := range cfg.AllowedOrigins {
		name, ok := requestHostname(origin)
		if !ok {
			continue
		}
		set[name] = struct{}{}
	}
	if !cfg.IsProduction {
		set["[::1]"] = struct{}{}
	}
	return set
}

func hostError(host string, allowed map[string]struct{}) string {
	if host == "" {
		return "Missing Host header"
	}
	name, ok := requestHostname("http://" + host)
	if !ok {
		return "Invalid Host header: " + host
	}
	if _, ok := allowed[name]; !ok {
		return "Invalid Host: " + name
	}
	return ""
}

func originError(origin string, allowed map[string]struct{}) string {
	if origin == "" {
		return ""
	}
	name, ok := requestHostname(origin)
	if !ok {
		return "Invalid Origin header: " + origin
	}
	if _, ok := allowed[name]; !ok {
		return "Invalid Origin: " + name
	}
	return ""
}

// requestHostname matches WHATWG URL.hostname. Go strips IPv6 brackets, so they are put back.
// An empty hostname is a failed parse: WHATWG rejects it, and the origin check must too.
func requestHostname(raw string) (string, bool) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", false
	}
	name := normalizeHostname(u.Hostname())
	if name == "" {
		return "", false
	}
	return name, true
}

func normalizeHostname(host string) string {
	host = strings.ToLower(host)
	if strings.Contains(host, ":") {
		return "[" + host + "]"
	}
	return host
}

func writeJSONRPC(w http.ResponseWriter, message string) {
	writeJSON(w, http.StatusForbidden, jsonRPCError{
		JSONRPC: "2.0",
		Error:   jsonRPCInner{Code: jsonRPCServerError, Message: message},
	})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(body)
}
