package events

import "context"

type originKey struct{}

// WithOrigin stores the socket that issued the request.
func WithOrigin(ctx context.Context, origin RealtimeOrigin) context.Context {
	return context.WithValue(ctx, originKey{}, origin)
}

// OriginFrom returns the socket stored by WithOrigin.
func OriginFrom(ctx context.Context) (RealtimeOrigin, bool) {
	if ctx == nil {
		return RealtimeOrigin{}, false
	}
	origin, ok := ctx.Value(originKey{}).(RealtimeOrigin)
	return origin, ok
}
