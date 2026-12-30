package httpapi

import (
	"bytes"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"testing/iotest"
	"time"

	"github.com/benalexb/zappaz-go/internal/logging"
	"github.com/benalexb/zappaz-go/internal/media"
)

var uploadPNG = append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 92)...)

func uploadServer(t *testing.T) (*Server, *media.Uploads) {
	t.Helper()
	uploads := media.NewUploads(1 << 20)
	srv := New(sessionTestConfig(), nil, WithUploads(uploads))
	t.Cleanup(srv.Close)
	return srv, uploads
}

func uploadPath(t *testing.T, uploads *media.Uploads, size int64) string {
	t.Helper()
	link, err := uploads.Create("sess", "image", size)
	if err != nil {
		t.Fatal(err)
	}
	return "/api/mcp/upload/" + link.Token
}

func TestUploadRoute(t *testing.T) {
	srv, uploads := uploadServer(t)
	path := uploadPath(t, uploads, 100)
	send := func(method, path string, body []byte) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest(method, "http://localhost:3001"+path, bytes.NewReader(body)))
		return rec
	}
	check := func(rec *httptest.ResponseRecorder, status int, text string) {
		t.Helper()
		if rec.Code != status || !strings.Contains(rec.Body.String(), text) {
			t.Fatalf("%d %s, want %d %s", rec.Code, rec.Body, status, text)
		}
	}
	for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodDelete} {
		check(send(method, path, uploadPNG), 404, `"ROUTE_NOT_FOUND"`)
	}
	check(send(http.MethodPut, "/api/mcp/upload/zappaz_wrong", uploadPNG), 404, `"NOT_FOUND"`)
	check(send(http.MethodPut, path, []byte("GIF, or so it says")), 415, `"UNSUPPORTED_MEDIA_TYPE"`)
	check(send(http.MethodPut, path, append(uploadPNG, 0)), 413, `"PAYLOAD_TOO_LARGE"`)
	check(send(http.MethodPut, path, nil), 400, "The file is empty")

	logs := logging.Capture(t)
	rec := send(http.MethodPut, path, uploadPNG)
	check(rec, 200, `{"data":{"mimeType":"image/png","size":100}`)
	if rec.Header().Get("RateLimit-Limit") == "" || rec.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatal(rec.Header())
	}
	check(send(http.MethodPut, path, uploadPNG), 404, "was already used")
	// The path is the credential.
	token := strings.TrimPrefix(path, "/api/mcp/upload/")
	if got := logs.String(); !strings.Contains(got, "/api/mcp/upload/[REDACTED]") || strings.Contains(got, token) {
		t.Fatal(got)
	}
}

func TestUploadRouteRateLimit(t *testing.T) {
	srv, _ := uploadServer(t)
	var rec *httptest.ResponseRecorder
	for range 101 {
		rec = httptest.NewRecorder()
		srv.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "http://localhost:3001/api/mcp/upload/zappaz_guess", strings.NewReader("x")))
	}
	if rec.Code != http.StatusTooManyRequests {
		t.Fatal(rec.Code, rec.Body)
	}
}

// A connection that breaks or stalls leaves the link usable.
func TestUploadRouteBrokenBody(t *testing.T) {
	previous := bodyReadTimeout
	bodyReadTimeout = 200 * time.Millisecond
	t.Cleanup(func() { bodyReadTimeout = previous })
	srv, uploads := uploadServer(t)
	path := uploadPath(t, uploads, 100)
	web := httptest.NewServer(srv)
	t.Cleanup(web.Close)
	if got := stalledRequest(t, web, "PUT "+path, string(uploadPNG[:50]), true); !strings.Contains(got, "400 Bad Request") || !strings.Contains(got, "The upload ended before the whole file arrived") {
		t.Fatal(got)
	}
	if got := stalledRequest(t, web, "PUT "+path, string(uploadPNG[:50]), false); !strings.Contains(got, "408 Request Timeout") {
		t.Fatal(got)
	}
	// A client that resets the connection hears nothing, but it must not look like a failure of the server.
	reset := httptest.NewRecorder()
	srv.ServeHTTP(reset, httptest.NewRequest(http.MethodPut, "http://localhost:3001"+path, iotest.ErrReader(&net.OpError{Op: "read", Err: os.NewSyscallError("read", syscall.ECONNRESET)})))
	if reset.Code != http.StatusBadRequest {
		t.Fatal(reset.Code, reset.Body)
	}
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodPut, "http://localhost:3001"+path, bytes.NewReader(uploadPNG)))
	if rec.Code != http.StatusOK {
		t.Fatal(rec.Code, rec.Body)
	}
}

// The command that the tool description and docs/mcp.md give. curl waits for "100 Continue" with a file of this size.
func TestUploadRouteWithCurl(t *testing.T) {
	curl, err := exec.LookPath("curl")
	if err != nil {
		t.Skip("curl is not installed")
	}
	srv, uploads := uploadServer(t)
	web := httptest.NewServer(srv)
	t.Cleanup(web.Close)
	file := filepath.Join(t.TempDir(), "photo.png")
	if err := os.WriteFile(file, append(uploadPNG, make([]byte, 1<<20-200)...), 0o600); err != nil {
		t.Fatal(err)
	}
	upload := func(path string) (string, error) {
		out, err := exec.CommandContext(t.Context(), curl, "-sS", "--noproxy", "127.0.0.1", "--fail-with-body", "-T", file, web.URL+path).CombinedOutput()
		return string(out), err
	}
	if out, err := upload(uploadPath(t, uploads, 1<<20)); err != nil || !strings.Contains(out, `"size":1048476`) {
		t.Fatal(out, err)
	}
	if out, err := upload(uploadPath(t, uploads, 1000)); err == nil || !strings.Contains(out, "larger than 1000 bytes") {
		t.Fatal(out, err)
	}
}
