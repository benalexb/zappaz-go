package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/chat"
	"github.com/benalexb/zappaz-go/internal/events"
	"github.com/benalexb/zappaz-go/internal/testutil/fixtures"
	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"github.com/coder/websocket"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"google.golang.org/protobuf/proto"
)

const liveJID = "5511888000001@s.whatsapp.net"

// TestStoredChangesReachTheSocket stores messages the way the WhatsApp engine does and reads
// them from a socket of the server that serve builds. The hub's own tests use a fake loader,
// so they passed while the real server had none.
func TestStoredChangesReachTheSocket(t *testing.T) {
	pool := testdb.New(t)
	store := chat.New(pool)
	srv := New(sessionTestConfig(), pool, WithChat(store))
	t.Cleanup(srv.Close)
	insertAccount(t, pool, "live@example.com", "password1", "USER")
	cookie := sessionSignIn(t, srv, "live@example.com")
	session := fixtures.Session(t, pool, fixtures.SessionOpts{UserID: accountID(t, pool, "live@example.com")})
	socket := openChatSocket(t, srv, cookie, session.ID)

	image := liveEnvelope(liveJID, "m1", &waE2E.Message{ImageMessage: &waE2E.ImageMessage{Mimetype: proto.String("image/jpeg"), Caption: proto.String("look")}})
	ref, err := store.StoreMessage(t.Context(), session.ID, image, events.SourceLive, "", "")
	if err != nil || ref == nil {
		t.Fatal(err, ref)
	}
	contact := socket.next(t, "chat.contact.upserted")
	message := socket.next(t, "chat.message.upserted")
	conversation := socket.next(t, "chat.conversation.upserted")
	if message["source"] != "live" {
		t.Fatalf("source %v", message["source"])
	}
	base := "/api/v1/session/" + session.ID + "/conversations/" + ref.ConversationID
	overHTTP := httpData(t, srv, cookie, base)
	if !reflect.DeepEqual(conversation["conversation"], overHTTP) {
		t.Fatalf("conversation\nsocket %v\nhttp   %v", conversation["conversation"], overHTTP)
	}
	if !reflect.DeepEqual(contact["contact"], overHTTP["contact"]) {
		t.Fatalf("contact\nsocket %v\nhttp   %v", contact["contact"], overHTTP["contact"])
	}
	if !reflect.DeepEqual(message["message"], overHTTP["lastMessage"]) {
		t.Fatalf("message\nsocket %v\nhttp   %v", message["message"], overHTTP["lastMessage"])
	}

	media := message["message"].(map[string]any)["media"].(map[string]any)
	events.PublishChat(events.ChatChange{SessionID: session.ID, ConversationID: ref.ConversationID, MessageID: ref.ID, MediaID: media["id"].(string), Source: events.SourceUpdate})
	if got := socket.next(t, "chat.message.upserted"); got["source"] != "update" {
		t.Fatalf("media source %v", got["source"])
	}
	updated := socket.next(t, "chat.media.updated")
	if !reflect.DeepEqual(updated["media"], any(media)) || !reflect.DeepEqual(updated["message"], message["message"]) {
		t.Fatalf("media %v", updated)
	}
	socket.next(t, "chat.conversation.upserted")

	// A message of a broadcast list sends nothing: the next event belongs to the message after it.
	list := liveEnvelope("1700000000@broadcast", "b1", &waE2E.Message{Conversation: proto.String("list")})
	if _, err := store.StoreMessage(t.Context(), session.ID, list, events.SourceLive, "", ""); err != nil {
		t.Fatal(err)
	}
	edit := chat.MessageUpdate{Message: &waE2E.Message{Conversation: proto.String("edited")}}
	if err := store.UpdateMessage(t.Context(), session.ID, image.Key(), edit, ""); err != nil {
		t.Fatal(err)
	}
	edited := socket.next(t, "chat.message.upserted")["message"].(map[string]any)
	if edited["text"] != "edited" || edited["editedAt"] == nil || edited["revision"].(float64) <= 1 {
		t.Fatalf("edited %v", edited)
	}
	socket.next(t, "chat.conversation.upserted")

	// A group is a chat like the others. Its members are not contacts, so it sends no contact.
	if err := store.StoreGroupNames(t.Context(), session.ID, []chat.GroupName{{JID: "120363000000000001@g.us", Name: "Vendas"}}); err != nil {
		t.Fatal(err)
	}
	team := liveEnvelope("120363000000000001@g.us", "g2", &waE2E.Message{Conversation: proto.String("oi")})
	team.Info.Key.Participant = proto.String("1001@lid")
	if _, err := store.StoreMessage(t.Context(), session.ID, team, events.SourceLive, "", ""); err != nil {
		t.Fatal(err)
	}
	said := socket.next(t, "chat.message.upserted")["message"].(map[string]any)
	if said["text"] != "oi" || said["sender"].(map[string]any)["jid"] != "1001@lid" {
		t.Fatalf("group message %v", said)
	}
	shown := socket.next(t, "chat.conversation.upserted")["conversation"].(map[string]any)
	if shown["displayName"] != "Vendas" || shown["isGroup"] != true || shown["unreadCount"].(float64) != 1 {
		t.Fatalf("group %v", shown)
	}
}

type chatSocket struct{ conn *websocket.Conn }

func openChatSocket(t *testing.T, srv *Server, cookie *http.Cookie, sessionID string) chatSocket {
	t.Helper()
	server := httptest.NewServer(srv)
	t.Cleanup(server.Close)
	header := http.Header{"Cookie": {cookie.Name + "=" + cookie.Value}}
	conn, resp, err := websocket.Dial(t.Context(), "ws"+strings.TrimPrefix(server.URL, "http")+"/api/ws", &websocket.DialOptions{HTTPHeader: header})
	if resp != nil && resp.Body != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.CloseNow() })
	conn.SetReadLimit(1 << 20)
	socket := chatSocket{conn: conn}
	frame := fmt.Sprintf(`{"t":"emit","event":"chat.session.subscribe","data":{"sessionId":%q},"ack":1}`, sessionID)
	if err := conn.Write(t.Context(), websocket.MessageText, []byte(frame)); err != nil {
		t.Fatal(err)
	}
	socket.next(t, "chat.session.state")
	return socket
}

// next returns the data of the next event, which must have this name.
func (s chatSocket) next(t *testing.T, name string) map[string]any {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	for {
		_, body, err := s.conn.Read(ctx)
		if err != nil {
			t.Fatalf("waiting for %s: %v", name, err)
		}
		var frame struct {
			T     string `json:"t"`
			Event string `json:"event"`
			Data  struct {
				Data map[string]any `json:"data"`
			} `json:"data"`
		}
		if err := json.Unmarshal(body, &frame); err != nil {
			t.Fatal(err)
		}
		if frame.T != "event" {
			continue
		}
		if frame.Event != name {
			t.Fatalf("event %s, want %s: %s", frame.Event, name, body)
		}
		return frame.Data.Data
	}
}

func liveEnvelope(remote, id string, message *waE2E.Message) *normalize.Envelope {
	return &normalize.Envelope{Info: &waWeb.WebMessageInfo{
		Key:              &waCommon.MessageKey{RemoteJID: proto.String(remote), ID: proto.String(id), FromMe: proto.Bool(false)},
		Message:          message,
		MessageTimestamp: proto.Uint64(1700000000),
		PushName:         proto.String("Ada"),
	}}
}

func httpData(t *testing.T, srv *Server, cookie *http.Cookie, path string) map[string]any {
	t.Helper()
	res := sessionCall(t, srv, http.MethodGet, path, "", cookie, "")
	var body struct {
		Data map[string]any `json:"data"`
	}
	if res.Code != http.StatusOK || json.Unmarshal(res.Body.Bytes(), &body) != nil || body.Data == nil {
		t.Fatalf("GET %s: %d %s", path, res.Code, res.Body)
	}
	return body.Data
}
