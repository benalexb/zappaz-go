package media

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sync"
	"sync/atomic"
	"time"

	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"github.com/minio/minio-go/v7/pkg/s3utils"
)

// Flydrive's S3 requestTimeout is 60s. A call that is one small request has that budget. A file, a listing or a deletion
// of many files can take longer, so for these it is how long S3 may stand still.
const s3CallTimeout = 60 * time.Second

// s3FinishTimeouts is for the end of an upload, when S3 has the file and puts the parts together. AWS says that this can
// take several minutes.
const s3FinishTimeouts = 5

// s3ReadTries is how often a read asks S3 before it fails. Every read that gets something starts from zero.
const s3ReadTries = 3

type s3Storage struct {
	bucket      string
	client      *minio.Client
	supportsACL bool
	timeout     time.Duration
}

func newS3(cfg config.MediaStorage) (Storage, error) {
	host, secure, err := s3Endpoint(cfg)
	if err != nil {
		return nil, err
	}
	// RemoveObjects returns before reading its input when the bucket name is invalid.
	if err := s3utils.CheckValidBucketName(cfg.Bucket); err != nil {
		return nil, fmt.Errorf("s3 bucket: %w", err)
	}
	lookup := minio.BucketLookupDNS
	if cfg.ForcePathStyle {
		lookup = minio.BucketLookupPath
	}
	transport, err := s3Transport(secure)
	if err != nil {
		return nil, fmt.Errorf("s3 transport: %w", err)
	}
	client, err := minio.New(host, &minio.Options{
		Transport:    uploadTransport{transport},
		Creds:        credentials.NewStaticV4(cfg.AccessKeyID, cfg.SecretAccessKey, ""),
		Secure:       secure,
		Region:       cfg.Region,
		BucketLookup: lookup,
	})
	if err != nil {
		return nil, fmt.Errorf("s3 client: %w", err)
	}
	return &s3Storage{bucket: cfg.Bucket, client: client, supportsACL: cfg.SupportsACL, timeout: s3CallTimeout}, nil
}

func s3Endpoint(cfg config.MediaStorage) (string, bool, error) {
	if cfg.Endpoint != "" {
		u, err := url.Parse(cfg.Endpoint)
		if err != nil {
			return "", false, fmt.Errorf("parse s3 endpoint: %w", err)
		}
		if u.Host == "" {
			return "", false, errors.New("s3 endpoint has no host")
		}
		return u.Host, u.Scheme == "https", nil
	}
	if cfg.Region == "" {
		return "", false, errors.New("s3 endpoint and region are empty")
	}
	return "s3." + cfg.Region + ".amazonaws.com", true, nil
}

func (s *s3Storage) Name() string { return "s3" }

func (s *s3Storage) call(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, s.timeout)
}

func (s *s3Storage) Put(ctx context.Context, key string, r io.Reader, size int64, contentType string) error {
	ctx, p := s.watch(ctx)
	defer p.stop()
	ctx = context.WithValue(ctx, uploadKey{}, p)
	opts := minio.PutObjectOptions{ContentType: contentType}
	if s.supportsACL {
		// minio-go copies an x-amz-* metadata entry onto the request as a header.
		opts.UserMetadata = map[string]string{"x-amz-acl": "private"}
	}
	if _, err := s.client.PutObject(ctx, s.bucket, key, r, size, opts); err != nil {
		return fmt.Errorf("put media object: %w", p.explain(err))
	}
	return nil
}

func (s *s3Storage) Stat(ctx context.Context, key string) (ObjectInfo, error) {
	ctx, cancel := s.call(ctx)
	defer cancel()
	info, err := s.client.StatObject(ctx, s.bucket, key, minio.StatObjectOptions{})
	if err != nil {
		if isNoSuchKey(err) {
			return ObjectInfo{}, ErrNotExist
		}
		return ObjectInfo{}, fmt.Errorf("stat media object: %w", err)
	}
	return ObjectInfo{Key: info.Key, Size: info.Size, ModTime: info.LastModified}, nil
}

// Open asks only for the size. The first read starts the body. Reading stops when ctx ends.
func (s *s3Storage) Open(ctx context.Context, key string) (Object, error) {
	callCtx, done := s.call(ctx)
	defer done()
	info, err := s.client.StatObject(callCtx, s.bucket, key, minio.StatObjectOptions{})
	if err != nil {
		if isNoSuchKey(err) {
			return nil, ErrNotExist
		}
		return nil, fmt.Errorf("open media object: %w", err)
	}
	ctx, cancel := context.WithCancel(ctx)
	return &s3Object{ctx: ctx, cancel: cancel, store: s, key: key, etag: info.ETag, size: info.Size, end: info.Size}, nil
}

func (s *s3Storage) Delete(ctx context.Context, key string) error {
	ctx, cancel := s.call(ctx)
	defer cancel()
	err := s.client.RemoveObject(ctx, s.bucket, key, minio.RemoveObjectOptions{})
	if err != nil {
		if isNoSuchKey(err) {
			return nil
		}
		return fmt.Errorf("delete media object: %w", err)
	}
	return nil
}

func (s *s3Storage) DeletePrefix(ctx context.Context, prefix string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := validPrefix(prefix); err != nil {
		return err
	}
	ctx, p := s.watch(ctx)
	defer p.stop()

	listed := s.client.ListObjects(ctx, s.bucket, minio.ListObjectsOptions{
		Prefix:    prefix,
		Recursive: true,
	})
	objects := make(chan minio.ObjectInfo)
	listErr := make(chan error, 1)
	go func() {
		defer close(objects)
		defer close(listErr)
		for object := range listed {
			if object.Err != nil {
				// ListObjects reports a failure as an object. RemoveObjects would try to delete that key.
				listErr <- object.Err
				for range listed {
				}
				return
			}
			p.moved()
			select {
			case objects <- object:
			case <-ctx.Done():
				for range listed {
				}
				return
			}
		}
	}()

	var first error
	for removed := range s.client.RemoveObjects(ctx, s.bucket, objects, minio.RemoveObjectsOptions{}) {
		if removed.Err != nil && first == nil {
			first = removed.Err
			p.cancel()
		}
	}
	// For services that delete one object at a time, minio-go ends without an error when ctx does.
	stopped := ctx.Err()
	p.cancel() // or the listing could wait for a reader that has gone
	if err := <-listErr; first == nil {
		first = err
	}
	if first == nil {
		first = stopped
	}
	if first != nil {
		return fmt.Errorf("delete media prefix: %w", p.explain(first))
	}
	return nil
}

// List does not count the time that fn takes.
func (s *s3Storage) List(ctx context.Context, fn func(ObjectInfo) error) error {
	listCtx, p := s.watch(ctx)
	defer p.stop()
	objects := s.client.ListObjects(listCtx, s.bucket, minio.ListObjectsOptions{Recursive: true})
	for object := range objects {
		if object.Err != nil {
			p.cancel()
			for range objects {
			}
			return fmt.Errorf("list media objects: %w", p.explain(object.Err))
		}
		p.pause()
		err := fn(ObjectInfo{Key: object.Key, Size: object.Size, ModTime: object.LastModified})
		if err != nil {
			p.cancel()
			for range objects {
			}
			return err
		}
		p.moved()
	}
	return nil
}

// watch returns a context that ends when S3 stands still for the timeout. The caller reports each step to p.
func (s *s3Storage) watch(ctx context.Context) (context.Context, *progress) {
	ctx, cancel := context.WithCancel(ctx)
	p := &progress{timeout: s.timeout, cancel: cancel}
	p.timer = time.AfterFunc(s.timeout, func() {
		p.stalled.Store(true)
		cancel()
	})
	return ctx, p
}

type progress struct {
	timeout time.Duration
	timer   *time.Timer
	cancel  context.CancelFunc
	stalled atomic.Bool

	mu      sync.Mutex
	sending int // requests of an upload that S3 does not have in full yet
}

func (p *progress) moved() { p.timer.Reset(p.timeout) }

func (p *progress) pause() { p.timer.Stop() }

func (p *progress) stop() {
	p.timer.Stop()
	p.cancel()
}

// send counts the requests of an upload. When S3 has all of them, it gets the longer limit to finish its work.
func (p *progress) send(n int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.sending += n
	if p.sending == 0 {
		p.timer.Reset(s3FinishTimeouts * p.timeout)
	} else {
		p.moved()
	}
}

func (p *progress) explain(err error) error {
	if p.stalled.Load() {
		return fmt.Errorf("s3 stood still: %w", err)
	}
	return err
}

// s3Transport is the one of minio-go without its limit for an answer, because every call has its own. With it, minio-go
// sends an upload again when S3 needs more than a minute to answer.
func s3Transport(secure bool) (*http.Transport, error) {
	transport, err := minio.DefaultTransport(secure)
	if err != nil {
		return nil, err
	}
	transport.ResponseHeaderTimeout = 0
	return transport, nil
}

type uploadKey struct{}

// uploadTransport reports what an upload sends to the progress in the context of its requests. It counts for each
// request, because minio-go sends the parts of a file in parallel, and sends a part again when it fails.
type uploadTransport struct{ http.RoundTripper }

func (t uploadTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	p, _ := req.Context().Value(uploadKey{}).(*progress)
	if p == nil || req.Body == nil || req.Body == http.NoBody {
		return t.RoundTripper.RoundTrip(req)
	}
	watched := func(body io.ReadCloser) io.ReadCloser {
		p.send(1)
		return &uploadBody{ReadCloser: body, p: p, left: req.ContentLength}
	}
	out := req.Clone(req.Context())
	out.Body = watched(req.Body)
	if req.GetBody != nil {
		out.GetBody = func() (io.ReadCloser, error) {
			body, err := req.GetBody()
			if err != nil {
				return nil, err
			}
			return watched(body), nil
		}
	}
	return t.RoundTripper.RoundTrip(out)
}

type uploadBody struct {
	io.ReadCloser
	p    *progress
	left int64
	sent sync.Once
}

func (b *uploadBody) Read(buf []byte) (int, error) {
	n, err := b.ReadCloser.Read(buf)
	b.left -= int64(n)
	if err != nil || b.left == 0 {
		b.end()
	} else {
		b.p.moved()
	}
	return n, err
}

func (b *uploadBody) Close() error {
	b.end()
	return b.ReadCloser.Close()
}

func (b *uploadBody) end() { b.sent.Do(func() { b.p.send(-1) }) }

func isNoSuchKey(err error) bool {
	return minio.ToErrorResponse(err).Code == minio.NoSuchKey
}

// s3Object reads an object as one stream, which starts again at the same place when the connection fails.
// minio.Object gives up after the first error, and holds a read back until the buffer is full.
type s3Object struct {
	ctx    context.Context // io.Reader has no room for it
	cancel context.CancelFunc
	store  *s3Storage
	key    string
	etag   string
	size   int64
	end    int64 // where Read stops. ServeMedia lowers it for a range.
	off    int64
	body   io.ReadCloser // nil before the first read and after a failed one
}

func (o *s3Object) Read(p []byte) (int, error) {
	if o.off >= o.end {
		return 0, io.EOF
	}
	if len(p) == 0 {
		return 0, nil
	}
	var err error
	for range s3ReadTries {
		if o.body == nil {
			_, err = o.limit(func() (n int, err error) { o.body, err = o.get(o.off, o.end); return 0, err })
			if err != nil {
				break // minio-go has already tried again, if that can help
			}
		}
		var n int
		n, err = o.limit(func() (int, error) { return o.body.Read(p) })
		o.off += int64(n)
		if err != nil {
			// Also after EOF. If there is more to read, the next read asks for it.
			o.drop()
		}
		if n > 0 || err == nil {
			return n, nil
		}
		if o.ctx.Err() != nil {
			break
		}
	}
	if errors.Is(err, io.EOF) {
		err = io.ErrUnexpectedEOF
	}
	return 0, fmt.Errorf("read media object: %w", err)
}

func (o *s3Object) ReadAt(p []byte, off int64) (int, error) {
	if off < 0 {
		return 0, errors.New("read media object: negative offset")
	}
	if off >= o.size {
		return 0, io.EOF
	}
	if len(p) == 0 {
		return 0, nil
	}
	want := min(int64(len(p)), o.size-off)
	n, err := o.limit(func() (int, error) {
		body, err := o.get(off, off+want)
		if err != nil {
			return 0, err
		}
		defer func() { _ = body.Close() }()
		return io.ReadFull(body, p[:want])
	})
	if err != nil {
		return n, fmt.Errorf("read media object: %w", err)
	}
	if n < len(p) {
		return n, io.EOF
	}
	return n, nil
}

func (o *s3Object) Seek(offset int64, whence int) (int64, error) {
	switch whence {
	case io.SeekCurrent:
		offset += o.off
	case io.SeekEnd:
		offset += o.size
	}
	if offset < 0 {
		return 0, errors.New("seek media object: negative offset")
	}
	if offset != o.off {
		o.drop()
	}
	o.off = offset
	return offset, nil
}

func (o *s3Object) Close() error {
	o.drop()
	o.cancel()
	return nil
}

// get asks for the bytes from off up to end.
func (o *s3Object) get(off, end int64) (io.ReadCloser, error) {
	var opts minio.GetObjectOptions
	if off > 0 || end < o.size {
		if err := opts.SetRange(off, end-1); err != nil {
			return nil, err
		}
	}
	if o.etag != "" {
		// Bytes of two versions must not end up in one file.
		if err := opts.SetMatchETag(o.etag); err != nil {
			return nil, err
		}
	}
	body, _, _, err := minio.Core{Client: o.store.client}.GetObject(o.ctx, o.store.bucket, o.key, opts)
	return body, err
}

func (o *s3Object) drop() {
	if o.body != nil {
		_ = o.body.Close()
		o.body = nil
	}
}

// limit ends the object when S3 takes too long. The time between two reads belongs to the client that gets the file.
func (o *s3Object) limit(read func() (int, error)) (int, error) {
	timer := time.AfterFunc(o.store.timeout, o.cancel)
	n, err := read()
	if !timer.Stop() && err != nil {
		return n, fmt.Errorf("s3 did not answer within %s: %w", o.store.timeout, err)
	}
	return n, err
}

var (
	_ Storage = (*s3Storage)(nil)
	_ Object  = (*s3Object)(nil)
)
