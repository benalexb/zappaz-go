package events

import (
	"context"
	"fmt"
	"log/slog"
	"sync"

	"github.com/benalexb/zappaz-go/internal/webhooks"
)

// WebhookLogCreated is a webhook attempt the log viewer can show.
type WebhookLogCreated struct {
	Log webhooks.LogDTO
}

// Bus fans events out in registration order. Publish returns after every subscriber
// has been called. Subscribers must copy what they need and return; a panic is logged
// and does not stop the rest.
type Bus struct {
	mu   sync.Mutex
	next uint64
	chat []sub[ChatChange]
	app  []sub[AppInvalidation]
	logs []sub[WebhookLogCreated]
}

type sub[T any] struct {
	id uint64
	fn func(T)
}

var defaultBus Bus

// Default is the process bus the HTTP server subscribes to.
func Default() *Bus { return &defaultBus }

// PublishChat emits one chat change on the process bus.
func PublishChat(change ChatChange) { Default().PublishChat(change) }

// PublishApp emits one invalidation. A nil Origin is filled from ctx.
func PublishApp(ctx context.Context, inv AppInvalidation) { Default().PublishApp(ctx, inv) }

// PublishWebhook emits one webhook log. A missing session id is a warning and is not emitted.
func PublishWebhook(log webhooks.LogDTO) { Default().PublishWebhook(log) }

// PublishChat emits one chat change.
func (b *Bus) PublishChat(change ChatChange) { fanout(&b.mu, &b.chat, change, "chat") }

// PublishApp emits one invalidation. A nil Origin is filled from ctx.
func (b *Bus) PublishApp(ctx context.Context, inv AppInvalidation) {
	if inv.Origin == nil {
		if origin, ok := OriginFrom(ctx); ok {
			inv.Origin = &origin
		}
	}
	fanout(&b.mu, &b.app, inv, "app")
}

// PublishWebhook emits one webhook log.
func (b *Bus) PublishWebhook(log webhooks.LogDTO) {
	if log.SessionID == nil || *log.SessionID == "" {
		slog.Warn("Failed to publish webhook log created event", "logId", log.ID, "webhookId", log.WebhookID)
		return
	}
	fanout(&b.mu, &b.logs, WebhookLogCreated{Log: log}, "webhook-log")
}

// SubscribeChat registers fn and returns an unsubscribe function.
func (b *Bus) SubscribeChat(fn func(ChatChange)) func() {
	return subscribe(b, &b.chat, fn)
}

// SubscribeApp registers fn and returns an unsubscribe function.
func (b *Bus) SubscribeApp(fn func(AppInvalidation)) func() {
	return subscribe(b, &b.app, fn)
}

// SubscribeWebhook registers fn and returns an unsubscribe function.
func (b *Bus) SubscribeWebhook(fn func(WebhookLogCreated)) func() {
	return subscribe(b, &b.logs, fn)
}

func subscribe[T any](b *Bus, list *[]sub[T], fn func(T)) func() {
	b.mu.Lock()
	b.next++
	id := b.next
	*list = append(*list, sub[T]{id: id, fn: fn})
	b.mu.Unlock()
	return func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		kept := make([]sub[T], 0, len(*list))
		for _, item := range *list {
			if item.id != id {
				kept = append(kept, item)
			}
		}
		*list = kept
	}
}

func fanout[T any](mu *sync.Mutex, list *[]sub[T], value T, name string) {
	mu.Lock()
	current := append([]sub[T]{}, *list...)
	mu.Unlock()
	for _, item := range current {
		func() {
			defer func() {
				if rec := recover(); rec != nil {
					slog.Error("event subscriber panicked", "bus", name, "err", fmt.Sprint(rec))
				}
			}()
			item.fn(value)
		}()
	}
}
