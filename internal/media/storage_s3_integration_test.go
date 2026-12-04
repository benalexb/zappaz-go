//go:build s3

package media

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/config"
)

// TestS3IntegrationRoundTrip talks to an already running S3-compatible endpoint.
// It skips when ZAPPAZ_S3_ENDPOINT is unset and does not start a server.
func TestS3IntegrationRoundTrip(t *testing.T) {
	endpoint := os.Getenv("ZAPPAZ_S3_ENDPOINT")
	if endpoint == "" {
		t.Skip("ZAPPAZ_S3_ENDPOINT is unset")
	}
	bucket := os.Getenv("ZAPPAZ_S3_BUCKET")
	if bucket == "" {
		t.Fatal("ZAPPAZ_S3_BUCKET is empty")
	}
	store, err := New(config.MediaStorage{
		Bucket:          bucket,
		Region:          os.Getenv("ZAPPAZ_S3_REGION"),
		Endpoint:        endpoint,
		AccessKeyID:     os.Getenv("ZAPPAZ_S3_ACCESS_KEY_ID"),
		SecretAccessKey: os.Getenv("ZAPPAZ_S3_SECRET_ACCESS_KEY"),
		ForcePathStyle:  os.Getenv("ZAPPAZ_S3_FORCE_PATH_STYLE") != "false",
		SupportsACL:     os.Getenv("ZAPPAZ_S3_SUPPORTS_ACL") == "true",
	}, "s3")
	if err != nil {
		t.Fatal(err)
	}
	prefix := "s3it" + strconv.FormatInt(time.Now().UnixNano(), 10) + "/"
	key := prefix + "obj"
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = store.DeletePrefix(ctx, prefix)
	})
	if err := store.Put(t.Context(), key, strings.NewReader("alpha"), 5, "text/plain"); err != nil {
		t.Fatal(err)
	}
	info, err := store.Stat(t.Context(), key)
	if err != nil || info.Size != 5 {
		t.Fatal(info, err)
	}
	if got := readObject(t, store, key); got != "alpha" {
		t.Fatal(got)
	}
	if err := store.Delete(t.Context(), key); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Stat(t.Context(), key); !errors.Is(err, ErrNotExist) {
		t.Fatal(err)
	}
}
