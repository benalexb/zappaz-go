package outbound

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDecodeMediaSource(t *testing.T) {
	t.Parallel()
	png := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	binary := []byte{0x00, 0x01, 0x02, 0x03, 0xff}
	c := loopbackClient(0)

	t.Run("data-url prefix", func(t *testing.T) {
		raw := "data:text/plain;charset=utf-8;base64," + base64.StdEncoding.EncodeToString(png)
		data, mediaType, err := c.DecodeMediaSource(t.Context(), raw, "x.bin", 1<<20, 1)
		if err != nil || mediaType != "image/png" || string(data) != string(png) {
			t.Fatalf("%v %s %q", err, mediaType, data)
		}
	})

	t.Run("invalid base64", func(t *testing.T) {
		_, _, err := c.DecodeMediaSource(t.Context(), "data:image/png;base64,@@@", "", 100, 1)
		requireApp(t, err, http.StatusBadRequest, "BAD_REQUEST", "Invalid media source, must be a URL or base64 string")
	})

	t.Run("oversize base64", func(t *testing.T) {
		raw := base64.StdEncoding.EncodeToString([]byte("abcdef"))
		_, _, err := c.DecodeMediaSource(t.Context(), raw, "a.pdf", 4, 9)
		requireApp(t, err, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "File exceeds 9 MiB")
	})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/missing":
			http.NotFound(w, r)
		case "/big":
			writeString(t, w, "012345678")
		case "/audio":
			w.Header().Set("Content-Type", "audio/ogg; codecs=opus")
			writeString(t, w, "opus")
		case "/plain":
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			writeString(t, w, "hello")
		case "/png":
			w.Header().Set("Content-Type", "application/octet-stream")
			if _, err := w.Write(png); err != nil {
				t.Errorf("write: %v", err)
			}
		case "/pdf":
			w.Header().Set("Content-Type", "application/octet-stream")
			if _, err := w.Write(binary); err != nil {
				t.Errorf("write: %v", err)
			}
		case "/nomime":
			w.Header().Set("Content-Type", "application/octet-stream")
			if _, err := w.Write(binary); err != nil {
				t.Errorf("write: %v", err)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	t.Run("url 404", func(t *testing.T) {
		_, _, err := c.DecodeMediaSource(t.Context(), srv.URL+"/missing", "a.png", 1<<20, 1)
		requireApp(t, err, http.StatusBadRequest, "BAD_REQUEST", "Could not fetch file from URL")
	})

	t.Run("url oversize", func(t *testing.T) {
		_, _, err := c.DecodeMediaSource(t.Context(), srv.URL+"/big", "a.png", 8, 2)
		requireApp(t, err, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE", "File exceeds 2 MiB")
	})

	t.Run("header with parameters", func(t *testing.T) {
		data, mediaType, err := c.DecodeMediaSource(t.Context(), srv.URL+"/audio", "a.bin", 100, 1)
		if err != nil || mediaType != "audio/ogg; codecs=opus" || string(data) != "opus" {
			t.Fatalf("%v %s %q", err, mediaType, data)
		}
		_, mediaType, err = c.DecodeMediaSource(t.Context(), srv.URL+"/plain", "a.bin", 100, 1)
		if err != nil || mediaType != "text/plain" {
			t.Fatalf("%v %s", err, mediaType)
		}
	})

	t.Run("octet-stream sniff then extension", func(t *testing.T) {
		_, mediaType, err := c.DecodeMediaSource(t.Context(), srv.URL+"/png", "x.unknown", 100, 1)
		if err != nil || mediaType != "image/png" {
			t.Fatalf("sniff %v %s", err, mediaType)
		}
		_, mediaType, err = c.DecodeMediaSource(t.Context(), srv.URL+"/pdf", "report.pdf", 100, 1)
		if err != nil || mediaType != "application/pdf" {
			t.Fatalf("extension %v %s", err, mediaType)
		}
	})

	t.Run("no mime", func(t *testing.T) {
		_, _, err := c.DecodeMediaSource(t.Context(), srv.URL+"/nomime", "noext", 100, 1)
		requireApp(t, err, http.StatusBadRequest, "BAD_REQUEST", "Could not determine mimetype from the provided source")
	})
}

// WhatsApp shows a voice note only with the codec in its type, which the sniffing library does not give.
func TestMediaTypeOfOpus(t *testing.T) {
	t.Parallel()
	page := append([]byte("OggS\x00\x02"), make([]byte, 40)...)
	page[26] = 1
	vorbis := append([]byte(nil), page...)
	copy(vorbis[28:], "\x01vorbis")
	opus := append([]byte(nil), page...)
	copy(opus[28:], "OpusHead")
	for want, file := range map[string][]byte{"audio/ogg; codecs=opus": opus, "audio/ogg": vorbis} {
		if got, err := MediaType(file, "note.ogg"); err != nil || got != want {
			t.Errorf("%s %v, want %s", got, err, want)
		}
	}
	if got, err := MediaType(opus[:30], ""); err != nil || got == "audio/ogg; codecs=opus" {
		t.Error(got, err)
	}
}
