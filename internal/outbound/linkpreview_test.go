package outbound

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/benalexb/zappaz-go/internal/jsutil"
)

func TestLinkPreview(t *testing.T) {
	t.Parallel()
	if loopbackClient(0).LinkPreview(t.Context(), "no link here") != nil {
		t.Fatal("expected no preview")
	}
	if got := firstURL("xx HTTPS://Example.com/a\u2003tail"); got != "HTTPS://Example.com/a" {
		t.Fatalf("match %q", got)
	}

	t.Run("og:title", func(t *testing.T) {
		t.Parallel()
		var hits atomic.Int32
		var srv *httptest.Server
		srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits.Add(1)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			writeString(t, w, `<html><head>
<meta property="og:title" content="Prop">
<meta name="og:title" content="Name">
<title>Fallback</title>
<meta property="og:image" content="`+srv.URL+`/img">
<meta name="description" content="Desc">
</head></html>`)
		}))
		t.Cleanup(srv.Close)
		got := loopbackClient(0).LinkPreview(t.Context(), "see "+srv.URL+" please")
		if got == nil || got.MatchedText != srv.URL || got.Title != "Prop" || got.Description == nil || *got.Description != "Desc" {
			t.Fatalf("%#v", got)
		}
		if hits.Load() != 1 {
			t.Fatalf("hits %d", hits.Load())
		}
	})

	t.Run("title only", func(t *testing.T) {
		t.Parallel()
		got := previewPage(t, "text/html", "<head><title>  Hello </title></head>")
		if got == nil || got.Title != "  Hello " || got.Description != nil {
			t.Fatalf("%#v", got)
		}
	})

	t.Run("name=og:title", func(t *testing.T) {
		t.Parallel()
		page := `<head><meta property="og:title" content=""><meta name="og:title" content="ByName"><title>T</title></head>`
		got := previewPage(t, "text/html", page)
		if got == nil || got.Title != "ByName" {
			t.Fatalf("%#v", got)
		}
	})

	t.Run("description order", func(t *testing.T) {
		t.Parallel()
		page := `<head>
<meta property="og:description" content="FromOG">
<meta name="Description" content="FromCaps">
<meta name="description" content="FromName">
<meta property="og:title" content="T">
</head>`
		got := previewPage(t, "text/html", page)
		if got == nil || got.Title != "T" || got.Description == nil || *got.Description != "FromName" {
			t.Fatalf("%#v", got)
		}
		emptyFirst := `<head>
<meta name="description" content="">
<meta name="Description" content="FromCaps">
<meta property="og:description" content="FromOG">
<title>T</title>
</head>`
		got = previewPage(t, "text/html", emptyFirst)
		if got == nil || got.Description == nil || *got.Description != "FromCaps" {
			t.Fatalf("%#v", got)
		}
	})

	t.Run("image/png", func(t *testing.T) {
		t.Parallel()
		if previewPage(t, "image/png", "<title>Nope</title>") != nil {
			t.Fatal("image response produced a preview")
		}
	})

	t.Run("application/json", func(t *testing.T) {
		t.Parallel()
		if previewPage(t, "application/json", `{"title":"x"}`) != nil {
			t.Fatal("json response produced a preview")
		}
	})

	t.Run("missing content type", func(t *testing.T) {
		t.Parallel()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			body := "<head><title>Bare</title></head>"
			hj, ok := w.(http.Hijacker)
			if !ok {
				t.Error("hijack")
				return
			}
			conn, buf, err := hj.Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			defer func() { _ = conn.Close() }()
			if _, err := fmt.Fprintf(buf, "HTTP/1.1 200 OK\r\nContent-Length: %d\r\nConnection: close\r\n\r\n%s", len(body), body); err != nil {
				t.Error(err)
			}
			if err := buf.Flush(); err != nil {
				t.Error(err)
			}
		}))
		t.Cleanup(srv.Close)
		got := loopbackClient(0).LinkPreview(t.Context(), srv.URL)
		if got == nil || got.Title != "Bare" {
			t.Fatalf("%#v", got)
		}
	})

	t.Run("1MiB+1", func(t *testing.T) {
		t.Parallel()
		body := make([]byte, (1<<20)+1)
		copy(body, []byte("<title>Big</title>"))
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			if _, err := w.Write(body); err != nil {
				t.Errorf("write: %v", err)
			}
		}))
		t.Cleanup(srv.Close)
		if loopbackClient(0).LinkPreview(t.Context(), srv.URL) != nil {
			t.Fatal("oversize body produced a preview")
		}
	})

	t.Run("redirect", func(t *testing.T) {
		t.Parallel()
		var final atomic.Int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/final" {
				final.Add(1)
				w.Header().Set("Content-Type", "text/html")
				writeString(t, w, "<title>Followed</title>")
				return
			}
			http.Redirect(w, r, "/final", http.StatusFound)
		}))
		t.Cleanup(srv.Close)
		if loopbackClient(0).LinkPreview(t.Context(), srv.URL) != nil || final.Load() != 0 {
			t.Fatalf("final hits %d", final.Load())
		}
	})

	t.Run("utf16 boundary", func(t *testing.T) {
		t.Parallel()
		assertTruncation(t, 511, 2047, false)
		assertTruncation(t, 510, 2046, true)
	})
}

func assertTruncation(t *testing.T, titleUnits, descUnits int, keepEmoji bool) {
	t.Helper()
	title := strings.Repeat("a", titleUnits) + "😀"
	desc := strings.Repeat("b", descUnits) + "😀"
	page := "<head><title>" + title + `</title><meta name="description" content="` + desc + `"></head>`
	got := previewPage(t, "text/html", page)
	if got == nil || got.Description == nil {
		t.Fatal(got)
	}
	wantTitle := jsutil.TruncateUTF16(title, 512)
	wantDesc := jsutil.TruncateUTF16(desc, 2048)
	if got.Title != wantTitle || *got.Description != wantDesc {
		t.Fatalf("title %q desc %q", got.Title, *got.Description)
	}
	if keepEmoji {
		if !strings.HasSuffix(got.Title, "😀") || !strings.HasSuffix(*got.Description, "😀") {
			t.Fatalf("emoji dropped title %q", got.Title)
		}
		return
	}
	if strings.Contains(got.Title, "😀") || strings.Contains(*got.Description, "😀") {
		t.Fatal("emoji crossed the utf-16 boundary")
	}
}

func previewPage(t *testing.T, contentType, body string) *Preview {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if contentType != "" {
			w.Header().Set("Content-Type", contentType)
		}
		writeString(t, w, body)
	}))
	t.Cleanup(srv.Close)
	return loopbackClient(0).LinkPreview(t.Context(), srv.URL)
}

func TestLinkPreviewStopsAtUnicodeSpace(t *testing.T) {
	t.Parallel()
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		w.Header().Set("Content-Type", "text/html")
		writeString(t, w, "<title>Path</title>")
	}))
	t.Cleanup(srv.Close)
	text := srv.URL + "/a\u00a0TAIL"
	got := loopbackClient(0).LinkPreview(t.Context(), text)
	if got == nil || got.Title != "Path" || path != "/a" || got.MatchedText != srv.URL+"/a" {
		t.Fatalf("path %q preview %#v", path, got)
	}
}
