package limits

import (
	"testing"
	"time"
)

func TestTryMedia(t *testing.T) {
	var releases []func()
	for i := 0; i < mediaSize; i++ {
		release, ok := TryMedia()
		if !ok {
			t.Fatalf("slot %d", i)
		}
		releases = append(releases, release)
	}
	if _, ok := TryMedia(); ok {
		t.Fatal("semaphore accepted a fifth slot")
	}
	releases[0]()
	releases[0]()
	release, ok := TryMedia()
	if !ok {
		t.Fatal("slot stayed taken after release")
	}
	release()
	for _, item := range releases[1:] {
		item()
	}
}

func TestSlotsThatWait(t *testing.T) {
	before := slotWait
	slotWait = 20 * time.Millisecond
	t.Cleanup(func() { slotWait = before })
	first, ok := AcquireView(t.Context())
	if !ok {
		t.Fatal("no slot")
	}
	if _, ok := AcquireView(t.Context()); ok {
		t.Fatal("two images at once")
	}
	slotWait = time.Minute
	go first()
	second, ok := AcquireView(t.Context())
	if !ok {
		t.Fatal("did not wait")
	}
	second()

	slotWait = 20 * time.Millisecond
	for range searchSize {
		release, ok := AcquireSearch(t.Context())
		if !ok {
			t.Fatal("no slot")
		}
		defer release()
	}
	if _, ok := AcquireSearch(t.Context()); ok {
		t.Fatal("one search too many")
	}
	for range speechSize {
		release, ok := AcquireSpeech(t.Context())
		if !ok {
			t.Fatal("no slot")
		}
		defer release()
	}
	if _, ok := AcquireSpeech(t.Context()); ok {
		t.Fatal("one recording too many")
	}
	for range aiSize {
		release, ok := AcquireAI(t.Context())
		if !ok {
			t.Fatal("no slot")
		}
		defer release()
	}
	if _, ok := AcquireAI(t.Context()); ok {
		t.Fatal("one request to an AI provider too many")
	}
}
