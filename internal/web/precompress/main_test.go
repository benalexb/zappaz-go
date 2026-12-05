package main

import (
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func write(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func exists(t *testing.T, path string) bool {
	t.Helper()
	_, err := os.Stat(path)
	if err == nil {
		return true
	}
	if !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return false
}

func TestRun(t *testing.T) {
	dir := t.TempDir()
	text := []byte(strings.Repeat("export const answer = 42;\n", 100))
	noise := make([]byte, 4096)
	if _, err := rand.Read(noise); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "assets", "app.js"), text)
	write(t, filepath.Join(dir, "icons", "noise.png"), noise)
	write(t, filepath.Join(dir, ".gitkeep"), nil)

	n, err := run(dir)
	if err != nil || n != 1 {
		t.Fatalf("run = %d, %v; want 1, nil", n, err)
	}
	if exists(t, filepath.Join(dir, "assets", "app.js")) {
		t.Fatal("app.js was kept next to its .gz")
	}
	packed, err := os.ReadFile(filepath.Join(dir, "assets", "app.js.gz"))
	if err != nil {
		t.Fatal(err)
	}
	zr, err := gzip.NewReader(bytes.NewReader(packed))
	if err != nil {
		t.Fatal(err)
	}
	if zr.Name != "" || !zr.ModTime.Equal(time.Time{}) {
		t.Fatalf("header name %q, mtime %v; want both empty", zr.Name, zr.ModTime)
	}
	got, err := io.ReadAll(zr)
	if err != nil || !bytes.Equal(got, text) {
		t.Fatalf("gunzip = %d bytes, %v; want the original", len(got), err)
	}
	for _, keep := range []string{"icons/noise.png", ".gitkeep"} {
		if !exists(t, filepath.Join(dir, keep)) || exists(t, filepath.Join(dir, keep+".gz")) {
			t.Fatalf("%s should stay uncompressed", keep)
		}
	}

	again, err := compress(text)
	if err != nil || !bytes.Equal(again, packed) {
		t.Fatal("compress is not deterministic")
	}

	n, err = run(dir)
	if err != nil || n != 0 {
		t.Fatalf("second run = %d, %v; want 0, nil", n, err)
	}
}

func TestRunRejectsExistingGzip(t *testing.T) {
	dir := t.TempDir()
	text := []byte(strings.Repeat("a", 1000))
	write(t, filepath.Join(dir, "app.js"), text)
	write(t, filepath.Join(dir, "app.js.gz"), []byte("stale"))
	if _, err := run(dir); err == nil || !strings.Contains(err.Error(), "already exists") {
		t.Fatalf("err = %v", err)
	}
}

func TestRunMissingDir(t *testing.T) {
	if _, err := run(filepath.Join(t.TempDir(), "missing")); !os.IsNotExist(err) {
		t.Fatalf("err = %v", err)
	}
}

func TestWorthIt(t *testing.T) {
	for _, c := range []struct {
		raw, packed int
		want        bool
	}{
		{100, 95, true},
		{100, 96, false},
		{1000, 400, true},
		{0, 20, false},
		{10, 30, false},
	} {
		if got := worthIt(c.raw, c.packed); got != c.want {
			t.Errorf("worthIt(%d, %d) = %v", c.raw, c.packed, got)
		}
	}
}
