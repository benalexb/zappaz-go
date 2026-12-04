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

// Flydrive's S3 requestTimeout is 60s. Every driver call uses that budget.
const s3CallTimeout = 60 * time.Second

type s3Storage struct {
	bucket      string
	client      *minio.Client
	supportsACL bool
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
	return &s3Storage{bucket: cfg.Bucket, client: client, supportsACL: cfg.SupportsACL}, nil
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
	return context.WithTimeout(ctx, s3CallTimeout)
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

func (s *s3Storage) Open(ctx context.Context, key string) (Object, error) {
	ctx, cancel := s.call(ctx)
	obj, err := s.client.GetObject(ctx, s.bucket, key, minio.GetObjectOptions{})
	if err != nil {
		if obj != nil {
			_ = obj.Close()
		}
		cancel()
		return nil, fmt.Errorf("open media object: %w", err)
	}
	if _, err := obj.Stat(); err != nil {
		_ = obj.Close()
		cancel()
		if isNoSuchKey(err) {
			return nil, ErrNotExist
		}
		return nil, fmt.Errorf("open media object: %w", err)
	}
	// The timeout stays with the body. Cancelling here would abort later reads.
	return &s3Object{Object: obj, cancel: cancel}, nil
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

// s3Object keeps the call timeout alive until Close.
type s3Object struct {
	*minio.Object
	cancel context.CancelFunc
}

func (o *s3Object) Close() error {
	err := o.Object.Close()
	o.cancel()
	return err
}

var (
	_ Storage = (*s3Storage)(nil)
	_ Object  = (*s3Object)(nil)
)
