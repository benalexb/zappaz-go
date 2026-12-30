package outbound

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/benalexb/zappaz-go/internal/limits"
)

const (
	defaultTimeout        = 15 * time.Second
	tlsHandshakeTimeout   = 10 * time.Second
	responseHeaderTimeout = 15 * time.Second
	idleConnTimeout       = 90 * time.Second
	maxIdleConnsPerHost   = 4
	maxMediaRedirects     = 3
)

// Options configures a Client.
// AllowPrivate is for tests that point the client at a loopback server.
// No environment variable, flag, or config key sets it. New leaves it false unless Options says otherwise.
type Options struct {
	AllowPrivate bool
	// Acquire takes one outbound slot. Nil uses limits.TryOutbound, which fails immediately when full.
	// A test can block inside Acquire or return the rate-limit error.
	Acquire func(ctx context.Context) (release func(), err error)
	// Timeout is the total deadline for Do and Stream. Zero means 15s. The media client has none.
	Timeout time.Duration
	// HeaderTimeout is how long the server may take to begin its answer. Zero means 15s. An AI provider needs more,
	// because it answers only when the whole text is ready.
	HeaderTimeout time.Duration
	// MaxRequestBytes caps the request body. Zero loads config.MediaRequestBodyBytes at send time.
	MaxRequestBytes int64
}

// Response is a completed outbound response.
// Stream leaves Body nil because the bytes were written to the caller.
type Response struct {
	Status    int
	Header    http.Header
	Body      []byte
	Truncated bool
}

// Client is the SSRF-safe HTTP client.
type Client struct {
	allowPrivate    bool
	acquire         func(context.Context) (func(), error)
	timeout         time.Duration
	maxRequestBytes int64
	dial            *safeDialer
	http            *http.Client
}

// New builds a client that does not follow redirects.
func New(opts Options) *Client {
	dialer := &safeDialer{allowPrivate: opts.AllowPrivate}
	return &Client{
		allowPrivate:    opts.AllowPrivate,
		acquire:         opts.Acquire,
		timeout:         opts.Timeout,
		maxRequestBytes: opts.MaxRequestBytes,
		dial:            dialer,
		http:            newHTTPClient(dialer, 0, opts.HeaderTimeout),
	}
}

var defaultClient = sync.OnceValue(func() *Client { return New(Options{}) })

var mediaHTTP = sync.OnceValue(func() *http.Client {
	return newHTTPClient(&safeDialer{}, maxMediaRedirects, 0)
})

// MediaHTTPClient is the shared whatsmeow download client.
// It uses the safe dialer, no proxy, and at most three redirects. It has no request deadline.
func MediaHTTPClient() *http.Client { return mediaHTTP() }

// WhatsAppSocketHTTPClient opens whatsmeow's websockets. It is what whatsmeow uses by default, a copy of
// http.DefaultTransport with the proxy from the environment, plus a time limit: a server or a proxy that never answers
// would block the connect for good. The websocket library applies Timeout only until the socket is open. The address is
// a constant in whatsmeow, so the address policy of this package does not apply.
func WhatsAppSocketHTTPClient(timeout time.Duration) *http.Client {
	return &http.Client{Transport: http.DefaultTransport.(*http.Transport).Clone(), Timeout: timeout}
}

func newHTTPClient(dialer *safeDialer, maxRedirects int, headerTimeout time.Duration) *http.Client {
	if headerTimeout <= 0 {
		headerTimeout = responseHeaderTimeout
	}
	transport := &http.Transport{
		Proxy:                 nil, // nil skips ProxyFromEnvironment; DefaultTransport is the one that reads it
		DialContext:           dialer.DialContext,
		ForceAttemptHTTP2:     true,
		TLSHandshakeTimeout:   tlsHandshakeTimeout,
		ResponseHeaderTimeout: headerTimeout,
		MaxIdleConnsPerHost:   maxIdleConnsPerHost,
		IdleConnTimeout:       idleConnTimeout,
	}
	client := &http.Client{Transport: transport, CheckRedirect: redirectPolicy(dialer, maxRedirects)}
	return client
}

func redirectPolicy(dialer *safeDialer, maxRedirects int) func(*http.Request, []*http.Request) error {
	if maxRedirects <= 0 {
		return func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	}
	return func(req *http.Request, via []*http.Request) error {
		// via counts requests already made. len >= max+1 means this hop would be one redirect too many.
		if len(via) >= maxRedirects+1 {
			return errors.New("stopped after 3 redirects")
		}
		if req == nil || req.URL == nil {
			return invalidURL()
		}
		if _, err := validateURL(req.URL.String(), dialer.allowPrivate); err != nil {
			return err
		}
		return nil
	}
}

// Do sends req and buffers at most maxBody response bytes.
func (c *Client) Do(ctx context.Context, req *http.Request, maxBody int64) (*Response, error) {
	return c.roundTrip(ctx, req, maxBody, nil)
}

// Stream writes the response body to w, up to maxBody bytes.
func (c *Client) Stream(ctx context.Context, req *http.Request, maxBody int64, w io.Writer) (*Response, error) {
	if w == nil {
		return nil, errors.New("nil outbound stream")
	}
	return c.roundTrip(ctx, req, maxBody, w)
}

func (c *Client) roundTrip(ctx context.Context, req *http.Request, maxBody int64, w io.Writer) (out *Response, err error) {
	if req == nil || req.URL == nil {
		return nil, invalidURL()
	}
	if _, err = validateURL(req.URL.String(), c.allowPrivate); err != nil {
		return nil, err
	}
	if err = rejectTransportHeaders(req.Header); err != nil {
		return nil, err
	}
	release, err := c.take(ctx)
	if err != nil {
		return nil, err
	}
	if release != nil {
		defer release()
	}

	timeout := c.timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req = req.Clone(ctx)
	if err = c.limitRequestBody(req); err != nil {
		return nil, err
	}

	resp, err := c.http.Do(req) //nolint:gosec // G704: this package is the SSRF boundary (§18)
	if err != nil {
		return nil, scrubTransportErr(err)
	}
	defer func() {
		cerr := resp.Body.Close()
		if cerr != nil && err == nil {
			err = fmt.Errorf("close outbound response: %w", cerr)
		}
	}()
	out, err = readLimited(resp, maxBody, w)
	if err != nil {
		err = scrubTransportErr(err)
	}
	return out, err
}

func (c *Client) take(ctx context.Context) (func(), error) {
	if c.acquire != nil {
		return c.acquire(ctx)
	}
	release, ok := limits.TryOutbound()
	if !ok {
		return nil, apperr.RateLimited("Resource capacity exceeded; retry later")
	}
	return release, nil
}

var forbiddenHeaders = []string{
	"Host",
	"Connection",
	"Content-Length",
	"Transfer-Encoding",
	"Proxy-Authorization",
	"Upgrade",
}

func rejectTransportHeaders(h http.Header) error {
	for _, name := range forbiddenHeaders {
		if _, ok := h[http.CanonicalHeaderKey(name)]; ok {
			return errTransportHeader
		}
	}
	return nil
}

// errTransportHeader is a typed error so the TS sentence can stay capitalized.
type transportHeaderError struct{}

func (transportHeaderError) Error() string { return "Outbound transport headers cannot be overridden" }

var errTransportHeader error = transportHeaderError{}

func (c *Client) limitRequestBody(req *http.Request) error {
	if req.Body == nil || req.Body == http.NoBody {
		return nil
	}
	limit := c.maxRequestBytes
	if limit <= 0 {
		cfg, err := config.Load()
		if err != nil {
			return fmt.Errorf("outbound request limit: %w", err)
		}
		limit = cfg.MediaRequestBodyBytes
	}
	req.Body = http.MaxBytesReader(nil, req.Body, limit)
	return nil
}

func readLimited(resp *http.Response, maxBody int64, w io.Writer) (*Response, error) {
	if maxBody < 0 {
		return nil, errors.New("negative outbound body limit")
	}
	out := &Response{Status: resp.StatusCode, Header: resp.Header.Clone()}
	if w == nil {
		buf, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
		if err != nil {
			return out, fmt.Errorf("read outbound response: %w", err)
		}
		if int64(len(buf)) > maxBody {
			out.Truncated = true
			out.Body = buf[:maxBody]
			return out, ErrBodyTooLarge
		}
		out.Body = buf
		return out, nil
	}
	if _, err := io.Copy(w, io.LimitReader(resp.Body, maxBody)); err != nil {
		return out, fmt.Errorf("read outbound response: %w", err)
	}
	var extra [1]byte
	n, err := resp.Body.Read(extra[:])
	if n > 0 {
		out.Truncated = true
		return out, ErrBodyTooLarge
	}
	if err != nil && !errors.Is(err, io.EOF) {
		return out, fmt.Errorf("read outbound response: %w", err)
	}
	return out, nil
}

func scrubTransportErr(err error) error {
	if err == nil {
		return nil
	}
	var ue *url.Error
	if errors.As(err, &ue) && ue.URL != "" {
		ue.URL = stripQuery(ue.URL)
	}
	return err
}

func stripQuery(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	u.RawQuery = ""
	u.ForceQuery = false
	return u.String()
}
