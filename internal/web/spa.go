package web

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"
)

//go:embed all:dist
var dist embed.FS

// files is what Serve reads. Tests replace it: the Go build does not run the frontend build.
var files fs.FS = dist

// builtAt is the Last-Modified value until the frontend build stamps a real one.
var builtAt = time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC)

var reservedPath = regexp.MustCompile(`^/(api|admin|health|mcp)(/|$)`)

// Serve writes a GET or HEAD for an embedded file. It returns false when the request should fall through to the JSON 404.
func Serve(w http.ResponseWriter, r *http.Request) bool {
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
	cache := cacheControl(decoded)
	if file, ok := readFile(name); ok {
		serve(w, r, name, file, cache)
		return true
	}
	if decoded == "/assets" || strings.HasPrefix(decoded, "/assets/") || hasExt(decoded) || !strings.Contains(r.Header.Get("Accept"), "text/html") {
		return false
	}
	file, ok := readFile("index.html")
	if !ok {
		return false
	}
	serve(w, r, "index.html", file, "no-cache")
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

func readFile(name string) ([]byte, bool) {
	if name == "" {
		return nil, false
	}
	f, err := files.Open(path.Join("dist", name))
	if err != nil {
		return nil, false
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || info.IsDir() {
		return nil, false
	}
	body, err := io.ReadAll(f)
	if err != nil {
		return nil, false
	}
	return body, true
}

func serve(w http.ResponseWriter, r *http.Request, name string, body []byte, cache string) {
	sum := sha256.Sum256(body)
	w.Header().Set("ETag", `"`+hex.EncodeToString(sum[:])+`"`)
	if cache != "" {
		w.Header().Set("Cache-Control", cache)
	}
	// Go's MIME table has no .webmanifest, so ServeContent would sniff text/plain.
	// Hono's serveStatic sent application/manifest+json.
	if path.Ext(name) == ".webmanifest" {
		w.Header().Set("Content-Type", "application/manifest+json")
	}
	http.ServeContent(w, r, path.Base(name), builtAt, bytes.NewReader(body))
}
