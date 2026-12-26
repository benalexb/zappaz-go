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

// longAfter is the time of a change long after all that the test has stored. A key from shortly before the notice counts as
// that of the new installation.
func longAfter() time.Time { return time.Now().Add(2 * clockTolerance) }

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
			c.identityNotice(t, from, longAfter())
			want(t, "our first message", ours(t, c, "hi again"), "hi again")
			c.both(t, "after")
		})
		t.Run("the contact writes first, notice for "+from.Server, func(t *testing.T) {
			c := newTalk(t)
			c.begin(t)
			c.both(t, "before")
			c.install(t)
			c.identityNotice(t, from, longAfter())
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
			c.identityNotice(t, from, longAfter())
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

			internals(cli.cli).DispatchEvent(&events.IdentityChange{JID: c.from, Timestamp: longAfter(), Implicit: true})
			if got := len(d.list(t, `SELECT their_id FROM whatsmeow_sessions`)); got != len(all)+1 {
				t.Errorf("%d sessions after a change that whatsmeow found in a message", got)
			}
			internals(cli.cli).DispatchEvent(&events.IdentityChange{JID: c.from, Timestamp: longAfter()})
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
		internals(cli.cli).DispatchEvent(&events.IdentityChange{JID: adaLID, Timestamp: longAfter()})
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
	// Not through whatsmeow, which would hide a panic.
	dropOldSessions(t.Context(), "s", cli.cli.Store, &events.IdentityChange{JID: ada, Timestamp: longAfter()})
}

func TestIdentityChangeOfOurOwnPhone(t *testing.T) {
	d := newDeviceDB(t)
	cli := d.paired(t)
	own := []string{"999_1:0", "999_1:7"}
	for _, address := range own {
		storeContact(t, cli.cli.Store, contactData{address, sessionOf("own"), 1, nil})
	}
	for _, from := range []types.JID{ownDevice.ToNonAD(), ownDeviceLID.ToNonAD()} {
		identityNotice(t, cli, from, longAfter())
	}
	d.want(t, `SELECT their_id FROM whatsmeow_sessions ORDER BY 1`, own...)
	identityNotice(t, cli, types.JID{User: ownDeviceLID.User, Device: 7, Server: ownDeviceLID.Server}, longAfter())
	d.want(t, `SELECT their_id FROM whatsmeow_sessions ORDER BY 1`, own[0])
}

// The notice can come after a message of the new installation, or once more. Its session must stay: the contact goes on
// with it.
func TestIdentityChangeKeepsNewSessions(t *testing.T) {
	web, webLID := types.JID{User: ada.User, Device: 12, Server: ada.Server}, types.JID{User: adaLID.User, Device: 12, Server: adaLID.Server}
	for name, run := range map[string]func(t *testing.T, c *talk, installed time.Time){
		"the notice comes again": func(t *testing.T, c *talk, installed time.Time) {
			c.identityNotice(t, ada, installed)
			want(t, "the first message", c.fromAda(t, "one", bundleOf(t, c.us, 1), knownLID)(), "one")
		},
		"the notice comes again after our message": func(t *testing.T, c *talk, installed time.Time) {
			c.identityNotice(t, ada, installed)
			want(t, "our message", c.adaReceives(t, encrypt(t, c.us, adaLID, bundleOf(t, c.ada, 0), text("hi"))), "hi")
		},
		"the message came to the number": func(t *testing.T, c *talk, _ time.Time) {
			want(t, "the first message", c.fromAda(t, "one", bundleOf(t, c.us, 1), unknownLID)(), "one")
			want(t, "the second message", c.fromAda(t, "two", nil, knownLID)(), "two")
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := newTalk(t)
			c.begin(t)
			c.restart(t) // forgets that the first installation is as new as the test
			installed := time.Now()
			c.install(t)
			run(t, c, installed)
			next := c.fromAda(t, "next", nil, knownLID)
			c.identityNotice(t, adaLID, installed)
			want(t, "the next message", next(), "next")
		})
	}
	t.Run("a new linked device", func(t *testing.T) {
		c := newTalk(t)
		phone := newDeviceDB(t).open(t, "")
		pairAs(t, phone, web, webLID)
		c.ada = phone.cli
		attrs := waBinary.Attrs{"from": web, "sender_lid": webLID}
		installed := time.Now()
		want(t, "the first message", c.fromAda(t, "one", bundleOf(t, c.us, 1), attrs)(), "one")
		next := c.fromAda(t, "next", nil, attrs)
		c.identityNotice(t, adaLID, installed)
		want(t, "the next message", next(), "next")
	})
}

// A message to a group stores many sessions in one transaction, in any order. The notice must not make it fail.
func TestIdentityChangeDuringGroupMessage(t *testing.T) {
	d := newDeviceDB(t)
	cli := d.paired(t)
	for _, address := range []string{adaPhoneLID, adaWebLID} {
		storeContact(t, cli.cli.Store, contactData{address, sessionOf("old"), 1, nil})
	}
	tx, err := d.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback(context.Background()) }()
	store := func(address string) {
		t.Helper()
		if _, err := tx.Exec(t.Context(), `UPDATE whatsmeow_sessions SET session=session WHERE their_id=$1`, address); err != nil {
			t.Fatalf("store the session of %s: %v", address, err)
		}
	}
	store(adaWebLID)
	dropped := make(chan struct{})
	go func() {
		defer close(dropped)
		internals(cli.cli).DispatchEvent(&events.IdentityChange{JID: adaLID, Timestamp: longAfter()})
	}()
	d.waitForLock(t)
	store(adaPhoneLID)
	if err := tx.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	<-dropped
	d.wantMoved(t, "after both")
}

// The move holds the rows of both addresses, and a message with a third identity key waits for one of them.
func TestDeleteIdentityDuringMove(t *testing.T) {
	d := newDeviceDB(t)
	cli := d.paired(t)
	device := cli.cli.Store
	storeContact(t, device, contactData{adaPhone, sessionOf("old"), 1, nil})
	storeContact(t, device, contactData{adaPhoneLID, sessionOf("new"), 2, nil})
	d.cut(t, 0, "DELETE ON whatsmeow_sessions", "OLD.their_id = '"+adaPhone+"' AND pg_advisory_xact_lock(82) IS NOT NULL")
	hold, err := d.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hold.Rollback(context.Background()) }()
	if _, err := hold.Exec(t.Context(), `SELECT pg_advisory_xact_lock(82)`); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	done := make(chan error, 2)
	go func() { done <- device.Sessions.MigratePNToLID(ctx, ada, adaLID) }()
	d.waitForLock(t)
	go func() { done <- device.Identities.DeleteIdentity(ctx, adaPhoneLID) }()
	time.Sleep(100 * time.Millisecond) // it waits for the move
	if err := hold.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := <-done; err != nil {
			t.Error(err)
		}
	}
}
