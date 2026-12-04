package wa

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const (
	profileSide      = 640
	profileQuality   = 50
	maxProfilePixels = 40_000_000
)

// profileJPEG centre-crops like sharp's default cover fit, then encodes 640×640 JPEG at quality 50.
// Baileys generateProfilePicture uses the same resize. Inputs over 40 million pixels are rejected
// before decode so a huge header never allocates a bitmap.
func profileJPEG(src []byte) ([]byte, error) {
	cfg, _, err := image.DecodeConfig(bytes.NewReader(src))
	if err != nil {
		return nil, fmt.Errorf("decode profile image: %w", err)
	}
	if cfg.Width < 1 || cfg.Height < 1 {
		return nil, errors.New("decode profile image: non-positive dimension")
	}
	if cfg.Width > maxProfilePixels || cfg.Height > maxProfilePixels/cfg.Width {
		return nil, apperr.BadRequest("Invalid image")
	}
	img, _, err := image.Decode(bytes.NewReader(src))
	if err != nil {
		return nil, fmt.Errorf("decode profile image: %w", err)
	}
	dst := image.NewRGBA(image.Rect(0, 0, profileSide, profileSide))
	draw.CatmullRom.Scale(dst, dst.Bounds(), img, coverSquare(img.Bounds()), draw.Src, nil)
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: profileQuality}); err != nil {
		return nil, fmt.Errorf("encode profile image: %w", err)
	}
	return buf.Bytes(), nil
}

// coverSquare is the centre square sharp extracts before a cover resize.
func coverSquare(b image.Rectangle) image.Rectangle {
	w, h := b.Dx(), b.Dy()
	side := w
	if h < side {
		side = h
	}
	x := b.Min.X + (w-side)/2
	y := b.Min.Y + (h-side)/2
	return image.Rect(x, y, x+side, y+side)
}
