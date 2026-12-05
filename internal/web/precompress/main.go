// Command precompress replaces each file of the Vite build with a gzipped
// copy when that saves at least 5%. The binary embeds the result, and
// internal/web serves it by Accept-Encoding; that keeps it under the 40 MB
// target of §1.3.
//
// Usage: go run ./internal/web/precompress internal/web/dist
package main

import (
	"bytes"
	"compress/gzip"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"strings"
)

func main() {
	if len(os.Args) != 2 {
		slog.Error("usage: precompress DIR")
		os.Exit(2)
	}
	n, err := run(os.Args[1])
	if err != nil {
		slog.Error("precompress failed", "dir", os.Args[1], "err", err)
		os.Exit(1)
	}
	slog.Info("precompress done", "dir", os.Args[1], "gzipped", n)
}

// run gzips every eligible file under dir and returns how many it replaced.
// Files already ending in .gz are skipped, so a second run changes nothing.
// os.Root keeps every read and write inside dir, even through a symlink.
func run(dir string) (int, error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return 0, err
	}
	defer func() { _ = root.Close() }()
	n := 0
	err = fs.WalkDir(root.FS(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.Type().IsRegular() || strings.HasSuffix(p, ".gz") {
			return nil
		}
		if _, err := root.Lstat(p + ".gz"); err == nil {
			return fmt.Errorf("%s.gz already exists next to %s", p, p)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		raw, err := root.ReadFile(p)
		if err != nil {
			return err
		}
		packed, err := compress(raw)
		if err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
		if !worthIt(len(raw), len(packed)) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if err := root.WriteFile(p+".gz", packed, info.Mode().Perm()); err != nil {
			return err
		}
		if err := root.Remove(p); err != nil {
			return err
		}
		n++
		return nil
	})
	return n, err
}

// compress uses level 9 and leaves the header's name and mtime empty, so the
// same input always gives the same bytes and builds stay reproducible.
func compress(raw []byte) ([]byte, error) {
	var buf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		return nil, err
	}
	if _, err := zw.Write(raw); err != nil {
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// worthIt keeps the gzipped copy only when it is at most 95% of the original:
// a smaller saving is not worth decoding for clients that do not send gzip.
func worthIt(raw, packed int) bool {
	return packed*100 <= raw*95
}
