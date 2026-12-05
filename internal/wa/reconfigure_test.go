package wa

import (
	"context"
	"errors"
	"sync"
	"testing"

	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

// TestReconfigureRunningSession: a config edit on a running session takes effect on the
// next event, without a reconnect (§14.10 "config edits applied live").
func TestReconfigureRunningSession(t *testing.T) {
	cli := &recClient{fakeClient: newFake(true)}
	opener := &countingOpener{cli: cli}
	sink := &memSink{}
	eng := NewWith(Deps{
		Store: &memStore{rows: map[string]Row{
			"s": {ID: "s", UserID: "u", Enabled: true, Status: "close", DisplayName: "n", Config: Config{ClientConnectionName: "ZappaZ"}},
		}},
		Opener:  opener,
		Sink:    sink,
		Forward: &recForward{},
	})
	t.Cleanup(func() { eng.Stop(context.Background()) })
	if err := eng.Connect(t.Context(), "s"); err != nil {
		t.Fatal(err)
	}
	cli.emit(&events.Connected{})
	if got := cli.presence(); len(got) != 1 || got[0] {
		t.Fatalf("presence before reconfigure %v", got)
	}

	group := textEvent(types.NewJID("120363000000000001", types.GroupServer), "g1", "oi", false)
	group.Info.IsGroup = true
	if !cli.emit(group) || len(sink.sources()) != 1 {
		t.Fatalf("group message before reconfigure: stored %v", sink.sources())
	}
	caller := types.NewJID("5511888000001", types.DefaultUserServer)
	offer := func(id string) *events.CallOffer {
		return &events.CallOffer{
			BasicCallMeta: types.BasicCallMeta{From: caller, CallID: id},
			Data:          &waBinary.Node{Tag: "offer"},
		}
	}
	cli.emit(offer("c1"))
	if cli.rejectedID != "" {
		t.Fatalf("call rejected before reconfigure: %s", cli.rejectedID)
	}

	eng.Reconfigure("s", Config{ClientConnectionName: "ZappaZ", IgnoreGroups: true, RejectCalls: true, MarkOnlineOnConnect: true}, "novo")

	group2 := textEvent(types.NewJID("120363000000000001", types.GroupServer), "g2", "oi", false)
	group2.Info.IsGroup = true
	if !cli.emit(group2) || len(sink.sources()) != 1 {
		t.Fatalf("ignoreGroups not applied: stored %v", sink.sources())
	}
	if !cli.emit(textEvent(caller, "d1", "oi", false)) || len(sink.sources()) != 2 {
		t.Fatalf("direct message after reconfigure: stored %v", sink.sources())
	}
	cli.emit(offer("c2"))
	if cli.rejectedID != "c2" || cli.rejectedFrom != caller.String() {
		t.Fatalf("rejectCalls not applied: %s %s", cli.rejectedFrom, cli.rejectedID)
	}
	// whatsmeow's own reconnect reuses the client, so markOnlineOnConnect must come from the live config.
	cli.emit(&events.Disconnected{})
	cli.emit(&events.Connected{})
	if got := cli.presence(); len(got) != 2 || !got[1] {
		t.Fatalf("markOnlineOnConnect not applied: %v", got)
	}
	if opener.count() != 1 {
		t.Fatalf("reconfigure reopened the client: %d opens", opener.count())
	}
	rt := eng.runtime("s")
	rt.mu.Lock()
	name := rt.displayName
	rt.mu.Unlock()
	if name != "novo" {
		t.Fatalf("display name %q", name)
	}
}

// TestLocalLogout drives Engine.Logout on an open session: WhatsApp is told to unlink,
// then the device is deleted and the session's messages are cleared (§12.7 completeLogout).
func TestLocalLogout(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct {
		name string
		err  error
	}{
		{name: "success"},
		{name: "remote error still cleans up", err: errors.New("unlink failed")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cli := &recClient{fakeClient: newFake(true), logoutErr: tc.err}
			cli.user = "5511888000009@s.whatsapp.net"
			sink := &recSink{}
			eng := NewWith(Deps{
				Store: &memStore{rows: map[string]Row{
					"s": {ID: "s", UserID: "u", Enabled: true, Status: "close", DisplayName: "n", Config: Config{ClientConnectionName: "ZappaZ"}},
				}},
				Opener:  &countingOpener{cli: cli},
				Sink:    sink,
				Forward: &recForward{},
			})
			t.Cleanup(func() { eng.Stop(context.Background()) })
			if err := eng.Connect(ctx, "s"); err != nil {
				t.Fatal(err)
			}
			cli.emit(&events.Connected{})
			if status, _ := eng.Status("s"); status != "open" {
				t.Fatalf("status %s", status)
			}

			err := eng.Logout(ctx, "s")
			if !errors.Is(err, tc.err) {
				t.Fatalf("logout error %v want %v", err, tc.err)
			}
			logouts, disconnects := cli.calls()
			if logouts != 1 || disconnects < 1 {
				t.Fatalf("logout calls %d disconnects %d", logouts, disconnects)
			}
			if !cli.deleted() {
				t.Fatal("device was not deleted")
			}
			if sink.count() != 1 {
				t.Fatalf("messages cleared %d times", sink.count())
			}
			if status, _ := eng.Status("s"); status != "close" {
				t.Fatalf("status %s", status)
			}
			rt := eng.runtime("s")
			rt.mu.Lock()
			jid, connected, disconnected, client := rt.jid, rt.connected, rt.disconnected, rt.client
			rt.mu.Unlock()
			if jid != "" || connected != nil || disconnected == nil || client != nil {
				t.Fatalf("jid %q connected %v disconnected %v client %v", jid, connected, disconnected, client != nil)
			}
			// A late event from the dropped client must not reopen the session.
			cli.emit(&events.Connected{})
			if status, _ := eng.Status("s"); status != "close" {
				t.Fatalf("stale event reopened the session: %s", status)
			}
		})
	}
}

// TestRemoteLogoutDoesNotCallLogout: when the phone removed the device, whatsmeow already
// unlinked it, so completeLogout(remote=true) must not call Logout again (§12.7).
func TestRemoteLogoutDoesNotCallLogout(t *testing.T) {
	cli := &recClient{fakeClient: newFake(true)}
	sink := &recSink{}
	eng := NewWith(Deps{
		Store: &memStore{rows: map[string]Row{
			"s": {ID: "s", UserID: "u", Enabled: true, Status: "close", DisplayName: "n", Config: Config{ClientConnectionName: "ZappaZ"}},
		}},
		Opener:  &countingOpener{cli: cli},
		Sink:    sink,
		Forward: &recForward{},
	})
	t.Cleanup(func() { eng.Stop(context.Background()) })
	if err := eng.Connect(t.Context(), "s"); err != nil {
		t.Fatal(err)
	}
	cli.emit(&events.Connected{})
	cli.emit(&events.LoggedOut{Reason: events.ConnectFailureLoggedOut})
	if logouts, _ := cli.calls(); logouts != 0 {
		t.Fatalf("remote logout called Logout %d times", logouts)
	}
	if !cli.deleted() || sink.count() != 1 {
		t.Fatalf("deleted %v cleared %d", cli.deleted(), sink.count())
	}
}

// recClient records the calls the shared fake does not.
type recClient struct {
	*fakeClient
	callMu      sync.Mutex
	logouts     int
	disconnects int
	presences   []bool
	logoutErr   error
}

func (c *recClient) Logout(context.Context) error {
	c.callMu.Lock()
	defer c.callMu.Unlock()
	c.logouts++
	return c.logoutErr
}

func (c *recClient) Disconnect() {
	c.callMu.Lock()
	c.disconnects++
	c.callMu.Unlock()
}

func (c *recClient) SendPresence(_ context.Context, available bool) error {
	c.callMu.Lock()
	c.presences = append(c.presences, available)
	c.callMu.Unlock()
	return nil
}

func (c *recClient) calls() (logouts, disconnects int) {
	c.callMu.Lock()
	defer c.callMu.Unlock()
	return c.logouts, c.disconnects
}

func (c *recClient) presence() []bool {
	c.callMu.Lock()
	defer c.callMu.Unlock()
	return append([]bool(nil), c.presences...)
}

type countingOpener struct {
	mu    sync.Mutex
	cli   Client
	opens int
}

func (o *countingOpener) Open(context.Context, string, string, func() (string, bool), func(error) bool) (Client, string, error) {
	o.mu.Lock()
	o.opens++
	o.mu.Unlock()
	return o.cli, "", nil
}

func (o *countingOpener) count() int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.opens
}
