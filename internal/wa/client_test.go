package wa

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/socket"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
	waLog "go.mau.fi/whatsmeow/util/log"
)

// A server that accepts the connection and never answers the websocket upgrade must not block a connect for good.
// whatsmeow uses one HTTP client before the login and another one after it.
// Not parallel: libsignal sets up its global logger on first use, without a lock.
func TestConnectToSilentServer(t *testing.T) {
	for name, paired := range map[string]bool{"before the login": false, "logged in": true} {
		t.Run(name, func(t *testing.T) {
			ln, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = ln.Close() }()
			opener := &meowOpener{container: sqlstore.NewWithDB(nil, "postgres", waLog.Noop), socketTimeout: 100 * time.Millisecond}
			opened, _, err := opener.Open(t.Context(), "s", "", nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			cli := opened.(*meowClient).cli
			cli.MessengerConfig = &whatsmeow.MessengerConfig{WebsocketURL: "ws://" + ln.Addr().String()}
			cli.InitialAutoReconnect = false // return the error instead of trying again in the background
			if paired {
				cli.Store.ID = &types.JID{User: "1555", Device: 1, Server: types.DefaultUserServer}
			}
			done := make(chan error, 1)
			go func() { done <- opened.Connect() }()
			select {
			case err := <-done:
				if !errors.Is(err, socket.ErrDialFailed) {
					t.Fatalf("connect %v", err)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("the connect did not end")
			}
		})
	}
}

// The first connection attempt fails while a logout, a disable, a delete or Stop waits for it. whatsmeow then
// reconnects in the background, and the call must end that. Otherwise the client connects as a deleted device, or
// after the shutdown.
// Not parallel, and the first client is opened alone, for the reason above.
func TestEndedClientStaysClosed(t *testing.T) {
	ends := map[string]func(*Engine) error{
		"logout":  func(e *Engine) error { return e.Logout(context.Background(), "s") },
		"disable": func(e *Engine) error { return e.Unload(context.Background(), "s", UnloadDisable) },
		"delete":  func(e *Engine) error { return e.Unload(context.Background(), "s", UnloadDelete) },
		"stop": func(e *Engine) error {
			e.Stop(context.Background())
			return nil
		},
	}
	if _, _, err := (&unreliableOpener{}).Open(t.Context(), "s", "", nil, nil); err != nil {
		t.Fatal(err)
	}
	for name, end := range ends {
		t.Run(name, func(t *testing.T) {
			var wg sync.WaitGroup
			for range 25 { // the race has more than one outcome
				wg.Go(func() { testEndedClient(t, end, name == "stop") })
			}
			wg.Wait()
		})
	}
}

// With hold, the server accepts the later connections and stays silent. Otherwise it refuses them all.
func testEndedClient(t *testing.T, end func(*Engine) error, hold bool) {
	var attempts, open atomic.Int32
	first, gate := make(chan struct{}), make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		open.Add(1)
		defer open.Add(-1)
		switch {
		case attempts.Add(1) == 1:
			close(first)
			<-gate
		case hold:
			if ws, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true}); err == nil {
				for err == nil {
					_, _, err = ws.Read(r.Context())
				}
				_ = ws.CloseNow()
			}
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	store := &rowStore{memStore: memStore{rows: map[string]Row{"s": {ID: "s", Enabled: true, Status: "close", DeviceJID: "device"}}}}
	opener := &unreliableOpener{url: "ws" + strings.TrimPrefix(srv.URL, "http")}
	eng := NewWith(Deps{Store: store, Devices: &recDevices{}, Opener: opener, Sink: &recSink{}, Forward: &recForward{}})
	defer eng.Stop(context.Background())
	connected := make(chan error, 1)
	go func() { connected <- eng.Connect(context.Background(), "s") }()
	<-first
	ended := make(chan error, 1)
	go func() { ended <- end(eng) }()
	time.Sleep(20 * time.Millisecond) // let it wait for the attempt
	close(gate)
	if err := <-ended; err != nil && !errors.Is(err, whatsmeow.ErrNotConnected) {
		t.Errorf("end %v", err)
	}
	if err := <-connected; err != nil {
		t.Errorf("connect %v", err)
	}
	for deadline := time.Now().Add(5 * time.Second); ; {
		before := attempts.Load()
		time.Sleep(30 * time.Millisecond)
		if attempts.Load() == before && open.Load() == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Errorf("the client goes on: %d attempts, %d connections", attempts.Load(), open.Load())
			opener.cli.EnableAutoReconnect = false
			opener.cli.Disconnect()
			return
		}
	}
}

// unreliableOpener opens a paired whatsmeow client for another server, without a database.
type unreliableOpener struct {
	url string
	cli *whatsmeow.Client
}

func (o *unreliableOpener) Open(ctx context.Context, id, device string, payload func() (string, bool), reconnect func(error) bool) (Client, string, error) {
	inner := &meowOpener{container: sqlstore.NewWithDB(nil, "postgres", waLog.Noop), socketTimeout: 5 * time.Second}
	opened, _, err := inner.Open(ctx, id, "", payload, reconnect)
	if err != nil {
		return nil, "", fmt.Errorf("open: %w", err)
	}
	o.cli = opened.(*meowClient).cli
	o.cli.Log = waLog.Noop
	o.cli.MessengerConfig = &whatsmeow.MessengerConfig{WebsocketURL: o.url}
	o.cli.Store.ID = &types.JID{User: "1555", Device: 1, Server: types.DefaultUserServer}
	hook := o.cli.AutoReconnectHook
	o.cli.AutoReconnectHook = func(err error) bool {
		o.cli.AutoReconnectErrors = 0 // try again at once
		return hook(err)
	}
	return keptClient{opened}, device, nil
}

// keptClient does not delete its device, which needs a database.
type keptClient struct{ Client }

func (keptClient) Delete(context.Context) error { return nil }
