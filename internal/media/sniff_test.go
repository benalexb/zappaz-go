package media

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestSniff(t *testing.T) {
	jpeg := []byte{0xFF, 0xD8, 0xFF}
	if got := Sniff(jpeg); got != "image/jpeg" {
		t.Fatalf("jpeg %q", got)
	}
	png := []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}
	if got := Sniff(png); got != "image/png" {
		t.Fatalf("png %q", got)
	}
	if got := Sniff([]byte("hello world\n")); got != "text/plain" {
		t.Fatalf("text %q", got)
	}
	if got := Sniff(nil); got != octetStream {
		t.Fatalf("nil %q", got)
	}
	if got := Sniff([]byte{}); got != octetStream {
		t.Fatalf("empty %q", got)
	}
	// A binary byte just past the window must not change the type.
	capped := append(bytes.Repeat([]byte("a"), sniffLimit), 0)
	if got := Sniff(capped); got != "text/plain" {
		t.Fatalf("capped %q", got)
	}
}

func TestSniffFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.jpg")
	if err := os.WriteFile(path, []byte{0xFF, 0xD8, 0xFF}, 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if got := SniffFile(f); got != "image/jpeg" {
		t.Fatalf("SniffFile() = %q", got)
	}

	emptyPath := filepath.Join(dir, "empty")
	if err := os.WriteFile(emptyPath, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	empty, err := os.Open(emptyPath)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = empty.Close() }()
	if got := SniffFile(empty); got != octetStream {
		t.Fatalf("empty SniffFile() = %q", got)
	}
}

func TestExtensionFor(t *testing.T) {
	if got := ExtensionFor("image/png"); got != "png" {
		t.Fatalf("png %q", got)
	}
	if got := ExtensionFor("image/png; charset=binary"); got != "png" {
		t.Fatalf("params %q", got)
	}
	if got := ExtensionFor("application/x-no-such-type"); got != "bin" {
		t.Fatalf("unknown %q", got)
	}
	if got := ExtensionFor(octetStream); got != "bin" {
		t.Fatalf("octet %q", got)
	}
	if got := ExtensionFor(""); got != "bin" {
		t.Fatalf("empty %q", got)
	}
}
