package media

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math/rand/v2"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/limits"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
)

func TestCanView(t *testing.T) {
	for _, tc := range []struct {
		kind, mime string
		want       bool
	}{
		{"image", "image/jpeg", true}, {"image", "", true}, {"sticker", "image/webp", true},
		{"document", "image/png", true}, {"document", "text/csv; charset=utf-8", true}, {"document", "TEXT/PLAIN", true},
		{"document", "application/json", true}, {"document", "application/pdf", true}, {"document", "image/heic", false}, {"document", "image/svg+xml", false}, {"document", "", false},
		{"image", "application/pdf", true}, {"video", "application/pdf", false}, {"video", "video/mp4", false}, {"audio", "audio/ogg", false}, {"video", "image/jpeg", false},
	} {
		mime := &tc.mime
		if tc.mime == "" {
			mime = nil
		}
		if got := CanView(tc.kind, mime); got != tc.want {
			t.Errorf("%s %s: %v", tc.kind, tc.mime, got)
		}
	}
}

func TestViewImage(t *testing.T) {
	small, err := viewImage(pngBytes(t))
	if err != nil || small.Width != 80 || small.Height != 40 {
		t.Fatal(err, small.Width, small.Height)
	}
	if r, g, b := pixel(t, small.Image, 40, 20); r < 190 || g > 60 || b > 60 {
		t.Fatal(r, g, b)
	}

	// Noise is the hardest to compress, so the image has to get smaller until it fits.
	noise := image.NewRGBA(image.Rect(0, 0, 3000, 1500))
	random := rand.New(rand.NewPCG(1, 2))
	for i := range noise.Pix {
		noise.Pix[i] = byte(random.IntN(256))
	}
	large, err := viewImage(encodePNG(t, noise))
	if err != nil || len(large.Image) > maxViewBytes || base64.StdEncoding.EncodedLen(len(large.Image)) >= 150_000 {
		t.Fatal(err, len(large.Image))
	}
	if large.Width != 2*large.Height || large.Width < 256 || large.Width > 1568 {
		t.Fatal(large.Width, large.Height)
	}

	// A transparent sticker gets a white background.
	clear, err := viewImage(encodePNG(t, image.NewNRGBA(image.Rect(0, 0, 32, 32))))
	if err != nil {
		t.Fatal(err)
	}
	if r, g, b := pixel(t, clear.Image, 16, 16); r < 250 || g < 250 || b < 250 {
		t.Fatal(r, g, b)
	}
}

// A phone stores a photo as the sensor saw it, and how to turn it.
func TestViewImageOrientation(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 80, 40))
	for y := range 40 {
		for x := range 80 {
			shade := color.RGBA{A: 255}
			if x < 40 {
				shade = color.RGBA{R: 255, G: 255, B: 255, A: 255}
			}
			img.SetRGBA(x, y, shade)
		}
	}
	var body bytes.Buffer
	if err := jpeg.Encode(&body, img, nil); err != nil {
		t.Fatal(err)
	}
	exif := []byte("\xff\xe1\x00\x22Exif\x00\x00II\x2a\x00\x08\x00\x00\x00\x01\x00\x12\x01\x03\x00\x01\x00\x00\x00\x06\x00\x00\x00\x00\x00\x00\x00")
	turned := append(append([]byte{0xff, 0xd8}, exif...), body.Bytes()[2:]...)
	view, err := viewImage(turned)
	if err != nil || view.Width != 40 || view.Height != 80 {
		t.Fatal(err, view.Width, view.Height)
	}
	if top, _, _ := pixel(t, view.Image, 20, 10); top < 200 {
		t.Fatal("the left side must be at the top", top)
	}
	if bottom, _, _ := pixel(t, view.Image, 20, 70); bottom > 50 {
		t.Fatal(bottom)
	}
	if bytes.Contains(view.Image, []byte("Exif")) {
		t.Fatal("the metadata of the photo is in the answer")
	}
}

func TestViewImageRefused(t *testing.T) {
	for name, body := range map[string][]byte{
		"text": []byte("not an image"), "empty": nil, "bomb": pngHeader(50_000, 50_000), "thin": pngHeader(65_536, 1), "tall": pngHeader(1, 40_000_000),
		"cut": pngBytes(t)[:60],
	} {
		_, err := viewImage(body)
		if !errors.Is(err, ErrNotViewable) {
			t.Errorf("%s: %v", name, err)
		}
		if limit := strings.Contains(fmt.Sprint(err), "maxPixels limit"); limit != slices.Contains([]string{"bomb", "thin", "tall"}, name) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestViewText(t *testing.T) {
	for _, tc := range []struct{ name, body, want string }{
		{"utf-8", "nome;ação\r\nZé;1\t2", "nome;ação\r\nZé;1\t2"},
		{"a byte order mark", "\ufeffola", "ola"},
		{"windows-1252", "a\xe7\xe3o \x80 5", "ação € 5"},
		{"empty", "", ""},
		{"exactly the limit", strings.Repeat("a", maxViewText), strings.Repeat("a", maxViewText)},
	} {
		if view, err := viewText([]byte(tc.body)); err != nil || view.Text != tc.want || view.Truncated {
			t.Errorf("%s: %v %.40q %v", tc.name, err, view.Text, view.Truncated)
		}
	}
	for _, letter := range []string{"ab", "é", "€", "👍"} {
		for shift := range 4 {
			body := strings.Repeat("x", shift) + strings.Repeat(letter, maxViewText)
			view, err := viewText([]byte(body[:maxViewText+1]))
			if err != nil || !view.Truncated || len(view.Text) > maxViewText || len(view.Text) < maxViewText-3 || !strings.HasPrefix(body, view.Text) || strings.ContainsRune(view.Text, '\ufffd') {
				t.Errorf("%s %d: %v %d %v", letter, shift, err, len(view.Text), view.Truncated)
			}
		}
	}
	for _, body := range []string{"PK\x03\x04", "a\x00b"} {
		if _, err := viewText([]byte(body)); !errors.Is(err, ErrNotViewable) {
			t.Errorf("%q: %v", body, err)
		}
	}
}

func TestView(t *testing.T) {
	row := insertMedia(t, "image", nil, strPtr("local"), strPtr("k1"))
	store := newMemStore("local")
	store.objs = map[string][]byte{"k1": pngBytes(t)}
	svc := row.service(store, 1<<20, nil)
	open := func(kind string) (View, error) {
		return svc.View(t.Context(), row.sessionID, row.conversationID, row.mediaID, kind)
	}
	view, err := open("image")
	if err != nil || view.Width != 80 || view.Text != "" {
		t.Fatal(err, view.Width)
	}
	for _, args := range [][3]string{{"other", row.conversationID, row.mediaID}, {row.sessionID, "other", row.mediaID}, {row.sessionID, row.conversationID, "other"}} {
		_, err := svc.View(t.Context(), args[0], args[1], args[2], "image")
		mustApp(t, err, http.StatusNotFound, apperr.CodeNotFound, "Media not found")
	}

	for name, body := range map[string][]byte{"too large": pngHeader(5_000, 5_000), "not an image": []byte("%PDF"), "no pixels": pngHeader(4_000, 6_000)} {
		store.objs["k1"] = body
		if _, err := open("image"); !errors.Is(err, ErrNotViewable) || strings.Contains(err.Error(), "5000 by 5000 pixels") != (name == "too large") {
			t.Errorf("%s: %v", name, err)
		}
	}
	store.objs["k1"] = pngBytes(t)

	release, ok := limits.AcquireView(t.Context())
	if !ok {
		t.Fatal("no slot")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	_, err = svc.View(ctx, row.sessionID, row.conversationID, row.mediaID, "image")
	cancel()
	release()
	mustApp(t, err, http.StatusTooManyRequests, apperr.CodeRateLimited, "Resource capacity exceeded; retry later")

	if _, err := row.pool.Exec(t.Context(), `UPDATE wa_message_media SET kind = 'document', mime_type = 'text/plain' WHERE id = $1`, row.mediaID); err != nil {
		t.Fatal(err)
	}
	if _, err := open("document"); !errors.Is(err, ErrNotViewable) {
		t.Fatal("a png that says it is a text", err)
	}
	store.objs["k1"] = []byte(strings.Repeat("olá ", 50_000))
	if view, err := open("document"); err != nil || !view.Truncated || !strings.HasPrefix(view.Text, "olá olá") || view.Image != nil {
		t.Fatal(err, view.Truncated)
	}

	// Nothing is stored, and WhatsApp no longer has the file.
	if _, err := row.pool.Exec(t.Context(), `UPDATE wa_message_media SET storage = NULL, key = NULL WHERE id = $1`, row.mediaID); err != nil {
		t.Fatal(err)
	}
	_, err = open("document")
	mustApp(t, err, http.StatusConflict, apperr.CodeSessionNotConnected, "Session is disconnected")
	row.openSession(t)
	svc.Download = func(context.Context, string, *normalize.Envelope, int64) (Payload, error) {
		return Payload{}, errors.New("410")
	}
	_, err = open("document")
	mustApp(t, err, http.StatusNotFound, apperr.CodeMediaUnavailable, "Media is no longer available")
}

func encodePNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func pixel(t *testing.T, body []byte, x, y int) (r, g, b uint8) {
	t.Helper()
	img, err := jpeg.Decode(bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	c := color.RGBAModel.Convert(img.At(x, y)).(color.RGBA)
	return c.R, c.G, c.B
}

// The only slot for viewing must not stay taken by a file that arrives slowly or for an agent that has left.
func TestViewReadEnds(t *testing.T) {
	for _, tc := range []struct {
		name, kind, mime string
		stall            int
	}{
		{"PDF", "document", "application/pdf", 0},
		{"image", "image", "image/png", 0},
		{"image that does not start", "image", "image/png", 1},
	} {
		row := insertMedia(t, tc.kind, strPtr("thumb"), strPtr("s3"), strPtr("k1"))
		if _, err := row.pool.Exec(t.Context(), `UPDATE wa_message_media SET mime_type = $2 WHERE id = $1`, row.mediaID, tc.mime); err != nil {
			t.Fatal(err)
		}
		// A real image at the start, because the size is read before the rest.
		s3 := &slowS3{body: append(pngBytes(t), make([]byte, 1<<20)...), parts: 100, pause: 100 * time.Millisecond, stall: tc.stall}
		svc := row.service(newS3Server(t, s3, false), 8<<20, nil)
		view := func(ctx context.Context) {
			t.Helper()
			start := time.Now()
			_, err := svc.View(ctx, row.sessionID, row.conversationID, row.mediaID, tc.kind)
			if took := time.Since(start); err == nil || took > 5*time.Second {
				t.Fatal(tc.name, took, err)
			}
			if errors.Is(err, ErrNotViewable) {
				t.Fatal("nothing is wrong with the file", err)
			}
			if ctx.Err() != nil {
				// MCP and HTTP log an error for anything that is not an apperr below 500.
				mustApp(t, err, http.StatusRequestTimeout, apperr.CodeRequestTimeout, "The request ended before the file was ready")
			}
			release, ok := limits.AcquireView(t.Context())
			if !ok {
				t.Fatal(tc.name, "the slot is still taken")
			}
			release()
		}
		t.Run(tc.name+", the agent leaves", func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			time.AfterFunc(300*time.Millisecond, cancel)
			view(ctx)
		})
		t.Run(tc.name+", too slow", func(t *testing.T) {
			old := viewReadTimeout
			viewReadTimeout = 300 * time.Millisecond
			defer func() { viewReadTimeout = old }()
			view(t.Context())
		})
	}
}
