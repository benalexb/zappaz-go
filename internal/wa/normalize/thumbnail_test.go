package normalize

import (
	"bytes"
	"image"
	"image/jpeg"
	"strings"
	"testing"

	"github.com/benalexb/zappaz-go/internal/limits"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"google.golang.org/protobuf/proto"
)

func TestExtractChatThumbnail(t *testing.T) {
	valid := jpegBytes(t, 2, 3)
	got := ExtractChatThumbnail(valid)
	if got == nil || got.MimeType != "image/jpeg" || got.Width != 2 || got.Height != 3 || got.Base64 == "" {
		t.Fatalf("thumbnail %+v", got)
	}
	if ExtractChatThumbnail(nil) != nil || ExtractChatThumbnail(valid[:len(valid)/2]) != nil {
		t.Fatal("empty or truncated jpeg accepted")
	}
	if ExtractChatThumbnail(bytes.Repeat([]byte{0xff}, maxThumbnailBytes+1)) != nil {
		t.Fatal("oversized jpeg accepted")
	}
	png := []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a}
	if ExtractChatThumbnail(png) != nil {
		t.Fatal("png accepted")
	}
	header := jpegConfig(4096, 4097)
	cfg, format, err := image.DecodeConfig(bytes.NewReader(header))
	if err != nil || format != "jpeg" || cfg.Width != 4096 || cfg.Height != 4097 {
		t.Fatalf("crafted header %v %s %v", cfg, format, err)
	}
	if ExtractChatThumbnail(header) != nil {
		t.Fatal("pixel limit accepted")
	}
	var held []func()
	for i := 0; i < 4; i++ {
		release, ok := limits.TryMedia()
		if !ok {
			t.Fatal("semaphore")
		}
		held = append(held, release)
	}
	if ExtractChatThumbnail(valid) != nil {
		t.Fatal("thumbnail decoded while the semaphore was full")
	}
	for _, release := range held {
		release()
	}
	if ExtractChatThumbnail(valid) == nil {
		t.Fatal("thumbnail missing after the semaphore was released")
	}
}

func TestExtractMessageThumbnailSkipsSticker(t *testing.T) {
	raw := jpegBytes(t, 1, 1)
	if ExtractMessageThumbnail(&waE2E.Message{StickerMessage: &waE2E.StickerMessage{PngThumbnail: raw}}) != nil {
		t.Fatal("sticker thumbnail")
	}
	got := ExtractMessageThumbnail(&waE2E.Message{ImageMessage: &waE2E.ImageMessage{JPEGThumbnail: raw}})
	if got == nil || got.Width != 1 {
		t.Fatal(got)
	}
}

func TestExtractLinkPreview(t *testing.T) {
	preview := ExtractLinkPreview(&waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
		Text:        proto.String("see HTTP://Example.COM/a"),
		MatchedText: proto.String(" HTTP://Example.COM/a "),
		Title:       proto.String("  " + strings.Repeat("á", 600)),
		Description: proto.String("  hello  "),
	}})
	if preview == nil || preview.URL != "http://example.com/a" || preview.Description == nil || *preview.Description != "hello" {
		t.Fatalf("preview %+v", preview)
	}
	if preview.Title == nil || len([]rune(*preview.Title)) != 512 {
		t.Fatalf("title %v", preview.Title)
	}
	if ExtractLinkPreview(&waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
		Text: proto.String("see https://example.com"), MatchedText: proto.String("https://other.example"),
	}}) != nil {
		t.Fatal("unmatched preview")
	}
	if ExtractLinkPreview(&waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
		Text: proto.String("http://user:secret@example.com"), MatchedText: proto.String("http://user:secret@example.com"), Title: proto.String("x"),
	}}) != nil {
		t.Fatal("userinfo preview")
	}
	if ExtractLinkPreview(&waE2E.Message{ExtendedTextMessage: &waE2E.ExtendedTextMessage{
		Text: proto.String("https://example.com"), MatchedText: proto.String("https://example.com"),
	}}) != nil {
		t.Fatal("empty preview")
	}
}

func TestNormalizeWithThumbnails(t *testing.T) {
	raw := jpegBytes(t, 1, 1)
	env := groupEnv(&waE2E.Message{ImageMessage: &waE2E.ImageMessage{
		Mimetype: proto.String("image/jpeg"), JPEGThumbnail: raw,
	}}, nil)
	plain, err := Normalize("s", env, "")
	if err != nil || plain.Media == nil || plain.Media.Thumbnail != nil {
		t.Fatal(err, plain)
	}
	got, err := NormalizeWithThumbnails("s", env, "")
	if err != nil || got.Media == nil || got.Media.Thumbnail == nil || got.Media.Thumbnail.Width != 1 {
		t.Fatal(err, got)
	}
}

func jpegBytes(t *testing.T, width, height int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, width, height)), &jpeg.Options{Quality: 80}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func jpegConfig(width, height int) []byte {
	// JFIF lets DecodeConfig stop at SOF, so the pixel cap is reached before a full decode.
	return []byte{
		0xff, 0xd8,
		0xff, 0xe0, 0x00, 0x07, 'J', 'F', 'I', 'F', 0x00,
		0xff, 0xc0, 0x00, 0x0b, 0x08,
		byte(height >> 8), byte(height),
		byte(width >> 8), byte(width),
		0x01, 0x01, 0x11, 0x00,
	}
}
