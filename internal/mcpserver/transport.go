package mcpserver

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/buildinfo"
	"github.com/benalexb/zappaz-go/internal/limits"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Handler serves stateless MCP HTTP.
// bodyLimit is cfg.MediaRequestBodyBytes. A POST batch is rejected before the SDK sees the body.
// JSON responses stay off so answers remain text/event-stream, matching the TS server.
// GET and DELETE are the SDK default: 405 with Allow: POST.
func Handler(bodyLimit int64, backend Backend) http.Handler {
	// DisableLocalhostProtection: CheckHost is the DNS-rebinding guard.
	stream := mcp.NewStreamableHTTPHandler(func(r *http.Request) *mcp.Server {
		return newMCPServer(r, backend)
	}, &mcp.StreamableHTTPOptions{
		Stateless:                  true,
		DisableLocalhostProtection: true,
	})
	return rejectBatch(bodyLimit, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !allowPreset(w, r) {
			return
		}
		stream.ServeHTTP(w, r)
	}))
}

// newMCPServer builds the per-request server. The name and version differ from TS on purpose (§29).
func newMCPServer(r *http.Request, backend Backend) *mcp.Server {
	if accessFrom(r.Context()) == nil {
		return nil
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "zappaz", Version: buildinfo.Version}, nil)
	registerTools(server, backend, r.Header.Get("X-Zappaz-Preset"))
	return server
}

// allowPreset repeats the TS handler parse. A missing stored user or session is 401, not an SDK error.
func allowPreset(w http.ResponseWriter, r *http.Request) bool {
	preset := r.Header.Get("X-Zappaz-Preset")
	if preset != presetUser && preset != presetSession {
		writeAppError(w, r, apperr.BadRequest("Invalid MCP preset"))
		return false
	}
	state := accessFrom(r.Context())
	if preset == presetSession {
		if state == nil || state.session == nil {
			writeAppError(w, r, apperr.Unauthorized("Access denied"))
			return false
		}
		return true
	}
	if state == nil || state.user == nil {
		writeAppError(w, r, apperr.Unauthorized("Access denied"))
		return false
	}
	return true
}

// rejectBatch refuses a JSON-RPC batch before the SDK, which would accept one.
// A single message is put back so the next reader sees the same bytes.
func rejectBatch(limit int64, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			next.ServeHTTP(w, r)
			return
		}
		data, err := readBody(r, limit)
		if err != nil {
			writeAppError(w, r, err)
			return
		}
		if batchJSON(data) {
			writeAppError(w, r, apperr.BadRequest("MCP batches are not supported"))
			return
		}
		next.ServeHTTP(w, r)
	})
}

// batchJSON is true when the first JSON token is '['.
// Only JSON whitespace counts; JSON.parse does not skip a form feed.
func batchJSON(data []byte) bool {
	data = bytes.TrimLeft(data, " \t\r\n")
	return len(data) > 0 && data[0] == '['
}

func readBody(r *http.Request, limit int64) ([]byte, error) {
	if r.Body == nil {
		return nil, nil
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	closeErr := r.Body.Close()
	r.Body = http.NoBody
	if err != nil {
		if mapped := mapBodyErr(err); mapped != nil {
			return nil, mapped
		}
		return nil, fmt.Errorf("read MCP request body: %w", err)
	}
	if closeErr != nil {
		return nil, fmt.Errorf("close MCP request body: %w", closeErr)
	}
	if int64(len(data)) > limit {
		return nil, payloadTooLarge()
	}
	r.Body = io.NopCloser(bytes.NewReader(data))
	return data, nil
}

func mapBodyErr(err error) error {
	switch {
	case errors.Is(err, limits.ErrBodyTooLarge):
		return payloadTooLarge()
	case errors.Is(err, limits.ErrBodyTimeout):
		return apperr.New(http.StatusRequestTimeout, apperr.CodeRequestTimeout, "Request body read timed out")
	case errors.Is(err, limits.ErrCapacity):
		return apperr.RateLimited("Resource capacity exceeded; retry later")
	default:
		return nil
	}
}

func payloadTooLarge() *apperr.Error {
	return apperr.New(http.StatusRequestEntityTooLarge, apperr.CodePayloadTooLarge, "Request body exceeds the configured request limit")
}
