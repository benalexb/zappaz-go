package media

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"
)

func TestServeMedia(t *testing.T) {
	const fileName = "a\"/\\\n.png"
	payload := []byte("abcdef")

	t.Run("full file", func(t *testing.T) {
		rec := callMedia(http.MethodGet, "image/png", fileName, "", payload)
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d", rec.Code)
		}
		if rec.Body.String() != "abcdef" {
			t.Fatalf("body %q", rec.Body.String())
		}
		if rec.Header().Get("Content-Type") != "image/png" {
			t.Fatalf("content-type %q", rec.Header().Get("Content-Type"))
		}
		if rec.Header().Get("Content-Length") != "6" {
			t.Fatalf("length %q", rec.Header().Get("Content-Length"))
		}
		if rec.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("cache %q", rec.Header().Get("Cache-Control"))
		}
		if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("nosniff %q", rec.Header().Get("X-Content-Type-Options"))
		}
		if rec.Header().Get("Accept-Ranges") != "bytes" {
			t.Fatalf("accept-ranges %q", rec.Header().Get("Accept-Ranges"))
		}
		if rec.Header().Get("Content-Disposition") != "inline; filename*=UTF-8''a____.png" {
			t.Fatalf("disposition %q", rec.Header().Get("Content-Disposition"))
		}
		if rec.Header().Get("Content-Range") != "" {
			t.Fatalf("content-range %q", rec.Header().Get("Content-Range"))
		}
	})

	t.Run("ranges", func(t *testing.T) {
		cases := []struct {
			spec, body, contentRange string
		}{
			{"bytes=1-3", "bcd", "bytes 1-3/6"},
			{"bytes=4-", "ef", "bytes 4-5/6"},
			{"bytes=-2", "ef", "bytes 4-5/6"},
			{"bytes=3-99", "def", "bytes 3-5/6"},
		}
		for _, tc := range cases {
			rec := callMedia(http.MethodGet, "image/png", fileName, tc.spec, payload)
			if rec.Code != http.StatusPartialContent {
				t.Fatalf("%s status %d", tc.spec, rec.Code)
			}
			if rec.Header().Get("Content-Range") != tc.contentRange {
				t.Fatalf("%s content-range %q", tc.spec, rec.Header().Get("Content-Range"))
			}
			if rec.Header().Get("Content-Length") != strconv.Itoa(len(tc.body)) {
				t.Fatalf("%s length %q", tc.spec, rec.Header().Get("Content-Length"))
			}
			if rec.Body.String() != tc.body {
				t.Fatalf("%s body %q", tc.spec, rec.Body.String())
			}
		}
	})

	t.Run("unsatisfiable", func(t *testing.T) {
		for _, spec := range []string{
			"bytes=6-",
			"bytes=-0",
			"bytes=3-2",
			"bytes=-",
			"bytes=0-1,3-4",
			"items=0-1",
			"bytes=9007199254740992-",
		} {
			rec := callMedia(http.MethodGet, "image/png", fileName, spec, payload)
			assertRangeNotSatisfiable(t, rec, "6")
		}
	})

	t.Run("attachment", func(t *testing.T) {
		for _, mimeType := range []string{"text/html", "image/svg+xml", ""} {
			rec := callMedia(http.MethodGet, mimeType, "é.html", "", payload)
			if rec.Header().Get("Content-Type") != octetStream {
				t.Fatalf("%q content-type %q", mimeType, rec.Header().Get("Content-Type"))
			}
			if rec.Header().Get("Content-Disposition") != "attachment; filename*=UTF-8''%C3%A9.html" {
				t.Fatalf("%q disposition %q", mimeType, rec.Header().Get("Content-Disposition"))
			}
		}
	})

	t.Run("audio parameters", func(t *testing.T) {
		rec := callMedia(http.MethodGet, "audio/ogg; codecs=opus", "voice.ogg", "", payload)
		if rec.Header().Get("Content-Type") != "audio/ogg" {
			t.Fatalf("content-type %q", rec.Header().Get("Content-Type"))
		}
		if rec.Header().Get("Content-Disposition") != "inline; filename*=UTF-8''voice.ogg" {
			t.Fatalf("disposition %q", rec.Header().Get("Content-Disposition"))
		}
		if rec.Body.String() != "abcdef" {
			t.Fatalf("body %q", rec.Body.String())
		}
	})

	t.Run("empty", func(t *testing.T) {
		rec := callMedia(http.MethodGet, "image/png", fileName, "", nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("status %d", rec.Code)
		}
		if rec.Header().Get("Content-Length") != "0" {
			t.Fatalf("length %q", rec.Header().Get("Content-Length"))
		}
		ranged := callMedia(http.MethodGet, "image/png", fileName, "bytes=0-", nil)
		if ranged.Code != http.StatusRequestedRangeNotSatisfiable {
			t.Fatalf("status %d", ranged.Code)
		}
		if ranged.Header().Get("Content-Range") != "bytes */0" {
			t.Fatalf("content-range %q", ranged.Header().Get("Content-Range"))
		}
	})

	t.Run("head", func(t *testing.T) {
		get := callMedia(http.MethodGet, "image/png", fileName, "", payload)
		head := callMedia(http.MethodHead, "image/png", fileName, "", payload)
		if head.Code != http.StatusOK {
			t.Fatalf("status %d", head.Code)
		}
		if head.Body.Len() != 0 {
			t.Fatalf("body %q", head.Body.String())
		}
		for _, key := range []string{
			"Content-Type",
			"Content-Length",
			"Cache-Control",
			"X-Content-Type-Options",
			"Accept-Ranges",
			"Content-Disposition",
		} {
			if head.Header().Get(key) != get.Header().Get(key) {
				t.Fatalf("%s head %q get %q", key, head.Header().Get(key), get.Header().Get(key))
			}
		}
	})
}

func callMedia(method, mimeType, fileName, spec string, payload []byte) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, "/", nil)
	if spec != "" {
		req.Header.Set("Range", spec)
	}
	ServeMedia(rec, req, bytes.NewReader(payload), int64(len(payload)), mimeType, fileName)
	return rec
}

func assertRangeNotSatisfiable(t *testing.T, rec *httptest.ResponseRecorder, size string) {
	t.Helper()
	if rec.Code != http.StatusRequestedRangeNotSatisfiable {
		t.Fatalf("status %d body %s", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("Content-Range") != "bytes */"+size {
		t.Fatalf("content-range %q", rec.Header().Get("Content-Range"))
	}
	if rec.Header().Get("Cache-Control") != "private, no-store" {
		t.Fatalf("cache %q", rec.Header().Get("Cache-Control"))
	}
	const want = `{"ok":false,"error":{"code":"RANGE_NOT_SATISFIABLE","message":"Invalid byte range"}}`
	if rec.Body.String() != want {
		t.Fatalf("body %s", rec.Body.String())
	}
}
