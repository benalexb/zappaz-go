package realtime

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
	"github.com/benalexb/zappaz-go/internal/webhooks"
	"github.com/coder/websocket"
	"github.com/google/uuid"
)

// TestRealtimeCloseCodes asserts the §11.1 close codes the other tests do not:
// 1003 for a binary frame, 1008 for a protocol error, 1001 when the server shuts down.
func TestRealtimeCloseCodes(t *testing.T) {
	pool := testdb.New(t)
	hub, srv, cookie := startSession(t, pool, "ada@example.com", WithTimings(Timings{Ping: time.Hour, Refresh: time.Hour}))

	for name, tc := range map[string]struct {
		kind  websocket.MessageType
		frame string
		want  websocket.StatusCode
	}{
		"binary frame":    {websocket.MessageBinary, `{"t":"pong"}`, websocket.StatusUnsupportedData},
		"malformed json":  {websocket.MessageText, `{"t":`, websocket.StatusPolicyViolation},
		"unknown type":    {websocket.MessageText, `{"t":"hello"}`, websocket.StatusPolicyViolation},
		"unknown field":   {websocket.MessageText, `{"t":"pong","x":1}`, websocket.StatusPolicyViolation},
		"emit with event": {websocket.MessageText, `{"t":"emit","event":"","ack":1}`, websocket.StatusPolicyViolation},
		"two documents":   {websocket.MessageText, `{"t":"pong"}{"t":"pong"}`, websocket.StatusPolicyViolation},
	} {
		t.Run(name, func(t *testing.T) {
			client := dial(t, srv, cookie, true)
			readEvent(t, client, "open")
			if err := client.conn.Write(context.Background(), tc.kind, []byte(tc.frame)); err != nil {
				t.Fatal(err)
			}
			if got := closeCode(t, client); got != tc.want {
				t.Fatalf("close %d want %d", got, tc.want)
			}
		})
	}

	t.Run("server shutdown", func(t *testing.T) {
		client := dial(t, srv, cookie, true)
		readEvent(t, client, "open")
		hub.Close()
		if got := closeCode(t, client); got != websocket.StatusGoingAway {
			t.Fatalf("close %d want %d", got, websocket.StatusGoingAway)
		}
	})
}

// TestRealtimeServerEvents asserts each §11.7 event not covered by TestRealtimeSessionFlow
// and TestRealtimeChatOrder on a real socket: presence subscription, typing, conversation
// deletion, webhook log entries and revocation, and app invalidation.
func TestRealtimeServerEvents(t *testing.T) {
	pool := testdb.New(t)
	engine := &eventsEngine{}
	bus := &events.Bus{}
	_, srv, cookie := startSession(t, pool, "ada@example.com", WithBus(bus), WithEngine(engine), WithTimings(Timings{Ping: time.Hour, Refresh: time.Hour}))
	owner := userID(t, pool, "ada@example.com")
	session := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: owner})
	webhookID := uuid.NewString()
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO webhooks (id, wa_session_id, url, enabled, events, headers)
		VALUES ($1, $2, 'https://example.com/hook', true, '{}', '{}')`, webhookID, session.ID); err != nil {
		t.Fatal(err)
	}
	client := dial(t, srv, cookie, true)
	readEvent(t, client, "open")
	conversationID := uuid.NewString()

	// Presence needs a subscription first.
	emit(t, client.conn, 1, "chat.presence.subscribe", fmt.Sprintf(`{"sessionId":%q,"conversationId":%q}`, session.ID, conversationID))
	if ack := readEvent(t, client, "ack"); !strings.Contains(string(ack), `"data":{"ok":false}`) {
		t.Fatalf("presence before subscribe %s", ack)
	}
	emit(t, client.conn, 2, "chat.session.subscribe", fmt.Sprintf(`{"sessionId":%q}`, session.ID))
	readEvent(t, client, "ack")
	state := readEvent(t, client, "chat.session.state")
	if !strings.Contains(string(state), `"connected":true`) {
		t.Fatalf("state %s", state)
	}
	emit(t, client.conn, 3, "chat.presence.subscribe", fmt.Sprintf(`{"sessionId":%q,"conversationId":%q}`, session.ID, conversationID))
	if ack := readEvent(t, client, "ack"); !strings.Contains(string(ack), `"ack":3`) || !strings.Contains(string(ack), `"data":{"ok":true}`) {
		t.Fatalf("presence ack %s", ack)
	}
	if got := engine.presenceCalls(); len(got) != 1 || got[0] != session.ID+"/"+conversationID {
		t.Fatalf("presence calls %v", got)
	}
	emit(t, client.conn, 4, "chat.presence.subscribe", fmt.Sprintf(`{"sessionId":%q,"conversationId":"not-a-uuid"}`, session.ID))
	if ack := readEvent(t, client, "ack"); !strings.Contains(string(ack), `"data":{"ok":false}`) {
		t.Fatalf("presence bad id %s", ack)
	}

	bus.PublishChat(events.ChatChange{SessionID: session.ID, Typing: &events.Typing{ConversationID: conversationID}})
	typing := chatEnvelope(t, readEvent(t, client, "chat.typing"), session.ID)
	if typing["conversationId"] != conversationID || len(typing) != 1 {
		t.Fatalf("typing %v", typing)
	}
	bus.PublishChat(events.ChatChange{SessionID: session.ID, DeletedConversation: &events.DeletedConversation{ConversationID: conversationID, DeletedAt: "2026-06-01T12:00:00.000Z"}})
	deleted := chatEnvelope(t, readEvent(t, client, "chat.conversation.deleted"), session.ID)
	if deleted["conversationId"] != conversationID || deleted["deletedAt"] != "2026-06-01T12:00:00.000Z" {
		t.Fatalf("deleted %v", deleted)
	}

	emit(t, client.conn, 5, "logs.subscribe", fmt.Sprintf(`{"sessionId":%q,"webhookId":%q}`, session.ID, webhookID))
	if ack := readEvent(t, client, "ack"); !strings.Contains(string(ack), `"subscribed":true`) {
		t.Fatalf("logs ack %s", ack)
	}
	event := "messages.upsert"
	logDTO := webhooks.LogDTO{
		ID: uuid.NewString(), WebhookID: webhookID, SessionID: &session.ID, Event: &event,
		CreatedAt: "2026-06-01T12:00:00.000Z", Payload: json.RawMessage(`{}`), Response: json.RawMessage(`null`),
	}
	bus.PublishWebhook(logDTO)
	entry := readEvent(t, client, "logs.entry")
	var gotEntry struct {
		Data struct {
			Version int             `json:"version"`
			Type    string          `json:"type"`
			Data    webhooks.LogDTO `json:"data"`
		} `json:"data"`
	}
	if err := json.Unmarshal(entry, &gotEntry); err != nil {
		t.Fatal(err)
	}
	if gotEntry.Data.Version != 1 || gotEntry.Data.Type != "webhook-log.created" || gotEntry.Data.Data.ID != logDTO.ID || gotEntry.Data.Data.WebhookID != webhookID {
		t.Fatalf("log entry %s", entry)
	}
	// A log for another webhook of the same session is not this socket's subscription.
	other := logDTO
	other.ID, other.WebhookID = uuid.NewString(), uuid.NewString()
	bus.PublishWebhook(other)
	if _, err := pool.Exec(context.Background(), `DELETE FROM webhooks WHERE id = $1`, webhookID); err != nil {
		t.Fatal(err)
	}
	bus.PublishWebhook(logDTO)
	revoked := readEvent(t, client, "logs.revoked")
	if !strings.Contains(string(revoked), fmt.Sprintf(`{"sessionId":%q,"webhookId":%q}`, session.ID, webhookID)) {
		t.Fatalf("revoked %s", revoked)
	}

	bus.PublishApp(context.Background(), events.AppInvalidation{Resource: events.ResourceWebhooks, SessionID: session.ID, WebhookID: webhookID, Deleted: true, OwnerID: owner})
	inv := readEvent(t, client, "app.invalidate")
	var gotInv struct {
		Data map[string]any `json:"data"`
	}
	if err := json.Unmarshal(inv, &gotInv); err != nil {
		t.Fatal(err)
	}
	id, _ := gotInv.Data["eventId"].(string)
	if _, err := uuid.Parse(id); err != nil || gotInv.Data["version"] != float64(1) || gotInv.Data["resource"] != string(events.ResourceWebhooks) ||
		gotInv.Data["sessionId"] != session.ID || gotInv.Data["webhookId"] != webhookID || gotInv.Data["deleted"] != true || len(gotInv.Data) != 6 {
		t.Fatalf("invalidate %s", inv)
	}
	assertNoEvent(t, client, "logs.entry")
}

// TestRealtimeOriginSuppression: the tab that made a change does not receive its own
// app.invalidate; the same user's other tab does, and another user does not (§10, §11.8).
func TestRealtimeOriginSuppression(t *testing.T) {
	pool := testdb.New(t)
	bus := &events.Bus{}
	_, srv, cookie := startSession(t, pool, "ada@example.com", WithBus(bus), WithTimings(Timings{Ping: time.Hour, Refresh: time.Hour}))
	owner := userID(t, pool, "ada@example.com")
	origin := dial(t, srv, cookie, true)
	sibling := dial(t, srv, cookie, true)
	var opened struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(readEvent(t, origin, "open"), &opened); err != nil {
		t.Fatal(err)
	}
	readEvent(t, sibling, "open")

	ctx := events.WithOrigin(context.Background(), events.RealtimeOrigin{SocketID: opened.ID, UserID: owner})
	bus.PublishApp(ctx, events.AppInvalidation{Resource: events.ResourceSessions, SessionID: "s1", OwnerID: owner})
	got := readEvent(t, sibling, "app.invalidate")
	if !strings.Contains(string(got), `"sessionId":"s1"`) {
		t.Fatalf("sibling %s", got)
	}
	// The same socket id with another user is not this tab's change.
	foreign := events.WithOrigin(context.Background(), events.RealtimeOrigin{SocketID: opened.ID, UserID: "someone-else"})
	bus.PublishApp(foreign, events.AppInvalidation{Resource: events.ResourceSessions, SessionID: "s2", OwnerID: owner})
	got = readEvent(t, origin, "app.invalidate")
	if !strings.Contains(string(got), `"sessionId":"s2"`) {
		t.Fatalf("origin tab missed another user's change: %s", got)
	}
	readEvent(t, sibling, "app.invalidate")
	// Another owner's change reaches neither socket of a non-admin user.
	bus.PublishApp(context.Background(), events.AppInvalidation{Resource: events.ResourceSessions, SessionID: "s3", OwnerID: "someone-else"})
	assertNoEvent(t, origin, "app.invalidate")
	assertNoEvent(t, sibling, "app.invalidate")
}

// chatEnvelope checks the §11.7 envelope and returns its data.
func chatEnvelope(t *testing.T, frame []byte, sessionID string) map[string]any {
	t.Helper()
	var got struct {
		Data struct {
			Version    int            `json:"version"`
			EventID    string         `json:"eventId"`
			OccurredAt string         `json:"occurredAt"`
			SessionID  string         `json:"sessionId"`
			Data       map[string]any `json:"data"`
		} `json:"data"`
	}
	if err := json.Unmarshal(frame, &got); err != nil {
		t.Fatal(err)
	}
	env := got.Data
	if _, err := uuid.Parse(env.EventID); err != nil || env.Version != 1 || env.SessionID != sessionID {
		t.Fatalf("envelope %s", frame)
	}
	if _, err := time.Parse("2006-01-02T15:04:05.000Z", env.OccurredAt); err != nil {
		t.Fatalf("occurredAt %s", frame)
	}
	return env.Data
}

// assertNoEvent waits briefly and fails if the named event arrives.
func assertNoEvent(t *testing.T, client *wsClient, name string) {
	t.Helper()
	deadline := time.Now().Add(150 * time.Millisecond)
	for {
		frame, ok := readUntil(t, client, deadline)
		if !ok {
			return
		}
		if strings.Contains(string(frame), `"event":"`+name+`"`) {
			t.Fatalf("unexpected %s: %s", name, frame)
		}
	}
}

type eventsEngine struct {
	mu       sync.Mutex
	presence []string
	acked    []string
}

func (e *eventsEngine) Connected(string) bool { return true }
func (e *eventsEngine) Sync(string) SyncView  { return SyncView{Status: "idle"} }
func (e *eventsEngine) SubscribePresence(_ context.Context, sessionID, conversationID string) (bool, error) {
	e.mu.Lock()
	e.presence = append(e.presence, sessionID+"/"+conversationID)
	e.mu.Unlock()
	return true, nil
}
func (e *eventsEngine) AckSyncError(_ context.Context, sessionID, errorID string) error {
	e.mu.Lock()
	e.acked = append(e.acked, sessionID+"/"+errorID)
	e.mu.Unlock()
	return nil
}

func (e *eventsEngine) presenceCalls() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]string(nil), e.presence...)
}

// calls returns every action performed.
func (e *eventsEngine) calls() []string {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append(append([]string(nil), e.presence...), e.acked...)
}

// An event for one user reaches only that person's tabs that show the session, and no integration.
func TestRealtimeEventForUser(t *testing.T) {
	pool := testdb.New(t)
	bus := &events.Bus{}
	// There is nothing to load for such an event.
	loader := loaderFunc(func(context.Context, events.ChatChange) (ChatSnapshot, error) {
		t.Error("loaded a snapshot")
		return ChatSnapshot{}, nil
	})
	_, srv, cookie := startSession(t, pool, "ada@example.com", WithBus(bus), WithLoader(loader), WithTimings(Timings{Ping: time.Hour, Refresh: time.Hour}))
	owner := userID(t, pool, "ada@example.com")
	session := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: owner}).ID
	exec(t, pool, "UPDATE users SET role = 'ADMIN' WHERE id = $1", owner)
	key := fixtures.APIKey(t, pool, owner).Plaintext
	first, second := subscribed(t, srv, cookie, session), subscribed(t, srv, cookie, session)
	integration := dialKey(t, srv, key)
	readEvent(t, integration, "open")
	subscribe(t, integration, 1, session)
	elsewhere := dial(t, srv, cookie, true)
	readEvent(t, elsewhere, "open")

	publish := func(user string) {
		bus.PublishChat(events.ChatChange{SessionID: session, ForUser: &events.ForUser{
			UserID: user, Event: "chat.translation.updated", Data: map[string]string{"for": user},
		}})
	}
	publish("somebody else")
	publish(owner)
	for _, client := range []*wsClient{first, second} {
		data := chatEnvelope(t, readEvent(t, client, "chat.translation.updated"), session)
		if data["for"] != owner {
			t.Fatalf("%v", data)
		}
	}
	assertNoEvent(t, integration, "chat.translation.updated")
	assertNoEvent(t, elsewhere, "chat.translation.updated")
}

// When the queue drops changes of the session because of an event for one user, all others reload too.
func TestRealtimeEventForUserReload(t *testing.T) {
	setDuration(t, &queryTimeout, time.Minute)
	for name, wait := range map[string]time.Duration{"full": time.Minute, "late": 20 * time.Millisecond} {
		t.Run(name, func(t *testing.T) {
			setDuration(t, &chatWaitMax, wait)
			pool := testdb.New(t)
			bus := &events.Bus{}
			loading, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			loader := loaderFunc(func(context.Context, events.ChatChange) (ChatSnapshot, error) {
				once.Do(func() { close(loading); <-release })
				return ChatSnapshot{}, nil
			})
			_, srv, cookie := startSession(t, pool, "ada@example.com", WithBus(bus), WithLoader(loader), WithTimings(Timings{Ping: time.Hour, Refresh: time.Hour, Resync: time.Millisecond}))
			owner := userID(t, pool, "ada@example.com")
			session := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: owner}).ID
			exec(t, pool, "UPDATE users SET role = 'ADMIN' WHERE id = $1", owner)
			integration := dialKey(t, srv, fixtures.APIKey(t, pool, owner).Plaintext)
			readEvent(t, integration, "open")
			subscribe(t, integration, 1, session)
			subscribed(t, srv, cookie, session)

			bus.PublishChat(events.ChatChange{SessionID: session, MessageID: "m"})
			<-loading
			count := 2
			if name == "full" {
				count = chatQueueMax + 1
			}
			for range count {
				bus.PublishChat(events.ChatChange{SessionID: session, ForUser: &events.ForUser{UserID: owner, Event: "chat.translation.updated"}})
			}
			if name == "late" {
				time.Sleep(2 * wait)
			}
			close(release)
			readEvent(t, integration, "app.resync")
		})
	}
}
