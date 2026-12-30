package media

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"io"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/limits"
	"golang.org/x/image/draw"
	"golang.org/x/text/encoding/charmap"
)

// ViewMIME is the type of the image in a View.
const ViewMIME = "image/jpeg"

// ErrNotViewable means that the content of a file cannot be shown, for example because it does not match its type.
var ErrNotViewable = errors.New("media: the content cannot be shown")

const (
	// maxViewBytes keeps an image below 150,000 characters in base64, where claude.ai cuts a tool result.
	maxViewBytes = 96_000
	maxViewText  = 80_000 // bytes of a text file
	// maxViewPixels is above the photos of a phone. The worst JPEG of this size needs about 500 MB while it is decoded.
	maxViewPixels = 24_000_000
)

// viewEncodings goes from sharp to small. The first one that fits in maxViewBytes wins. Models shrink a longer side
// than 1568 pixels themselves.
var viewEncodings = [...]struct{ size, quality int }{
	{1568, 80}, {1568, 60}, {1280, 60}, {1024, 60}, {1024, 40}, {768, 40}, {512, 40}, {256, 40},
}

// View is what a person sees when they open a file: an image, or the start of a text or of the text of a PDF.
type View struct {
	Image         []byte // ViewMIME
	Width, Height int
	Text          string
	Truncated     bool // the text goes on
	PDF           bool
	Pages         int // of a PDF; 0 when it is not known
}

// CanView reports whether View can show a file of this kind and type, before anything is downloaded.
func CanView(kind string, mimeType *string) bool {
	return viewsImage(kind, mimeType) || viewsText(kind, mimeType) || viewsPDF(kind, mimeType)
}

func viewsImage(kind string, mimeType *string) bool {
	if kind != "document" {
		return kind == "image" || kind == "sticker"
	}
	switch viewType(mimeType) {
	case "image/jpeg", "image/png", "image/gif", "image/webp":
		return true
	}
	return false
}

func viewsText(kind string, mimeType *string) bool {
	mime := viewType(mimeType)
	return kind == "document" && (strings.HasPrefix(mime, "text/") || mime == "application/json" || mime == "application/xml")
}

// viewReadTimeout is for the whole file, because the only slot for viewing is taken while a file is read.
var viewReadTimeout = 60 * time.Second

func viewType(mimeType *string) string {
	if mimeType == nil {
		return ""
	}
	return mediaTypeOf(*mimeType)
}

// View downloads a file, unless it is stored, and returns its content in a size that fits in an answer.
// An image is encoded again, which also removes its metadata, such as the place where it was taken.
func (m *Service) View(ctx context.Context, sessionID, conversationID, mediaID, kind string) (_ View, err error) {
	defer func() {
		var answer *apperr.Error
		if err != nil && ctx.Err() != nil && !errors.As(err, &answer) {
			err = callerLeft(ctx)
		}
	}()
	file, err := m.Retrieve(ctx, sessionID, conversationID, mediaID, true)
	if err != nil {
		return View{}, err
	}
	defer file.Release()
	// Not a deadline: viewPDF takes that error for a PDF that its tools cannot finish.
	readCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	defer time.AfterFunc(viewReadTimeout, cancel).Stop()
	object, err := file.Open(readCtx)
	if err != nil {
		return View{}, fmt.Errorf("view media: %w", err)
	}
	defer func() { _ = object.Close() }()
	if viewsText(kind, file.MimeType) {
		head, err := io.ReadAll(io.LimitReader(object, maxViewText+1))
		if err != nil {
			return View{}, fmt.Errorf("view media: %w", err)
		}
		return viewText(head)
	}
	if viewsPDF(kind, file.MimeType) {
		return viewPDF(ctx, object)
	}
	release, ok := limits.AcquireView(ctx)
	if !ok {
		return View{}, apperr.RateLimited("Resource capacity exceeded; retry later")
	}
	defer release()
	// Only the header, because a file can be large and something else than an image.
	source := &sourceReader{r: object}
	cfg, _, err := image.DecodeConfig(source)
	if source.err != nil && !errors.Is(source.err, io.EOF) {
		return View{}, fmt.Errorf("view media: %w", source.err)
	}
	if err != nil {
		return View{}, fmt.Errorf("%w: %w", ErrNotViewable, err)
	}
	if cfg.Width < 1 || cfg.Height > maxViewPixels/cfg.Width {
		return View{}, fmt.Errorf("%w: %d by %d pixels", ErrNotViewable, cfg.Width, cfg.Height)
	}
	if _, err := object.Seek(0, io.SeekStart); err != nil {
		return View{}, fmt.Errorf("view media: %w", err)
	}
	body, err := readLimited(object, m.MaxBytes)
	if errors.Is(err, errStoredTooLarge) {
		return View{}, tooLarge(m.MaxBytes)
	}
	if err != nil {
		return View{}, fmt.Errorf("view media: %w", err)
	}
	return viewImage(body)
}

func viewImage(body []byte) (View, error) {
	img, orientation, err := decodeImage(body)
	if err != nil {
		return View{}, fmt.Errorf("%w: %w", ErrNotViewable, err)
	}
	size := 0
	for _, enc := range viewEncodings {
		if enc.size != size {
			size = enc.size
			w, h := fitInside(img.Bounds().Dx(), img.Bounds().Dy(), size)
			small := image.NewRGBA(image.Rect(0, 0, w, h))
			// JPEG has no transparency, and a sticker on black is hard to see.
			draw.Draw(small, small.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
			draw.CatmullRom.Scale(small, small.Bounds(), img, img.Bounds(), draw.Over, nil)
			img = small // the next size is not larger, and starts faster from this one
		}
		var out bytes.Buffer
		upright := orient(img, orientation)
		if err := jpeg.Encode(&out, upright, &jpeg.Options{Quality: enc.quality}); err != nil {
			return View{}, fmt.Errorf("view media: %w", err)
		}
		if out.Len() <= maxViewBytes {
			return View{Image: out.Bytes(), Width: upright.Bounds().Dx(), Height: upright.Bounds().Dy()}, nil
		}
	}
	return View{}, ErrNotViewable
}

// viewText accepts UTF-8 and Windows-1252, in which many programs still export tables.
func viewText(head []byte) (View, error) {
	truncated := len(head) > maxViewText
	if truncated {
		head = head[:maxViewText]
		for cut := 1; cut < utf8.UTFMax && cut < len(head); cut++ {
			if last := head[len(head)-cut:]; utf8.RuneStart(last[0]) {
				if !utf8.FullRune(last) {
					head = head[:len(head)-cut]
				}
				break
			}
		}
	}
	if bytes.ContainsFunc(head, func(r rune) bool { return r < ' ' && !strings.ContainsRune("\t\n\r\f", r) }) {
		return View{}, ErrNotViewable
	}
	if !utf8.Valid(head) {
		decoded, err := charmap.Windows1252.NewDecoder().Bytes(head)
		if err != nil {
			return View{}, fmt.Errorf("%w: %w", ErrNotViewable, err)
		}
		head = decoded
	}
	return View{Text: strings.TrimPrefix(string(head), "\ufeff"), Truncated: truncated}, nil
}
