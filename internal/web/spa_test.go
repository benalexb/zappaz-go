package web

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"
)

// testFiles is the shape of a Vite + vite-plugin-pwa build.
var testFiles = fstest.MapFS{
	"dist/index.html":              {Data: []byte("<!doctype html><title>Zappaz</title>")},
	"dist/assets/index-AbC123.js":  {Data: []byte("console.log(1)")},
	"dist/assets/index-AbC123.css": {Data: []byte("body{}")},
	"dist/sw.js":                   {Data: []byte("self.addEventListener('fetch',()=>{})")},
	"dist/registerSW.js":           {Data: []byte("navigator.serviceWorker.register('/sw.js')")},
	"dist/workbox-1a2b3c.js":       {Data: []byte("/* workbox */")},
	"dist/manifest.webmanifest":    {Data: []byte(`{"name":"Zappaz","short_name":"Zappaz"}`)},
	"dist/offline.html":            {Data: []byte("<!doctype html><title>Sem conexão · Zappaz</title>")},
	"dist/pwa-icon.webp":           {Data: []byte("RIFF\x00\x00\x00\x00WEBPVP8 ")},
	"dist/favicon.ico":             {Data: []byte("\x00\x00\x01\x00")},
	"dist/.vite/manifest.json":     {Data: []byte("{}")},
}

func useFiles(t *testing.T) {
	t.Helper()
	prev := files
	files = testFiles
	t.Cleanup(func() { files = prev })
}

func get(t *testing.T, method, path, accept string) (*httptest.ResponseRecorder, bool) {
	t.Helper()
	req := httptest.NewRequest(method, path, nil)
	if accept != "" {
		req.Header.Set("Accept", accept)
	}
	rec := httptest.NewRecorder()
	return rec, Serve(rec, req)
}

// TestServeCacheHeaders covers §8.10 steps 3 and 4: HTML and the service worker files
// revalidate on every load, and content-hashed assets are immutable (§29 #9).
func TestServeCacheHeaders(t *testing.T) {
	useFiles(t)
	for _, tc := range []struct {
		path, cache, contentType string
	}{
		{"/", "no-cache", "text/html; charset=utf-8"},
		{"/index.html", "no-cache", "text/html; charset=utf-8"},
		{"/sw.js", "no-cache", "text/javascript; charset=utf-8"},
		{"/manifest.webmanifest", "no-cache", "application/manifest+json"},
		{"/assets/index-AbC123.js", "public, max-age=31536000, immutable", "text/javascript; charset=utf-8"},
		{"/assets/index-AbC123.css", "public, max-age=31536000, immutable", "text/css; charset=utf-8"},
		{"/registerSW.js", "", "text/javascript; charset=utf-8"},
		{"/workbox-1a2b3c.js", "", "text/javascript; charset=utf-8"},
		{"/offline.html", "", "text/html; charset=utf-8"},
		{"/pwa-icon.webp", "", "image/webp"},
		{"/favicon.ico", "", "image/vnd.microsoft.icon"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			rec, ok := get(t, http.MethodGet, tc.path, "")
			if !ok || rec.Code != http.StatusOK {
				t.Fatalf("served %v status %d", ok, rec.Code)
			}
			if got := rec.Header().Get("Cache-Control"); got != tc.cache {
				t.Fatalf("Cache-Control %q want %q", got, tc.cache)
			}
			if got := rec.Header().Get("Content-Type"); got != tc.contentType {
				t.Fatalf("Content-Type %q want %q", got, tc.contentType)
			}
			if rec.Header().Get("ETag") == "" || rec.Header().Get("Last-Modified") == "" {
				t.Fatalf("validators %+v", rec.Header())
			}
		})
	}
}

// TestServeFallbacks covers §8.10 steps 1, 2 and 5.
func TestServeFallbacks(t *testing.T) {
	useFiles(t)
	// A client route with an HTML Accept header gets index.html, never cached.
	rec, ok := get(t, http.MethodGet, "/chat/123", "text/html,application/xhtml+xml")
	if !ok || rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-cache" || rec.Body.String() != "<!doctype html><title>Zappaz</title>" {
		t.Fatalf("spa fallback %v %d %q %q", ok, rec.Code, rec.Header().Get("Cache-Control"), rec.Body)
	}
	head, ok := get(t, http.MethodHead, "/", "")
	if !ok || head.Code != http.StatusOK || head.Body.Len() != 0 || head.Header().Get("Cache-Control") != "no-cache" {
		t.Fatalf("head %v %d %q", ok, head.Code, head.Body)
	}
	for _, tc := range []struct{ name, method, path, accept string }{
		{"missing asset", http.MethodGet, "/assets/gone-123.js", "text/html"},
		{"assets root", http.MethodGet, "/assets", "text/html"},
		{"missing file with extension", http.MethodGet, "/robots.txt", "text/html"},
		{"client route without html accept", http.MethodGet, "/chat/123", "application/json"},
		{"api path", http.MethodGet, "/api/v1/nope", "text/html"},
		{"admin path", http.MethodGet, "/admin", "text/html"},
		{"health path", http.MethodGet, "/health/x", "text/html"},
		{"mcp path", http.MethodGet, "/mcp", "text/html"},
		{"dot segment", http.MethodGet, "/.vite/manifest.json", "text/html"},
		{"encoded dot segment", http.MethodGet, "/%2Evite/manifest.json", "text/html"},
		{"post", http.MethodPost, "/", "text/html"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec, ok := get(t, tc.method, tc.path, tc.accept)
			if ok {
				t.Fatalf("served %d %q; want the JSON 404", rec.Code, rec.Body)
			}
		})
	}
}

// TestServeRange: static files support Range like serveStatic did.
func TestServeRange(t *testing.T) {
	useFiles(t)
	req := httptest.NewRequest(http.MethodGet, "/assets/index-AbC123.js", nil)
	req.Header.Set("Range", "bytes=0-6")
	rec := httptest.NewRecorder()
	if !Serve(rec, req) || rec.Code != http.StatusPartialContent || rec.Body.String() != "console" {
		t.Fatalf("range %d %q", rec.Code, rec.Body)
	}
	etag := rec.Header().Get("ETag")
	req = httptest.NewRequest(http.MethodGet, "/assets/index-AbC123.js", nil)
	req.Header.Set("If-None-Match", etag)
	rec = httptest.NewRecorder()
	if !Serve(rec, req) || rec.Code != http.StatusNotModified {
		t.Fatalf("conditional %d", rec.Code)
	}
}
