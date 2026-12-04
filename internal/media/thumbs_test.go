package media

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"image/png"
	"net/http"
	"testing"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/limits"
)

func TestGenerateThumb(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 800, 600))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.RGBA{R: 200, G: 30, B: 40, A: 255}), image.Point{}, draw.Src)
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	thumb, err := GenerateThumb(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if thumb.MIME != "image/jpeg" {
		t.Fatalf("mime %q", thumb.MIME)
	}
	if len(thumb.Base64) == 0 || len(thumb.Base64) > 4096 {
		t.Fatalf("base64 length %d", len(thumb.Base64))
	}
	if thumb.Width < 1 || thumb.Height < 1 || thumb.Width > 64 || thumb.Height > 64 || thumb.Width <= thumb.Height {
		t.Fatalf("dimensions %dx%d", thumb.Width, thumb.Height)
	}
	cfg, format := decodeThumbConfig(t, thumb)
	if format != "jpeg" || cfg.Width != thumb.Width || cfg.Height != thumb.Height {
		t.Fatalf("jpeg %s %dx%d", format, cfg.Width, cfg.Height)
	}
}

func TestGenerateThumbPixels(t *testing.T) {
	hdr := pngHeader(10_000, 4_001)
	cfg, format, err := image.DecodeConfig(bytes.NewReader(hdr))
	if err != nil || format != "png" || int64(cfg.Width)*int64(cfg.Height) <= 40_000_000 {
		t.Fatalf("header %s %v %v", format, cfg, err)
	}
	_, err = GenerateThumb(hdr)
	if err == nil || err.Error() != "Image: input exceeds maxPixels limit" {
		t.Fatalf("got %v", err)
	}
	var releases []func()
	t.Cleanup(func() {
		for _, release := range releases {
			release()
		}
	})
	for range 4 {
		release, ok := limits.TryMedia()
		if !ok {
			t.Fatal("pixel rejection leaked a media slot")
		}
		releases = append(releases, release)
	}
}

func TestGenerateThumbSemaphore(t *testing.T) {
	// Fills the process-wide media semaphore. Must stay sequential with the other media tests.
	releases := fillMedia(t)
	if len(releases) < 4 {
		t.Fatalf("filled %d", len(releases))
	}
	_, err := GenerateThumb([]byte("not an image"))
	var app *apperr.Error
	if !errors.As(err, &app) {
		t.Fatalf("got %v", err)
	}
	if app.Status != http.StatusTooManyRequests || app.Code != apperr.CodeRateLimited || app.Message != "Resource capacity exceeded; retry later" {
		t.Fatalf("status %d code %s message %q", app.Status, app.Code, app.Message)
	}
}

func TestEXIFOrientation(t *testing.T) {
	raw := halfJPEG(t)
	if got := exifOrientation(raw); got != 1 {
		t.Fatalf("missing orientation %d", got)
	}
	if got := exifOrientation(patchEXIF(raw, 0, false)); got != 1 {
		t.Fatalf("orientation 0 -> %d", got)
	}
	if got := exifOrientation(patchEXIF(raw, 9, false)); got != 1 {
		t.Fatalf("orientation 9 -> %d", got)
	}
	for n := 1; n <= 8; n++ {
		if got := exifOrientation(patchEXIF(raw, n, false)); got != n {
			t.Fatalf("le %d -> %d", n, got)
		}
		if got := exifOrientation(patchEXIF(raw, n, true)); got != n {
			t.Fatalf("be %d -> %d", n, got)
		}
	}

	plain := mustThumb(t, raw)
	if plain.Width != 32 || plain.Height != 16 {
		t.Fatalf("unoriented %dx%d", plain.Width, plain.Height)
	}
	assertPixel(t, plain, 4, 4, "red")
	assertPixel(t, plain, 28, 4, "blue")

	flipped := mustThumb(t, patchEXIF(raw, 2, false))
	if flipped.Width != 32 || flipped.Height != 16 {
		t.Fatalf("flip %dx%d", flipped.Width, flipped.Height)
	}
	assertPixel(t, flipped, 4, 4, "blue")
	assertPixel(t, flipped, 28, 4, "red")

	turned := mustThumb(t, patchEXIF(raw, 6, false))
	if turned.Width != 16 || turned.Height != 32 {
		t.Fatalf("rotate %dx%d", turned.Width, turned.Height)
	}
	assertPixel(t, turned, 8, 4, "red")
	assertPixel(t, turned, 8, 28, "blue")
}

func mustThumb(t *testing.T, raw []byte) Thumb {
	t.Helper()
	thumb, err := GenerateThumb(raw)
	if err != nil {
		t.Fatal(err)
	}
	if thumb.MIME != "image/jpeg" || len(thumb.Base64) == 0 || len(thumb.Base64) > 4096 {
		t.Fatalf("thumb mime %q base64 %d", thumb.MIME, len(thumb.Base64))
	}
	return thumb
}

func assertPixel(t *testing.T, thumb Thumb, x, y int, want string) {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(thumb.Base64)
	if err != nil {
		t.Fatal(err)
	}
	img, err := jpeg.Decode(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	pt := image.Point{X: x, Y: y}.Add(img.Bounds().Min)
	if !pt.In(img.Bounds()) {
		t.Fatalf("pixel %d,%d outside %v", x, y, img.Bounds())
	}
	r, g, b, _ := img.At(pt.X, pt.Y).RGBA()
	got := "other"
	if r > 0x8000 && r > g && r > b {
		got = "red"
	}
	if b > 0x8000 && b > r && b > g {
		got = "blue"
	}
	if got != want {
		t.Fatalf("pixel %d,%d r=%d g=%d b=%d want %s", x, y, r, g, b, want)
	}
}

func decodeThumbConfig(t *testing.T, thumb Thumb) (image.Config, string) {
	t.Helper()
	raw, err := base64.StdEncoding.DecodeString(thumb.Base64)
	if err != nil {
		t.Fatal(err)
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	return cfg, format
}

func halfJPEG(t *testing.T) []byte {
	t.Helper()
	const w, h = 32, 16
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := color.RGBA{R: 255, A: 255}
			if x >= w/2 {
				c = color.RGBA{B: 255, A: 255}
			}
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 100}); err != nil {
		t.Fatal(err)
	}
	if buf.Len() < 2 || buf.Bytes()[0] != 0xff || buf.Bytes()[1] != 0xd8 {
		t.Fatal("fixture is not a jpeg")
	}
	return buf.Bytes()
}

func patchEXIF(jpeg []byte, orientation int, bigEndian bool) []byte {
	app1 := exifAPP1(orientation, bigEndian)
	out := make([]byte, 0, len(jpeg)+len(app1))
	out = append(out, jpeg[:2]...)
	out = append(out, app1...)
	out = append(out, jpeg[2:]...)
	return out
}

func exifAPP1(orientation int, bigEndian bool) []byte {
	val := byte(orientation)
	tiff := []byte{
		'I', 'I',
		0x2a, 0x00,
		0x08, 0x00, 0x00, 0x00,
		0x01, 0x00,
		0x12, 0x01,
		0x03, 0x00,
		0x01, 0x00, 0x00, 0x00,
		val, 0x00, 0x00, 0x00,
		0x00, 0x00, 0x00, 0x00,
	}
	if bigEndian {
		tiff = []byte{
			'M', 'M',
			0x00, 0x2a,
			0x00, 0x00, 0x00, 0x08,
			0x00, 0x01,
			0x01, 0x12,
			0x00, 0x03,
			0x00, 0x00, 0x00, 0x01,
			0x00, val, 0x00, 0x00,
			0x00, 0x00, 0x00, 0x00,
		}
	}
	payload := append([]byte("Exif\x00\x00"), tiff...)
	seg := make([]byte, 4+len(payload))
	seg[0], seg[1] = 0xff, 0xe1
	binary.BigEndian.PutUint16(seg[2:4], uint16(len(payload)+2))
	copy(seg[4:], payload)
	return seg
}

// pngHeader is a signature plus one IHDR. DecodeConfig stops there, so the
// pixel guard is reached without an IDAT bitmap.
func pngHeader(width, height uint32) []byte {
	buf := make([]byte, 33)
	copy(buf, "\x89PNG\r\n\x1a\n")
	binary.BigEndian.PutUint32(buf[8:12], 13)
	copy(buf[12:16], "IHDR")
	binary.BigEndian.PutUint32(buf[16:20], width)
	binary.BigEndian.PutUint32(buf[20:24], height)
	buf[24] = 8
	buf[25] = 2
	binary.BigEndian.PutUint32(buf[29:33], crc32.ChecksumIEEE(buf[12:29]))
	return buf
}
