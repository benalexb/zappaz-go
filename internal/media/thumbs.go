package media

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"math"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/limits"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp"
)

const (
	maxThumbPixels = 40_000_000
	maxImageSide   = 65_535 // also the limit of a jpeg. Scaling needs memory for each pixel of a side
	maxThumbBase64 = 4096
	thumbMIME      = "image/jpeg"
)

// thumbEncodings is the order from generate-thumb.ts. The first result that
// fits in 4 KB of base64 wins, so the larger, sharper attempts come first.
var thumbEncodings = [...]struct {
	size    int
	quality int
}{
	{64, 50},
	{64, 30},
	{48, 30},
	{32, 20},
	{16, 15},
}

// Thumb is the stored-media preview.
type Thumb struct {
	Base64 string
	MIME   string // image/jpeg
	Width  int
	Height int
}

// GenerateThumb returns a JPEG preview whose base64 form fits in 4 KB.
// jpeg, png, gif and webp are accepted. DecodeConfig runs before Decode so a
// huge header never allocates the bitmap. The media semaphore is released on
// every path, including the pixel-limit rejection.
func GenerateThumb(b []byte) (Thumb, error) {
	release, ok := limits.TryMedia()
	if !ok {
		return Thumb{}, apperr.RateLimited("Resource capacity exceeded; retry later")
	}
	defer release()
	return encodeThumb(b)
}

func encodeThumb(b []byte) (Thumb, error) {
	img, orientation, err := decodeImage(b)
	if err != nil {
		return Thumb{}, err
	}
	img = orient(img, orientation)
	bounds := img.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	for _, enc := range thumbEncodings {
		dw, dh := fitInside(w, h, enc.size)
		dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
		draw.CatmullRom.Scale(dst, dst.Bounds(), img, bounds, draw.Src, nil)
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, dst, &jpeg.Options{Quality: enc.quality}); err != nil {
			return Thumb{}, fmt.Errorf("encode jpeg: %w", err)
		}
		encoded := base64.StdEncoding.EncodeToString(buf.Bytes())
		if len(encoded) <= maxThumbBase64 {
			return Thumb{Base64: encoded, MIME: thumbMIME, Width: dw, Height: dh}, nil
		}
	}
	// generate-thumb.ts throws this when every encoding is still over 4 KB of base64.
	return Thumb{}, errors.New("Generated thumbnail exceeds the 4 KB base64 limit") //nolint:staticcheck // ST1005: TypeScript error text.
}

// decodeImage reads a jpeg, png, gif or webp of up to 40 megapixels and 65,535 pixels a side, and the EXIF orientation of a jpeg.
func decodeImage(b []byte) (image.Image, int, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(b))
	if err != nil {
		return nil, 0, fmt.Errorf("decode image config: %w", err)
	}
	if cfg.Width < 1 || cfg.Height < 1 {
		return nil, 0, fmt.Errorf("decode image config: non-positive dimension %dx%d", cfg.Width, cfg.Height)
	}
	// Bun.Image reports maxPixels from the header, before it allocates RGBA.
	if cfg.Width > maxImageSide || cfg.Height > maxImageSide || cfg.Height > maxThumbPixels/cfg.Width {
		return nil, 0, errors.New("Image: input exceeds maxPixels limit") //nolint:staticcheck // ST1005: Bun Image error text.
	}
	img, _, err := image.Decode(bytes.NewReader(b))
	if err != nil {
		return nil, 0, fmt.Errorf("decode image: %w", err)
	}
	if img.Bounds().Empty() {
		return nil, 0, errors.New("decode image: empty bounds")
	}
	if format == "jpeg" {
		return img, exifOrientation(b), nil
	}
	return img, 1, nil
}

// fitInside matches Bun's resize fit "inside" and does not enlarge a smaller image.
func fitInside(w, h, size int) (int, int) {
	scale := min(float64(size)/float64(w), float64(size)/float64(h), 1.0)
	dw := max(1, int(math.Round(float64(w)*scale)))
	dh := max(1, int(math.Round(float64(h)*scale)))
	return dw, dh
}

// orient applies EXIF values 2–8. 5–8 swap the axes, so a single-axis flip cannot cover them.
// Any other value keeps the decoded grid, which is already orientation 1.
func orient(src image.Image, orientation int) image.Image {
	if orientation < 2 || orientation > 8 {
		return src
	}
	b := src.Bounds()
	w, h := b.Dx(), b.Dy()
	dw, dh := w, h
	if orientation >= 5 {
		dw, dh = h, w
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := 0; y < dh; y++ {
		for x := 0; x < dw; x++ {
			sx, sy := exifSource(orientation, x, y, w, h)
			dst.Set(x, y, src.At(b.Min.X+sx, b.Min.Y+sy))
		}
	}
	return dst
}

func exifSource(orientation, x, y, w, h int) (int, int) {
	switch orientation {
	case 2:
		return w - 1 - x, y
	case 3:
		return w - 1 - x, h - 1 - y
	case 4:
		return x, h - 1 - y
	case 5:
		return y, x
	case 6:
		return y, h - 1 - x
	case 7:
		return w - 1 - y, h - 1 - x
	case 8:
		return w - 1 - y, x
	default:
		return x, y
	}
}

// exifOrientation reads JPEG APP1 IFD0 tag 0x0112.
// Missing or unreadable orientation is 1 because the stored pixels are already upright.
func exifOrientation(b []byte) int {
	if len(b) < 2 || b[0] != 0xff || b[1] != 0xd8 {
		return 1
	}
	i := 2
	for i < len(b) {
		if b[i] != 0xff {
			return 1
		}
		i++
		for i < len(b) && b[i] == 0xff {
			i++
		}
		if i >= len(b) {
			return 1
		}
		marker := b[i]
		i++
		// FF 00 is a stuffed byte. RST markers carry no length.
		if marker == 0x00 || (marker >= 0xd0 && marker <= 0xd7) {
			continue
		}
		if marker == 0xd9 {
			return 1
		}
		if i+2 > len(b) {
			return 1
		}
		// The JPEG segment length includes these two bytes.
		n := int(b[i])<<8 | int(b[i+1])
		if n < 2 || i+n > len(b) {
			return 1
		}
		if marker == 0xe1 {
			if o := app1Orientation(b[i+2 : i+n]); o != 0 {
				return o
			}
		}
		// Entropy-coded data starts at SOS, so later FF bytes are not markers.
		if marker == 0xda {
			return 1
		}
		i += n
	}
	return 1
}

// app1Orientation returns 0 when the segment is not EXIF, so the scan can continue.
// A present EXIF segment returns 1–8, using 1 when the tag is missing or out of range.
func app1Orientation(payload []byte) int {
	if len(payload) < 6 || string(payload[:6]) != "Exif\x00\x00" {
		return 0
	}
	return tiffOrientation(payload[6:])
}

func tiffOrientation(tiff []byte) int {
	if len(tiff) < 8 {
		return 1
	}
	order := string(tiff[:2])
	if order != "II" && order != "MM" {
		return 1
	}
	le := order == "II"
	if u16(tiff[2:4], le) != 42 {
		return 1
	}
	off := int(u32(tiff[4:8], le))
	if off < 8 || off > len(tiff)-2 {
		return 1
	}
	n := int(u16(tiff[off:off+2], le))
	entries := off + 2
	if n > (len(tiff)-entries)/12 {
		return 1
	}
	for i := 0; i < n; i++ {
		e := entries + i*12
		if u16(tiff[e:e+2], le) != 0x0112 {
			continue
		}
		return orientationValue(tiff[e:e+12], le)
	}
	return 1
}

func orientationValue(entry []byte, le bool) int {
	if u32(entry[4:8], le) != 1 {
		return 1
	}
	var v uint32
	switch u16(entry[2:4], le) {
	case 3:
		v = uint32(u16(entry[8:10], le))
	case 4:
		v = u32(entry[8:12], le)
	default:
		return 1
	}
	if v < 1 || v > 8 {
		return 1
	}
	return int(v)
}

func u16(b []byte, le bool) uint16 {
	if le {
		return binary.LittleEndian.Uint16(b)
	}
	return binary.BigEndian.Uint16(b)
}

func u32(b []byte, le bool) uint32 {
	if le {
		return binary.LittleEndian.Uint32(b)
	}
	return binary.BigEndian.Uint32(b)
}
