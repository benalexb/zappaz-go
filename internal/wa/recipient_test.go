package wa

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"unsafe"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/logging"
	"github.com/coder/websocket"
	"go.mau.fi/whatsmeow"
	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/socket"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/types"
	waLog "go.mau.fi/whatsmeow/util/log"
)

const unregistered = "5511888000001"

// A real whatsmeow client asks the server for a number it does not know, and the server has no account for it.
func TestNumberWithoutWhatsApp(t *testing.T) {
	to := phoneJID(unregistered)
	for name, users := range map[string][]waBinary.Node{
		"not in the answer": nil,
		"without a LID":     {{Tag: "user", Attrs: waBinary.Attrs{"jid": to}}},
	} {
		t.Run(name, func(t *testing.T) {
			logs := logging.Capture(t)
			wire := &fakeWire{users: users}
			sink := &sendSink{}
			hist := &histStore{memStore: memStore{rows: map[string]Row{}}}
			eng := sendEngine(t, "open", wire.client(t), sink, hist, &sendForward{})

			_, err := eng.Send(t.Context(), "s", SendRequest{To: to, Content: textMessage("oi"), Type: "text"})
			requireNotOnWhatsApp(t, err)
			_, err = eng.BlockContact(t.Context(), "s", unregistered)
			requireNotOnWhatsApp(t, err)

			if got := wire.received(); !slices.Equal(got, []string{"iq usync", "iq usync"}) {
				t.Fatal("something else was sent", got)
			}
			if len(sink.stored) != 0 || len(hist.rows) != 0 {
				t.Fatal("a message that was not sent was recorded", sink.stored, hist.rows)
			}
			if out := logs.String(); strings.Contains(out, unregistered) || strings.Contains(out, "ERROR") {
				t.Fatal(out)
			}
		})
	}
}

// The session ends when WhatsApp has the message but has not confirmed it yet. A 4xx would say that nothing was sent.
func TestSessionEndsAfterTheMessage(t *testing.T) {
	to := phoneJID("5511888000002")
	lid := waBinary.Node{Tag: "lid", Attrs: waBinary.Attrs{"val": types.NewJID("777", types.HiddenUserServer)}}
	var eng *Engine
	wire := &fakeWire{
		users:     []waBinary.Node{{Tag: "user", Attrs: waBinary.Attrs{"jid": to}, Content: []waBinary.Node{lid}}},
		onMessage: func() { eng.runtime("s").cancel() },
	}
	eng = sendEngine(t, "open", wire.client(t), &sendSink{}, nil, &sendForward{})
	_, err := eng.Send(t.Context(), "s", SendRequest{To: to, Content: textMessage("oi"), Type: "text"})
	if !isCode(err, http.StatusInternalServerError, apperr.CodeInternalServerError, "Internal server error") || !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if got := wire.received(); !slices.Contains(got, "message") {
		t.Fatal("the message did not leave", got)
	}
}

func requireNotOnWhatsApp(t *testing.T, err error) {
	t.Helper()
	if !isCode(err, http.StatusBadRequest, apperr.CodeRecipientNotOnWhatsApp, "The recipient is not on WhatsApp") || !errors.Is(err, whatsmeow.ErrRecipientNotOnWhatsApp) {
		t.Fatal(err)
	}
}

// fakeWire is a WhatsApp server after the handshake. It answers each user query with the same users, and a message
// not at all.
type fakeWire struct {
	users     []waBinary.Node
	onMessage func()

	mu  sync.Mutex
	got []string
}

func (w *fakeWire) received() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.got)
}

// client returns a production client whose socket is connected to the server.
func (w *fakeWire) client(t *testing.T) Client {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(w.serve))
	t.Cleanup(server.Close)

	quiet := &store.NoopStore{}
	device := &store.Device{ID: &types.JID{User: "1555", Device: 1, Server: types.DefaultUserServer}, LID: types.JID{User: "999", Device: 1, Server: types.HiddenUserServer}}
	device.SetAllStores(quiet)
	device.LIDs, device.Container = quiet, quiet
	cli := whatsmeow.NewClient(device, waLog.Noop)

	frames := socket.NewFrameSocket(waLog.Noop, server.Client())
	frames.URL = "ws" + strings.TrimPrefix(server.URL, "http")
	if err := frames.Connect(context.WithoutCancel(t.Context())); err != nil {
		t.Fatal(err)
	}
	noise := socket.NewNoiseHandshake()
	noise.Start(socket.NoiseStartPattern, frames.Header)
	conn, err := noise.Finish(frames, func(ctx context.Context, data []byte) {
		internals(cli).HandleFrame(ctx, data, nil)
	}, func(context.Context, *socket.NoiseSocket, bool) {})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Stop(true, false) })
	// Stands in for Connect, which only accepts the real server's certificate.
	field := reflect.ValueOf(cli).Elem().FieldByName("socket")
	*(**socket.NoiseSocket)(unsafe.Pointer(field.UnsafeAddr())) = conn
	return &meowClient{cli: cli}
}

func (w *fakeWire) serve(rw http.ResponseWriter, r *http.Request) {
	conn, err := websocket.Accept(rw, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	defer func() { _ = conn.CloseNow() }()
	fromClient, toClient := wireKeys()
	header := len(socket.WAConnHeader)
	var answers uint32
	for count := uint32(0); ; count++ {
		_, frame, err := conn.Read(r.Context())
		if err != nil {
			return
		}
		plain, err := fromClient.Open(nil, wireIV(count), frame[header+socket.FrameLengthSize:], nil)
		header = 0
		if err != nil {
			return
		}
		answer, err := w.answer(plain)
		if err != nil {
			return
		}
		if answer == nil {
			continue
		}
		sealed := toClient.Seal(nil, wireIV(answers), answer, nil)
		answers++
		size := []byte{byte(len(sealed) >> 16), byte(len(sealed) >> 8), byte(len(sealed))}
		if conn.Write(r.Context(), websocket.MessageBinary, append(size, sealed...)) != nil {
			return
		}
	}
}

func (w *fakeWire) answer(plain []byte) ([]byte, error) {
	data, err := waBinary.Unpack(plain)
	if err != nil {
		return nil, err
	}
	node, err := waBinary.Unmarshal(data)
	if err != nil {
		return nil, err
	}
	w.mu.Lock()
	w.got = append(w.got, strings.TrimSpace(node.Tag+" "+node.AttrGetter().OptionalString("xmlns")))
	w.mu.Unlock()
	if node.Tag == "message" {
		w.onMessage()
		return nil, nil
	}
	return waBinary.Marshal(waBinary.Node{
		Tag:   "iq",
		Attrs: waBinary.Attrs{"id": node.Attrs["id"], "type": "result", "from": types.ServerJID},
		Content: []waBinary.Node{{
			Tag:     "usync",
			Content: []waBinary.Node{{Tag: "list", Content: w.users}},
		}},
	})
}

// wireKeys are the keys that both sides have when no key was exchanged.
func wireKeys() (fromClient, toClient cipher.AEAD) {
	keys, err := hkdf.Key(sha256.New, nil, []byte(socket.NoiseStartPattern), "", 64)
	if err != nil {
		panic(err)
	}
	seal := func(key []byte) cipher.AEAD {
		block, err := aes.NewCipher(key)
		if err != nil {
			panic(err)
		}
		aead, err := cipher.NewGCM(block)
		if err != nil {
			panic(err)
		}
		return aead
	}
	return seal(keys[:32]), seal(keys[32:])
}

func wireIV(count uint32) []byte {
	return binary.BigEndian.AppendUint32(make([]byte, 8), count)
}
