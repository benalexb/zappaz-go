package outbound

import (
	"errors"
	"io"
	"net/http"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
)

func loopbackClient(timeout time.Duration) *Client {
	return New(Options{AllowPrivate: true, Timeout: timeout, MaxRequestBytes: 1 << 20})
}

func requireApp(t *testing.T, err error, status int, code apperr.Code, message string) {
	t.Helper()
	var app *apperr.Error
	if !errors.As(err, &app) || app.Status != status || app.Code != code || app.Message != message {
		t.Fatalf("got %v want %d %s %q", err, status, code, message)
	}
}

func writeString(t *testing.T, w http.ResponseWriter, body string) {
	t.Helper()
	if _, err := io.WriteString(w, body); err != nil {
		t.Errorf("write: %v", err)
	}
}
