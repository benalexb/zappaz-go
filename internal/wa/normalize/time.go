package normalize

import (
	"math"
	"time"
)

const timeLayout = "2006-01-02T15:04:05.000Z"

// FormatUnix formats a WhatsApp seconds timestamp. A nil value is null. Zero is the epoch.
func FormatUnix(seconds *uint64) *string {
	if seconds == nil || *seconds > math.MaxInt64 {
		return nil
	}
	formatted := time.Unix(int64(*seconds), 0).UTC().Format(timeLayout)
	return &formatted
}

func formatUnixInt(seconds int64) *string {
	formatted := time.Unix(seconds, 0).UTC().Format(timeLayout)
	return &formatted
}
