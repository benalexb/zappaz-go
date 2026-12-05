package web

import (
	"bytes"
	"compress/gzip"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"
)

var (
	indexHTML = []byte(`<!doctype html><html lang="pt-BR"><head><title>Zappaz</title></head><body><div id="root"></div>` + strings.Repeat("<!-- pad -->", 40) + `</body></html>`)
	appJS     = []byte(strings.Repeat("export const answer = 42;\n", 200))
	swJS      = []byte(strings.Repeat("self.addEventListener('fetch', () => {});\n", 20))
	manifest  = []byte(`{"name":"Zappaz","short_name":"Zappaz","start_url":"/","display":"standalone"` + strings.Repeat(` `, 200) + `}`)
	license   = []byte(strings.Repeat("Permission is hereby granted, free of charge.\n", 20))
	iconPNG   = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR not really compressible")
)

func gz(t *testing.T, raw []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := zw.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func gunzip(t *testing.T, b []byte) []byte {
	t.Helper()
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	out, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func fixture(t *testing.T) (*site, fstest.MapFS) {
	t.Helper()
	fsys := fstest.MapFS{
		"index.html.gz":           {Data: gz(t, indexHTML)},
		"assets/app-abc123.js.gz": {Data: gz(t, appJS)},
		"sw.js.gz":                {Data: gz(t, swJS)},
		"manifest.webmanifest.gz": {Data: gz(t, manifest)},
		"pdfjs/cmaps/LICENSE.gz":  {Data: gz(t, license)},
		"icons/pwa-192.png":       {Data: iconPNG},
		"assets/new-session.webp": {Data: []byte("RIFF\x00\x00\x00\x00WEBPVP8 ")},
		".gitkeep":                {Data: nil},
	}
	s, err := newSite(fsys)
	if err != nil {
		t.Fatal(err)
	}
	return s, fsys
}

func do(t *testing.T, s *site, method, target string, header http.Header) (*httptest.ResponseRecorder, bool) {
	t.Helper()
	r := httptest.NewRequest(method, target, nil)
	for k, vs := range header {
		for _, v := range vs {
			r.Header.Add(k, v)
		}
	}
	w := httptest.NewRecorder()
	handled := s.serve(w, r)
	return w, handled
}

func hdr(kv ...string) http.Header {
	h := http.Header{}
	for i := 0; i+1 < len(kv); i += 2 {
		h.Add(kv[i], kv[i+1])
	}
	return h
}

func TestServeGzipVariants(t *testing.T) {
	s, fsys := fixture(t)
	tests := []struct {
		target, ctype, cache string
		raw                  []byte
		stored               string
	}{
		{"/assets/app-abc123.js", "text/javascript; charset=utf-8", "public, max-age=31536000, immutable", appJS, "assets/app-abc123.js.gz"},
		{"/", "text/html; charset=utf-8", "no-cache", indexHTML, "index.html.gz"},
		{"/index.html", "text/html; charset=utf-8", "no-cache", indexHTML, "index.html.gz"},
		{"/sw.js", "text/javascript; charset=utf-8", "no-cache", swJS, "sw.js.gz"},
		{"/manifest.webmanifest", "text/plain; charset=utf-8", "no-cache", manifest, "manifest.webmanifest.gz"},
		{"/pdfjs/cmaps/LICENSE", "text/plain; charset=utf-8", "", license, "pdfjs/cmaps/LICENSE.gz"},
	}
	for _, tt := range tests {
		t.Run(tt.target, func(t *testing.T) {
			stored := fsys[tt.stored].Data

			w, ok := do(t, s, http.MethodGet, tt.target, hdr("Accept-Encoding", "gzip, deflate, br, zstd"))
			if !ok || w.Code != http.StatusOK {
				t.Fatalf("gzip: handled=%v status=%d", ok, w.Code)
			}
			if got := w.Header().Get("Content-Encoding"); got != "gzip" {
				t.Fatalf("Content-Encoding = %q", got)
			}
			if !bytes.Equal(w.Body.Bytes(), stored) || !bytes.Equal(gunzip(t, w.Body.Bytes()), tt.raw) {
				t.Fatal("gzip body is not the stored file")
			}
			if got := w.Header().Get("Content-Length"); got != strconv.Itoa(len(stored)) {
				t.Fatalf("Content-Length = %q, want %d", got, len(stored))
			}
			gzETag := w.Header().Get("ETag")
			if !strings.HasSuffix(gzETag, `-gz"`) {
				t.Fatalf("gzip ETag = %q", gzETag)
			}
			checkCommon(t, w, tt.ctype, tt.cache)

			w, _ = do(t, s, http.MethodGet, tt.target, nil)
			if w.Code != http.StatusOK || w.Header().Get("Content-Encoding") != "" {
				t.Fatalf("identity: status=%d Content-Encoding=%q", w.Code, w.Header().Get("Content-Encoding"))
			}
			if !bytes.Equal(w.Body.Bytes(), tt.raw) {
				t.Fatal("identity body differs from the original")
			}
			if got := w.Header().Get("Content-Length"); got != strconv.Itoa(len(tt.raw)) {
				t.Fatalf("identity Content-Length = %q, want %d", got, len(tt.raw))
			}
			plainETag := w.Header().Get("ETag")
			if plainETag == "" || plainETag == gzETag || strings.TrimSuffix(gzETag, `-gz"`) != strings.TrimSuffix(plainETag, `"`) {
				t.Fatalf("ETags: plain %q, gzip %q", plainETag, gzETag)
			}
			checkCommon(t, w, tt.ctype, tt.cache)

			for _, c := range []struct {
				enc, etag string
				want      int
			}{
				{"gzip", gzETag, http.StatusNotModified},
				{"", plainETag, http.StatusNotModified},
				{"", gzETag, http.StatusOK},
				{"gzip", plainETag, http.StatusOK},
			} {
				h := hdr("If-None-Match", c.etag)
				if c.enc != "" {
					h.Set("Accept-Encoding", c.enc)
				}
				w, _ = do(t, s, http.MethodGet, tt.target, h)
				if w.Code != c.want {
					t.Fatalf("If-None-Match %s with Accept-Encoding %q: status %d, want %d", c.etag, c.enc, w.Code, c.want)
				}
				if w.Code == http.StatusNotModified && (w.Body.Len() != 0 || w.Header().Get("Content-Encoding") != "") {
					t.Fatal("304 carries a body or Content-Encoding")
				}
			}
		})
	}
}

func checkCommon(t *testing.T, w *httptest.ResponseRecorder, ctype, cache string) {
	t.Helper()
	if got := w.Header().Get("Content-Type"); got != ctype {
		t.Fatalf("Content-Type = %q, want %q", got, ctype)
	}
	if got := w.Header().Get("Cache-Control"); got != cache {
		t.Fatalf("Cache-Control = %q, want %q", got, cache)
	}
	if got := w.Header().Get("Vary"); got != "Accept-Encoding" {
		t.Fatalf("Vary = %q", got)
	}
	if got := w.Header().Get("Last-Modified"); got == "" {
		t.Fatal("Last-Modified missing")
	}
}

func TestServeRange(t *testing.T) {
	s, fsys := fixture(t)
	stored := fsys["assets/app-abc123.js.gz"].Data

	w, _ := do(t, s, http.MethodGet, "/assets/app-abc123.js", hdr("Accept-Encoding", "gzip", "Range", "bytes=0-9"))
	if w.Code != http.StatusPartialContent {
		t.Fatalf("gzip range status %d", w.Code)
	}
	if got, want := w.Header().Get("Content-Range"), "bytes 0-9/"+strconv.Itoa(len(stored)); got != want {
		t.Fatalf("Content-Range = %q, want %q", got, want)
	}
	if w.Header().Get("Content-Encoding") != "gzip" || w.Header().Get("Content-Length") != "10" || !bytes.Equal(w.Body.Bytes(), stored[:10]) {
		t.Fatalf("gzip range: headers %v, body %q", w.Header(), w.Body.Bytes())
	}

	w, _ = do(t, s, http.MethodGet, "/assets/app-abc123.js", hdr("Range", "bytes=0-9"))
	if w.Code != http.StatusPartialContent || w.Header().Get("Content-Encoding") != "" || !bytes.Equal(w.Body.Bytes(), appJS[:10]) {
		t.Fatalf("identity range: status %d, body %q", w.Code, w.Body.Bytes())
	}

	w, _ = do(t, s, http.MethodGet, "/assets/app-abc123.js", hdr("Accept-Encoding", "gzip", "Range", "bytes=999999-"))
	if w.Code != http.StatusRequestedRangeNotSatisfiable || w.Header().Get("Content-Encoding") != "" {
		t.Fatalf("unsatisfiable range: status %d, Content-Encoding %q", w.Code, w.Header().Get("Content-Encoding"))
	}
}

func TestServeHead(t *testing.T) {
	s, fsys := fixture(t)
	for _, enc := range []string{"gzip", ""} {
		h := hdr("Accept-Encoding", enc)
		get, _ := do(t, s, http.MethodGet, "/assets/app-abc123.js", h)
		head, ok := do(t, s, http.MethodHead, "/assets/app-abc123.js", h)
		if !ok || head.Code != http.StatusOK || head.Body.Len() != 0 {
			t.Fatalf("HEAD %q: handled=%v status=%d body=%d", enc, ok, head.Code, head.Body.Len())
		}
		for _, k := range []string{"Content-Type", "Content-Encoding", "Content-Length", "ETag", "Cache-Control", "Vary", "Last-Modified", "Accept-Ranges"} {
			if get.Header().Get(k) != head.Header().Get(k) {
				t.Fatalf("HEAD %q: %s = %q, GET has %q", enc, k, head.Header().Get(k), get.Header().Get(k))
			}
		}
	}
	head, _ := do(t, s, http.MethodHead, "/assets/app-abc123.js", hdr("Accept-Encoding", "gzip"))
	if head.Header().Get("Content-Length") != strconv.Itoa(len(fsys["assets/app-abc123.js.gz"].Data)) {
		t.Fatalf("HEAD gzip Content-Length = %q", head.Header().Get("Content-Length"))
	}
}

func TestServePlainFile(t *testing.T) {
	s, _ := fixture(t)
	for _, tt := range []struct{ target, ctype, cache string }{
		{"/icons/pwa-192.png", "image/png", ""},
		{"/assets/new-session.webp", "image/webp", "public, max-age=31536000, immutable"},
	} {
		w, ok := do(t, s, http.MethodGet, tt.target, hdr("Accept-Encoding", "gzip"))
		if !ok || w.Code != http.StatusOK {
			t.Fatalf("%s: handled=%v status=%d", tt.target, ok, w.Code)
		}
		if w.Header().Get("Content-Encoding") != "" || w.Header().Get("Vary") != "" {
			t.Fatalf("%s: Content-Encoding %q, Vary %q", tt.target, w.Header().Get("Content-Encoding"), w.Header().Get("Vary"))
		}
		if w.Header().Get("Content-Type") != tt.ctype || w.Header().Get("Cache-Control") != tt.cache {
			t.Fatalf("%s: Content-Type %q, Cache-Control %q", tt.target, w.Header().Get("Content-Type"), w.Header().Get("Cache-Control"))
		}
		etag := w.Header().Get("ETag")
		w, _ = do(t, s, http.MethodGet, tt.target, hdr("If-None-Match", etag))
		if w.Code != http.StatusNotModified {
			t.Fatalf("%s: If-None-Match status %d", tt.target, w.Code)
		}
	}
}

func TestServeSPAFallback(t *testing.T) {
	s, _ := fixture(t)
	w, ok := do(t, s, http.MethodGet, "/chats/123", hdr("Accept", "text/html,application/xhtml+xml", "Accept-Encoding", "gzip"))
	if !ok || w.Code != http.StatusOK {
		t.Fatalf("handled=%v status=%d", ok, w.Code)
	}
	if w.Header().Get("Content-Encoding") != "gzip" || !bytes.Equal(gunzip(t, w.Body.Bytes()), indexHTML) {
		t.Fatal("fallback did not serve gzipped index.html")
	}
	checkCommon(t, w, "text/html; charset=utf-8", "no-cache")

	w, _ = do(t, s, http.MethodGet, "/chats/123", hdr("Accept", "text/html"))
	if w.Header().Get("Content-Encoding") != "" || !bytes.Equal(w.Body.Bytes(), indexHTML) {
		t.Fatal("identity fallback did not serve index.html")
	}
}

func TestServeFallsThrough(t *testing.T) {
	s, _ := fixture(t)
	html := hdr("Accept", "text/html")
	for _, c := range []struct {
		method, target string
		header         http.Header
	}{
		{http.MethodPost, "/", html},
		{http.MethodGet, "/api/v1/session", html},
		{http.MethodGet, "/admin", html},
		{http.MethodGet, "/health", html},
		{http.MethodGet, "/mcp/x", html},
		{http.MethodGet, "/.gitkeep", html},
		{http.MethodGet, "/assets/missing.js", html},
		{http.MethodGet, "/assets", html},
		{http.MethodGet, "/missing.png", html},
		{http.MethodGet, "/chats/123", hdr("Accept", "application/json")},
		{http.MethodGet, "/index.html.gz", html},
	} {
		if _, ok := do(t, s, c.method, c.target, c.header); ok {
			t.Fatalf("%s %s was served", c.method, c.target)
		}
	}
}

func TestNewSiteRejectsPlainAndGzipped(t *testing.T) {
	_, err := newSite(fstest.MapFS{
		"app.js":    {Data: appJS},
		"app.js.gz": {Data: gz(t, appJS)},
	})
	if err == nil || !strings.Contains(err.Error(), "app.js is stored both plain and gzipped") {
		t.Fatalf("err = %v", err)
	}
}

func TestNewSiteRejectsBrokenGzip(t *testing.T) {
	_, err := newSite(fstest.MapFS{"LICENSE.gz": {Data: []byte("not gzip")}})
	if err == nil || !strings.Contains(err.Error(), "LICENSE.gz: gunzip") {
		t.Fatalf("err = %v", err)
	}
}

func TestAcceptsGzip(t *testing.T) {
	for _, c := range []struct {
		header []string
		want   bool
	}{
		{nil, false},
		{[]string{""}, false},
		{[]string{"gzip"}, true},
		{[]string{"GZIP"}, true},
		{[]string{"x-gzip"}, true},
		{[]string{"gzip, deflate, br, zstd"}, true},
		{[]string{"br", "gzip"}, true},
		{[]string{"br;q=1.0, gzip;q=0.8"}, true},
		{[]string{"gzip;q=0"}, false},
		{[]string{"gzip; q=0.000"}, false},
		{[]string{"identity"}, false},
		{[]string{"br, deflate"}, false},
		{[]string{"*"}, true},
		{[]string{"*;q=0"}, false},
		{[]string{"gzip;q=0, *"}, false},
		{[]string{"*;q=0, gzip"}, true},
		{[]string{"gzip;q=abc"}, false},
	} {
		if got := acceptsGzip(c.header); got != c.want {
			t.Errorf("acceptsGzip(%q) = %v, want %v", c.header, got, c.want)
		}
	}
}

// TestEmbeddedDist indexes the real embedded build. In CI's Go job dist
// holds only .gitkeep; after make web-build it checks every gzipped file.
func TestEmbeddedDist(t *testing.T) {
	s := embedded()
	for name, f := range s.files {
		if !f.gzip {
			continue
		}
		b, err := fs.ReadFile(s.fsys, f.stored)
		if err != nil {
			t.Fatal(err)
		}
		zr, err := gzip.NewReader(bytes.NewReader(b))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, err := io.Copy(io.Discard, zr); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

// A failed precondition is answered by ServeContent without a body, so the
// response must not carry the stored file's Content-Length or encoding.
func TestServePreconditionFailed(t *testing.T) {
	s, _ := fixture(t)
	for _, enc := range []string{"gzip", ""} {
		for _, h := range []http.Header{
			hdr("If-Match", `"nope"`),
			hdr("If-Unmodified-Since", "Mon, 01 Jan 2024 00:00:00 GMT"),
		} {
			if enc != "" {
				h.Set("Accept-Encoding", enc)
			}
			w, _ := do(t, s, http.MethodGet, "/assets/app-abc123.js", h)
			if w.Code != http.StatusPreconditionFailed {
				t.Fatalf("%v: status %d", h, w.Code)
			}
			if got := w.Header().Get("Content-Length"); got != "" && got != strconv.Itoa(w.Body.Len()) {
				t.Fatalf("%v: Content-Length %q with a %d-byte body", h, got, w.Body.Len())
			}
			if got := w.Header().Get("Content-Encoding"); got != "" && w.Body.Len() == 0 {
				t.Fatalf("%v: Content-Encoding %q on an empty 412", h, got)
			}
		}
	}
}
