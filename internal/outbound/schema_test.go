package outbound

import (
	"strings"
	"testing"
)

func TestOutboundURL(t *testing.T) {
	t.Parallel()
	if err := OutboundURL("https://example.com/a"); err != nil {
		t.Fatal(err)
	}
	base := "https://example.com/"
	exact := base + strings.Repeat("a", 2048-len(base))
	if jsutilLen(exact) != 2048 {
		t.Fatalf("fixture length %d", jsutilLen(exact))
	}
	if err := OutboundURL(exact); err != nil {
		t.Fatal(err)
	}
	if err := OutboundURL(exact + "a"); err == nil || err.Error() != "Too big: expected string to have <=2048 characters" {
		t.Fatal(err)
	}
	// 😀 is 4 bytes and 2 UTF-16 units, so the byte length is over 2048 while the JS length is not.
	emojiURL := "https://example.com/" + strings.Repeat("a", 2026) + "😀"
	if len(emojiURL) <= 2048 || jsutilLen(emojiURL) != 2048 {
		t.Fatalf("fixture bytes %d utf16 %d", len(emojiURL), jsutilLen(emojiURL))
	}
	if err := OutboundURL(emojiURL); err != nil {
		t.Fatal(err)
	}
	if err := OutboundURL("ftp://example.com/"); err == nil || err.Error() != "Outbound destination is not permitted" {
		t.Fatal(err)
	}
	if err := OutboundURL("http://127.0.0.1/"); err == nil || err.Error() != "Outbound destination is not permitted" {
		t.Fatal(err)
	}
	if err := OutboundURL("not a url"); err == nil || err.Error() != "Invalid URL" {
		t.Fatal(err)
	}
}

func TestMediaSource(t *testing.T) {
	t.Parallel()
	if err := MediaSource("data:image/svg+xml;base64,YQ==", 1000, 1); err != nil {
		t.Fatal(err)
	}
	if err := MediaSource("YQ==", 1000, 1); err != nil {
		t.Fatal(err)
	}
	if err := MediaSource("YWJj", 1000, 3); err != nil {
		t.Fatal(err)
	}
	if err := MediaSource("YWI=", 1000, 1); err == nil || err.Error() != msgMediaSource {
		t.Fatal(err)
	}
	oversize := strings.Repeat("A", 2052)
	if err := MediaSource(oversize, 100000, 10); err == nil || err.Error() != msgMediaSource {
		t.Fatal(err)
	}
	if err := MediaSource(oversize, 100000, 10000); err != nil {
		t.Fatal(err)
	}
	if err := MediaSource("https://example.com/a.png", 100000, 1); err != nil {
		t.Fatal(err)
	}
	if err := MediaSource("http://127.0.0.1/a", 100000, 1); err == nil || err.Error() != msgMediaSource {
		t.Fatal(err)
	}
	if err := MediaSource("", 10, 10); err == nil || err.Error() != "Too small: expected string to have >=1 characters" {
		t.Fatal(err)
	}
	if err := MediaSource(strings.Repeat("b", 1026), 1, 10); err == nil || err.Error() != "Too big: expected string to have <=1025 characters" {
		t.Fatal(err)
	}
}

func jsutilLen(s string) int {
	n := 0
	for _, r := range s {
		n++
		if r > 0xFFFF {
			n++
		}
	}
	return n
}
