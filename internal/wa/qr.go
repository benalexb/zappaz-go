package wa

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"

	"github.com/skip2/go-qrcode"
)

// QRCodePNG renders a pairing code the way the TypeScript server did:
// high error correction, no library border, a 3-module white margin and 4 pixels per module.
// The result is standard base64 with no data: prefix.
func QRCodePNG(code string) (string, error) {
	q, err := qrcode.New(code, qrcode.Highest)
	if err != nil {
		return "", err
	}
	q.DisableBorder = true
	modules := q.Bitmap()
	n := len(modules)
	size := (n + 6) * 4
	img := image.NewPaletted(image.Rect(0, 0, size, size), color.Palette{color.White, color.Black})
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			if !modules[y][x] {
				continue
			}
			for dy := 0; dy < 4; dy++ {
				for dx := 0; dx < 4; dx++ {
					img.SetColorIndex((x+3)*4+dx, (y+3)*4+dy, 1)
				}
			}
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes()), nil
}
