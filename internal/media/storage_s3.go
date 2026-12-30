package media

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"time"

	"github.com/benalexb/zappaz-go/internal/config"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
	"github.com/minio/minio-go/v7/pkg/s3utils"
)

// Flydrive's S3 requestTimeout is 60s. Every driver call uses that budget. For the body of an object, it is the budget
// of each read, because a client can take longer to receive a large file.
const s3CallTimeout = 60 * time.Second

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
	client, err := minio.New(host, &minio.Options{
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
	ctx, cancel := s.call(ctx)
	defer cancel()
	opts := minio.PutObjectOptions{ContentType: contentType}
	if s.supportsACL {
		// minio-go copies an x-amz-* metadata entry onto the request as a header.
		opts.UserMetadata = map[string]string{"x-amz-acl": "private"}
	}
	if _, err := s.client.PutObject(ctx, s.bucket, key, r, size, opts); err != nil {
		return fmt.Errorf("put media object: %w", err)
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
	return &s3Object{ctx: ctx, cancel: cancel, store: s, key: key, etag: info.ETag, size: info.Size}, nil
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
	ctx, cancel := s.call(ctx)
	defer cancel()

	listed := s.client.ListObjects(ctx, s.bucket, minio.ListObjectsOptions{
		Prefix:    prefix,
		Recursive: true,
	})
	objects := make(chan minio.ObjectInfo)
	listErr := make(chan error, 1)
	go func() {
		defer close(objects)
		for object := range listed {
			if object.Err != nil {
				// ListObjects reports a failure as an object. RemoveObjects would try to delete that key.
				listErr <- object.Err
				cancel()
				for range listed {
				}
				return
			}
			select {
			case objects <- object:
			case <-ctx.Done():
				select {
				case listErr <- ctx.Err():
				default:
				}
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
			cancel()
		}
	}
	select {
	case err := <-listErr:
		if first == nil {
			first = err
		}
	default:
	}
	if first != nil {
		return fmt.Errorf("delete media prefix: %w", first)
	}
	return nil
}

func (s *s3Storage) List(ctx context.Context, fn func(ObjectInfo) error) error {
	ctx, cancel := s.call(ctx)
	defer cancel()
	objects := s.client.ListObjects(ctx, s.bucket, minio.ListObjectsOptions{Recursive: true})
	for object := range objects {
		if object.Err != nil {
			cancel()
			for range objects {
			}
			return fmt.Errorf("list media objects: %w", object.Err)
		}
		err := fn(ObjectInfo{Key: object.Key, Size: object.Size, ModTime: object.LastModified})
		if err != nil {
			cancel()
			for range objects {
			}
			return err
		}
	}
	return nil
}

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
	off    int64
	body   io.ReadCloser // nil before the first read and after a failed one
}

func (o *s3Object) Read(p []byte) (int, error) {
	if o.off >= o.size {
		return 0, io.EOF
	}
	if len(p) == 0 {
		return 0, nil
	}
	var err error
	for range s3ReadTries {
		var n int
		n, err = o.limit(func() (int, error) {
			if o.body == nil {
				body, err := o.get(o.off, 0)
				if err != nil {
					return 0, err
				}
				o.body = body
			}
			return o.body.Read(p[:min(int64(len(p)), o.size-o.off)])
		})
		o.off += int64(n)
		if err != nil {
			// Also after EOF. If the object has more, the next read asks for it.
			o.drop()
		}
		if n > 0 || err == nil {
			return n, nil
		}
		if o.ctx.Err() != nil || minio.ToErrorResponse(err).Code != "" {
			break // out of time, or an answer from S3, which minio-go has already asked for again if that can help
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
		body, err := o.get(off, want)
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

// get asks for length bytes from off, or for the rest when length is 0.
func (o *s3Object) get(off, length int64) (io.ReadCloser, error) {
	var opts minio.GetObjectOptions
	var err error
	switch {
	case length > 0:
		err = opts.SetRange(off, off+length-1)
	case off > 0:
		err = opts.SetRange(off, 0)
	}
	if err != nil {
		return nil, err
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
