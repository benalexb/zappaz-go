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
	"time"
	"unsafe"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/logging"
	"github.com/benalexb/zappaz-go/internal/wa/jidutil"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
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

// CreateJID writes these numbers in the short form, and a contact can be saved in either. WhatsApp has the account under
// one of them.
func TestNumberWithTwoForms(t *testing.T) {
	for _, tc := range []struct{ given, known string }{
		{"5491112345678", "5491112345678"},
		{"5215512345678", "5215512345678"},
		{"5531987654321", "5531987654321"},
		{"5531987654321@s.whatsapp.net", "553187654321"},
	} {
		t.Run(tc.given, func(t *testing.T) {
			logs := logging.Capture(t)
			wire := &fakeWire{accounts: map[string]string{tc.known: "777"}}
			sink, fwd := &sendSink{}, &sendForward{}
			hist := &histStore{memStore: memStore{rows: map[string]Row{}}}
			eng := sendEngine(t, "open", wire.client(t), sink, hist, fwd)
			to, err := types.ParseJID(jidutil.CreateJID(tc.given))
			if err != nil {
				t.Fatal(err)
			}
			known := phoneJID(tc.known)
			// The answers arrive in the chat of the known number, so a message to quote is there.
			sink.raw = func(_, chat string) (*normalize.Envelope, error) {
				if chat != known.String() {
					return nil, nil
				}
				return sentEnvelope(chat, textMessage("antes"), "Q1", time.Time{}, true, ""), nil
			}

			on, err := eng.IsOnWhatsApp(t.Context(), "s", tc.given)
			if err != nil || !on.IsOnWhatsApp {
				t.Fatal(on, err)
			}
			res, err := eng.Send(t.Context(), "s", SendRequest{To: to, Content: textMessage("oi"), Type: "text", QuotedID: "Q1"})
			if err != nil {
				t.Fatal(err)
			}
			if res.Env.Key().RemoteJID != known.String() || res.Env.OldNumber != to.String() {
				t.Fatal(res.Env.Key(), res.Env.OldNumber)
			}
			if id := res.Env.Info.Message.GetExtendedTextMessage().GetContextInfo().GetStanzaID(); id != "Q1" {
				t.Fatal("the quote is lost", id)
			}
			if len(sink.stored) != 1 || len(fwd.events) != 1 || len(hist.rows) != 1 || hist.rows[0].recipient != known.String() {
				t.Fatal(sink.stored, fwd.events, hist.rows)
			}
			sent := 0
			for _, node := range wire.received() {
				if node == "message" {
					sent++
				}
			}
			if sent != 1 {
				t.Fatal(wire.received())
			}
			// whatsmeow asks for the account of the number before it changes the list.
			for _, block := range []func(context.Context, string, string) (StatusMessage, error){eng.BlockContact, eng.UnblockContact} {
				if _, err := block(t.Context(), "s", tc.given); err != nil {
					t.Fatal(err)
				}
			}
			if out := logs.String(); strings.Contains(out, "ERROR") || strings.Contains(out, to.User) {
				t.Fatal(out)
			}
		})
	}
}

// The answer names the account of each number. Only the numbers that were asked for count.
func TestKnownNumber(t *testing.T) {
	const short, long = "541112345678", "5491112345678"
	row := func(lid, number string, in bool) types.IsOnWhatsAppResponse {
		return types.IsOnWhatsAppResponse{IsIn: in, JID: types.NewJID(lid, types.HiddenUserServer), PhoneNumber: phoneJID(number)}
	}
	for name, tc := range map[string]struct {
		rows []types.IsOnWhatsAppResponse
		want string
	}{
		"only the other form":          {[]types.IsOnWhatsAppResponse{row("777", short, false), row("777", long, true)}, long},
		"only the given form":          {[]types.IsOnWhatsAppResponse{row("777", short, true), row("777", long, false)}, short},
		"one number for both forms":    {[]types.IsOnWhatsAppResponse{row("777", long, true), row("777", long, true)}, long},
		"one account under both forms": {[]types.IsOnWhatsAppResponse{row("777", short, true), row("777", long, true)}, long},
		"two accounts":                 {[]types.IsOnWhatsAppResponse{row("888", long, true), row("777", short, true)}, short},
		"no account":                   {[]types.IsOnWhatsAppResponse{row("777", short, false), row("777", long, false)}, ""},
		"another number":               {[]types.IsOnWhatsAppResponse{row("777", "541199999999", true)}, ""},
		"no number":                    {[]types.IsOnWhatsAppResponse{{IsIn: true, JID: types.NewJID("777", types.HiddenUserServer)}}, ""},
		"no answer":                    {nil, ""},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := knownNumber(t.Context(), &lookupClient{rows: tc.rows}, phoneJID(short), whatsmeow.ErrRecipientNotOnWhatsApp)
			if got.User != tc.want || (tc.want == "") != errors.Is(err, whatsmeow.ErrRecipientNotOnWhatsApp) {
				t.Fatal(got, err)
			}
		})
	}
}

// An unanswered question is not an answer. A number with one form is not asked for again.
func TestLookupFails(t *testing.T) {
	cli := &lookupClient{err: errors.New("rate limited")}
	cli.sendErr = whatsmeow.ErrRecipientNotOnWhatsApp
	eng := sendEngine(t, "open", cli, &sendSink{}, nil, &sendForward{})
	_, err := eng.Send(t.Context(), "s", SendRequest{To: phoneJID("541112345678"), Content: textMessage("oi"), Type: "text"})
	if !isCode(err, http.StatusInternalServerError, apperr.CodeInternalServerError, "Internal server error") || !errors.Is(err, cli.err) {
		t.Fatal(err)
	}
	if len(cli.sent) != 1 || !slices.Equal(cli.phones, []string{"+541112345678", "+5491112345678"}) {
		t.Fatal(cli.sent, cli.phones)
	}
	_, err = eng.Send(t.Context(), "s", SendRequest{To: phoneJID("14155552671"), Content: textMessage("oi"), Type: "text"})
	requireNotOnWhatsApp(t, err)
}

type lookupClient struct {
	sendClient
	rows   []types.IsOnWhatsAppResponse
	err    error
	phones []string
}

func (c *lookupClient) IsOnWhatsApp(_ context.Context, phones []string) ([]types.IsOnWhatsAppResponse, error) {
	c.phones = phones
	return c.rows, c.err
}

func requireNotOnWhatsApp(t *testing.T, err error) {
	t.Helper()
	if !isCode(err, http.StatusBadRequest, apperr.CodeRecipientNotOnWhatsApp, "The recipient is not on WhatsApp") || !errors.Is(err, whatsmeow.ErrRecipientNotOnWhatsApp) {
		t.Fatal(err)
	}
}

// fakeWire is a WhatsApp server after the handshake. It answers a user query from accounts, or always with users when
// there are none. It confirms a message, unless onMessage takes it.
type fakeWire struct {
	users     []waBinary.Node
	accounts  map[string]string // number to LID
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
		if w.onMessage != nil {
			w.onMessage()
			return nil, nil
		}
		return waBinary.Marshal(waBinary.Node{Tag: "ack", Attrs: waBinary.Attrs{"id": node.Attrs["id"], "class": "message", "t": "1700000000"}})
	}
	if node.AttrGetter().OptionalString("xmlns") == "blocklist" {
		return waBinary.Marshal(waBinary.Node{Tag: "iq", Attrs: waBinary.Attrs{"id": node.Attrs["id"], "type": "result", "from": types.ServerJID}, Content: []waBinary.Node{{Tag: "list"}}})
	}
	users := w.users
	if w.accounts != nil {
		usync := node.GetChildByTag("usync")
		list := usync.GetChildByTag("list")
		users = w.lookup(list.GetChildren())
	}
	return waBinary.Marshal(waBinary.Node{
		Tag:   "iq",
		Attrs: waBinary.Attrs{"id": node.Attrs["id"], "type": "result", "from": types.ServerJID},
		Content: []waBinary.Node{{
			Tag:     "usync",
			Content: []waBinary.Node{{Tag: "list", Content: users}},
		}},
	})
}

// lookup knows only the exact number of an account, both by JID and as a contact.
func (w *fakeWire) lookup(asked []waBinary.Node) []waBinary.Node {
	var out []waBinary.Node
	for _, user := range asked {
		jid := user.AttrGetter().OptionalJIDOrEmpty("jid")
		if contact, ok := user.GetOptionalChildByTag("contact"); ok {
			query, _ := contact.Content.([]byte)
			number := strings.TrimSuffix(strings.TrimPrefix(string(query), "+"), "@"+types.LegacyUserServer)
			attrs, answer := waBinary.Attrs{"pn_jid": phoneJID(number)}, "out"
			if lid := w.accounts[number]; lid != "" {
				attrs["jid"], answer = types.NewJID(lid, types.HiddenUserServer), "in"
			}
			out = append(out, waBinary.Node{Tag: "user", Attrs: attrs, Content: []waBinary.Node{{Tag: "contact", Attrs: waBinary.Attrs{"type": answer}, Content: query}}})
		} else if lid := w.accounts[jid.User]; lid != "" {
			out = append(out, waBinary.Node{Tag: "user", Attrs: waBinary.Attrs{"jid": jid}, Content: []waBinary.Node{
				{Tag: "lid", Attrs: waBinary.Attrs{"val": types.NewJID(lid, types.HiddenUserServer)}},
			}})
		}
	}
	return out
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
