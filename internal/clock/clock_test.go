package clock

import (
	"testing"
	"time"
)

func TestNowIsUTCMilliseconds(t *testing.T) {
	Set(t, func() time.Time {
		return time.Date(2026, 12, 2, 15, 4, 5, 123456789, time.FixedZone("X", 3*60*60))
	})
	got := Now()
	if got.Location() != time.UTC {
		t.Fatalf("location %s", got.Location())
	}
	want := time.Date(2026, 12, 2, 12, 4, 5, 123000000, time.UTC)
	if !got.Equal(want) {
		t.Fatalf("got %s want %s", got.Format(time.RFC3339Nano), want.Format(time.RFC3339Nano))
	}
}

func TestSetRestores(t *testing.T) {
	before := Now()
	t.Run("shifted", func(t *testing.T) {
		Set(t, func() time.Time { return time.Unix(0, 0) })
		if got := Now(); !got.Equal(time.Unix(0, 0).UTC()) {
			t.Fatalf("got %s", got)
		}
	})
	after := Now()
	if after.Sub(before) > time.Second || before.Sub(after) > time.Second {
		t.Fatalf("clock not restored: before %s after %s", before, after)
	}
}
