package outbound

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/coder/websocket"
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
	client := newHTTPClient(&safeDialer{allowPrivate: true}, maxMediaRedirects, 0)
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

// The socket client differs from whatsmeow's default, a copy of http.DefaultTransport, only in the time limit.
func TestWhatsAppSocketHTTPClient(t *testing.T) {
	t.Parallel()
	base := http.DefaultTransport.(*http.Transport)
	client := WhatsAppSocketHTTPClient(time.Second)
	got := client.Transport.(*http.Transport)
	if got == base || client.Timeout != time.Second {
		t.Fatalf("limit %s, shared transport %v", client.Timeout, got == base)
	}
	if reflect.ValueOf(got.Proxy).Pointer() != reflect.ValueOf(base.Proxy).Pointer() ||
		reflect.ValueOf(got.DialContext).Pointer() != reflect.ValueOf(base.DialContext).Pointer() ||
		got.TLSHandshakeTimeout != base.TLSHandshakeTimeout || got.ForceAttemptHTTP2 != base.ForceAttemptHTTP2 {
		t.Fatal("proxy, dial or TLS settings changed")
	}
}

// Whoever accepts the connection and then stays silent, the server or a proxy, cannot block the dial.
func TestWhatsAppSocketSilentPeer(t *testing.T) {
	t.Parallel()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	addr := ln.Addr().String()
	for name, tc := range map[string]struct{ target, proxy string }{
		"server":             {target: "ws://" + addr},
		"TLS server":         {target: "wss://" + addr},
		"SOCKS proxy":        {target: "wss://whatsapp.invalid", proxy: "socks5://" + addr},
		"HTTP proxy":         {target: "wss://whatsapp.invalid", proxy: "http://" + addr},
		"HTTP proxy, no TLS": {target: "ws://whatsapp.invalid", proxy: "http://" + addr},
		"HTTPS proxy":        {target: "wss://whatsapp.invalid", proxy: "https://" + addr},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			client := WhatsAppSocketHTTPClient(100 * time.Millisecond)
			if tc.proxy != "" {
				proxy, err := url.Parse(tc.proxy)
				if err != nil {
					t.Fatal(err)
				}
				client.Transport.(*http.Transport).Proxy = http.ProxyURL(proxy)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second) // under every limit of the transport
			defer cancel()
			_, _, err := websocket.Dial(ctx, tc.target, &websocket.DialOptions{HTTPClient: client}) //nolint:bodyclose // it fails
			if !errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
				t.Fatalf("dial %v, test limit %v", err, ctx.Err())
			}
		})
	}
}

// The limit must not close a socket that is open.
func TestWhatsAppSocketOutlivesLimit(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer func() { _ = ws.CloseNow() }()
		for {
			kind, data, err := ws.Read(r.Context())
			if err != nil || ws.Write(r.Context(), kind, data) != nil {
				return
			}
		}
	}))
	t.Cleanup(srv.Close)
	const limit = time.Second
	ws, _, err := websocket.Dial(t.Context(), "ws"+strings.TrimPrefix(srv.URL, "http"), &websocket.DialOptions{HTTPClient: WhatsAppSocketHTTPClient(limit)}) //nolint:bodyclose // the socket owns it
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ws.CloseNow() }()
	time.Sleep(limit + 200*time.Millisecond)
	if err := ws.Write(t.Context(), websocket.MessageText, []byte("hello")); err != nil {
		t.Fatal(err)
	}
	if _, data, err := ws.Read(t.Context()); err != nil || string(data) != "hello" {
		t.Fatalf("read %q %v", data, err)
	}
}

func TestHeaderTimeout(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(300 * time.Millisecond):
		case <-r.Context().Done():
		}
		writeString(t, w, "late")
	}))
	t.Cleanup(srv.Close)
	call := func(wait time.Duration) (*Response, error) {
		client := New(Options{AllowPrivate: true, HeaderTimeout: wait, MaxRequestBytes: 1024})
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL, nil)
		if err != nil {
			t.Fatal(err)
		}
		return client.Do(t.Context(), req, 1024)
	}
	if _, err := call(50 * time.Millisecond); err == nil {
		t.Fatal("waited longer than HeaderTimeout")
	}
	if res, err := call(10 * time.Second); err != nil || string(res.Body) != "late" {
		t.Fatalf("%+v %v", res, err)
	}
	if got := New(Options{}).http.Transport.(*http.Transport).ResponseHeaderTimeout; got != responseHeaderTimeout {
		t.Fatalf("default %s", got)
	}
	if got := New(Options{HeaderTimeout: time.Minute}).http.Transport.(*http.Transport).ResponseHeaderTimeout; got != time.Minute {
		t.Fatalf("set %s", got)
	}
}
