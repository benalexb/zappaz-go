package media

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/benalexb/zappaz-go/internal/logging"
)

func TestStorageKey(t *testing.T) {
	t.Parallel()
	key, err := StorageKey("Az09_-", "b", "c")
	if err != nil || key != "Az09_-/b/c" {
		t.Fatal(key, err)
	}

	key, err = StorageKey("a.b", "c/d", ".")
	if err != nil || key != "!YS5i/!Yy9k/!Lg" {
		t.Fatal(key, err)
	}
	if strings.Contains(key, ".") {
		t.Fatal(key)
	}

	key, err = StorageKey("/", "ü", "ok")
	if err != nil || key != "!Lw/!w7w/ok" {
		t.Fatal(key, err)
	}
	if strings.Contains(key, "/") && strings.Count(key, "/") != 2 {
		t.Fatal(key)
	}

	key, err = StorageKey("sess", "conv", "你好")
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(key, "/")
	if len(parts) != 3 || parts[0] != "sess" || parts[1] != "conv" || !strings.HasPrefix(parts[2], "!") {
		t.Fatal(key)
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[2][1:])
	if err != nil || string(raw) != "你好" || strings.Contains(key, "你") {
		t.Fatal(key, err)
	}

	long := strings.Repeat("a", 1024)
	key, err = StorageKey(long, "b", "c")
	if err != nil || key != long+"/b/c" {
		t.Fatal(err, len(key))
	}
	too := strings.Repeat("b", 1025)
	empties := [][3]string{{"", "b", "c"}, {"a", "", "c"}, {"a", "b", ""}, {too, "b", "c"}, {"a", too, "c"}, {"a", "b", too}}
	for _, part := range empties {
		_, err := StorageKey(part[0], part[1], part[2])
		if err == nil || err.Error() != "Invalid media identity" {
			t.Fatal(part, err)
		}
	}
}

func TestSessionPrefix(t *testing.T) {
	t.Parallel()
	got, err := SessionPrefix("abc")
	if err != nil || got != "abc/" {
		t.Fatal(got, err)
	}
	got, err = SessionPrefix("a.b")
	if err != nil || got != "!YS5i/" {
		t.Fatal(got, err)
	}
	conv, err := ConversationPrefix("a.b", "c/d")
	if err != nil || conv != "!YS5i/!Yy9k/" {
		t.Fatal(conv, err)
	}
	key, err := StorageKey("a.b", "c/d", "msg")
	if err != nil || key != "!YS5i/!Yy9k/msg" {
		t.Fatal(key, err)
	}
	if !strings.HasPrefix(key, got) || !strings.HasPrefix(key, conv) {
		t.Fatal(got, conv, key)
	}
	if _, err := SessionPrefix(""); err == nil || err.Error() != "Invalid media identity" {
		t.Fatal(err)
	}
	if _, err := SessionPrefix(strings.Repeat("a", 1025)); err == nil || err.Error() != "Invalid media identity" {
		t.Fatal(err)
	}
}

func TestStorageNew(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for _, driver := range []string{"", "fs", "local"} {
		store, err := New(config.MediaStorage{Enabled: false, Path: dir}, driver)
		if err != nil || store == nil || store.Name() != "local" {
			t.Fatalf("%q: %v %v", driver, store, err)
		}
	}
	if _, err := New(config.MediaStorage{Path: dir}, "memory"); err == nil {
		t.Fatal("unknown driver")
	}
	if _, err := New(config.MediaStorage{}, "fs"); err == nil {
		t.Fatal("empty path")
	}
}

func TestStorageActiveDisabled(t *testing.T) {
	t.Parallel()
	if Active(config.MediaStorage{Path: t.TempDir()}) != nil {
		t.Fatal("disabled")
	}
}

func TestStorageActiveOnce(t *testing.T) {
	dir := t.TempDir()
	cfg := config.MediaStorage{Enabled: true, Driver: "fs", Path: dir}
	first := Active(cfg)
	if first == nil || first.Name() != "local" {
		t.Fatal(first)
	}
	if err := first.Put(t.Context(), "a/b/c", strings.NewReader("z"), 1, "text/plain"); err != nil {
		t.Fatal(err)
	}
	second := Active(config.MediaStorage{Enabled: true, Driver: "s3", Bucket: "other", Region: "eu-west-1"})
	if second != first {
		t.Fatal("rebuilt")
	}
	if Active(config.MediaStorage{Enabled: false, Path: dir}) != nil {
		t.Fatal("disabled")
	}
}

func TestStorageActiveLogsFailure(t *testing.T) {
	buf := logging.Capture(t)
	cfg := config.MediaStorage{Enabled: true, Driver: "s3", SecretAccessKey: "super-secret-value"}
	if openActive(cfg) != nil {
		t.Fatal("built")
	}
	text := buf.String()
	if !strings.Contains(text, "s3 endpoint and region are empty") || strings.Contains(text, "super-secret-value") {
		t.Fatal(text)
	}
}

func TestFSDriver(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	store, err := New(config.MediaStorage{Path: dir}, "fs")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := store.Put(ctx, "a/b/c", strings.NewReader("z"), 1, "text/plain"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}

	ctx = t.Context()
	if err := store.Put(ctx, "a/b/c", strings.NewReader("alpha"), 5, "text/plain"); err != nil {
		t.Fatal(err)
	}
	if err := store.Put(ctx, "a/d/e", strings.NewReader("beta"), 4, "image/png"); err != nil {
		t.Fatal(err)
	}
	if err := store.Put(ctx, "x/y/z", strings.NewReader("v1"), 2, "text/plain"); err != nil {
		t.Fatal(err)
	}
	if err := store.Put(ctx, "empty/file/x", strings.NewReader(""), 0, "application/octet-stream"); err != nil {
		t.Fatal(err)
	}

	info, err := store.Stat(ctx, "a/b/c")
	if err != nil || info.Key != "a/b/c" || info.Size != 5 || info.ModTime.IsZero() {
		t.Fatal(info, err)
	}
	empty, err := store.Stat(ctx, "empty/file/x")
	if err != nil || empty.Size != 0 {
		t.Fatal(empty, err)
	}

	obj, err := store.Open(ctx, "a/b/c")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := obj.(*os.File); !ok {
		t.Fatalf("%T", obj)
	}
	chunk := make([]byte, 5)
	n, err := obj.ReadAt(chunk, 0)
	if n != 5 || string(chunk) != "alpha" || (err != nil && !errors.Is(err, io.EOF)) {
		t.Fatal(n, string(chunk), err)
	}
	if _, err := obj.Seek(0, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(obj)
	_ = obj.Close()
	if err != nil || string(body) != "alpha" {
		t.Fatal(string(body), err)
	}

	fileInfo, err := os.Stat(filepath.Join(dir, "a", "b", "c"))
	if err != nil || fileInfo.Mode().Perm() != 0o600 {
		t.Fatal(fileInfo.Mode().Perm(), err)
	}
	for _, sub := range []string{filepath.Join(dir, "a"), filepath.Join(dir, "a", "b")} {
		dirInfo, err := os.Stat(sub)
		if err != nil || dirInfo.Mode().Perm() != 0o700 {
			t.Fatal(sub, dirInfo.Mode().Perm(), err)
		}
	}

	if err := store.Put(ctx, "x/y/z", strings.NewReader("v2"), 5, "text/plain"); err == nil {
		t.Fatal("short write")
	}
	if got := readObject(t, store, "x/y/z"); got != "v1" {
		t.Fatal(got)
	}
	if err := store.Put(ctx, "x/y/z", strings.NewReader("way-too-long"), 2, "text/plain"); err == nil {
		t.Fatal("long write")
	}
	if got := readObject(t, store, "x/y/z"); got != "v1" {
		t.Fatal(got)
	}
	if err := store.Put(ctx, "x/y/z", boomReader{}, 2, "text/plain"); err == nil {
		t.Fatal("reader")
	}
	if got := readObject(t, store, "x/y/z"); got != "v1" {
		t.Fatal(got)
	}
	if err := store.Put(ctx, "x/y/z", strings.NewReader("v2"), 2, "text/plain"); err != nil {
		t.Fatal(err)
	}
	if got := readObject(t, store, "x/y/z"); got != "v2" {
		t.Fatal(got)
	}
	if temps := countTempFiles(t, dir); temps != 0 {
		t.Fatal(temps)
	}

	got := listKeys(t, store)
	want := map[string]int64{"a/b/c": 5, "a/d/e": 4, "x/y/z": 2, "empty/file/x": 0}
	if len(got) != len(want) {
		t.Fatal(got)
	}
	for key, size := range want {
		if got[key] != size {
			t.Fatal(key, got[key])
		}
	}
	if err := store.List(ctx, func(ObjectInfo) error { return errors.New("stop") }); err == nil || !strings.Contains(err.Error(), "stop") {
		t.Fatal(err)
	}

	if err := os.Mkdir(filepath.Join(dir, "emptydir"), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, ok := listKeys(t, store)["emptydir"]; ok {
		t.Fatal("directory listed")
	}

	if err := store.DeletePrefix(ctx, "missing/prefix/"); err != nil {
		t.Fatal(err)
	}
	if err := store.DeletePrefix(ctx, "a"); err == nil {
		t.Fatal("prefix slash")
	}
	if err := store.DeletePrefix(ctx, "a/"); err != nil {
		t.Fatal(err)
	}
	got = listKeys(t, store)
	if len(got) != 2 || got["x/y/z"] != 2 || got["empty/file/x"] != 0 {
		t.Fatal(got)
	}
	if _, err := os.Stat(filepath.Join(dir, "a")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}

	if err := store.Delete(ctx, "x/y/z"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Stat(ctx, "x/y/z"); !errors.Is(err, ErrNotExist) {
		t.Fatal(err)
	}
	if _, err := store.Open(ctx, "x/y/z"); !errors.Is(err, ErrNotExist) {
		t.Fatal(err)
	}
	if err := store.Delete(ctx, "x/y/z"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Stat(ctx, "no/such/file"); !errors.Is(err, ErrNotExist) {
		t.Fatal(err)
	}
	if _, err := store.Open(ctx, "no/such/file"); !errors.Is(err, ErrNotExist) {
		t.Fatal(err)
	}
	if err := store.Delete(ctx, "no/such/file"); err != nil {
		t.Fatal(err)
	}
}

func TestFSRejectsEscape(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	store, err := New(config.MediaStorage{Path: dir}, "local")
	if err != nil {
		t.Fatal(err)
	}
	name := "zappaz-escape-probe"
	outside := filepath.Join(filepath.Dir(dir), name)
	t.Cleanup(func() { _ = os.Remove(outside) })
	// Join keeps a leading slash inside the root on this Go. ".." still climbs out, and that is what we reject.
	for _, key := range []string{"../" + name, ".", "a/..", "foo/../../" + name} {
		if err := store.Put(t.Context(), key, strings.NewReader("x"), 1, "text/plain"); err == nil {
			t.Fatal(key)
		}
	}
	if err := store.Put(t.Context(), "/"+name, strings.NewReader("x"), 1, "text/plain"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(outside); !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}

func TestFSMissingRoot(t *testing.T) {
	t.Parallel()
	store, err := New(config.MediaStorage{Path: filepath.Join(t.TempDir(), "missing")}, "fs")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.List(t.Context(), func(ObjectInfo) error {
		t.Fatal("listed")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

type boomReader struct{}

func (boomReader) Read([]byte) (int, error) { return 0, errors.New("boom") }

func readObject(t *testing.T, store Storage, key string) string {
	t.Helper()
	obj, err := store.Open(t.Context(), key)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = obj.Close() }()
	body, err := io.ReadAll(obj)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func listKeys(t *testing.T, store Storage) map[string]int64 {
	t.Helper()
	got := map[string]int64{}
	err := store.List(t.Context(), func(info ObjectInfo) error {
		if _, ok := got[info.Key]; ok {
			t.Fatal("dup", info.Key)
		}
		if info.ModTime.IsZero() {
			t.Fatal("modtime", info.Key)
		}
		got[info.Key] = info.Size
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func countTempFiles(t *testing.T, root string) int {
	t.Helper()
	n := 0
	err := filepath.WalkDir(root, func(_ string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if strings.Contains(d.Name(), ".media-") {
			n++
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

// Storing a file takes no lock, so a file can come into the folder of a session that is being removed.
func TestFSDeletePrefixWhileStoring(t *testing.T) {
	t.Parallel()
	store, err := newFS(config.MediaStorage{Path: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	put := func(key string) error {
		return store.Put(t.Context(), key, strings.NewReader("x"), 1, "text/plain")
	}
	for range 10 {
		for i := range 300 {
			if err := put(fmt.Sprintf("s/c%d/m", i)); err != nil {
				t.Fatal(err)
			}
		}
		var wg sync.WaitGroup
		for i := range maxStoring {
			wg.Go(func() {
				time.Sleep(time.Duration(i) * 500 * time.Microsecond)
				_ = put(fmt.Sprintf("s/new%d/m", i)) // fails when its folder goes at the wrong moment
			})
		}
		err := store.DeletePrefix(t.Context(), "s/")
		wg.Wait()
		if err != nil {
			t.Fatal(err)
		}
	}
}
