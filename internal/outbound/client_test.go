package outbound

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
)

func TestClientRedirectNotFollowed(t *testing.T) {
	t.Parallel()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/final" {
			hits.Add(1)
			writeString(t, w, "final")
			return
		}
		http.Redirect(w, r, "/final", http.StatusFound)
	}))
	t.Cleanup(srv.Close)
	var released bool
	c := New(Options{
		AllowPrivate:    true,
		MaxRequestBytes: 1024,
		Acquire: func(context.Context) (func(), error) {
			return func() { released = true }, nil
		},
	})
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+"/start", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := c.Do(t.Context(), req, 1024)
	if err != nil {
		t.Fatal(err)
	}
	if resp.Status != http.StatusFound || hits.Load() != 0 {
		t.Fatalf("status %d hits %d body %q", resp.Status, hits.Load(), resp.Body)
	}
	if !released {
		t.Fatal("limiter was not released")
	}
}

func TestClientShortDeadline(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	t.Cleanup(srv.Close)
	c := New(Options{AllowPrivate: true, Timeout: 100 * time.Millisecond, MaxRequestBytes: 1024})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_, err = c.Do(ctx, req, 1024)
	if time.Since(start) > time.Second {
		t.Fatalf("deadline took %s", time.Since(start))
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}

func TestClientBodyLimit(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeString(t, w, "hello")
	}))
	t.Cleanup(srv.Close)
	c := loopbackClient(0)
	req := func() *http.Request {
		t.Helper()
		out, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL, nil)
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	resp, err := c.Do(t.Context(), req(), 4)
	if !errors.Is(err, ErrBodyTooLarge) || resp == nil || !resp.Truncated || string(resp.Body) != "hell" {
		t.Fatalf("limited: %v %#v", err, resp)
	}
	resp, err = c.Do(t.Context(), req(), 5)
	if err != nil || string(resp.Body) != "hello" || resp.Truncated {
		t.Fatalf("exact: %v %#v", err, resp)
	}
	var buf bytes.Buffer
	resp, err = c.Stream(t.Context(), req(), 4, &buf)
	if !errors.Is(err, ErrBodyTooLarge) || buf.String() != "hell" || resp == nil || resp.Body != nil || !resp.Truncated {
		t.Fatalf("stream: %v %q %#v", err, buf.String(), resp)
	}
}

func TestClientForbiddenHeaders(t *testing.T) {
	t.Parallel()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		hits.Add(1)
	}))
	t.Cleanup(srv.Close)
	c := loopbackClient(0)
	for _, name := range forbiddenHeaders {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL, nil)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set(name, "x")
		_, err = c.Do(t.Context(), req, 64)
		if err == nil || err.Error() != "Outbound transport headers cannot be overridden" {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if hits.Load() != 0 {
		t.Fatalf("server hits %d", hits.Load())
	}
}

func TestClientLimiterFull(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("request was sent")
	}))
	t.Cleanup(srv.Close)
	c := New(Options{
		AllowPrivate:    true,
		MaxRequestBytes: 64,
		Acquire: func(context.Context) (func(), error) {
			return nil, apperr.RateLimited("Resource capacity exceeded; retry later")
		},
	})
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Do(t.Context(), req, 64)
	requireApp(t, err, http.StatusTooManyRequests, apperr.CodeRateLimited, "Resource capacity exceeded; retry later")
}

func TestClientBlockingAcquireWaits(t *testing.T) {
	t.Parallel()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		writeString(t, w, "ok")
	}))
	t.Cleanup(srv.Close)
	entered := make(chan struct{})
	releaseGate := make(chan struct{})
	c := New(Options{
		AllowPrivate:    true,
		MaxRequestBytes: 64,
		Acquire: func(ctx context.Context) (func(), error) {
			close(entered)
			select {
			case <-releaseGate:
				return func() {}, nil
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		},
	})
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		resp, err := c.Do(t.Context(), req, 64)
		if err == nil && (resp == nil || string(resp.Body) != "ok") {
			err = errors.New("unexpected response")
		}
		done <- err
	}()
	<-entered
	if hits.Load() != 0 {
		t.Fatal("request started before the limiter released")
	}
	close(releaseGate)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if hits.Load() != 1 {
		t.Fatalf("hits %d", hits.Load())
	}
}

func TestClientRequestBodyCap(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeString(t, w, "ok")
	}))
	t.Cleanup(srv.Close)
	c := New(Options{AllowPrivate: true, MaxRequestBytes: 8, Timeout: time.Second})
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL, strings.NewReader(strings.Repeat("a", 9)))
	if err != nil {
		t.Fatal(err)
	}
	_, err = c.Do(t.Context(), req, 64)
	var tooBig *http.MaxBytesError
	if !errors.As(err, &tooBig) {
		t.Fatal(err)
	}
}

func TestClientRefusesLoopbackWithoutAllowPrivate(t *testing.T) {
	t.Parallel()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		hits.Add(1)
	}))
	t.Cleanup(srv.Close)
	c := New(Options{})
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := c.Do(t.Context(), req, 64)
	if resp != nil || hits.Load() != 0 {
		t.Fatalf("resp %#v hits %d", resp, hits.Load())
	}
	requireApp(t, err, http.StatusBadRequest, apperr.CodeBadRequest, "Outbound destination is not permitted")
}

func TestMediaClientRedirectLimit(t *testing.T) {
	t.Parallel()
	var hops atomic.Int32
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := hops.Add(1)
		if n <= 3 {
			http.Redirect(w, r, srv.URL+"/next", http.StatusFound)
			return
		}
		writeString(t, w, "done")
	}))
	t.Cleanup(srv.Close)
	client := newHTTPClient(&safeDialer{allowPrivate: true}, maxMediaRedirects)
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	if err := resp.Body.Close(); err != nil {
		t.Fatal(err)
	}
	if hops.Load() != 4 || string(body) != "done" {
		t.Fatalf("hops %d body %q", hops.Load(), body)
	}

	hops.Store(0)
	always := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hops.Add(1)
		http.Redirect(w, r, r.URL.String(), http.StatusFound)
	}))
	t.Cleanup(always.Close)
	req, err = http.NewRequestWithContext(t.Context(), http.MethodGet, always.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err = client.Do(req)
	if err == nil {
		if resp != nil && resp.Body != nil {
			_ = resp.Body.Close()
		}
		t.Fatal("expected the fourth redirect to stop")
	}
	if resp != nil && resp.Body != nil {
		if err := resp.Body.Close(); err != nil {
			t.Fatal(err)
		}
	}
	if hops.Load() != 4 {
		t.Fatalf("redirect hops %d", hops.Load())
	}
}

func TestMediaHTTPClientRefusesLoopback(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://127.0.0.1:1/", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := MediaHTTPClient().Do(req)
	if resp != nil && resp.Body != nil {
		if closeErr := resp.Body.Close(); closeErr != nil {
			t.Fatal(closeErr)
		}
	}
	if !errors.Is(err, ErrNotPermitted) {
		t.Fatal(err)
	}
}

func TestScrubTransportErrDropsQuery(t *testing.T) {
	t.Parallel()
	err := scrubTransportErr(&url.Error{Op: "Get", URL: "http://example.com/a?token=secret", Err: errors.New("boom")})
	if strings.Contains(err.Error(), "token") || strings.Contains(err.Error(), "secret") {
		t.Fatal(err)
	}
}
