package app

import (
	"context"
	"net/http"
	"time"

	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/limits"
	"github.com/benalexb/zappaz-go/internal/outbound"
	"github.com/benalexb/zappaz-go/internal/webhooks"
	"github.com/jackc/pgx/v5/pgxpool"
)

// webhookPoster adapts the SSRF client. outbound cannot be named from webhooks:
// outbound imports media, media imports events, and events imports webhooks.
type webhookPoster struct{ client *outbound.Client }

func (p webhookPoster) Do(ctx context.Context, req *http.Request, maxBody int64) (*webhooks.PostResult, error) {
	resp, err := p.client.Do(ctx, req, maxBody)
	if resp == nil {
		return nil, err
	}
	return &webhooks.PostResult{Status: resp.Status, Header: resp.Header, Body: resp.Body, Truncated: resp.Truncated}, err
}

func newWebhookDispatcher(pool *pgxpool.Pool, engine webhooks.Runtime, maxBody int64) *webhooks.Dispatcher {
	if maxBody <= 0 {
		maxBody = 8 << 20
	}
	client := outbound.New(outbound.Options{
		Acquire:         limits.AcquireWebhook,
		MaxRequestBytes: maxBody,
	})
	return webhooks.NewDispatcher(pool, engine, webhookPoster{client: client}, webhooks.Publish{
		Log: events.PublishWebhook,
		App: publishWebhookApp,
	})
}

func publishWebhookApp(ctx context.Context, resource, sessionID, webhookID, ownerID string) {
	events.PublishApp(ctx, events.AppInvalidation{
		Resource:  events.Resource(resource),
		SessionID: sessionID,
		WebhookID: webhookID,
		OwnerID:   ownerID,
	})
}

func stopWebhooks(d *webhooks.Dispatcher) {
	if d == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	d.Shutdown(ctx)
}
