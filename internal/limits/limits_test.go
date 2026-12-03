package limits

import "testing"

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
