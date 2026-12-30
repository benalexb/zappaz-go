package media

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"

	"github.com/benalexb/zappaz-go/internal/config"
)

type fsStorage struct {
	root string
}

// fsRemoveTries is more than enough: only maxStoring files can come in meanwhile.
const fsRemoveTries = 10

func newFS(cfg config.MediaStorage) (Storage, error) {
	if cfg.Path == "" {
		return nil, errors.New("media storage path is empty")
	}
	root, err := filepath.Abs(cfg.Path)
	if err != nil {
		return nil, fmt.Errorf("media storage path: %w", err)
	}
	return &fsStorage{root: root}, nil
}

func (s *fsStorage) Name() string { return "local" }

// Put streams into a temp file in the destination directory, then renames it over the key.
// Same-directory rename stays on one filesystem. A size mismatch removes the temp file and leaves the previous object.
// contentType is not stored: the media row owns it.
func (s *fsStorage) Put(ctx context.Context, key string, r io.Reader, size int64, _ string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	path, err := s.objectPath(key)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create media directory: %w", err)
	}
	// mkdir applies the process umask. chmod is what makes the directory private.
	if err := chmodTree(s.root, dir); err != nil {
		return fmt.Errorf("media directory mode: %w", err)
	}
	f, err := os.CreateTemp(dir, ".media-*")
	if err != nil {
		return fmt.Errorf("create media temp file: %w", err)
	}
	tmp := f.Name()
	committed := false
	defer func() {
		if committed {
			return
		}
		_ = f.Close()
		_ = os.Remove(tmp)
	}()
	if err := f.Chmod(0o600); err != nil {
		return fmt.Errorf("media temp mode: %w", err)
	}
	n, err := io.Copy(f, limitedBody(ctx, r, size))
	if err != nil {
		return fmt.Errorf("write media object: %w", err)
	}
	if size >= 0 && n != size {
		return fmt.Errorf("write media object: got %d bytes, want %d", n, size)
	}
	if err := f.Sync(); err != nil {
		return fmt.Errorf("sync media object: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("close media object: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("rename media object: %w", err)
	}
	committed = true
	return nil
}

func (s *fsStorage) Stat(ctx context.Context, key string) (ObjectInfo, error) {
	if err := ctx.Err(); err != nil {
		return ObjectInfo{}, err
	}
	path, err := s.objectPath(key)
	if err != nil {
		return ObjectInfo{}, err
	}
	info, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ObjectInfo{}, ErrNotExist
		}
		return ObjectInfo{}, fmt.Errorf("stat media object: %w", err)
	}
	if info.IsDir() {
		return ObjectInfo{}, ErrNotExist
	}
	return ObjectInfo{Key: key, Size: info.Size(), ModTime: info.ModTime()}, nil
}

func (s *fsStorage) Open(ctx context.Context, key string) (Object, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	path, err := s.objectPath(key)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(path) //nolint:gosec // G304: objectPath already rejected a key that escapes the storage root
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, ErrNotExist
		}
		return nil, fmt.Errorf("open media object: %w", err)
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("stat media object: %w", err)
	}
	if info.IsDir() {
		_ = f.Close()
		return nil, ErrNotExist
	}
	return f, nil
}

func (s *fsStorage) Delete(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	path, err := s.objectPath(key)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("delete media object: %w", err)
	}
	return nil
}

func (s *fsStorage) DeletePrefix(ctx context.Context, prefix string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := validPrefix(prefix); err != nil {
		return err
	}
	path, err := s.objectPath(prefix)
	if err != nil {
		return err
	}
	// A file that is being stored takes no lock, so it can come into a folder that is being removed.
	for range fsRemoveTries {
		if err = os.RemoveAll(path); !errors.Is(err, os.ErrExist) { // this includes "directory not empty"
			break
		}
	}
	if err != nil {
		return fmt.Errorf("delete media prefix: %w", err)
	}
	return nil
}

func (s *fsStorage) List(ctx context.Context, fn func(ObjectInfo) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	err := filepath.WalkDir(s.root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			return err
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if d == nil || !d.Type().IsRegular() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(s.root, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if !pathInside(s.root, path) {
			return errors.New("media key escapes storage root")
		}
		return fn(ObjectInfo{Key: rel, Size: info.Size(), ModTime: info.ModTime()})
	})
	if err != nil {
		return fmt.Errorf("list media objects: %w", err)
	}
	return nil
}

// objectPath rejects a cleaned path that is the root or sits outside it.
// Join drops earlier elements when a key is absolute, and Clean collapses "..".
func (s *fsStorage) objectPath(key string) (string, error) {
	cleaned := filepath.Clean(filepath.Join(s.root, filepath.FromSlash(key)))
	if !pathInside(s.root, cleaned) {
		return "", errors.New("media key escapes storage root")
	}
	return cleaned, nil
}

func pathInside(root, cleaned string) bool {
	if cleaned == root {
		return false
	}
	prefix := root
	if !strings.HasSuffix(prefix, string(os.PathSeparator)) {
		prefix += string(os.PathSeparator)
	}
	return strings.HasPrefix(cleaned, prefix)
}

func chmodTree(root, dir string) error {
	rel, err := filepath.Rel(root, dir)
	if err != nil {
		return err
	}
	if rel == "." {
		return nil
	}
	current := root
	for _, part := range strings.Split(rel, string(os.PathSeparator)) {
		if part == "" || part == "." {
			continue
		}
		current = filepath.Join(current, part)
		if err := os.Chmod(current, 0o700); err != nil { //nolint:gosec // G302: storage directories are 0700, files stay 0600
			return err
		}
	}
	return nil
}

// limitedBody stops one byte past size so a long reader cannot fill the disk.
// size < 0 means the length is unknown and the reader is copied until it ends.
func limitedBody(ctx context.Context, r io.Reader, size int64) io.Reader {
	body := io.Reader(&ctxReader{ctx: ctx, r: r})
	if size < 0 {
		return body
	}
	limit := size + 1
	if size == math.MaxInt64 {
		limit = size
	}
	return io.LimitReader(body, limit)
}

// ctxReader abandons the copy after the caller cancels. A blocked Read still waits for the reader.
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c *ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}

var (
	_ Storage = (*fsStorage)(nil)
	_ Object  = (*os.File)(nil)
)
