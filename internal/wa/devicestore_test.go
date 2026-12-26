package wa

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"go.mau.fi/whatsmeow/proto/waAdv"
	"go.mau.fi/whatsmeow/proto/waCommon"
	"go.mau.fi/whatsmeow/proto/waHistorySync"
	"go.mau.fi/whatsmeow/proto/waWeb"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
	waLog "go.mau.fi/whatsmeow/util/log"
	"google.golang.org/protobuf/proto"
)

var (
	ownDevice    = types.JID{User: "1555", Device: 1, Server: types.DefaultUserServer}
	ownDeviceLID = types.JID{User: "999", Device: 1, Server: types.HiddenUserServer}
	ada          = types.NewJID("5511888000001", types.DefaultUserServer)
	bob          = types.NewJID("5511888000002", types.DefaultUserServer)
	adaLID       = types.NewJID("1001", types.HiddenUserServer)
	bobLID       = types.NewJID("1002", types.HiddenUserServer)

	// The characters that PostgreSQL refuses.
	unstorable = map[string]string{"NUL": "a\x00b", "not UTF-8": "a\xffb"}
)

const cleaned = "a\uFFFDb"

// deviceDB is whatsmeow's store on PostgreSQL, behind the production opener.
type deviceDB struct {
	pool   *pgxpool.Pool
	device *meowOpener
}

func newDeviceDB(t *testing.T) *deviceDB {
	t.Helper()
	pool := testdb.New(t)
	sqlDB := stdlib.OpenDBFromPool(pool)
	t.Cleanup(func() { _ = sqlDB.Close() })
	return &deviceDB{pool: pool, device: Open(sqlDB, nil, nil).opener.(*meowOpener)}
}

func (d *deviceDB) open(t *testing.T, deviceJID string) *meowClient {
	t.Helper()
	cli, _, err := d.device.Open(t.Context(), "s", deviceJID, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	cli.(*meowClient).cli.Log = waLog.Noop
	return cli.(*meowClient)
}

// pair saves the device as whatsmeow does at the end of a pairing.
func pair(t *testing.T, cli *meowClient) {
	t.Helper()
	pairAs(t, cli, ownDevice, ownDeviceLID)
}

func pairAs(t *testing.T, cli *meowClient, id, lid types.JID) {
	t.Helper()
	device := cli.cli.Store
	device.ID, device.LID = &id, lid
	device.Account = &waAdv.ADVSignedDeviceIdentity{
		Details: []byte{1}, AccountSignature: make([]byte, 64), AccountSignatureKey: make([]byte, 32), DeviceSignature: make([]byte, 64),
	}
	if err := device.Save(t.Context()); err != nil {
		t.Fatalf("save: %v", err)
	}
}

// paired is a client of a device that was loaded, as after a restart.
func (d *deviceDB) paired(t *testing.T) *meowClient {
	t.Helper()
	pair(t, d.open(t, ""))
	return d.open(t, ownDevice.String())
}

func (d *deviceDB) list(t *testing.T, query string) []string {
	t.Helper()
	rows, err := d.pool.Query(t.Context(), query)
	if err != nil {
		t.Fatal(err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func (d *deviceDB) want(t *testing.T, query string, want ...string) {
	t.Helper()
	if got := d.list(t, query); !slices.Equal(got, want) {
		t.Errorf("%s\n got %q\nwant %q", query, got, want)
	}
}

// The way in which the engine gets the stores must not matter: a device that has just paired, or one that is loaded.
// Not parallel: libsignal sets up its global logger on first use, without a lock.
func eachDevice(t *testing.T, run func(t *testing.T, d *deviceDB, device *store.Device, bad string)) {
	for kind, open := range map[string]func(t *testing.T, d *deviceDB) *meowClient{
		"loaded": func(t *testing.T, d *deviceDB) *meowClient { return d.paired(t) },
		"just paired": func(t *testing.T, d *deviceDB) *meowClient {
			cli := d.open(t, "")
			pair(t, cli)
			return cli
		},
	} {
		for name, bad := range unstorable {
			t.Run(kind+", "+name, func(t *testing.T) {
				d := newDeviceDB(t)
				run(t, d, open(t, d).cli.Store, bad)
			})
		}
	}
}

// whatsmeow writes each of these lists in one transaction, or in one statement.
func TestDeviceStoreLeavesBadEntriesOut(t *testing.T) {
	eachDevice(t, func(t *testing.T, d *deviceDB, device *store.Device, bad string) {
		badPN, badLID := types.NewJID(bad, types.DefaultUserServer), types.NewJID(bad, types.HiddenUserServer)

		secrets := []store.MessageSecretInsert{
			{Chat: ada, Sender: ada, ID: "m1", Secret: []byte{1}}, {Chat: ada, Sender: ada, ID: bad, Secret: []byte{2}},
			{Chat: badPN, Sender: ada, ID: "m3", Secret: []byte{3}}, {Chat: ada, Sender: badPN, ID: "m4", Secret: []byte{4}},
			{Chat: types.JID{User: "1", Server: bad}, Sender: ada, ID: "m5", Secret: []byte{5}}, {Chat: ada, Sender: ada, ID: "m6", Secret: []byte{0, 0xff}},
		}
		before := slices.Clone(secrets)
		if err := device.MsgSecrets.PutMessageSecrets(t.Context(), secrets); err != nil {
			t.Error(err)
		}
		d.want(t, `SELECT message_id || ' ' || encode(key, 'hex') FROM whatsmeow_message_secrets ORDER BY 1`, "m1 01", "m6 00ff")
		if !slices.EqualFunc(secrets, before, func(a, b store.MessageSecretInsert) bool { return a.ID == b.ID && a.Chat == b.Chat }) {
			t.Error("the caller's list changed")
		}

		if err := device.LIDs.PutManyLIDMappings(t.Context(), []store.LIDMapping{
			{LID: adaLID, PN: ada}, {LID: types.NewJID("1003", types.HiddenUserServer), PN: badPN}, {LID: badLID, PN: types.NewJID("77", types.DefaultUserServer)}, {}, {LID: bobLID, PN: bob},
		}); err != nil {
			t.Error(err)
		}
		d.want(t, `SELECT lid || ' ' || pn FROM whatsmeow_lid_map ORDER BY 1`, "1001 5511888000001", "1002 5511888000002")
		lids, err := device.LIDs.GetManyLIDsForPNs(t.Context(), []types.JID{badPN, ada})
		if err != nil || !maps.Equal(lids, map[types.JID]types.JID{ada: adaLID}) {
			t.Errorf("LIDs %v, %v", lids, err)
		}

		if err := device.Contacts.PutAllContactNames(t.Context(), []store.ContactEntry{
			{JID: ada, FirstName: "Ada", FullName: "Ada L"}, {JID: badPN, FirstName: "Eve"}, {JID: bob, FirstName: "Bob"},
		}); err != nil {
			t.Error(err)
		}
		if err := device.Contacts.PutManyRedactedPhones(t.Context(), []store.RedactedPhoneEntry{
			{JID: badLID, RedactedPhone: "+55 1"}, {JID: ada, RedactedPhone: "+55 2"},
		}); err != nil {
			t.Error(err)
		}
		d.want(t, `SELECT concat_ws(',', their_jid, first_name, full_name, redacted_phone) FROM whatsmeow_contacts ORDER BY 1`,
			ada.String()+",Ada,Ada L,+55 2", bob.String()+",Bob,")

		now := time.Unix(1_700_000_000, 0)
		for _, tokens := range [][]store.PrivacyToken{
			{{User: badLID, Token: []byte{1}, Timestamp: now}, {User: adaLID, Token: []byte{2}, Timestamp: now}},
			{{User: badLID, Token: []byte{1}, Timestamp: now}},
		} {
			if err := device.PrivacyTokens.PutPrivacyTokens(t.Context(), tokens...); err != nil {
				t.Error(err)
			}
		}
		d.want(t, `SELECT their_jid || ' ' || encode(token, 'hex') FROM whatsmeow_privacy_tokens ORDER BY 1`, adaLID.String()+" 02")

		sessions := map[string][]byte{"1001_1:0": {1}, bad + "_1:0": {2}}
		if err := device.Sessions.PutManySessions(t.Context(), sessions); err != nil || len(sessions) != 2 {
			t.Errorf("%v, and the caller's map has %d entries", err, len(sessions))
		}
		stored, err := device.Sessions.GetManySessions(t.Context(), []string{"1001_1:0", bad + "_1:0", "1002_1:0"})
		if err != nil || !maps.EqualFunc(stored, map[string][]byte{"1001_1:0": {1}, "1002_1:0": nil}, bytes.Equal) {
			t.Errorf("sessions %v, %v", stored, err)
		}
	})
}

// A contact with a phone number chat and a LID chat has two tokens in one history batch.
func TestPrivacyTokensOfOneContact(t *testing.T) {
	d := newDeviceDB(t)
	device := d.paired(t).cli.Store
	contact, other := types.NewJID("1001", types.HiddenUserServer), types.NewJID("1002", types.HiddenUserServer)
	token := func(user types.JID, name string, at int64) store.PrivacyToken {
		return store.PrivacyToken{User: user, Token: []byte(name), Timestamp: time.Unix(at, 0)}
	}
	withDevice := types.JID{User: contact.User, Device: 2, Server: contact.Server}
	tokens := []store.PrivacyToken{
		token(contact, "old", 1), token(withDevice, "new", 3), token(other, "other", 1), token(contact, "middle", 2), token(other, "same time", 1),
	}
	if err := device.PrivacyTokens.PutPrivacyTokens(t.Context(), tokens...); err != nil {
		t.Fatal(err)
	}
	d.want(t, `SELECT their_jid || ' ' || convert_from(token, 'UTF8') FROM whatsmeow_privacy_tokens ORDER BY 1`, "1001@lid new", "1002@lid same time")
}

func TestDeviceStoreCleansNames(t *testing.T) {
	eachDevice(t, func(t *testing.T, d *deviceDB, device *store.Device, bad string) {
		contacts := []store.ContactEntry{{JID: ada, FirstName: bad, FullName: bad + " L"}, {JID: bob, FirstName: "Bob", FullName: "Bob 👋"}}
		if err := device.Contacts.PutAllContactNames(t.Context(), contacts); err != nil {
			t.Error(err)
		}
		if contacts[0].FirstName != bad || contacts[0].JID != ada {
			t.Errorf("the caller's list changed: %q", contacts)
		}
		phones := []store.RedactedPhoneEntry{{JID: ada, RedactedPhone: bad}}
		if err := device.Contacts.PutManyRedactedPhones(t.Context(), phones); err != nil || phones[0].RedactedPhone != bad {
			t.Errorf("%v, and the caller's list is %q", err, phones)
		}
		d.want(t, `SELECT concat_ws(',', their_jid, first_name, full_name, redacted_phone) FROM whatsmeow_contacts ORDER BY 1`,
			ada.String()+","+cleaned+","+cleaned+" L,"+cleaned, bob.String()+",Bob,Bob 👋")

		if err := device.Contacts.PutContactName(t.Context(), bob, "F "+bad, bad); err != nil {
			t.Error(err)
		}
		for i := range 2 { // the second one is not a change
			if changed, old, err := device.Contacts.PutBusinessName(t.Context(), bob, bad); err != nil || changed != (i == 0) || old != "" {
				t.Errorf("business name: changed %v from %q, %v", changed, old, err)
			}
		}
		d.want(t, `SELECT concat_ws(',', first_name, full_name, business_name) FROM whatsmeow_contacts WHERE their_jid = '`+bob.String()+`'`,
			"F "+cleaned+","+cleaned+","+cleaned)
	})
}

// whatsmeow sends an event when a name differs from the stored one: one for each change, and not one for each message.
func TestPushNameEvent(t *testing.T) {
	eachDevice(t, func(t *testing.T, d *deviceDB, device *store.Device, bad string) {
		cli := d.open(t, ownDevice.String())
		cli.cli.Store = device
		var got []events.PushName
		cli.OnEvent(func(evt any) bool {
			if name, ok := evt.(*events.PushName); ok {
				got = append(got, events.PushName{JID: name.JID, JIDAlt: name.JIDAlt, OldPushName: name.OldPushName, NewPushName: name.NewPushName})
			}
			return true
		})
		for _, name := range []string{bad, bad, bad, "Ada", bad} {
			internals(cli.cli).UpdatePushName(t.Context(), ada, adaLID, nil, name)
		}
		// The handler gets the name as WhatsApp sent it, for the webhook, and the chat store cleans it.
		if want := []events.PushName{
			{JID: ada, JIDAlt: adaLID, NewPushName: bad},
			{JID: ada, JIDAlt: adaLID, OldPushName: cleaned, NewPushName: "Ada"},
			{JID: ada, JIDAlt: adaLID, OldPushName: "Ada", NewPushName: bad},
		}; !slices.Equal(got, want) {
			t.Errorf("events %+v", got)
		}
		d.want(t, `SELECT their_jid || ' ' || push_name FROM whatsmeow_contacts ORDER BY 1`, adaLID.String()+" "+cleaned, ada.String()+" "+cleaned)
	})
}

// The names of our own account are in the device row, with everything else that whatsmeow stores there.
func TestDeviceWithUnstorableNames(t *testing.T) {
	for name, bad := range unstorable {
		t.Run(name, func(t *testing.T) {
			d := newDeviceDB(t)
			cli := d.open(t, "")
			cli.cli.Store.BusinessName, cli.cli.Store.Platform = bad, bad
			pair(t, cli)
			device := cli.cli.Store
			device.PushName, device.CompanionMetaNonce, device.LIDMigrationTimestamp = bad, bad, 5
			contacts := device.Contacts
			if err := device.Save(t.Context()); err != nil {
				t.Fatal(err)
			}
			if device.Contacts != contacts {
				t.Error("a later save replaced the stores")
			}
			d.want(t, `SELECT concat_ws(',', business_name, platform, push_name, companion_meta_nonce, lid_migration_ts) FROM whatsmeow_device`,
				cleaned+","+cleaned+","+cleaned+",,5")

			if err := cli.Delete(t.Context()); err != nil {
				t.Fatal(err)
			}
			if _, _, err := device.Contacts.PutPushName(t.Context(), ada, "Ada"); err == nil {
				t.Error("a deleted device still stores")
			}
			d.want(t, `SELECT jid FROM whatsmeow_device`)
		})
	}
}

// cutOnce makes PostgreSQL close the connection of the first transaction that stores this row, at its end.
func (d *deviceDB) cutOnce(t *testing.T, table, when string) {
	t.Helper()
	d.cut(t, 1, "INSERT ON "+table, when)
}

// cut does it to the first transactions with this event.
func (d *deviceDB) cut(t *testing.T, times int, event, when string) {
	t.Helper()
	if _, err := d.pool.Exec(t.Context(), fmt.Sprintf(`
		CREATE SEQUENCE cut;
		CREATE FUNCTION cut() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
			IF nextval('cut') <= %d THEN PERFORM pg_terminate_backend(pg_backend_pid()); END IF;
			RETURN NULL;
		END $$;
		CREATE CONSTRAINT TRIGGER cut AFTER %s DEFERRABLE INITIALLY DEFERRED FOR EACH ROW WHEN (%s) EXECUTE FUNCTION cut()`, times, event, when)); err != nil {
		t.Fatal(err)
	}
}

// The cache that replaces the first one after a failed write is still part of the transactions of whatsmeow's stores.
func TestReplacedLIDCacheInTransaction(t *testing.T) {
	d := newDeviceDB(t)
	device := d.paired(t).cli.Store
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	if err := device.LIDs.PutLIDMapping(gone, bobLID, bob); err == nil {
		t.Fatal("written without a context")
	}
	undone := errors.New("undone")
	if err := device.EventBuffer.DoDecryptionTxn(t.Context(), func(ctx context.Context) error {
		if err := device.LIDs.PutLIDMapping(ctx, adaLID, ada); err != nil {
			t.Error(err)
		}
		return undone
	}); !errors.Is(err, undone) {
		t.Error(err)
	}
	d.want(t, `SELECT lid FROM whatsmeow_lid_map`)
}

// whatsmeow remembers the mappings of a transaction before it commits, and skips the ones that it remembers.
func TestLIDMappingsAfterFailedWrite(t *testing.T) {
	ctx := context.Background()
	for name, put := range map[string]func(lids store.LIDStore) error{
		"list": func(lids store.LIDStore) error {
			return lids.PutManyLIDMappings(ctx, []store.LIDMapping{{LID: adaLID, PN: ada}, {LID: bobLID, PN: bob}})
		},
		"single": func(lids store.LIDStore) error { return lids.PutLIDMapping(ctx, bobLID, bob) },
	} {
		t.Run(name, func(t *testing.T) {
			d := newDeviceDB(t)
			first, second := d.paired(t).cli.Store, d.open(t, ownDevice.String()).cli.Store
			d.cutOnce(t, "whatsmeow_lid_map", "NEW.lid = '1002'")
			if err := put(first.LIDs); err == nil {
				t.Fatal("the connection was not cut")
			}
			if lid, err := second.LIDs.GetLIDForPN(ctx, bob); err != nil || !lid.IsEmpty() {
				t.Errorf("after the failed write: %v, %v", lid, err)
			}
			// All devices share the mappings.
			cache := d.device.container.lids.cache.Load()
			if err := put(second.LIDs); err != nil {
				t.Fatal(err)
			}
			if d.device.container.lids.cache.Load() != cache {
				t.Error("a write that worked emptied the cache")
			}
			d.want(t, `SELECT pn FROM whatsmeow_lid_map WHERE lid = '1002'`, bob.User)
			if pn, err := first.LIDs.GetPNForLID(ctx, bobLID); err != nil || pn != bob {
				t.Errorf("after the second write: %v, %v", pn, err)
			}
		})
	}
}

// The write that fails has put the mapping into the cache already. Another write of it, which waited, must not find it
// there: it would report a mapping as stored that is nowhere.
func TestLIDMappingDuringFailedWrite(t *testing.T) {
	ctx := t.Context()
	d := newDeviceDB(t)
	lids := d.paired(t).cli.Store.LIDs
	d.cutOnce(t, "whatsmeow_lid_map", "pg_advisory_xact_lock(80) IS NOT NULL") // waits for the test, and is cut at its end
	hold, err := d.pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := hold.Exec(ctx, `SELECT pg_advisory_xact_lock(80)`); err != nil {
		t.Fatal(err)
	}
	put := func() chan error {
		done := make(chan error, 1)
		go func() { done <- lids.PutLIDMapping(ctx, bobLID, bob) }()
		time.Sleep(50 * time.Millisecond) // until it waits
		return done
	}
	first, second := put(), put()
	if err := hold.Rollback(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-first; err == nil {
		t.Fatal("the connection was not cut")
	}
	if err := <-second; err != nil {
		t.Fatal(err)
	}
	d.want(t, `SELECT pn FROM whatsmeow_lid_map`, bob.User)
}

func TestLIDMappingsConcurrentFailures(t *testing.T) {
	d := newDeviceDB(t)
	lids := d.paired(t).cli.Store.LIDs
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	var wg sync.WaitGroup
	for i := range 20 {
		pn, lid := types.NewJID(fmt.Sprintf("55%02d", i), types.DefaultUserServer), types.NewJID(fmt.Sprintf("%02d", i), types.HiddenUserServer)
		wg.Go(func() {
			if err := lids.PutLIDMapping(gone, lid, pn); err == nil {
				t.Error("stored without a context")
			}
			if err := lids.PutLIDMapping(t.Context(), lid, pn); err != nil {
				t.Error(err)
			}
		})
		wg.Go(func() {
			if _, err := lids.GetLIDForPN(t.Context(), pn); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	d.want(t, `SELECT count(*)::text FROM whatsmeow_lid_map WHERE pn = '55' || lid`, "20")
}

// storedHistory is a meowHistory whose clients have a paired device in PostgreSQL.
type storedHistory struct {
	*meowHistory
	*deviceDB
}

func newStoredHistory(t *testing.T) *storedHistory {
	t.Helper()
	h := &storedHistory{meowHistory: newMeowHistory(t), deviceDB: newDeviceDB(t)}
	pair(t, h.open(t, ""))
	h.eng.opener = h
	return h
}

func (h *storedHistory) Open(ctx context.Context, id, device string, payload func() (string, bool), reconnect func(error) bool) (Client, string, error) {
	opened, _, err := h.device.Open(ctx, id, ownDevice.String(), payload, reconnect)
	if err != nil {
		return nil, "", err
	}
	return h.offline(opened.(*meowClient)), device, nil
}

// secretBatch is a complete history of one chat. Each message has a secret, as a poll has.
func secretBatch(ids ...string) *waHistorySync.HistorySync {
	conv := &waHistorySync.Conversation{ID: proto.String(ada.String()), TcToken: []byte{9}, TcTokenTimestamp: tokenTime()}
	for _, id := range ids {
		conv.Messages = append(conv.Messages, &waHistorySync.HistorySyncMsg{Message: &waWeb.WebMessageInfo{
			Key:           &waCommon.MessageKey{RemoteJID: conv.ID, ID: proto.String(id), FromMe: proto.Bool(false)},
			MessageSecret: bytes.Repeat([]byte{7}, 32), MessageTimestamp: proto.Uint64(1_700_000_000),
		}})
	}
	return &waHistorySync.HistorySync{
		SyncType: waHistorySync.HistorySync_FULL.Enum(), Progress: proto.Uint32(100), Conversations: []*waHistorySync.Conversation{conv}, NctSalt: []byte{1},
		PhoneNumberToLidMappings: []*waHistorySync.PhoneNumberToLIDMapping{{PnJID: proto.String(ada.String()), LidJID: proto.String(adaLID.String())}},
	}
}

// A list method that an update of whatsmeow adds is not cleaned. It needs a method in devicestore.go, or a place here.
func TestDeviceStoreKnowsAllLists(t *testing.T) {
	known := []string{
		"DeleteAppStateMutationMACs", "GetManyLIDsForPNs", "GetManySessions", "PutAllContactNames", "PutAppStateMutationMACs", // the MACs are bytes
		"PutManyLIDMappings", "PutManyRedactedPhones", "PutManySessions", "PutMessageSecrets", "PutPrivacyTokens",
	}
	for method := range reflect.TypeFor[store.AllStores]().Methods() {
		for param := range method.Type.Ins() {
			list := param.Kind() == reflect.Map || param.Kind() == reflect.Slice && param.Elem().Kind() != reflect.Uint8
			if list && !slices.Contains(known, method.Name) {
				t.Errorf("%s takes a list: does one bad entry lose all of it?", method.Name)
			}
		}
	}
}

// tokenTime is recent, because whatsmeow deletes expired privacy tokens in the background.
func tokenTime() *uint64 { return proto.Uint64(uint64(time.Now().Unix())) }

// A message ID that PostgreSQL refuses costs only the secret of its own message.
func TestHistorySecretsWithBadMessageID(t *testing.T) {
	for name, bad := range unstorable {
		t.Run(name, func(t *testing.T) {
			h := newStoredHistory(t)
			cli := h.connect(t)
			data := secretBatch("m0", "m1", "m2", bad, "m4", "m5", "m6", "m7", "m8", "m9")
			data.PhoneNumberToLidMappings = append(data.PhoneNumberToLidMappings, &waHistorySync.PhoneNumberToLIDMapping{
				PnJID: proto.String(bob.String()), LidJID: proto.String(bad + "@lid"),
			})
			data.Conversations = append(data.Conversations, &waHistorySync.Conversation{
				ID: proto.String(bad + "@s.whatsapp.net"), TcToken: []byte{8}, TcTokenTimestamp: tokenTime(),
			})
			if !h.deliver(t, cli, "h0", h.media.upload(t, "h0", data)) {
				t.Fatal("not accepted")
			}
			for deadline := time.Now().Add(20 * time.Second); h.media.count("DELETE h0") == 0; time.Sleep(5 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatal("the import did not end")
				}
			}
			d := h.deviceDB
			d.want(t, `SELECT message_id FROM whatsmeow_message_secrets ORDER BY 1`, "m0", "m1", "m2", "m4", "m5", "m6", "m7", "m8", "m9")
			d.want(t, `SELECT lid || ' ' || pn FROM whatsmeow_lid_map`, adaLID.User+" "+ada.User)
			d.want(t, `SELECT their_jid FROM whatsmeow_privacy_tokens`, adaLID.String())
		})
	}
}

// whatsmeow only logs that it could not store its part of a batch. The import has to know, or the batch is marked as
// done and its secrets are lost.
func TestHistoryDownloadReportsLostWrite(t *testing.T) {
	names := &waHistorySync.HistorySync{
		SyncType:  waHistorySync.HistorySync_PUSH_NAME.Enum(),
		Pushnames: []*waHistorySync.Pushname{{ID: proto.String(ada.String()), Pushname: proto.String("Ada")}},
	}
	for table, when := range map[string]string{
		"whatsmeow_message_secrets": "NEW.message_id = 'm1'", "whatsmeow_lid_map": "true", "whatsmeow_privacy_tokens": "true",
		"whatsmeow_nct_salt": "true", "whatsmeow_contacts": "true",
	} {
		t.Run(table, func(t *testing.T) {
			h := newStoredHistory(t)
			h.cutOnce(t, table, when)
			opened, _, err := h.Open(t.Context(), "s", "", nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			cli := opened.(offlineClient)
			d := h.deviceDB
			if table == "whatsmeow_contacts" {
				notif := h.media.upload(t, "h0", names)
				if _, err := cli.DownloadHistorySync(t.Context(), notif); !transient(err) {
					t.Errorf("the first download returned %v", err)
				}
				if _, err := cli.DownloadHistorySync(t.Context(), notif); err != nil {
					t.Errorf("the second download returned %v", err)
				}
				d.want(t, `SELECT push_name FROM whatsmeow_contacts`, "Ada")
				return
			}
			notif := h.media.upload(t, "h0", secretBatch("m0", "m1", "m2"))
			if data, err := cli.DownloadHistorySync(t.Context(), notif); !transient(err) || finalDownload(err) || data == nil {
				t.Errorf("the first download returned %v, %v", data, err)
			}
			if data, err := cli.DownloadHistorySync(t.Context(), notif); err != nil || len(data.GetConversations()) != 1 {
				t.Errorf("the second download returned %v", err)
			}
			d.want(t, `SELECT message_id FROM whatsmeow_message_secrets ORDER BY 1`, "m0", "m1", "m2")
			d.want(t, `SELECT encode(salt, 'hex') FROM whatsmeow_nct_salt`, "01")
			d.want(t, `SELECT lid FROM whatsmeow_lid_map`, adaLID.User)
			d.want(t, `SELECT their_jid FROM whatsmeow_privacy_tokens WHERE their_jid LIKE '%@lid'`, adaLID.String())
		})
	}
}

// A write that can never succeed must not make the import try the batch again.
func TestHistoryDownloadIgnoresRefusedWrite(t *testing.T) {
	h := newStoredHistory(t)
	opened, _, err := h.Open(t.Context(), "s", "", nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.pool.Exec(t.Context(), `DELETE FROM whatsmeow_device`); err != nil { // the foreign key refuses the secrets
		t.Fatal(err)
	}
	if _, err := opened.(offlineClient).DownloadHistorySync(t.Context(), h.media.upload(t, "h0", secretBatch("m0"))); err != nil {
		t.Error(err)
	}
	h.want(t, `SELECT message_id FROM whatsmeow_message_secrets`)
}
