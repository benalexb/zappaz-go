package events

import (
	"context"
	"testing"

	"github.com/benalexb/zappaz-go/internal/webhooks"
)

func TestBusOrderPanicAndOrigin(t *testing.T) {
	bus := &Bus{}
	var got []string
	unsub := bus.SubscribeChat(func(change ChatChange) {
		if change.SessionID == "panic" {
			panic("subscriber blew up")
		}
		got = append(got, "a:"+change.SessionID)
	})
	bus.SubscribeChat(func(change ChatChange) { got = append(got, "b:"+change.SessionID) })
	bus.PublishChat(ChatChange{SessionID: "one"})
	bus.PublishChat(ChatChange{SessionID: "panic"})
	unsub()
	bus.PublishChat(ChatChange{SessionID: "two"})
	if len(got) != 4 || got[0] != "a:one" || got[1] != "b:one" || got[2] != "b:panic" || got[3] != "b:two" {
		t.Fatalf("order %v", got)
	}

	ctx := WithOrigin(context.Background(), RealtimeOrigin{SocketID: "sock", UserID: "user"})
	var inv AppInvalidation
	bus.SubscribeApp(func(change AppInvalidation) { inv = change })
	bus.PublishApp(ctx, AppInvalidation{Resource: ResourceSessions, SessionID: "s"})
	if inv.Origin == nil || inv.Origin.SocketID != "sock" || inv.Origin.UserID != "user" {
		t.Fatalf("origin %+v", inv.Origin)
	}
	explicit := RealtimeOrigin{SocketID: "other", UserID: "user"}
	bus.PublishApp(ctx, AppInvalidation{Resource: ResourceSessions, SessionID: "s", Origin: &explicit})
	if inv.Origin.SocketID != "other" {
		t.Fatalf("explicit origin %s", inv.Origin.SocketID)
	}
	bus.PublishApp(context.Background(), AppInvalidation{Resource: ResourceWebhooks, SessionID: "s"})
	if inv.Origin != nil {
		t.Fatal("background origin")
	}

	var logged int
	bus.SubscribeWebhook(func(WebhookLogCreated) { logged++ })
	bus.PublishWebhook(webhooks.LogDTO{ID: "log", WebhookID: "hook"})
	session := "session"
	bus.PublishWebhook(webhooks.LogDTO{ID: "log", WebhookID: "hook", SessionID: &session})
	if logged != 1 {
		t.Fatalf("logs %d", logged)
	}
}
