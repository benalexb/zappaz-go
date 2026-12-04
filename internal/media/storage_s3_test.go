package media

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/config"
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
	srv := httptest.NewServer(h)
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
