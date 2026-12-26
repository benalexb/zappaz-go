package wa

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

// identityNotice is what WhatsApp sends when a contact has a new identity key.
func identityNotice(t *testing.T, cli *meowClient, from types.JID, at time.Time) {
	t.Helper()
	internals(cli.cli).HandleEncryptNotification(t.Context(), &waBinary.Node{
		Tag: "notification", Attrs: waBinary.Attrs{"from": from, "type": "encrypt", "t": fmt.Sprint(at.Unix())},
		Content: []waBinary.Node{{Tag: "identity"}},
	})
}

func (c *talk) identityNotice(t *testing.T, from types.JID, at time.Time) {
	t.Helper()
	identityNotice(t, &meowClient{cli: c.us}, from, at)
}

// Not parallel, like all tests with libsignal.
func TestContactReinstalls(t *testing.T) {
	// ours is a message to the contact with the stored session, or with the keys from the server when there is none.
	ours := func(t *testing.T, c *talk, s string) string {
		t.Helper()
		if len(c.list(t, `SELECT their_id FROM whatsmeow_sessions`)) > 0 {
			return c.toAda(t, s)
		}
		return c.adaReceives(t, encrypt(t, c.us, adaLID, bundleOf(t, c.ada, 0), text(s)))
	}
	for _, from := range []types.JID{ada, adaLID} {
		t.Run("we write first, notice for "+from.Server, func(t *testing.T) {
			c := newTalk(t)
			c.begin(t)
			c.both(t, "before")
			c.install(t)
			c.identityNotice(t, from, time.Now())
			want(t, "our first message", ours(t, c, "hi again"), "hi again")
			c.both(t, "after")
		})
		t.Run("the contact writes first, notice for "+from.Server, func(t *testing.T) {
			c := newTalk(t)
			c.begin(t)
			c.both(t, "before")
			c.install(t)
			c.identityNotice(t, from, time.Now())
			want(t, "the first message", c.fromAda(t, "new phone", bundleOf(t, c.us, 1), knownLID)(), "new phone")
			c.both(t, "after")
		})
		// whatsmeow handles the notice in another goroutine than the messages. The contact uses the keys of our device for
		// one session only, so we could not read her second message without the session of the first.
		t.Run("the notice comes after a message, for "+from.Server, func(t *testing.T) {
			c := newTalk(t)
			c.begin(t)
			c.both(t, "before")
			installed := time.Now()
			c.install(t)
			want(t, "the first message", c.fromAda(t, "new phone", bundleOf(t, c.us, 1), knownLID)(), "new phone")
			second := c.fromAda(t, "second", nil, knownLID)
			c.identityNotice(t, from, installed)
			want(t, "the second message", second(), "second")
			c.both(t, "after")

			c.install(t) // and once more
			c.identityNotice(t, from, time.Now().Add(time.Second))
			want(t, "our first message", ours(t, c, "hi again"), "hi again")
			c.both(t, "after the next installation")
		})
	}
}

func TestIdentityChangeDropsOldSessions(t *testing.T) {
	const bobPhoneLID, similar = "1002_1:0", "100121:0" // 1001_1:0 as a pattern fits the second one too
	addresses := func(kind string, of ...string) (out []string) {
		for _, address := range of {
			out = append(out, kind+" "+address)
		}
		return out
	}
	all := []string{adaPhoneLID, adaWebLID, bobPhoneLID, similar, adaPhone, adaWeb}
	for name, c := range map[string]struct {
		from types.JID
		left []string
	}{
		"a new phone":                            {ada, []string{bobPhoneLID, similar}},
		"a new phone, notice for the LID":        {adaLID, []string{bobPhoneLID, similar}},
		"a linked device":                        {types.JID{User: adaLID.User, Device: 7, Server: adaLID.Server}, []string{adaPhoneLID, bobPhoneLID, similar, adaPhone}},
		"a contact without a known phone number": {types.NewJID("1002", types.HiddenUserServer), []string{adaPhoneLID, adaWebLID, similar, adaPhone, adaWeb}},
		"a stranger":                             {bob, all},
		"another server":                         {types.NewJID("1001", types.BotServer), all},
	} {
		t.Run(name, func(t *testing.T) {
			d := newDeviceDB(t)
			cli := d.paired(t)
			device := cli.cli.Store
			if err := device.LIDs.PutLIDMapping(t.Context(), adaLID, ada); err != nil {
				t.Fatal(err)
			}
			for _, address := range all {
				storeContact(t, device, contactData{address, sessionOf("old"), 1, nil})
			}
			storeContact(t, device, contactData{address: adaPhoneLID, key: senderKeyOf(1)})
			other := d.open(t, "")
			pairAs(t, other, types.JID{User: "1666", Device: 1, Server: types.DefaultUserServer}, types.JID{User: "888", Device: 1, Server: types.HiddenUserServer})
			storeContact(t, other.cli.Store, contactData{adaPhoneLID, sessionOf("other"), 2, nil})

			internals(cli.cli).DispatchEvent(&events.IdentityChange{JID: c.from, Timestamp: time.Now(), Implicit: true})
			if got := len(d.list(t, `SELECT their_id FROM whatsmeow_sessions`)); got != len(all)+1 {
				t.Errorf("%d sessions after a change that whatsmeow found in a message", got)
			}
			internals(cli.cli).DispatchEvent(&events.IdentityChange{JID: c.from, Timestamp: time.Now()})
			left := slices.Clone(c.left)
			slices.Sort(left)
			d.want(t, `SELECT 'left ' || their_id FROM whatsmeow_sessions WHERE our_jid LIKE '1555%' ORDER BY their_id COLLATE "C"`, addresses("left", left...)...)
			d.want(t, `SELECT 'left ' || their_id FROM whatsmeow_identity_keys WHERE our_jid LIKE '1555%' ORDER BY their_id COLLATE "C"`, addresses("left", left...)...)
			d.want(t, `SELECT their_id FROM whatsmeow_sessions WHERE our_jid LIKE '1666%'`, adaPhoneLID)
			d.want(t, `SELECT sender_id FROM whatsmeow_sender_keys`, adaPhoneLID) // new ones come with the next group message
		})
	}
}

// The _ of a LID is no pattern.
func TestDeleteIdentityOfOneAddress(t *testing.T) {
	d := newDeviceDB(t)
	device := d.paired(t).cli.Store
	for _, address := range []string{adaPhoneLID, "100121:0"} {
		storeContact(t, device, contactData{address: address, identity: 1})
	}
	if err := device.Identities.DeleteIdentity(t.Context(), adaPhoneLID); err != nil {
		t.Fatal(err)
	}
	d.want(t, `SELECT their_id FROM whatsmeow_identity_keys`, "100121:0")
}

// A move that reads the old session before the notice deletes it must not store it under the LID afterwards.
func TestIdentityChangeDuringMove(t *testing.T) {
	d := newDeviceDB(t)
	cli := d.paired(t)
	device := cli.cli.Store
	if err := device.LIDs.PutLIDMapping(t.Context(), adaLID, ada); err != nil {
		t.Fatal(err)
	}
	storeContact(t, device, contactData{adaPhone, sessionOf("old"), 1, nil})
	d.cut(t, 0, "INSERT ON whatsmeow_sessions", "pg_advisory_xact_lock(82) IS NOT NULL")
	hold, err := d.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hold.Rollback(context.Background()) }() // or the pool never closes
	if _, err := hold.Exec(t.Context(), `SELECT pg_advisory_xact_lock(82)`); err != nil {
		t.Fatal(err)
	}
	moved, dropped := make(chan error, 1), make(chan struct{})
	go func() { moved <- device.Sessions.MigratePNToLID(t.Context(), ada, adaLID) }()
	d.waitForLock(t)
	go func() {
		defer close(dropped)
		internals(cli.cli).DispatchEvent(&events.IdentityChange{JID: adaLID, Timestamp: time.Now()})
	}()
	select {
	case <-dropped:
		t.Error("the notice did not wait for the move")
	case <-time.After(100 * time.Millisecond):
	}
	if err := hold.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-moved; err != nil {
		t.Error(err)
	}
	<-dropped
	d.wantMoved(t, "after both")
}

func TestIdentityChangeAfterLogout(t *testing.T) {
	cli := newDeviceDB(t).paired(t)
	if err := cli.Delete(t.Context()); err != nil {
		t.Fatal(err)
	}
	identityNotice(t, cli, ada, time.Now())
}
