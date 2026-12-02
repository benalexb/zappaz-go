package httpapi

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/clock"
	"github.com/benalexb/zappaz-go/internal/limits"
)

type limiter struct {
	windows *limits.Windows
}

func newLimiter(ctx context.Context) *limiter {
	return &limiter{windows: limits.NewWindows(ctx)}
}

func (l *limiter) middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := r.Header.Get("X-Zappaz-Client-Ip")
		if key == "" {
			key = "unknown"
		}
		hit := l.windows.Hit(key, 100, 5*time.Second)
		secs := limits.ResetSeconds(clock.Now(), hit.Reset)
		h := w.Header()
		h.Set("RateLimit-Policy", "100;w=5")
		h.Set("RateLimit-Limit", "100")
		h.Set("RateLimit-Remaining", strconv.Itoa(hit.Remaining))
		if secs > 0 {
			h.Set("RateLimit-Reset", strconv.Itoa(secs))
		}
		if hit.Limited {
			h.Set("Retry-After", strconv.Itoa(secs))
			when := clock.Now().Add(5 * time.Second).Format("15:04:05 GMT-0700 (MST)")
			WriteError(w, r, apperr.RateLimited("Rate limit exceeded. Blocked until "+when+", five seconds."))
			return
		}
		next.ServeHTTP(w, r)
	})
}
