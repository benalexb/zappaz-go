package wa

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"go.mau.fi/libsignal/ecc"
	"go.mau.fi/libsignal/groups"
	"go.mau.fi/libsignal/groups/ratchet"
	groupRecord "go.mau.fi/libsignal/groups/state/record"
	"go.mau.fi/libsignal/keys/identity"
	"go.mau.fi/libsignal/keys/prekey"
	"go.mau.fi/libsignal/protocol"
	"go.mau.fi/libsignal/state/record"
	"go.mau.fi/libsignal/util/optional"
	"go.mau.fi/whatsmeow"
	waBinary "go.mau.fi/whatsmeow/binary"
	"go.mau.fi/whatsmeow/proto/waE2E"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	"google.golang.org/protobuf/proto"
)

const (
	adaPhone, adaPhoneLID = "5511888000001:0", "1001_1:0" // the Signal addresses of Ada's phone
	adaWeb, adaWebLID     = "5511888000001:7", "1001_1:7" // and of one of her linked devices
	group                 = "120363000000000001@g.us"
)

// cutMoves makes the next moves of Ada's session fail when they commit. Nothing else deletes a session here.
func (d *deviceDB) cutMoves(t *testing.T, times int) {
	t.Helper()
	d.cut(t, times, "DELETE ON whatsmeow_sessions", "OLD.their_id = '"+adaPhone+"'")
}

// sessionOf is a session record with these states, the one in use first. Only their root keys matter here.
func sessionOf(states ...string) []byte {
	var out record.SessionStructure
	for i, name := range states {
		state := &record.StateStructure{RootKey: []byte(name)}
		if i == 0 {
			out.SessionState = state
		} else {
			out.PreviousStates = append(out.PreviousStates, state)
		}
	}
	return store.SignalProtobufSerializer.Session.Serialize(&out)
}

func senderKeyOf(ids ...uint32) []byte {
	var out groupRecord.SenderKeyStructure
	for _, id := range ids {
		out.SenderKeyStates = append(out.SenderKeyStates, &groupRecord.SenderKeyStateStructure{KeyID: id})
	}
	return store.SignalProtobufSerializer.SenderKeyRecord.Serialize(&out)
}

// moved lists what is stored for a contact: the address and, in order, the states of a session or the IDs of a sender key.
func (d *deviceDB) moved(t *testing.T) []string {
	t.Helper()
	return slices.Concat(
		d.list(t, `SELECT concat_ws(' ', 'session', their_id, convert_from(decode(j #>> '{SessionState,RootKey}', 'base64'), 'UTF8'),
			(SELECT string_agg(convert_from(decode(p ->> 'RootKey', 'base64'), 'UTF8'), ' ' ORDER BY n)
			 FROM jsonb_array_elements(nullif(j -> 'PreviousStates', 'null')) WITH ORDINALITY AS x (p, n)))
			FROM whatsmeow_sessions, LATERAL (SELECT convert_from(session, 'UTF8')::jsonb) AS s (j) ORDER BY 1`),
		d.list(t, `SELECT concat_ws(' ', 'identity', their_id, get_byte(identity, 0)) FROM whatsmeow_identity_keys ORDER BY 1`),
		d.list(t, `SELECT concat_ws(' ', 'key', sender_id, (SELECT string_agg(p ->> 'KeyID', ' ' ORDER BY n)
			 FROM jsonb_array_elements(nullif(convert_from(sender_key, 'UTF8')::jsonb -> 'SenderKeyStates', 'null')) WITH ORDINALITY AS x (p, n)))
			FROM whatsmeow_sender_keys ORDER BY 1`),
	)
}

func (d *deviceDB) wantMoved(t *testing.T, when string, want ...string) {
	t.Helper()
	if got := d.moved(t); !slices.Equal(got, want) {
		t.Errorf("%s:\n got %q\nwant %q", when, got, want)
	}
}

// contactData is what whatsmeow stores for one device of a contact.
type contactData struct {
	address  string
	session  []byte
	identity byte
	key      []byte
}

func storeContact(t *testing.T, device *store.Device, data contactData) {
	t.Helper()
	if data.session != nil {
		if err := device.Sessions.PutSession(t.Context(), data.address, data.session); err != nil {
			t.Fatal(err)
		}
	}
	if data.identity != 0 {
		if err := device.Identities.PutIdentity(t.Context(), data.address, [32]byte{data.identity}); err != nil {
			t.Fatal(err)
		}
	}
	if data.key != nil {
		if err := device.SenderKeys.PutSenderKey(t.Context(), group, data.address, data.key); err != nil {
			t.Fatal(err)
		}
	}
}

// Not parallel, like all tests with libsignal: it sets up its global logger on first use, without a lock.
func TestFailedMoveIsRepeated(t *testing.T) {
	old := contactData{adaPhone, sessionOf("old"), 1, senderKeyOf(1)}
	untouched, done := []string{"session " + adaPhone + " old", "identity " + adaPhone + " 1", "key " + adaPhone + " 1"},
		[]string{"session " + adaPhoneLID + " old", "identity " + adaPhoneLID + " 1", "key " + adaPhoneLID + " 1"}

	t.Run("at once", func(t *testing.T) {
		d := newDeviceDB(t)
		device := d.paired(t).cli.Store
		storeContact(t, device, old)
		d.cutMoves(t, 1)
		if err := device.Sessions.MigratePNToLID(t.Context(), ada, adaLID); err != nil {
			t.Error(err)
		}
		d.wantMoved(t, "after a connection that was cut", done...)
	})
	t.Run("when it is needed again", func(t *testing.T) {
		d := newDeviceDB(t)
		device := d.paired(t).cli.Store
		storeContact(t, device, old)
		d.cutMoves(t, 2)
		if err := device.Sessions.MigratePNToLID(t.Context(), ada, adaLID); !transient(err) {
			t.Errorf("the failed move returned %v", err)
		}
		d.wantMoved(t, "after the failed move", untouched...)
		if err := device.Sessions.MigratePNToLID(t.Context(), ada, adaLID); err != nil {
			t.Error(err)
		}
		d.wantMoved(t, "after the next one", done...)
	})
	// The rows under the phone number are changed before they move, in the same transaction.
	t.Run("with newer data under the LID", func(t *testing.T) {
		d := newDeviceDB(t)
		device := d.paired(t).cli.Store
		storeContact(t, device, old)
		storeContact(t, device, contactData{adaPhoneLID, sessionOf("new"), 2, senderKeyOf(2)})
		before := d.moved(t)
		d.cutMoves(t, 2)
		if err := device.Sessions.MigratePNToLID(t.Context(), ada, adaLID); err == nil {
			t.Error("the connection was not cut")
		}
		d.wantMoved(t, "after the failed move", before...)
	})
	// A user who gives up on a request while it sends its first message to a contact.
	t.Run("after a cancelled context", func(t *testing.T) {
		d := newDeviceDB(t)
		device := d.paired(t).cli.Store
		storeContact(t, device, old)
		gone, cancel := context.WithCancel(t.Context())
		cancel()
		if err := device.Sessions.MigratePNToLID(gone, ada, adaLID); err == nil {
			t.Error("moved without a context")
		}
		d.wantMoved(t, "after the cancelled move", untouched...)
		if err := device.Sessions.MigratePNToLID(t.Context(), ada, adaLID); err != nil {
			t.Error(err)
		}
		d.wantMoved(t, "after the next one", done...)
	})
}

// After a failed move whatsmeow goes on with the LID and stores new sessions there. The next move must not replace them,
// on the same client and on a new one, which knows nothing of the failure.
func TestMoveKeepsWhatIsUnderTheLID(t *testing.T) {
	tooManyStates := func(name string, count int) (out []string) {
		for i := range count {
			out = append(out, fmt.Sprintf("%s%d", name, i))
		}
		return out
	}
	many := slices.Concat([]string{"new0", "old0"}, tooManyStates("new", 40)[1:])
	for name, c := range map[string]struct {
		old, under []contactData
		want       []string
	}{
		"all kinds": {
			[]contactData{{adaPhone, sessionOf("old", "older"), 1, senderKeyOf(1, 2)}},
			[]contactData{{adaPhoneLID, sessionOf("new", "newer"), 1, senderKeyOf(3, 4)}},
			[]string{"session " + adaPhoneLID + " new old newer older", "identity " + adaPhoneLID + " 1", "key " + adaPhoneLID + " 3 1 4 2"},
		},
		"only a session":    {[]contactData{{adaPhone, sessionOf("old"), 0, nil}}, nil, []string{"session " + adaPhoneLID + " old"}},
		"only an identity":  {[]contactData{{adaPhone, nil, 1, nil}}, nil, []string{"identity " + adaPhoneLID + " 1"}},
		"only a sender key": {[]contactData{{adaPhone, nil, 0, senderKeyOf(1)}}, nil, []string{"key " + adaPhoneLID + " 1"}},
		"another device of the contact": {
			[]contactData{{adaPhone, sessionOf("phone"), 1, senderKeyOf(1)}, {adaWeb, sessionOf("web"), 2, senderKeyOf(2)}},
			[]contactData{{adaWebLID, sessionOf("web2"), 2, senderKeyOf(3)}},
			[]string{
				"session " + adaPhoneLID + " phone", "session " + adaWebLID + " web2 web",
				"identity " + adaPhoneLID + " 1", "identity " + adaWebLID + " 2", "key " + adaPhoneLID + " 1", "key " + adaWebLID + " 3 2",
			},
		},
		// A new identity means that the contact has installed WhatsApp again. No old session of that device works then.
		"new identity": {
			[]contactData{{adaPhone, sessionOf("old"), 1, senderKeyOf(1)}},
			[]contactData{{adaPhoneLID, sessionOf("new"), 2, nil}},
			[]string{"session " + adaPhoneLID + " new", "identity " + adaPhoneLID + " 2", "key " + adaPhoneLID + " 1"},
		},
		"new identity without a session": {
			[]contactData{{adaPhone, sessionOf("old"), 1, nil}, {adaWeb, sessionOf("web"), 1, nil}},
			[]contactData{{adaPhoneLID, nil, 2, nil}},
			[]string{"session " + adaWebLID + " web", "identity " + adaPhoneLID + " 2", "identity " + adaWebLID + " 1"},
		},
		"as many states as libsignal keeps": {
			[]contactData{{adaPhone, sessionOf(tooManyStates("old", 41)...), 1, senderKeyOf(1, 2, 3, 4, 5)}},
			[]contactData{{adaPhoneLID, sessionOf(tooManyStates("new", 41)...), 1, senderKeyOf(6, 7, 8, 9, 10)}},
			[]string{"session " + adaPhoneLID + " " + strings.Join(many, " "), "identity " + adaPhoneLID + " 1", "key " + adaPhoneLID + " 6 1 7 8 9"},
		},
		"empty sender keys": {
			[]contactData{{adaPhone, nil, 0, senderKeyOf()}, {adaWeb, nil, 0, senderKeyOf(1)}},
			[]contactData{{adaPhoneLID, nil, 0, senderKeyOf(2)}, {adaWebLID, nil, 0, senderKeyOf()}},
			[]string{"key " + adaPhoneLID + " 2", "key " + adaWebLID + " 1"},
		},
	} {
		for _, restart := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, new client %v", name, restart), func(t *testing.T) {
				d := newDeviceDB(t)
				device := d.paired(t).cli.Store
				for _, data := range c.old {
					storeContact(t, device, data)
				}
				lost, cancel := context.WithCancel(t.Context())
				cancel()
				if err := device.Sessions.MigratePNToLID(lost, ada, adaLID); err == nil {
					t.Fatal("the move did not fail")
				}
				for _, data := range c.under {
					storeContact(t, device, data)
				}
				if restart {
					device = d.open(t, ownDevice.String()).cli.Store
				}
				if err := device.Sessions.MigratePNToLID(t.Context(), ada, adaLID); err != nil {
					t.Error(err)
				}
				d.wantMoved(t, "after the next move", c.want...)
			})
		}
	}
}

// The app has many devices in the same tables, and they can have the same contacts and groups.
func TestMoveLeavesOtherRows(t *testing.T) {
	d := newDeviceDB(t)
	device, other := d.paired(t).cli.Store, d.open(t, "")
	pairAs(t, other, types.JID{User: "1666", Device: 1, Server: types.DefaultUserServer}, types.JID{User: "888", Device: 1, Server: types.HiddenUserServer})
	storeContact(t, device, contactData{adaPhone, sessionOf("old"), 1, senderKeyOf(1)})
	storeContact(t, device, contactData{adaPhoneLID, nil, 1, nil})
	storeContact(t, other.cli.Store, contactData{adaPhone, sessionOf("other old"), 1, senderKeyOf(3)})
	storeContact(t, other.cli.Store, contactData{adaPhoneLID, sessionOf("other new"), 2, senderKeyOf(4)})
	// The key of another group, only under the LID.
	if err := device.SenderKeys.PutSenderKey(t.Context(), "120363000000000002@g.us", adaPhoneLID, senderKeyOf(2)); err != nil {
		t.Fatal(err)
	}
	if err := device.Sessions.MigratePNToLID(t.Context(), ada, adaLID); err != nil {
		t.Fatal(err)
	}
	d.wantMoved(t, "after the move of one device",
		"session "+adaPhoneLID+" old", "session "+adaPhoneLID+" other new", "session "+adaPhone+" other old",
		"identity "+adaPhoneLID+" 1", "identity "+adaPhoneLID+" 2", "identity "+adaPhone+" 1",
		"key "+adaPhoneLID+" 1", "key "+adaPhoneLID+" 2", "key "+adaPhoneLID+" 4", "key "+adaPhone+" 3")
}

// A record that libsignal cannot read is worth nothing, wherever it is.
func TestMoveWithBrokenRecords(t *testing.T) {
	good, bad := "good", "\x01"
	for name, c := range map[string]struct{ old, under, want string }{
		"under the phone number": {bad, good, good}, "under the LID": {good, bad, good}, "both": {"\x02", bad, bad},
		"without a state": {"{}", good, good}, "without a state under the LID": {good, "{}", good},
	} {
		t.Run(name, func(t *testing.T) {
			d := newDeviceDB(t)
			device := d.paired(t).cli.Store
			for address, value := range map[string]string{adaPhone: c.old, adaPhoneLID: c.under} {
				data := contactData{address, []byte(value), 0, []byte(value)}
				if value == good {
					data.session, data.key = sessionOf(good), senderKeyOf(1)
				}
				storeContact(t, device, data)
			}
			if err := device.Sessions.MigratePNToLID(t.Context(), ada, adaLID); err != nil {
				t.Fatal(err)
			}
			session, err := device.Sessions.GetSession(t.Context(), adaPhoneLID)
			if err != nil {
				t.Fatal(err)
			}
			key, err := device.SenderKeys.GetSenderKey(t.Context(), group, adaPhoneLID)
			if err != nil {
				t.Fatal(err)
			}
			wantSession, wantKey := c.want, c.want
			if c.want == good {
				wantSession, wantKey = string(sessionOf(good)), string(senderKeyOf(1))
			}
			if string(session) != wantSession || string(key) != wantKey {
				t.Errorf("session %q, sender key %q", session, key)
			}
			d.want(t, `SELECT their_id FROM whatsmeow_sessions UNION SELECT sender_id FROM whatsmeow_sender_keys`, adaPhoneLID)
		})
	}
}

// A contact is looked at once for each client, also when there was nothing to move and when it can never be moved.
func TestMoveRunsOnce(t *testing.T) {
	for name, stored := range map[string]bool{"moved": true, "nothing to move": false} {
		t.Run(name, func(t *testing.T) {
			d := newDeviceDB(t)
			device := d.paired(t).cli.Store
			if stored {
				storeContact(t, device, contactData{address: adaWeb, session: sessionOf("web")})
			}
			if err := device.Sessions.MigratePNToLID(t.Context(), ada, adaLID); err != nil {
				t.Fatal(err)
			}
			// It would be moved by another query. Another device of the contact counts as the same contact.
			storeContact(t, device, contactData{address: adaPhone, session: sessionOf("late")})
			for _, pn := range []types.JID{ada, {User: ada.User, Device: 7, Server: ada.Server}} {
				if err := device.Sessions.MigratePNToLID(t.Context(), pn, adaLID); err != nil {
					t.Error(err)
				}
			}
			d.want(t, `SELECT their_id FROM whatsmeow_sessions WHERE their_id LIKE '%:0'`, adaPhone)
		})
	}
	for name, bad := range unstorable {
		t.Run("refused address, "+name, func(t *testing.T) {
			device := newDeviceDB(t).paired(t).cli.Store
			for i := range 3 {
				err := device.Sessions.MigratePNToLID(t.Context(), types.NewJID(bad, types.DefaultUserServer), adaLID)
				if (err != nil) != (i == 0) {
					t.Errorf("call %d returned %v", i, err)
				}
			}
		})
	}
}

// Without the wait, the second one finds no session under the LID yet and makes a new one, which then replaces the
// session that is being moved.
func TestMoveInAnotherGoroutine(t *testing.T) {
	d := newDeviceDB(t)
	device := d.paired(t).cli.Store
	storeContact(t, device, contactData{address: adaPhone, session: sessionOf("old")})
	d.cut(t, 0, "INSERT ON whatsmeow_sessions", "pg_advisory_xact_lock(82) IS NOT NULL") // waits for the test at its end
	hold, err := d.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = hold.Rollback(context.Background()) }() // or the pool never closes
	if _, err := hold.Exec(t.Context(), `SELECT pg_advisory_xact_lock(82)`); err != nil {
		t.Fatal(err)
	}
	move := func(contact, lid types.JID) chan error {
		done := make(chan error, 1)
		go func() { done <- device.Sessions.MigratePNToLID(t.Context(), contact, lid) }()
		return done
	}
	first := move(ada, adaLID)
	d.waitForLock(t)
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	if err := device.Sessions.MigratePNToLID(gone, ada, adaLID); err == nil {
		t.Error("a cancelled call reports the move as done")
	}
	if err := <-move(bob, bobLID); err != nil { // another contact does not wait
		t.Error(err)
	}
	second := move(ada, adaLID)
	select {
	case err := <-second:
		t.Errorf("the second one returned %v before the first", err)
		second <- err
	case <-time.After(100 * time.Millisecond):
	}
	if err := hold.Rollback(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-first; err != nil {
		t.Error(err)
	}
	if err := <-second; err != nil {
		t.Error(err)
	}
	d.wantMoved(t, "after both", "session "+adaPhoneLID+" old")
}

// waitForLock waits until another connection to this database waits for a lock.
func (d *deviceDB) waitForLock(t *testing.T) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); len(d.list(t, `SELECT 'waits' FROM pg_stat_activity
		WHERE datname = current_database() AND wait_event_type = 'Lock'`)) == 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("nothing waits for a lock")
		}
	}
}

// A message to the LID does not ask for a move, so it can store its session during one. An earlier state of that session
// would use a message key a second time, and the contact would drop the message.
func TestMoveDuringUseOfTheLID(t *testing.T) {
	d := newDeviceDB(t)
	device := d.paired(t).cli.Store
	storeContact(t, device, contactData{adaPhone, sessionOf("old"), 1, senderKeyOf(1)})
	storeContact(t, device, contactData{adaPhoneLID, sessionOf("new"), 1, senderKeyOf(2)})
	use, err := d.pool.Begin(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = use.Rollback(context.Background()) }() // or the pool never closes
	for query, value := range map[string][]byte{
		`UPDATE whatsmeow_sessions SET session = $1 WHERE their_id = '` + adaPhoneLID + `'`:        sessionOf("newer"),
		`UPDATE whatsmeow_sender_keys SET sender_key = $1 WHERE sender_id = '` + adaPhoneLID + `'`: senderKeyOf(3),
	} {
		if _, err := use.Exec(t.Context(), query, value); err != nil {
			t.Fatal(err)
		}
	}
	done := make(chan error, 1)
	go func() { done <- device.Sessions.MigratePNToLID(t.Context(), ada, adaLID) }()
	d.waitForLock(t)
	if err := use.Commit(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Error(err)
	}
	d.wantMoved(t, "after both", "session "+adaPhoneLID+" newer old", "identity "+adaPhoneLID+" 1", "key "+adaPhoneLID+" 3 1")
}

func TestMoveAfterDelete(t *testing.T) {
	d := newDeviceDB(t)
	cli := d.paired(t)
	device, sessions := cli.cli.Store, cli.cli.Store.Sessions // a call that whatsmeow started before the logout
	storeContact(t, device, contactData{adaPhone, sessionOf("old"), 1, senderKeyOf(1)})
	d.cutMoves(t, 2)
	if err := sessions.MigratePNToLID(t.Context(), ada, adaLID); err == nil {
		t.Fatal("the connection was not cut")
	}
	if err := cli.Delete(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := sessions.MigratePNToLID(t.Context(), ada, adaLID); err != nil {
		t.Error(err)
	}
	d.wantMoved(t, "after the logout")
	if err := device.Sessions.MigratePNToLID(t.Context(), ada, adaLID); err == nil {
		t.Error("a deleted device still moves")
	}
}

// The move handles every table that whatsmeow keys by a Signal address: identity keys, sender keys and sessions. A new
// table that has such a column needs a place in both of its queries.
func TestTablesWithSignalAddresses(t *testing.T) {
	d := newDeviceDB(t)
	d.want(t, `SELECT table_name FROM information_schema.tables WHERE table_name LIKE 'whatsmeow\_%' ORDER BY 1`,
		"whatsmeow_app_state_mutation_macs", "whatsmeow_app_state_sync_keys", "whatsmeow_app_state_version",
		"whatsmeow_chat_settings", "whatsmeow_contacts", "whatsmeow_device", "whatsmeow_event_buffer",
		"whatsmeow_identity_keys", "whatsmeow_lid_map", "whatsmeow_message_secrets", "whatsmeow_nct_salt",
		"whatsmeow_pre_keys", "whatsmeow_privacy_tokens", "whatsmeow_retry_buffer", "whatsmeow_sender_keys",
		"whatsmeow_sessions", "whatsmeow_version")
}

// talk is a conversation of our device with the phone of a contact. Both are whatsmeow clients with their own database,
// and messages go through whatsmeow's own code, without a socket.
type talk struct {
	*deviceDB
	us, ada *whatsmeow.Client
	sent    int
}

func newTalk(t *testing.T) *talk {
	t.Helper()
	d := newDeviceDB(t)
	c := &talk{deviceDB: d, us: d.paired(t).cli}
	c.us.AutomaticMessageRerequestFromPhone = false
	c.install(t)
	return c
}

// install gives the contact a phone with a new identity.
func (c *talk) install(t *testing.T) {
	t.Helper()
	phone := newDeviceDB(t).open(t, "")
	pairAs(t, phone, ada, adaLID)
	c.ada = phone.cli
	c.ada.AutomaticMessageRerequestFromPhone = false
}

// restart opens our device again, as a new connect does.
func (c *talk) restart(t *testing.T) {
	t.Helper()
	c.us = c.open(t, ownDevice.String()).cli
	c.us.AutomaticMessageRerequestFromPhone = false
}

func (c *talk) id() string {
	c.sent++
	return fmt.Sprintf("M%d", c.sent)
}

func plaintextOf(t *testing.T, message *waE2E.Message) []byte {
	t.Helper()
	raw, err := proto.Marshal(message)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// bundleOf is what the server gives out for a new session with a device.
func bundleOf(t *testing.T, cli *whatsmeow.Client, device uint32) *prekey.Bundle {
	t.Helper()
	key, err := cli.Store.PreKeys.GenOnePreKey(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	signed := cli.Store.SignedPreKey
	return prekey.NewBundle(cli.Store.RegistrationID, device, optional.NewOptionalUint32(key.KeyID), signed.KeyID,
		ecc.NewDjbECPublicKey(*key.Pub), ecc.NewDjbECPublicKey(*signed.Pub), *signed.Signature,
		identity.NewKey(ecc.NewDjbECPublicKey(*cli.Store.IdentityKey.Pub)))
}

// encrypt uses the stored session, or makes a new one when there is a bundle.
func encrypt(t *testing.T, cli *whatsmeow.Client, to types.JID, bundle *prekey.Bundle, message *waE2E.Message) waBinary.Node {
	t.Helper()
	enc, _, err := internals(cli).EncryptMessageForDevice(t.Context(), plaintextOf(t, message), to, bundle, waBinary.Attrs{}, nil)
	if err != nil {
		t.Fatalf("encrypt for %s: %v", to, err)
	}
	return *enc
}

func text(s string) *waE2E.Message { return &waE2E.Message{Conversation: proto.String(s)} }

// receive gives a message stanza to whatsmeow and returns the text that comes out, or "undecryptable".
func receive(t *testing.T, cli *whatsmeow.Client, attrs waBinary.Attrs, content ...waBinary.Node) string {
	t.Helper()
	got := "nothing"
	handler := cli.AddEventHandler(func(evt any) {
		switch evt := evt.(type) {
		case *events.Message:
			got = evt.Message.GetConversation()
		case *events.UndecryptableMessage:
			got = "undecryptable"
		}
	})
	defer cli.RemoveEventHandler(handler)
	attrs["t"], attrs["type"] = fmt.Sprint(time.Now().Unix()), "text"
	internals(cli).HandleEncryptedMessage(t.Context(), &waBinary.Node{Tag: "message", Attrs: attrs, Content: content})
	return got
}

// fromAda encrypts a message of the contact with her stored session, or with a new one when there is a bundle. The
// attributes say how WhatsApp addresses it.
func (c *talk) fromAda(t *testing.T, s string, bundle *prekey.Bundle, attrs waBinary.Attrs) (deliver func() string) {
	t.Helper()
	enc := encrypt(t, c.ada, ownDeviceLID, bundle, text(s))
	id := c.id()
	return func() string {
		t.Helper()
		stanza := waBinary.Attrs{"id": id}
		for name, value := range attrs {
			stanza[name] = value
		}
		return receive(t, c.us, stanza, enc)
	}
}

var (
	unknownLID = waBinary.Attrs{"from": ada}
	knownLID   = waBinary.Attrs{"from": ada, "sender_lid": adaLID}
	onlyLID    = waBinary.Attrs{"from": adaLID}
)

// toAda sends to the phone number as whatsmeow does, with the session that is stored.
func (c *talk) toAda(t *testing.T, s string) string {
	t.Helper()
	nodes, _, err := internals(c.us).EncryptMessageForDevices(t.Context(), []types.JID{ada}, "x", plaintextOf(t, text(s)), nil, waBinary.Attrs{})
	if err != nil {
		t.Fatal(err)
	}
	if len(nodes) != 1 {
		return "not encrypted"
	}
	return c.adaReceives(t, nodes[0].GetChildren()[0])
}

func (c *talk) adaReceives(t *testing.T, enc waBinary.Node) string {
	t.Helper()
	return receive(t, c.ada, waBinary.Attrs{"id": c.id(), "from": ownDeviceLID}, enc)
}

func want(t *testing.T, step, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("%s: got %q, want %q", step, got, want)
	}
}

// begin makes a session under the phone number, before the LID is known.
func (c *talk) begin(t *testing.T) {
	t.Helper()
	want(t, "the first message", c.fromAda(t, "hello", bundleOf(t, c.us, 1), unknownLID)(), "hello")
	want(t, "the first answer", c.toAda(t, "hi"), "hi")
	c.want(t, `SELECT their_id FROM whatsmeow_sessions`, adaPhone)
}

// both checks that messages arrive in both directions, more than once, so that both sides use new keys.
func (c *talk) both(t *testing.T, when string) {
	t.Helper()
	for i := range 3 {
		s := fmt.Sprintf("%s %d", when, i)
		want(t, "from the contact", c.fromAda(t, s, nil, knownLID)(), s)
		want(t, "to the contact", c.toAda(t, s), s)
	}
	c.want(t, `SELECT their_id FROM whatsmeow_sessions`, adaPhoneLID)
}

func TestMessagesAfterFailedMove(t *testing.T) {
	// The move works on the second try, so not even the message that needed it is lost.
	t.Run("a connection that was cut", func(t *testing.T) {
		c := newTalk(t)
		c.begin(t)
		c.cutMoves(t, 1)
		c.both(t, "after the cut")
		c.restart(t)
		c.both(t, "after the restart")
	})
	t.Run("a connection that was cut before a send", func(t *testing.T) {
		c := newTalk(t)
		c.begin(t)
		c.us.StoreLIDPNMapping(t.Context(), adaLID, ada)
		c.cutMoves(t, 1)
		want(t, "to the contact", c.toAda(t, "one"), "one")
		c.both(t, "after the cut")
	})
	// The contact sends the message again when it gets the retry receipt, from the same session.
	t.Run("no new session", func(t *testing.T) {
		for _, restart := range []bool{false, true} {
			c := newTalk(t)
			c.begin(t)
			c.cutMoves(t, 2)
			want(t, "during the failure", c.fromAda(t, "one", nil, knownLID)(), "undecryptable")
			if restart {
				c.restart(t)
			}
			want(t, "sent again", c.fromAda(t, "one", nil, knownLID)(), "one")
			c.both(t, "after the failure")
		}
	})
	// We make a new session under the LID, and the contact has sent a message with the old one before she gets it.
	t.Run("a new session from us", func(t *testing.T) {
		for _, answered := range []bool{false, true} {
			c := newTalk(t)
			c.begin(t)
			c.cutMoves(t, 2)
			internals(c.us).MigrateSessionStore(t.Context(), ada, adaLID)
			want(t, "with the new session", c.adaReceives(t, encrypt(t, c.us, adaLID, bundleOf(t, c.ada, 0), text("one"))), "one")
			if answered {
				want(t, "the answer to the LID", c.fromAda(t, "two", nil, onlyLID)(), "two")
			}
			c.restart(t)
			want(t, "to the contact", c.toAda(t, "three"), "three")
			c.both(t, "after the failure")
		}
	})
	t.Run("a new session from us and a message that crosses it", func(t *testing.T) {
		for _, restart := range []bool{false, true} {
			c := newTalk(t)
			c.begin(t)
			c.cutMoves(t, 2)
			internals(c.us).MigrateSessionStore(t.Context(), ada, adaLID)
			fresh := encrypt(t, c.us, adaLID, bundleOf(t, c.ada, 0), text("one"))
			crossing := c.fromAda(t, "two", nil, knownLID)
			want(t, "with the new session", c.adaReceives(t, fresh), "one")
			answer := c.fromAda(t, "three", nil, knownLID)
			if restart {
				c.restart(t)
			}
			want(t, "with the old session", crossing(), "two")
			want(t, "the answer", answer(), "three")
			c.both(t, "after the failure")
		}
	})
	t.Run("a new session from the contact", func(t *testing.T) {
		for _, restart := range []bool{false, true} {
			c := newTalk(t)
			c.begin(t)
			c.cutMoves(t, 2)
			want(t, "with the new session", c.fromAda(t, "one", bundleOf(t, c.us, 1), knownLID)(), "one")
			if restart {
				c.restart(t)
			}
			c.both(t, "after the failure")
		}
	})
	// libsignal refuses the old session with the new identity key, and the new session with the old one.
	t.Run("a new identity", func(t *testing.T) {
		for _, restart := range []bool{false, true} {
			c := newTalk(t)
			c.begin(t)
			c.install(t)
			c.cutMoves(t, 2)
			want(t, "with the new identity", c.fromAda(t, "one", bundleOf(t, c.us, 1), knownLID)(), "one")
			if restart {
				c.restart(t)
			}
			c.both(t, "after the failure")
		}
	})
}

// The phone number can have the newer session, without any failure: we know a contact from a group that hides phone
// numbers, and write to another group of hers that shows them before WhatsApp has told us that it is the same person. whatsmeow's move is right
// then, and a move that only kept what is under the LID would lose the session that the contact uses.
func TestMoveOfNewerSession(t *testing.T) {
	c := newTalk(t)
	want(t, "from the group", c.fromAda(t, "one", bundleOf(t, c.us, 1), onlyLID)(), "one")
	fresh := encrypt(t, c.us, ada, bundleOf(t, c.ada, 0), text("two"))
	c.want(t, `SELECT their_id FROM whatsmeow_sessions ORDER BY 1`, adaPhoneLID, adaPhone)
	crossing := c.fromAda(t, "three", nil, knownLID) // before she gets the new session
	want(t, "to the number", c.adaReceives(t, fresh), "two")
	want(t, "with the session of the group", crossing(), "three")
	c.both(t, "after the move")
}

// Two sessions with a contact, also without a failure: she wrote to us before we knew her LID, and SendMessage to her
// number uses the LID. Both stay in use while messages cross, and each message tries the wrong one first at some point.
func TestBothSessionsAfterMove(t *testing.T) {
	// toGroup encrypts for the number, as a message to a group with phone numbers does. It moves the contact.
	toGroup := func(t *testing.T, c *talk, s string) waBinary.Node {
		t.Helper()
		nodes, _, err := internals(c.us).EncryptMessageForDevices(t.Context(), []types.JID{ada}, "x", plaintextOf(t, text(s)), nil, waBinary.Attrs{})
		if err != nil || len(nodes) != 1 {
			t.Fatalf("%d messages, %v", len(nodes), err)
		}
		return nodes[0].GetChildren()[0]
	}
	t.Run("messages in order", func(t *testing.T) {
		c := newTalk(t)
		c.begin(t)
		c.us.StoreLIDPNMapping(t.Context(), adaLID, ada)
		one := encrypt(t, c.us, adaLID, bundleOf(t, c.ada, 0), text("one"))
		two := toGroup(t, c, "two")
		want(t, "ours with the new session", c.adaReceives(t, one), "one")
		want(t, "hers with the new session", c.fromAda(t, "three", nil, knownLID)(), "three")
		want(t, "ours with the old session", c.adaReceives(t, two), "two")
		c.both(t, "after the move")
	})
	// Her retry receipt has brought us the keys for a new session, and she has not used it yet.
	t.Run("a contact who has lost her old session", func(t *testing.T) {
		c := newTalk(t)
		c.begin(t)
		c.us.StoreLIDPNMapping(t.Context(), adaLID, ada)
		if err := c.ada.Store.Sessions.DeleteSession(t.Context(), ownDeviceLID.SignalAddress().String()); err != nil {
			t.Fatal(err)
		}
		want(t, "ours with the new session", c.adaReceives(t, encrypt(t, c.us, adaLID, bundleOf(t, c.ada, 0), text("one"))), "one")
		want(t, "ours after the move", c.toAda(t, "two"), "two")
		c.both(t, "after the move")
	})
	t.Run("a late message", func(t *testing.T) {
		c := newTalk(t)
		c.begin(t)
		late := c.fromAda(t, "late", nil, knownLID)
		want(t, "ours with the new session", c.adaReceives(t, encrypt(t, c.us, adaLID, bundleOf(t, c.ada, 0), text("one"))), "one")
		want(t, "hers with the new session", c.fromAda(t, "two", nil, onlyLID)(), "two")
		three := c.fromAda(t, "three", nil, knownLID)
		want(t, "hers with the old session", late(), "late")
		want(t, "hers with the new session again", three(), "three")
		want(t, "ours", c.toAda(t, "four"), "four")
		c.both(t, "after the move")
	})
}

// A stored session has at most the states that libsignal keeps, and a state is there once.
func TestPreviousStatesStayAsStored(t *testing.T) {
	d := newDeviceDB(t)
	sessions := d.paired(t).cli.Store.Sessions
	of := func(states ...string) []byte { // a name is the base key and, after a slash, the root key
		var out record.SessionStructure
		for _, state := range states {
			base, root, _ := strings.Cut(state, "/")
			out.PreviousStates = append(out.PreviousStates, &record.StateStructure{SenderBaseKey: []byte(base), RootKey: []byte(root)})
		}
		out.SessionState, out.PreviousStates = out.PreviousStates[0], out.PreviousStates[1:]
		return store.SignalProtobufSerializer.Session.Serialize(&out)
	}
	many := []string{"0/a"}
	for i := range 40 {
		many = append(many, fmt.Sprintf("%d/a", i+1))
	}
	for name, c := range map[string]struct{ stored, written, want []string }{
		"a new session":                        {nil, []string{"1/a", "2/b"}, []string{"1/a", "2/b"}},
		"a message":                            {[]string{"1/a", "2/a"}, []string{"1/b", "2/a"}, []string{"1/b", "2/a"}},
		"an older session":                     {[]string{"1/a", "2/a", "3/a"}, []string{"3/b", "1/damaged", "2/damaged"}, []string{"3/b", "1/a", "2/a"}},
		"a session that is there twice":        {[]string{"1/a", "2/a", "1/old"}, []string{"1/b", "2/a", "1/old"}, []string{"1/b", "2/a"}},
		"another session with the most states": {many, append([]string{"new/a"}, many[:40]...), append([]string{"new/a"}, many[:40]...)},
	} {
		t.Run(name, func(t *testing.T) {
			if c.stored != nil {
				if err := sessions.(*deviceStore).SQLStore.PutSession(t.Context(), name, of(c.stored...)); err != nil {
					t.Fatal(err)
				}
			}
			if err := sessions.PutSession(t.Context(), name, of(c.written...)); err != nil {
				t.Fatal(err)
			}
			got, err := sessions.GetSession(t.Context(), name)
			if err != nil || string(got) != string(of(c.want...)) {
				t.Errorf("stored %s, %v", got, err)
			}
		})
	}
}

// One sender key can be under both addresses: a group message that came with the LID, where the key was not, brings a later
// state of it when it is sent again. A message from before that state must not look like one that we have seen.
func TestOneSenderKeyUnderBothAddresses(t *testing.T) {
	at := func(iteration uint32, own byte) []byte {
		return store.SignalProtobufSerializer.SenderKeyRecord.Serialize(&groupRecord.SenderKeyStructure{
			SenderKeyStates: []*groupRecord.SenderKeyStateStructure{{
				KeyID: 1, SenderChainKey: &ratchet.SenderChainKeyStructure{Iteration: iteration}, SigningKeyPrivate: []byte{0, own},
			}},
		})
	}
	early, late, ownEarly, ownLate := at(1, 0), at(3, 0), at(1, 1), at(3, 1)
	for name, c := range map[string]struct{ underLID, underPN, want []byte }{
		"later under the LID": {late, early, early}, "later under the number": {early, late, early},
		"our own, later under the LID": {ownLate, ownEarly, ownLate}, "our own, later under the number": {ownEarly, ownLate, ownLate},
	} {
		if got := joinSenderKeys(c.underLID, c.underPN); string(got) != string(c.want) {
			t.Errorf("%s: got %s", name, got)
		}
	}
}

// The keys of group messages move too. Each one is sent only once, and every message needs it.
func TestGroupMessagesAfterFailedMove(t *testing.T) {
	stanza := func(c *talk, attrs waBinary.Attrs) waBinary.Attrs {
		out := waBinary.Attrs{"id": c.id(), "from": types.NewJID("120363000000000001", types.GroupServer), "participant": attrs["from"]}
		if lid, ok := attrs["sender_lid"]; ok {
			out["participant_lid"] = lid
		}
		return out
	}
	for _, restart := range []bool{false, true} {
		c := newTalk(t)
		c.begin(t)
		sender := func(id string) (say func(s string) waBinary.Node, key *waE2E.Message) {
			// Another key needs another record on her side.
			name := protocol.NewSenderKeyName(group+id, adaLID.SignalAddress())
			builder := groups.NewGroupSessionBuilder(c.ada.Store, store.SignalProtobufSerializer)
			distribution, err := builder.Create(t.Context(), name)
			if err != nil {
				t.Fatal(err)
			}
			return func(s string) waBinary.Node {
				padded := append(plaintextOf(t, text(s)), 1)
				encrypted, err := groups.NewGroupCipher(builder, name, c.ada.Store).Encrypt(t.Context(), padded)
				if err != nil {
					t.Fatal(err)
				}
				return waBinary.Node{Tag: "enc", Attrs: waBinary.Attrs{"v": "2", "type": "skmsg"}, Content: encrypted.SignedSerialize()}
			}, &waE2E.Message{SenderKeyDistributionMessage: &waE2E.SenderKeyDistributionMessage{
				GroupID: proto.String(group), AxolotlSenderKeyDistributionMessage: distribution.Serialize(),
			}}
		}
		first, firstKey := sender("")
		second, secondKey := sender("second")
		want(t, "with the first key", receive(t, c.us, stanza(c, unknownLID), encrypt(t, c.ada, ownDeviceLID, nil, firstKey), first("one")), "one")

		c.cutMoves(t, 2)
		// The new key comes with a new session, so it is stored under the LID.
		want(t, "with the second key", receive(t, c.us, stanza(c, knownLID),
			encrypt(t, c.ada, ownDeviceLID, bundleOf(t, c.us, 1), secondKey), second("two")), "two")
		if restart {
			c.restart(t)
		}
		want(t, "with the second key again", receive(t, c.us, stanza(c, knownLID), second("three")), "three")
		want(t, "with the first key again", receive(t, c.us, stanza(c, knownLID), first("four")), "four")
	}
}
