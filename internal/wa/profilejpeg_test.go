package wa

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"testing"

	"github.com/benalexb/zappaz-go/internal/apperr"
)

func TestProfileJPEG(t *testing.T) {
	out, err := profileJPEG(widePNG(t))
	if err != nil {
		t.Fatal(err)
	}
	img, format, err := image.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatal(err)
	}
	if format != "jpeg" || img.Bounds().Dx() != profileSide || img.Bounds().Dy() != profileSide {
		t.Fatalf("format %s bounds %v", format, img.Bounds())
	}
	for _, pt := range []image.Point{{64, 320}, {320, 320}, {576, 320}} {
		if !greenish(img.At(pt.X, pt.Y)) {
			t.Fatalf("pixel %v is %v, wide image was not centre-cropped", pt, img.At(pt.X, pt.Y))
		}
	}

	for _, src := range [][]byte{nil, {}, []byte("not an image"), {0xff, 0xd8, 0xff, 0x00}} {
		if _, err := profileJPEG(src); err == nil {
			t.Fatal("garbage accepted")
		}
	}

	_, err = profileJPEG(pngHeader(50000, 50000))
	if !isCode(err, http.StatusBadRequest, apperr.CodeBadRequest, "Invalid image") {
		t.Fatal(err)
	}
}

func widePNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 300, 100))
	for y := range 100 {
		for x := range 300 {
			c := color.NRGBA{R: 255, A: 255}
			if x >= 100 && x < 200 {
				c = color.NRGBA{G: 255, A: 255}
			}
			if x >= 200 {
				c = color.NRGBA{B: 255, A: 255}
			}
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func greenish(c color.Color) bool {
	r, g, b, _ := c.RGBA()
	return g > 40000 && g > r+8000 && g > b+8000
}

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
