package httpapi

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/benalexb/zappaz-go/internal/limits"
)

// A handler can go on for long after it has read its body, such as a create that waits for a QR code. It must not keep
// one of the few slots of the whole server meanwhile.
func freeBodySlots() (n int) {
	for {
		release, err := limits.AcquireBody()
		if err != nil {
			return n
		}
		defer release()
		n++
	}
}

// A client that stops sending gets its answer, also when nobody reads the rest of its body.
func TestStalledBodyGetsAnAnswer(t *testing.T) {
	previous := bodyReadTimeout
	bodyReadTimeout = 100 * time.Millisecond
	t.Cleanup(func() { bodyReadTimeout = previous })
	all := freeBodySlots()
	for _, tc := range []struct {
		name, status string
		max          int64
		handler      http.HandlerFunc
	}{
		{"refused before reading", "404 Not Found", 100, func(w http.ResponseWriter, r *http.Request) {
			WriteError(w, r, apperr.NotFound("no"))
		}},
		{"refused after a part", "404 Not Found", 100, func(w http.ResponseWriter, r *http.Request) {
			if _, err := io.ReadFull(r.Body, make([]byte, 4)); err != nil {
				t.Error(err)
			}
			WriteError(w, r, apperr.NotFound("no"))
		}},
		{"over the limit", "413 Request Entity Too Large", 50, func(http.ResponseWriter, *http.Request) {
			t.Error("the handler ran")
		}},
		{"read whole by the chat", "408 Request Timeout", 100, func(w http.ResponseWriter, r *http.Request) {
			if takeBody(w, r, 100, "too large") {
				t.Error("the body was taken")
			}
		}},
	} {
		web := httptest.NewServer(requestLimits(&config.Config{MediaRequestBodyBytes: tc.max})(tc.handler))
		if got := stalledRequest(t, web, "POST /x", "body", false); !strings.HasPrefix(got, "HTTP/1.1 "+tc.status) {
			t.Errorf("%s: %s", tc.name, got)
		}
		web.Close()
		if got := freeBodySlots(); got != all {
			t.Errorf("%s: %d of %d slots free", tc.name, got, all)
		}
	}
}

// A handler may leave the end of a body unread. The connection then stays good for the next request.
func TestUnreadBodyKeepsTheConnection(t *testing.T) {
	previous := bodyReadTimeout
	bodyReadTimeout = 100 * time.Millisecond
	t.Cleanup(func() { bodyReadTimeout = previous })
	addresses := map[string]bool{}
	web := httptest.NewServer(requestLimits(&config.Config{MediaRequestBodyBytes: 100})(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		addresses[r.RemoteAddr] = true
		if r.Header.Get("X-Slow") != "" {
			time.Sleep(3 * bodyReadTimeout)
			if r.Context().Err() != nil {
				t.Error("the request was cancelled")
			}
		}
	})))
	t.Cleanup(web.Close)
	for _, slow := range []string{"", "yes", ""} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, web.URL, strings.NewReader("body"))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("X-Slow", slow)
		res, err := web.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, res.Body)
		_ = res.Body.Close()
	}
	if len(addresses) != 1 {
		t.Fatal(addresses)
	}
}

func TestBodySlotEndsWithBody(t *testing.T) {
	all := freeBodySlots()
	handler := requestLimits(&config.Config{MediaRequestBodyBytes: 100})(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		if _, err := r.Body.Read(make([]byte, 1)); err != nil {
			t.Error(err)
		}
		if got := freeBodySlots(); got != all-1 {
			t.Errorf("%d of %d slots free while reading", got, all)
		}
		if _, err := io.ReadAll(r.Body); err != nil {
			t.Error(err)
		}
		if got := freeBodySlots(); got != all {
			t.Errorf("%d of %d slots free after reading", got, all)
		}
	}))
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodPost, "/", strings.NewReader("body")))
}
