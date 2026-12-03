package sessions

import (
	"testing"
	"time"
)

func TestHistoryBucketUsesMondayYear(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 1, 1, 15, 0, 0, 0, time.UTC)
	if got := historyBucket(at, "week"); got != "1-2025" {
		t.Fatalf("week %s", got)
	}
	if got := historyBucket(at, "month"); got != "1-2026" {
		t.Fatalf("month %s", got)
	}
	if got := historyBucket(at, "day"); got != "2026-01-01" {
		t.Fatalf("day %s", got)
	}
}
