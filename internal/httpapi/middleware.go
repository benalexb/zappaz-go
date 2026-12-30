package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/benalexb/zappaz-go/internal/limits"
	"github.com/go-chi/chi/v5"
)

type nonceKey struct{}

// DocsNonce is the per-request CSP nonce for /docs.
func DocsNonce(ctx context.Context) string {
	s, _ := ctx.Value(nonceKey{}).(string)
	return s
}

func recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			p := recover()
			if p == nil {
				return
			}
			slog.Error("HTTP panic", "err", p, "trace", string(debug.Stack()))
			WriteError(w, r, apperr.New(http.StatusInternalServerError, apperr.CodeInternalServerError, "Internal server error"))
		}()
		next.ServeHTTP(w, r)
	})
}

func clientIP(cfg *config.Config) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ip := resolveIP(r, cfg.TrustProxy)
			r.Header.Del("X-Zappaz-Client-Ip")
			if ip != "" {
				r.Header.Set("X-Zappaz-Client-Ip", ip)
			}
			next.ServeHTTP(w, r)
		})
	}
}

func resolveIP(r *http.Request, trustProxy bool) string {
	if trustProxy {
		if ip := r.Header.Get("X-Real-Ip"); net.ParseIP(ip) != nil {
			return ip
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func securityHeaders(cfg *config.Config) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			nonce := ""
			if r.URL.Path == "/docs" {
				var buf [16]byte
				if _, err := rand.Read(buf[:]); err != nil {
					WriteError(w, r, err)
					return
				}
				nonce = base64.StdEncoding.EncodeToString(buf[:])
				r = r.WithContext(context.WithValue(r.Context(), nonceKey{}, nonce))
			}
			h := w.Header()
			h.Set("Content-Security-Policy", csp(r, cfg, nonce))
			h.Set("Cross-Origin-Resource-Policy", "same-origin")
			h.Set("Cross-Origin-Opener-Policy", openerPolicy(r.URL.Path))
			h.Set("Origin-Agent-Cluster", "?1")
			h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
			h.Set("X-Content-Type-Options", "nosniff")
			h.Set("X-DNS-Prefetch-Control", "off")
			h.Set("X-Download-Options", "noopen")
			h.Set("X-Frame-Options", "DENY")
			h.Set("X-Permitted-Cross-Domain-Policies", "none")
			h.Set("X-XSS-Protection", "0")
			h.Set("Permissions-Policy", "camera=(), microphone=(self), geolocation=(), payment=(), usb=()")
			next.ServeHTTP(w, r)
		})
	}
}

// openerPolicy keeps other websites away from the window of the app. The page on which a person allows an app is an
// exception: ChatGPT or Claude can open it as a popup, and would see that popup as closed while it is still in use.
func openerPolicy(path string) string {
	if strings.TrimSuffix(path, "/") == "/oauth/authorize" {
		return "unsafe-none"
	}
	return "same-origin"
}

func csp(r *http.Request, cfg *config.Config, nonce string) string {
	script := "script-src 'self' 'wasm-unsafe-eval'"
	if nonce != "" {
		script += " 'nonce-" + nonce + "' https://cdn.jsdelivr.net"
	}
	return "default-src 'self'; base-uri 'self'; object-src 'none'; frame-ancestors 'none'; form-action 'self'; " +
		script + "; script-src-attr 'none'; style-src 'self' 'unsafe-inline'; img-src 'self' https: data: blob:; " +
		"media-src 'self' blob: data:; font-src 'self' data:; worker-src 'self' blob:; " +
		"frame-src https://www.youtube.com https://www.youtube-nocookie.com; connect-src 'self' " + wsOrigin(r, cfg)
}

func wsOrigin(r *http.Request, cfg *config.Config) string {
	raw := cfg.AppURL
	if !cfg.IsProduction {
		scheme := "http"
		if r.TLS != nil {
			scheme = "https"
		}
		raw = scheme + "://" + r.Host
	}
	return wsFrom(raw)
}

func wsFrom(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "ws://localhost"
	}
	scheme := "ws"
	if u.Scheme == "https" {
		scheme = "wss"
	}
	return scheme + "://" + u.Host
}

func privateResponse(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		private := privatePath(r.URL.Path) || hasHeader(r, "Cookie") || hasHeader(r, "Authorization") || hasHeader(r, "X-Api-Key")
		next.ServeHTTP(&privateWriter{ResponseWriter: w, private: private}, r)
	})
}

func privatePath(path string) bool {
	if path == "/docs" || path == "/openapi.json" {
		return true
	}
	return strings.HasPrefix(path, "/api/") || path == "/api" || strings.HasPrefix(path, "/admin/") || path == "/admin" || strings.HasPrefix(path, "/mcp/") || path == "/mcp"
}

type privateWriter struct {
	http.ResponseWriter
	private bool
	wrote   bool
}

func (w *privateWriter) WriteHeader(status int) {
	if w.wrote {
		return
	}
	w.wrote = true
	if w.private {
		w.Header().Set("Cache-Control", "private, no-store")
		w.Header().Set("Pragma", "no-cache")
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *privateWriter) Write(b []byte) (int, error) {
	if !w.wrote {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(b)
}

func (w *privateWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *privateWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func requestLimits(cfg *config.Config) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			maxSize := cfg.MediaRequestBodyBytes
			if strings.HasPrefix(r.URL.Path, "/api/auth/") || strings.HasPrefix(r.URL.Path, "/api/ai/") || r.URL.Path == "/api/oauth/token" {
				maxSize = 16 * 1024
			}
			if r.Body == nil || r.ContentLength == 0 {
				next.ServeHTTP(w, r)
				return
			}
			body := &limitedBody{src: r.Body, max: maxSize, endReads: http.NewResponseController(w).SetReadDeadline}
			r.Body = body
			defer func() { _ = body.Close() }()
			if r.ContentLength > maxSize {
				WriteError(w, r, bodyError(limits.ErrBodyTooLarge))
				return
			}
			next.ServeHTTP(w, r)
			if body.Fault() == nil || wroteHeader(w) {
				return
			}
			WriteError(w, r, bodyError(body.Fault()))
		})
	}
}

func bodyError(err error) error {
	switch {
	case errors.Is(err, limits.ErrBodyTooLarge):
		return apperr.New(http.StatusRequestEntityTooLarge, apperr.CodePayloadTooLarge, "Request body exceeds the configured request limit")
	case errors.Is(err, limits.ErrBodyTimeout):
		return apperr.New(http.StatusRequestTimeout, apperr.CodeRequestTimeout, "Request body read timed out")
	case errors.Is(err, limits.ErrCapacity):
		return apperr.RateLimited("Resource capacity exceeded; retry later")
	default:
		return err
	}
}

func wroteHeader(w http.ResponseWriter) bool {
	for {
		if p, ok := w.(*privateWriter); ok {
			return p.wrote
		}
		u, ok := w.(interface{ Unwrap() http.ResponseWriter })
		if !ok {
			return false
		}
		w = u.Unwrap()
	}
}

var bodyReadTimeout = 15 * time.Second

type limitedBody struct {
	mu       sync.Mutex
	src      io.ReadCloser
	max      int64
	endReads func(at time.Time) error // lets no Read of src wait for the client after that time
	read     int64
	release  func() // nil before the first read, and once nothing is left to read
	acquired bool
	timer    *time.Timer
	fault    error
}

func (b *limitedBody) Fault() error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.fault
}

func (b *limitedBody) Read(p []byte) (int, error) {
	b.mu.Lock()
	if b.fault != nil {
		err := b.fault
		b.mu.Unlock()
		return 0, err
	}
	if !b.acquired {
		release, err := limits.AcquireBody()
		if err != nil {
			b.fault = err
			b.mu.Unlock()
			return 0, err
		}
		b.release = release
		b.acquired = true
		b.timer = time.AfterFunc(bodyReadTimeout, func() {
			b.mu.Lock()
			defer b.mu.Unlock()
			if b.release == nil || b.fault != nil {
				return
			}
			b.fault = limits.ErrBodyTimeout
			// Closing src does not help: net/http lets Close wait for the Read.
			if err := b.endReads(time.Unix(1, 0)); err != nil {
				slog.Error("interrupt request body", "err", err)
			}
		})
	}
	// Read at most one byte past the limit, and never hand that byte to the caller.
	// json.Decoder returns a value that is complete in its buffer even when the read
	// that filled it also failed, so a body over the limit could otherwise decode.
	if room := b.max - b.read + 1; int64(len(p)) > room {
		p = p[:room]
	}
	b.mu.Unlock()
	n, err := b.src.Read(p)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.fault != nil {
		return n, b.fault
	}
	b.read += int64(n)
	if b.read > b.max {
		b.fault = limits.ErrBodyTooLarge
		return n - int(b.read-b.max), b.fault
	}
	if err != nil {
		b.doneLocked()
	}
	return n, err
}

// doneLocked gives the slot back once nothing is left to read. The handler can go on for much longer.
func (b *limitedBody) doneLocked() {
	if b.timer != nil {
		b.timer.Stop()
	}
	if b.release != nil {
		b.release()
		b.release = nil
	}
}

func (b *limitedBody) Close() error {
	b.mu.Lock()
	complete := b.acquired && b.release == nil
	var err error
	if !complete && !errors.Is(b.fault, limits.ErrBodyTimeout) {
		// net/http reads the rest of a refused body before it answers, and would wait for a client that sends nothing.
		err = b.endReads(clock.Now().Add(bodyReadTimeout))
	}
	b.doneLocked()
	b.mu.Unlock()
	return errors.Join(err, b.src.Close())
}

func accessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &statusRecorder{ResponseWriter: w}
		start := clock.Now()
		next.ServeHTTP(rec, r)
		if r.URL.Path == "/health" || strings.HasPrefix(r.URL.Path, "/assets/") {
			return
		}
		status := rec.status
		if status == 0 {
			status = http.StatusOK
		}
		ms := clock.Now().Sub(start).Milliseconds()
		args := []any{"source", "http", "function", "accessLog", "method", r.Method, "path", r.URL.Path, "status", status, "durationMs", ms}
		switch {
		case status >= 500:
			slog.Error("HTTP request completed", args...)
		case status >= 400:
			slog.Warn("HTTP request completed", args...)
		default:
			slog.Info("HTTP request completed", args...)
		}
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func (s *statusRecorder) WriteHeader(status int) {
	if s.wrote {
		return
	}
	s.wrote = true
	s.status = status
	s.ResponseWriter.WriteHeader(status)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	if !s.wrote {
		s.WriteHeader(http.StatusOK)
	}
	return s.ResponseWriter.Write(b)
}

func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

func (s *statusRecorder) Flush() {
	if f, ok := s.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func cors(cfg *config.Config) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h := w.Header()
			h.Set("Access-Control-Allow-Credentials", "true")
			h.Set("Access-Control-Expose-Headers", "Content-Length,HX-Redirect,Mcp-Session-Id,MCP-Protocol-Version,Content-Range,Content-Disposition,Accept-Ranges,Retry-After")
			h.Add("Vary", "Origin")
			origin := r.Header.Get("Origin")
			if originAllowed(cfg, origin) {
				h.Set("Access-Control-Allow-Origin", origin)
			}
			if r.Method == http.MethodOptions && hasHeader(r, "Access-Control-Request-Method") {
				h.Set("Access-Control-Allow-Methods", "GET,POST,PUT,PATCH,DELETE,OPTIONS")
				h.Set("Access-Control-Allow-Headers", "Content-Type,Authorization,X-Api-Key,HX-Request,MCP-Protocol-Version,Mcp-Session-Id,Last-Event-ID,Range,X-Realtime-Socket-Id")
				h.Set("Access-Control-Max-Age", "600")
				w.WriteHeader(http.StatusNoContent)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func originAllowed(cfg *config.Config, origin string) bool {
	if origin == "" {
		return false
	}
	for _, item := range cfg.AllowedOrigins {
		if item == origin {
			return true
		}
	}
	return false
}

func hasHeader(r *http.Request, name string) bool {
	_, ok := r.Header[http.CanonicalHeaderKey(name)]
	return ok
}

// decodeParams decodes the route parameters, as Hono did. chi matches on the escaped
// path when a client escapes more than Go would, such as the @ of a JID, and then hands
// out the escaped text. It has to run after the match, so it is mounted with With, not Use.
func decodeParams(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		values := chi.RouteContext(r.Context()).URLParams.Values
		for i, value := range values {
			if r.URL.RawPath != "" {
				decoded, err := url.PathUnescape(value)
				if err != nil {
					WriteError(w, r, apperr.BadRequest("Invalid request path"))
					return
				}
				value = decoded
			}
			// PostgreSQL refuses invalid UTF-8 with an error, which would answer 500.
			values[i] = strings.ToValidUTF8(value, "\uFFFD")
		}
		next.ServeHTTP(w, r)
	})
}

func stripSlash(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" || !strings.HasSuffix(r.URL.Path, "/") {
			next.ServeHTTP(w, r)
			return
		}
		r2 := r.Clone(r.Context())
		u := *r.URL
		u.Path = strings.TrimRight(u.Path, "/")
		if u.Path == "" {
			u.Path = "/"
		}
		u.RawPath = ""
		r2.URL = &u
		next.ServeHTTP(w, r2)
	})
}
