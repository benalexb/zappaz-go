package web

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed all:dist
var dist embed.FS

// builtAt is the Last-Modified value until the frontend build stamps a real one.
var builtAt = time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)

var reservedPath = regexp.MustCompile(`^/(api|admin|health|mcp)(/|$)`)

// gzSuffix marks a file that precompress stored gzipped. The request name drops it.
const gzSuffix = ".gz"

// embedded is built on the first request, not at init: every subcommand,
// including the healthcheck Docker runs every 15 s, links this package and
// should not hash the whole build.
var embedded = sync.OnceValue(func() *site {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(fmt.Errorf("web: open embedded dist: %w", err))
	}
	s, err := newSite(sub)
	if err != nil {
		panic(fmt.Errorf("web: index embedded dist: %w", err))
	}
	return s
})

// Serve writes a GET or HEAD for an embedded file. It returns false when the request should fall through to the JSON 404.
func Serve(w http.ResponseWriter, r *http.Request) bool {
	return embedded().serve(w, r)
}

type file struct {
	stored string // path in the FS, with gzSuffix when gzip is true
	gzip   bool
	etag   string // quoted hash of the stored bytes
	ctype  string
}

type site struct {
	fsys  fs.FS
	files map[string]file // keyed by request name
}

func newSite(fsys fs.FS) (*site, error) {
	s := &site{fsys: fsys, files: map[string]file{}}
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.Type().IsRegular() {
			return nil
		}
		f, err := indexFile(fsys, p)
		if err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
		name := strings.TrimSuffix(p, gzSuffix)
		if _, dup := s.files[name]; dup {
			return fmt.Errorf("%s is stored both plain and gzipped", name)
		}
		s.files[name] = f
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s, nil
}

func indexFile(fsys fs.FS, p string) (file, error) {
	f := file{stored: p, gzip: strings.HasSuffix(p, gzSuffix)}
	body, err := fs.ReadFile(fsys, p)
	if err != nil {
		return file{}, fmt.Errorf("read: %w", err)
	}
	sum := sha256.Sum256(body)
	f.etag = `"` + hex.EncodeToString(sum[:]) + `"`
	name := strings.TrimSuffix(p, gzSuffix)
	// Go's MIME table has no .webmanifest, so it would sniff as text/plain.
	// Hono's serveStatic sent application/manifest+json.
	if path.Ext(name) == ".webmanifest" {
		f.ctype = "application/manifest+json"
		return f, nil
	}
	// Same rule as http.ServeContent: extension first, then sniff the decoded bytes.
	f.ctype = mime.TypeByExtension(path.Ext(name))
	if f.ctype != "" {
		return f, nil
	}
	head := body
	if f.gzip {
		zr, err := gzip.NewReader(bytes.NewReader(body))
		if err != nil {
			return file{}, fmt.Errorf("gunzip: %w", err)
		}
		head = make([]byte, 512)
		n, err := io.ReadFull(zr, head)
		if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
			return file{}, fmt.Errorf("gunzip: %w", err)
		}
		head = head[:n]
	}
	f.ctype = http.DetectContentType(head)
	return f, nil
}

func (s *site) serve(w http.ResponseWriter, r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	decoded, err := url.PathUnescape(r.URL.Path)
	if err != nil || fallthroughPath(decoded) {
		return false
	}
	name := cleanName(decoded)
	if name == "" && decoded != "/" {
		return false
	}
	if f, ok := s.files[name]; ok {
		s.write(w, r, f, cacheControl(decoded))
		return true
	}
	if decoded == "/assets" || strings.HasPrefix(decoded, "/assets/") || hasExt(decoded) || !strings.Contains(r.Header.Get("Accept"), "text/html") {
		return false
	}
	f, ok := s.files["index.html"]
	if !ok {
		return false
	}
	s.write(w, r, f, "no-cache")
	return true
}

func fallthroughPath(p string) bool {
	if reservedPath.MatchString(p) {
		return true
	}
	for _, seg := range strings.Split(p, "/") {
		if strings.HasPrefix(seg, ".") {
			return true
		}
	}
	return false
}

func cleanName(decoded string) string {
	cleaned := path.Clean("/" + decoded)
	if cleaned == "/" {
		return "index.html"
	}
	if strings.HasPrefix(cleaned, "/..") {
		return ""
	}
	return strings.TrimPrefix(cleaned, "/")
}

func cacheControl(decoded string) string {
	if decoded == "/" || strings.HasSuffix(decoded, "/index.html") || decoded == "/sw.js" || decoded == "/manifest.webmanifest" {
		return "no-cache"
	}
	if strings.HasPrefix(decoded, "/assets/") {
		return "public, max-age=31536000, immutable"
	}
	return ""
}

func hasExt(p string) bool {
	return strings.Contains(path.Base(p), ".")
}

// write panics when an indexed file cannot be read back: the FS is compiled
// in, so that is a broken build, and the recoverer logs it and answers 500.
func (s *site) write(w http.ResponseWriter, r *http.Request, f file, cache string) {
	h := w.Header()
	if cache != "" {
		h.Set("Cache-Control", cache)
	}
	h.Set("Content-Type", f.ctype)
	stored, err := s.fsys.Open(f.stored)
	if err != nil {
		panic(fmt.Errorf("web: open %s: %w", f.stored, err))
	}
	defer func() { _ = stored.Close() }()
	content, ok := stored.(io.ReadSeeker)
	if !ok {
		panic(fmt.Errorf("web: %s is not seekable", f.stored))
	}
	if !f.gzip {
		h.Set("ETag", f.etag)
		http.ServeContent(w, r, "", builtAt, content)
		return
	}
	h.Add("Vary", "Accept-Encoding")
	if acceptsGzip(r.Header.Values("Accept-Encoding")) {
		h.Set("ETag", strings.TrimSuffix(f.etag, `"`)+`-gz"`)
		http.ServeContent(gzipWriter{w}, r, "", builtAt, content)
		return
	}
	// Every browser sends gzip, so this path is rare: decoding into memory
	// keeps Range and conditional requests on ServeContent.
	zr, err := gzip.NewReader(content)
	if err != nil {
		panic(fmt.Errorf("web: gunzip %s: %w", f.stored, err))
	}
	body, err := io.ReadAll(zr)
	if err != nil {
		panic(fmt.Errorf("web: gunzip %s: %w", f.stored, err))
	}
	h.Set("ETag", f.etag)
	http.ServeContent(w, r, "", builtAt, bytes.NewReader(body))
}

// gzipWriter adds Content-Encoding only to the 200 or 206 that carries the
// stored bytes. Set before ServeContent, it would stop ServeContent from
// setting Content-Length on a 200, and it would label a bodiless 412.
type gzipWriter struct{ http.ResponseWriter }

func (w gzipWriter) WriteHeader(code int) {
	if code == http.StatusOK || code == http.StatusPartialContent {
		w.Header().Set("Content-Encoding", "gzip")
	}
	w.ResponseWriter.WriteHeader(code)
}

// Unwrap lets http.ResponseController reach the server's writer.
func (w gzipWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// acceptsGzip reads Accept-Encoding (RFC 9110 §12.5.3): gzip, x-gzip or *
// with a q above 0. An explicit gzip entry wins over *.
func acceptsGzip(values []string) bool {
	star := false
	for _, v := range values {
		for _, part := range strings.Split(v, ",") {
			coding, params, _ := strings.Cut(part, ";")
			coding = strings.ToLower(strings.TrimSpace(coding))
			ok := qualityAboveZero(params)
			switch coding {
			case "gzip", "x-gzip":
				return ok
			case "*":
				star = ok
			}
		}
	}
	return star
}

func qualityAboveZero(params string) bool {
	for _, p := range strings.Split(params, ";") {
		k, v, found := strings.Cut(strings.TrimSpace(p), "=")
		if !found || !strings.EqualFold(strings.TrimSpace(k), "q") {
			continue
		}
		q, err := strconv.ParseFloat(strings.TrimSpace(v), 64)
		return err == nil && q > 0
	}
	return true
}
