package media

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"time"

	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/benalexb/zappaz-go/internal/logging"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

func TestS3Endpoint(t *testing.T) {
	t.Parallel()
	if _, err := New(config.MediaStorage{Bucket: "media"}, "s3"); err == nil {
		t.Fatal("empty endpoint and region")
	}
	if _, err := New(config.MediaStorage{Bucket: "media", Region: "eu-west-1"}, "s3"); err != nil {
		t.Fatal(err)
	}
	aws, err := New(config.MediaStorage{
		Bucket: "media", Region: "eu-west-1", AccessKeyID: "access", SecretAccessKey: "secret",
	}, "s3")
	if err != nil {
		t.Fatal(err)
	}
	u := aws.(*s3Storage).client.EndpointURL()
	if u.Scheme != "https" || u.Host != "s3.eu-west-1.amazonaws.com" || aws.Name() != "s3" {
		t.Fatal(u, aws.Name())
	}

	local, err := New(config.MediaStorage{
		Bucket: "media", Region: "auto", Endpoint: "http://127.0.0.1:9000",
		AccessKeyID: "access", SecretAccessKey: "secret", ForcePathStyle: true,
	}, "s3")
	if err != nil {
		t.Fatal(err)
	}
	u = local.(*s3Storage).client.EndpointURL()
	if u.Scheme != "http" || u.Host != "127.0.0.1:9000" {
		t.Fatal(u)
	}
	if err := local.DeletePrefix(t.Context(), "abc"); err == nil {
		t.Fatal("prefix slash")
	}

	secure, err := New(config.MediaStorage{
		Bucket: "media", Region: "auto", Endpoint: "https://s3.example.com:8443",
		AccessKeyID: "access", SecretAccessKey: "secret",
	}, "s3")
	if err != nil {
		t.Fatal(err)
	}
	u = secure.(*s3Storage).client.EndpointURL()
	if u.Scheme != "https" || u.Host != "s3.example.com:8443" {
		t.Fatal(u)
	}
	if _, err := New(config.MediaStorage{
		Bucket: "media", Endpoint: "http://", Region: "auto",
		AccessKeyID: "access", SecretAccessKey: "secret",
	}, "s3"); err == nil {
		t.Fatal("host")
	}
	if _, err := New(config.MediaStorage{Region: "eu-west-1"}, "s3"); err == nil {
		t.Fatal("bucket")
	}
}

func TestS3PathStyleACL(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var hits []s3Hit
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		body, err := objectBytes(r, raw)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		mu.Lock()
		hits = append(hits, s3Hit{path: r.URL.Path, acl: r.Header.Get("x-amz-acl"), ctype: r.Header.Get("Content-Type"), body: string(body)})
		mu.Unlock()
		w.Header().Set("ETag", `"abc"`)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	withACL := newS3At(t, srv.URL, true)
	if err := withACL.Put(t.Context(), "sess/conv/msg", strings.NewReader("hi"), 2, "text/plain"); err != nil {
		t.Fatal(err)
	}
	without := newS3At(t, srv.URL, false)
	if err := without.Put(t.Context(), "sess/conv/msg", strings.NewReader("yo"), 2, "text/plain"); err != nil {
		t.Fatal(err)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(hits) != 2 {
		t.Fatal(hits)
	}
	if !strings.Contains(hits[0].path, "/media-bucket/") || hits[0].acl != "private" || hits[0].ctype != "text/plain" || hits[0].body != "hi" {
		t.Fatal(hits[0])
	}
	if !strings.Contains(hits[1].path, "/media-bucket/") || hits[1].acl != "" || hits[1].body != "yo" {
		t.Fatal(hits[1])
	}
}

func TestS3RoundTrip(t *testing.T) {
	t.Parallel()
	fake := newFakeS3("media-bucket")
	store := newS3Server(t, fake, true)
	ctx := t.Context()
	if err := store.Put(ctx, "a/b/c", strings.NewReader("alpha"), 5, "text/plain"); err != nil {
		t.Fatal(err)
	}
	if err := store.Put(ctx, "a/d/e", strings.NewReader("beta"), 4, "text/plain"); err != nil {
		t.Fatal(err)
	}
	if err := store.Put(ctx, "z/y/x", strings.NewReader("gamma"), 5, "text/plain"); err != nil {
		t.Fatal(err)
	}
	info, err := store.Stat(ctx, "a/b/c")
	if err != nil || info.Key != "a/b/c" || info.Size != 5 || info.ModTime.IsZero() {
		t.Fatal(info, err)
	}
	if got := readObject(t, store, "a/b/c"); got != "alpha" {
		t.Fatal(got)
	}
	got := listKeys(t, store)
	if got["a/b/c"] != 5 || got["a/d/e"] != 4 || got["z/y/x"] != 5 || len(got) != 3 {
		t.Fatal(got)
	}
	if err := store.Delete(ctx, "a/b/c"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Stat(ctx, "a/b/c"); !errors.Is(err, ErrNotExist) {
		t.Fatal(err)
	}
	if _, err := store.Open(ctx, "a/b/c"); !errors.Is(err, ErrNotExist) {
		t.Fatal(err)
	}
	if err := store.Delete(ctx, "a/b/c"); err != nil {
		t.Fatal(err)
	}
	if err := store.DeletePrefix(ctx, "a/"); err != nil {
		t.Fatal(err)
	}
	got = listKeys(t, store)
	if len(got) != 1 || got["z/y/x"] != 5 {
		t.Fatal(got)
	}
	if err := store.List(ctx, func(ObjectInfo) error { return errors.New("stop") }); err == nil || !strings.Contains(err.Error(), "stop") {
		t.Fatal(err)
	}
	for _, hit := range fake.puts() {
		if !strings.Contains(hit.path, "/media-bucket/") || hit.acl != "private" {
			t.Fatal(hit)
		}
	}
}

func TestS3Missing(t *testing.T) {
	t.Parallel()
	store := newS3Server(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}), false)
	if _, err := store.Stat(t.Context(), "a/b/c"); !errors.Is(err, ErrNotExist) {
		t.Fatal(err)
	}
	if _, err := store.Open(t.Context(), "a/b/c"); !errors.Is(err, ErrNotExist) {
		t.Fatal(err)
	}
	if err := store.Delete(t.Context(), "a/b/c"); err != nil {
		t.Fatal(err)
	}
}

func TestS3StatForbidden(t *testing.T) {
	t.Parallel()
	store := newS3Server(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
	}), false)
	_, err := store.Stat(t.Context(), "a/b/c")
	if err == nil || errors.Is(err, ErrNotExist) {
		t.Fatal(err)
	}
}

// slowS3 sends an object in parts, with a pause before each one. It never sends the part number stall, counted from 1.
// The connection of the first drops requests ends instead of sending the part number dropAt.
type slowS3 struct {
	body   []byte
	parts  int
	pause  time.Duration
	stall  int
	drops  int32
	dropAt int
	gets   atomic.Int32
	asked  atomic.Value // the last Range
	other  atomic.Bool  // somebody replaced the object
}

func (s *slowS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	etag := `"abc"`
	if s.other.Load() {
		etag = `"other"`
	}
	w.Header().Set("ETag", etag)
	w.Header().Set("Last-Modified", time.Now().UTC().Format(http.TimeFormat))
	get := int32(0)
	if r.Method == http.MethodGet {
		get = s.gets.Add(1)
		s.asked.Store(r.Header.Get("Range"))
	}
	if match := r.Header.Get("If-Match"); match != "" && match != etag {
		w.WriteHeader(http.StatusPreconditionFailed)
		return
	}
	body, status := s.body, http.StatusOK
	if spec := r.Header.Get("Range"); spec != "" {
		start, length, _, ok := byteSpan(spec, int64(len(body)))
		if !ok {
			w.WriteHeader(http.StatusRequestedRangeNotSatisfiable)
			return
		}
		body, status = body[start:start+length], http.StatusPartialContent
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(status)
	if r.Method == http.MethodHead {
		return
	}
	_ = http.NewResponseController(w).Flush()
	size := (len(body) + s.parts - 1) / s.parts
	for i := 1; len(body) > 0; i++ {
		if i == s.dropAt && get <= s.drops {
			panic(http.ErrAbortHandler)
		}
		wait := time.After(s.pause)
		if i == s.stall {
			wait = nil
		}
		select {
		case <-wait:
		case <-r.Context().Done():
			return
		}
		part := body[:min(size, len(body))]
		if _, err := w.Write(part); err != nil {
			return
		}
		_ = http.NewResponseController(w).Flush()
		body = body[len(part):]
	}
}

func (s *slowS3) open(t *testing.T, timeout time.Duration) Object {
	t.Helper()
	store := newS3Server(t, s, false)
	store.(*s3Storage).timeout = timeout
	obj, err := store.Open(t.Context(), "a/b/c")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = obj.Close() })
	return obj
}

// slowClient waits before it takes the first bytes.
type slowClient struct {
	*httptest.ResponseRecorder
	wait time.Duration
}

func (c *slowClient) Write(p []byte) (int, error) {
	time.Sleep(c.wait)
	c.wait = 0
	return c.ResponseRecorder.Write(p)
}

// A download takes as long as it needs, also with a slow storage or a slow client, and with one request to S3.
func TestS3ServeLongerThanTimeout(t *testing.T) {
	t.Parallel()
	const timeout = time.Second
	body := make([]byte, 1<<20)
	for i := range body {
		body[i] = byte(i / 1000)
	}
	for _, tc := range []struct {
		name   string
		header string
		asked  string
		want   []byte
		parts  int
		client time.Duration
	}{
		{"slow storage", "", "", body, 12, 0},
		{"slow storage, range", "bytes=1000-", "bytes=1000-1048575", body[1000:], 12, 0},
		{"slow client", "", "", body, 1, timeout + 500*time.Millisecond},
		{"small range", "bytes=5000-5009", "bytes=5000-5009", body[5000:5010], 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s3 := &slowS3{body: body, parts: tc.parts, pause: 100 * time.Millisecond}
			obj := s3.open(t, timeout)
			req := httptest.NewRequest(http.MethodGet, "/", nil)
			if tc.header != "" {
				req.Header.Set("Range", tc.header)
			}
			rec := &slowClient{ResponseRecorder: httptest.NewRecorder(), wait: tc.client}
			start := time.Now()
			ServeMedia(rec, req, obj, int64(len(body)), "video/mp4", "clip.mp4")
			if !bytes.Equal(rec.Body.Bytes(), tc.want) {
				t.Fatalf("got %d bytes, want %d", rec.Body.Len(), len(tc.want))
			}
			if took := time.Since(start); (tc.parts > 1 || tc.client > 0) && took < timeout {
				t.Fatal("the download was too fast to test the limit", took)
			}
			if n := s3.gets.Load(); n != 1 {
				t.Fatal("requests", n)
			}
			// S3 charges for what it sends, so it must not send the rest of the file for a small range.
			if asked := s3.asked.Load(); asked != tc.asked {
				t.Fatal("range", asked)
			}
		})
	}
}

// A connection that drops costs one more request, which goes on at the same place.
func TestS3ServeAfterDrops(t *testing.T) {
	body := make([]byte, 1<<20)
	for i := range body {
		body[i] = byte(i / 1000)
	}
	for _, tc := range []struct {
		name   string
		drops  int32
		dropAt int
		change bool
		want   int // bytes
		gets   int32
	}{
		// Each request gets one part of four, so the parts become smaller.
		{"many drops", 5, 2, false, len(body), 6},
		{"no answer twice", 2, 1, false, len(body), 3},
		{"no answer", 100, 1, false, 0, s3ReadTries},
		{"another version", 1, 2, true, len(body) / 4, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			logs := logging.Capture(t)
			s3 := &slowS3{body: body, parts: 4, drops: tc.drops, dropAt: tc.dropAt}
			obj := s3.open(t, 20*time.Second)
			rec := httptest.NewRecorder()
			var w http.ResponseWriter = rec
			if tc.change {
				w = &eventClient{ResponseRecorder: rec, event: func() { s3.other.Store(true) }}
			}
			ServeMedia(w, httptest.NewRequest(http.MethodGet, "/", nil), obj, int64(len(body)), "video/mp4", "clip.mp4")
			if !bytes.Equal(rec.Body.Bytes(), body[:tc.want]) {
				t.Fatalf("got %d bytes, want %d", rec.Body.Len(), tc.want)
			}
			if n := s3.gets.Load(); n != tc.gets {
				t.Fatal("requests", n)
			}
			// The status is 200 in any case, so the log has to tell.
			if logged := strings.Contains(logs.String(), "Media response was cut short"); logged != (tc.want < len(body)) {
				t.Fatal(logs.String())
			}
		})
	}
}

// minio-go repeats a request without an answer by itself. Repeating that again would only make the client wait longer.
func TestS3NoAnswer(t *testing.T) {
	t.Parallel()
	var gets atomic.Int32
	store := newS3Server(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet {
			gets.Add(1)
			panic(http.ErrAbortHandler)
		}
		w.Header().Set("Content-Length", "10")
		w.Header().Set("Last-Modified", time.Now().UTC().Format(http.TimeFormat))
	}), false)
	obj, err := store.Open(t.Context(), "a/b/c")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = obj.Close() }()
	if _, err := obj.Read(make([]byte, 10)); err == nil {
		t.Fatal("read")
	}
	// net/http can add one for a connection that was open before.
	if n := gets.Load(); n > int32(minio.MaxRetry)+1 { //nolint:gosec // G115: 10
		t.Fatal(n)
	}
}

// eventClient makes something happen when it gets bytes.
type eventClient struct {
	*httptest.ResponseRecorder
	event func()
}

func (c *eventClient) Write(p []byte) (int, error) {
	c.event()
	return c.ResponseRecorder.Write(p)
}

// slowPut takes the body of an upload in pieces, with a pause before each one, or stops in the middle.
type slowPut struct {
	pause time.Duration
	end   time.Duration // before the answer
	stall chan struct{} // nil for none. A server does not notice that a client left before it has read the body.
	got   atomic.Int64
}

func (s *slowPut) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	buf := make([]byte, 1<<20)
	for i := 0; ; i++ {
		if s.stall != nil && i == 1 {
			<-s.stall
			return
		}
		time.Sleep(s.pause)
		n, err := io.ReadFull(r.Body, buf)
		s.got.Add(int64(n))
		if err != nil {
			break
		}
	}
	select {
	case <-time.After(s.end):
	case <-r.Context().Done():
	}
	w.Header().Set("ETag", `"abc"`)
}

// An upload takes as long as it needs. Only an S3 that stands still ends it.
func TestS3PutLongerThanTimeout(t *testing.T) {
	t.Parallel()
	const size = 15 << 20 // more than the buffers of the sockets, and still one request
	put := func(t *testing.T, s3 *slowPut) (time.Duration, error) {
		store := newS3Server(t, s3, false)
		store.(*s3Storage).timeout = time.Second
		start := time.Now()
		err := store.Put(t.Context(), "a/b/c", bytes.NewReader(make([]byte, size)), size, "video/mp4")
		return time.Since(start), err
	}
	t.Run("slow", func(t *testing.T) {
		t.Parallel()
		s3 := &slowPut{pause: 150 * time.Millisecond}
		took, err := put(t, s3)
		if err != nil || took < time.Second || s3.got.Load() < size {
			t.Fatal(took, err, s3.got.Load())
		}
	})
	// AWS can take minutes to put the parts of a large file together.
	t.Run("slow end", func(t *testing.T) {
		t.Parallel()
		if took, err := put(t, &slowPut{end: 2 * time.Second}); err != nil || took < 2*time.Second {
			t.Fatal(took, err)
		}
	})
	t.Run("no end", func(t *testing.T) {
		t.Parallel()
		took, err := put(t, &slowPut{end: time.Minute})
		if err == nil || !strings.Contains(err.Error(), "s3 stood still") || took < s3FinishTimeouts*time.Second || took > 20*time.Second {
			t.Fatal(took, err)
		}
	})
	t.Run("stands still", func(t *testing.T) {
		t.Parallel()
		stall := make(chan struct{})
		defer close(stall)
		took, err := put(t, &slowPut{stall: stall})
		if err == nil || !strings.Contains(err.Error(), "s3 stood still") || took > 4*time.Second {
			t.Fatal(took, err)
		}
	})
}

func TestS3TransportWaitsForAnswer(t *testing.T) {
	t.Parallel()
	transport, err := s3Transport(true)
	if err != nil || transport.ResponseHeaderTimeout != 0 {
		t.Fatal(transport, err)
	}
}

// When minio-go sends a file again, the limit is the short one again.
func TestS3PutStallsAtSecondTry(t *testing.T) {
	t.Parallel()
	const size = 15 << 20 // more than the buffers of the sockets, and still one request
	stall := make(chan struct{})
	defer close(stall)
	var tries atomic.Int32
	store := newS3Server(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if tries.Add(1) == 1 {
			_, _ = io.Copy(io.Discard, r.Body)
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		<-stall // the sockets take the first megabytes
	}), false)
	store.(*s3Storage).timeout = time.Second
	start := time.Now()
	err := store.Put(t.Context(), "a/b/c", bytes.NewReader(make([]byte, size)), size, "video/mp4")
	if took := time.Since(start); err == nil || !strings.Contains(err.Error(), "s3 stood still") || tries.Load() != 2 || took > 4*time.Second {
		t.Fatal(took, tries.Load(), err)
	}
}

// A large file goes in parts, several at a time, and S3 can need long to put them together.
func TestS3PutParts(t *testing.T) {
	t.Parallel()
	const size = 40 << 20
	var got atomic.Int64
	store := newS3Server(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Query().Has("uploads"):
			_, _ = io.WriteString(w, `<InitiateMultipartUploadResult><UploadId>u1</UploadId></InitiateMultipartUploadResult>`)
		case r.Method == http.MethodPut:
			n, _ := io.Copy(io.Discard, r.Body)
			got.Add(n)
			w.Header().Set("ETag", `"abc"`)
		default:
			_, _ = io.Copy(io.Discard, r.Body)
			time.Sleep(2 * time.Second)
			_, _ = io.WriteString(w, `<CompleteMultipartUploadResult><Bucket>media-bucket</Bucket><ETag>"abc"</ETag></CompleteMultipartUploadResult>`)
		}
	}), false)
	store.(*s3Storage).timeout = time.Second
	if err := store.Put(t.Context(), "a/b/c", bytes.NewReader(make([]byte, size)), size, "video/mp4"); err != nil || got.Load() < size {
		t.Fatal(got.Load(), err)
	}
}

// The log must say why the files could not be deleted. What was listed before is deleted.
func TestS3DeletePrefixListingFails(t *testing.T) {
	t.Parallel()
	s3 := &pagedS3{pages: 3, stall: -1}
	store := newS3Server(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("continuation-token") == "1" {
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `<Error><Code>AccessDenied</Code><Message>No access</Message></Error>`)
			return
		}
		s3.ServeHTTP(w, r)
	}), false)
	err := store.DeletePrefix(t.Context(), "a/")
	if err == nil || !strings.Contains(err.Error(), "No access") || s3.deleted.Load() != 1 {
		t.Fatal(s3.deleted.Load(), err)
	}
}

// pagedS3 lists one object for each page, with a pause before each answer. It never answers for the page stall.
type pagedS3 struct {
	pages   int
	pause   time.Duration
	stall   int
	last    bool // stand still at the last deletion
	deleted atomic.Int32
}

func (s *pagedS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost {
		raw, _ := io.ReadAll(r.Body)
		n := strings.Count(string(raw), "<Object>")
		s.deleted.Add(int32(n)) //nolint:gosec // a few
		_, _ = io.WriteString(w, `<?xml version="1.0" encoding="UTF-8"?><DeleteResult></DeleteResult>`)
		return
	}
	if r.Method == http.MethodDelete { // Google has no deletion of many at once
		if s.deleted.Add(1) == int32(s.pages) && s.last { //nolint:gosec // a few
			<-r.Context().Done()
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	page, _ := strconv.Atoi(r.URL.Query().Get("continuation-token"))
	if page == s.stall {
		<-r.Context().Done()
		return
	}
	time.Sleep(s.pause)
	_, _ = fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?><ListBucketResult><IsTruncated>%t</IsTruncated>
		<NextContinuationToken>%d</NextContinuationToken>
		<Contents><Key>a/b/%d</Key><LastModified>2026-01-01T00:00:00.000Z</LastModified><ETag>"abc"</ETag><Size>1</Size></Contents></ListBucketResult>`,
		page+1 < s.pages, page+1, page)
}

func (s *pagedS3) open(t *testing.T) Storage {
	t.Helper()
	store := newS3Server(t, s, false)
	store.(*s3Storage).timeout = time.Second
	return store
}

// A bucket with many files needs many requests, so their total time says nothing.
func TestS3ManyFiles(t *testing.T) {
	t.Parallel()
	t.Run("list", func(t *testing.T) {
		t.Parallel()
		n := 0
		start := time.Now()
		err := (&pagedS3{pages: 6, pause: 250 * time.Millisecond, stall: -1}).open(t).List(t.Context(), func(ObjectInfo) error { n++; return nil })
		if err != nil || n != 6 || time.Since(start) < time.Second {
			t.Fatal(n, time.Since(start), err)
		}
	})
	t.Run("list, slow caller", func(t *testing.T) {
		t.Parallel()
		n := 0
		err := (&pagedS3{pages: 3, stall: -1}).open(t).List(t.Context(), func(ObjectInfo) error {
			if n++; n == 1 {
				time.Sleep(1200 * time.Millisecond)
			}
			return nil
		})
		if err != nil || n != 3 {
			t.Fatal(n, err)
		}
	})
	t.Run("list, stands still", func(t *testing.T) {
		t.Parallel()
		n := 0
		err := (&pagedS3{pages: 3, stall: 2}).open(t).List(t.Context(), func(ObjectInfo) error { n++; return nil })
		if err == nil || !strings.Contains(err.Error(), "s3 stood still") || n != 2 {
			t.Fatal(n, err)
		}
	})
	t.Run("delete", func(t *testing.T) {
		t.Parallel()
		s3 := &pagedS3{pages: 6, pause: 250 * time.Millisecond, stall: -1}
		start := time.Now()
		if err := s3.open(t).DeletePrefix(t.Context(), "a/"); err != nil || s3.deleted.Load() != 6 || time.Since(start) < time.Second {
			t.Fatal(s3.deleted.Load(), time.Since(start), err)
		}
	})
	t.Run("delete, stands still", func(t *testing.T) {
		t.Parallel()
		err := (&pagedS3{pages: 3, stall: 2}).open(t).DeletePrefix(t.Context(), "a/")
		if err == nil || !strings.Contains(err.Error(), "s3 stood still") {
			t.Fatal(err)
		}
	})
}

// For Google, minio-go deletes the objects one by one and says nothing when the context ends. The rows of the files must
// not be deleted then.
func TestS3DeletePrefixGoogle(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		s3    *pagedS3
		fails bool
	}{
		{"all", &pagedS3{pages: 4, stall: -1}, false},
		{"listing stands still", &pagedS3{pages: 4, stall: 2}, true},
		{"last deletion stands still", &pagedS3{pages: 4, stall: -1, last: true}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			srv := httptest.NewServer(tc.s3)
			t.Cleanup(srv.Close)
			client, err := minio.New("storage.googleapis.com", &minio.Options{
				Creds:  credentials.NewStaticV4("access", "secret", ""),
				Region: "us-east-1",
				Transport: &http.Transport{DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
					return new(net.Dialer).DialContext(ctx, network, srv.Listener.Addr().String())
				}},
				BucketLookup: minio.BucketLookupPath,
			})
			if err != nil {
				t.Fatal(err)
			}
			store := &s3Storage{bucket: "media-bucket", client: client, timeout: 300 * time.Millisecond}
			for range 5 { // which of the two sides ends first is chance
				tc.s3.deleted.Store(0)
				err := store.DeletePrefix(t.Context(), "a/")
				if tc.fails != (err != nil) || tc.fails && !strings.Contains(err.Error(), "s3 stood still") {
					t.Fatal(err)
				}
				if n := tc.s3.deleted.Load(); !tc.fails && n != 4 {
					t.Fatal(n)
				}
			}
		})
	}
}

// Deleting a chat or a session uses the settings and not an open driver. AWS needs no endpoint there either.
func TestDeletePrefixByName(t *testing.T) {
	t.Parallel()
	fake := newFakeS3("media-bucket")
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	cfg := config.MediaStorage{
		Path: t.TempDir(), Bucket: "media-bucket", Region: "us-east-1", Endpoint: srv.URL,
		AccessKeyID: "access", SecretAccessKey: "secret", ForcePathStyle: true,
	}
	for _, name := range []string{"local", "s3"} {
		store, err := New(cfg, name)
		if err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"a/b/1", "a/b/2", "a/other/1"} {
			if err := store.Put(t.Context(), key, strings.NewReader("x"), 1, "text/plain"); err != nil {
				t.Fatal(err)
			}
		}
		if err := DeletePrefix(t.Context(), cfg, name, "a/b/"); err != nil {
			t.Fatal(name, err)
		}
		if left := listKeys(t, store); len(left) != 1 || left["a/other/1"] != 1 {
			t.Fatal(name, left)
		}
	}
	if err := DeletePrefix(t.Context(), cfg, "nope", "a/b/"); err == nil {
		t.Fatal("unknown storage")
	}
	cfg.Endpoint = ""
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	if err := DeletePrefix(ended, cfg, "s3", "a/b/"); !errors.Is(err, context.Canceled) {
		t.Fatal(err) // it gets as far as the first request
	}
}

func TestS3Object(t *testing.T) {
	t.Parallel()
	body := []byte("the content of a small file")
	if err := iotest.TestReader((&slowS3{body: body, parts: 3}).open(t, 20*time.Second), body); err != nil {
		t.Fatal(err)
	}
	empty := (&slowS3{parts: 1}).open(t, 20*time.Second)
	if got, err := io.ReadAll(empty); err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
}

// Reading ends with the context of whoever opened the object, and that is no failure of the storage.
func TestS3ReaderLeaves(t *testing.T) {
	logs := logging.Capture(t)
	s3 := &slowS3{body: make([]byte, 1000), parts: 2, stall: 2}
	store := newS3Server(t, s3, false)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	obj, err := store.Open(ctx, "a/b/c")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = obj.Close() }()
	rec := httptest.NewRecorder()
	ServeMedia(&eventClient{ResponseRecorder: rec, event: cancel}, httptest.NewRequestWithContext(ctx, http.MethodGet, "/", nil), obj, 1000, "video/mp4", "clip.mp4")
	if rec.Body.Len() != 500 || s3.gets.Load() != 1 || strings.Contains(logs.String(), "cut short") {
		t.Fatal(rec.Body.Len(), s3.gets.Load(), logs.String())
	}
}

func TestS3Stalls(t *testing.T) {
	t.Parallel()
	const timeout = 200 * time.Millisecond
	body := make([]byte, 1<<20)
	stalled := func(t *testing.T, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "s3 did not answer within 200ms") {
			t.Fatal(err)
		}
	}
	t.Run("serve", func(t *testing.T) {
		t.Parallel()
		obj := (&slowS3{body: body, parts: 4, stall: 3}).open(t, timeout)
		rec := httptest.NewRecorder()
		ServeMedia(rec, httptest.NewRequest(http.MethodGet, "/", nil), obj, int64(len(body)), "video/mp4", "clip.mp4")
		if got := rec.Body.Len(); got == 0 || got > len(body)/2 {
			t.Fatal(got)
		}
	})
	t.Run("read", func(t *testing.T) {
		t.Parallel()
		obj := (&slowS3{body: body, parts: 4, stall: 3}).open(t, timeout)
		got, err := io.ReadAll(obj)
		stalled(t, err)
		if len(got) != len(body)/2 {
			t.Fatal(len(got))
		}
	})
	t.Run("read at", func(t *testing.T) {
		t.Parallel()
		obj := (&slowS3{body: body, parts: 1, stall: 1}).open(t, timeout)
		_, err := obj.ReadAt(make([]byte, 100), 0)
		stalled(t, err)
	})
	t.Run("open", func(t *testing.T) {
		t.Parallel()
		store := newS3Server(t, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }), false)
		store.(*s3Storage).timeout = timeout
		if _, err := store.Open(t.Context(), "a/b/c"); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatal(err)
		}
	})
}

type s3Hit struct {
	path  string
	acl   string
	ctype string
	body  string
}

func newS3At(t *testing.T, endpoint string, acl bool) Storage {
	t.Helper()
	store, err := New(config.MediaStorage{
		Bucket:          "media-bucket",
		Region:          "us-east-1",
		Endpoint:        endpoint,
		AccessKeyID:     "access",
		SecretAccessKey: "secret",
		ForcePathStyle:  true,
		SupportsACL:     acl,
	}, "s3")
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func newS3Server(t *testing.T, h http.Handler, acl bool) Storage {
	t.Helper()
	srv := httptest.NewUnstartedServer(h)
	// Small, or the sockets could take a whole file that the server does not read.
	srv.Config.ConnContext = func(ctx context.Context, conn net.Conn) context.Context {
		_ = conn.(*net.TCPConn).SetReadBuffer(256 << 10)
		return ctx
	}
	srv.Start()
	t.Cleanup(srv.Close)
	return newS3At(t, srv.URL, acl)
}

type fakeBlob struct {
	body []byte
	mod  time.Time
}

type fakeS3 struct {
	bucket string
	mu     sync.Mutex
	objs   map[string]fakeBlob
	putHit []s3Hit
}

func newFakeS3(bucket string) *fakeS3 {
	return &fakeS3{bucket: bucket, objs: map[string]fakeBlob{}}
}

func (f *fakeS3) puts() []s3Hit {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]s3Hit, len(f.putHit))
	copy(out, f.putHit)
	return out
}

func (f *fakeS3) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !strings.HasPrefix(r.URL.Path, "/"+f.bucket) {
		http.Error(w, r.URL.Path, http.StatusNotFound)
		return
	}
	key := strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, "/"+f.bucket), "/")
	q := r.URL.Query()
	switch {
	case r.Method == http.MethodGet && q.Get("list-type") == "2":
		f.list(w, q.Get("prefix"))
	case r.Method == http.MethodPost && q.Has("delete"):
		f.remove(w, r)
	case r.Method == http.MethodPut:
		f.put(w, r, key)
	case r.Method == http.MethodHead:
		f.writeObject(w, r, key, true)
	case r.Method == http.MethodGet:
		f.writeObject(w, r, key, false)
	case r.Method == http.MethodDelete:
		f.mu.Lock()
		delete(f.objs, key)
		f.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	default:
		http.Error(w, r.Method+" "+r.URL.RequestURI(), http.StatusBadRequest)
	}
}

func (f *fakeS3) put(w http.ResponseWriter, r *http.Request, key string) {
	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	body, err := objectBytes(r, raw)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	f.objs[key] = fakeBlob{body: body, mod: time.Now().UTC()}
	f.putHit = append(f.putHit, s3Hit{path: r.URL.Path, acl: r.Header.Get("x-amz-acl"), ctype: r.Header.Get("Content-Type"), body: string(body)})
	f.mu.Unlock()
	w.Header().Set("ETag", `"abc"`)
	w.WriteHeader(http.StatusOK)
}

func (f *fakeS3) writeObject(w http.ResponseWriter, r *http.Request, key string, head bool) {
	f.mu.Lock()
	blob, ok := f.objs[key]
	f.mu.Unlock()
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(blob.body)))
	w.Header().Set("Last-Modified", blob.mod.Format(http.TimeFormat))
	w.Header().Set("ETag", `"abc"`)
	w.WriteHeader(http.StatusOK)
	if head {
		return
	}
	_, _ = w.Write(blob.body)
}

func (f *fakeS3) list(w http.ResponseWriter, prefix string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?><ListBucketResult><IsTruncated>false</IsTruncated>`)
	for key, blob := range f.objs {
		if !strings.HasPrefix(key, prefix) {
			continue
		}
		b.WriteString("<Contents><Key>")
		b.WriteString(xmlEscape(key))
		b.WriteString("</Key><LastModified>")
		b.WriteString(blob.mod.Format(time.RFC3339))
		b.WriteString("</LastModified><ETag>&quot;abc&quot;</ETag><Size>")
		b.WriteString(strconv.Itoa(len(blob.body)))
		b.WriteString("</Size></Contents>")
	}
	b.WriteString("</ListBucketResult>")
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(b.String()))
}

func (f *fakeS3) remove(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	var req struct {
		Object []struct {
			Key string `xml:"Key"`
		} `xml:"Object"`
	}
	if err := xml.Unmarshal(body, &req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	f.mu.Lock()
	for _, object := range req.Object {
		delete(f.objs, object.Key)
	}
	f.mu.Unlock()
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?><DeleteResult></DeleteResult>`))
}

// objectBytes undoes aws-chunked signing. A real S3 stores the decoded object, not the chunk frames.
func objectBytes(r *http.Request, body []byte) ([]byte, error) {
	if !strings.Contains(strings.ToLower(r.Header.Get("Content-Encoding")), "aws-chunked") {
		return body, nil
	}
	return decodeAWSChunked(body)
}

func decodeAWSChunked(body []byte) ([]byte, error) {
	var out []byte
	for len(body) > 0 {
		line, rest, ok := bytes.Cut(body, []byte("\r\n"))
		if !ok {
			return nil, errors.New("aws chunk line")
		}
		body = rest
		if len(line) == 0 {
			continue
		}
		sizePart, _, _ := bytes.Cut(line, []byte(";"))
		n, err := strconv.ParseInt(string(sizePart), 16, 64)
		if err != nil {
			return nil, err
		}
		if n == 0 {
			return out, nil
		}
		if int64(len(body)) < n+2 {
			return nil, errors.New("short aws chunk")
		}
		out = append(out, body[:n]...)
		if body[n] != '\r' || body[n+1] != '\n' {
			return nil, errors.New("aws chunk ending")
		}
		body = body[n+2:]
	}
	return out, nil
}

func xmlEscape(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}
