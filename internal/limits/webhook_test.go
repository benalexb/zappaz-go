package limits

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestAcquireWebhookWaits(t *testing.T) {
	var releases []func()
	for i := 0; i < webhookSize; i++ {
		release, err := AcquireWebhook(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		releases = append(releases, release)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if _, err := AcquireWebhook(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	releases[0]()
	got, err := AcquireWebhook(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	got()
	for _, release := range releases[1:] {
		release()
	}
	release, err := AcquireWebhook(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	release()
	release()
}
