package wa

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"maps"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/benalexb/zappaz-go/internal/logging"
	"github.com/benalexb/zappaz-go/internal/pgtext"
	"go.mau.fi/libsignal/state/record"
	"go.mau.fi/util/dbutil"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
)

// deviceContainer is whatsmeow's own storage, adapted to what PostgreSQL refuses (§12.4). whatsmeow writes a list in one
// transaction and only logs the error, so one bad entry would lose all of them.
//
// Names are cleaned. A list goes on without the entries whose identifier PostgreSQL refuses. A call for a single
// such identifier still fails, and that loses nothing else.
//
// This type and deviceStore embed whatsmeow's own, so that a method that whatsmeow adds to them is not hidden.
type deviceContainer struct {
	*sqlstore.Container
	db   *dbutil.Database // the one of whatsmeow's stores, so that a transaction can span both
	lids *lidMap
}

func newDeviceContainer(sqlDB *sql.DB) *deviceContainer {
	db, err := dbutil.NewWithDB(sqlDB, "postgres")
	if err != nil {
		panic(err) // only for an unknown dialect
	}
	c := &deviceContainer{
		Container: sqlstore.NewWithWrappedDB(db, logging.WhatsmeowLogger("")), db: db,
		lids: &lidMap{empty: func() *sqlstore.CachedLIDMap { return sqlstore.NewCachedLIDMap(db) }},
	}
	c.lids.cache.Store(c.LIDMap)
	return c
}

// attach replaces the stores that whatsmeow gave to a device. One that has not paired has none yet: see PutDevice.
func (c *deviceContainer) attach(device *store.Device) {
	device.Container = c
	if device.Initialized {
		device.SetAllStores(&deviceStore{
			SQLStore: sqlstore.NewSQLStore(c.Container, *device.ID), db: c.db, lids: c.lids,
			moves: map[string]*contactMove{}, newKeys: map[[32]byte]time.Time{},
		})
		device.LIDs = c.lids
	}
}

func (c *deviceContainer) PutDevice(ctx context.Context, device *store.Device) error {
	for _, name := range []*string{&device.PushName, &device.BusinessName, &device.Platform} {
		if !pgtext.Valid(*name) { // no write otherwise, because other goroutines read these fields
			*name = pgtext.Clean(*name)
		}
	}
	if !pgtext.Valid(device.CompanionMetaNonce) {
		slog.Warn("whatsmeow companion nonce left out: PostgreSQL refuses it")
		device.CompanionMetaNonce = "" // it is an identifier, and every later save would fail
	}
	hadStores := device.Initialized
	err := c.Container.PutDevice(ctx, device)
	if device.Initialized && !hadStores {
		c.attach(device) // the device has just paired, and whatsmeow has set its own stores
	}
	return err
}

// deviceStore is the storage of one device.
type deviceStore struct {
	*sqlstore.SQLStore
	db   *dbutil.Database
	lids *lidMap

	movesLock sync.Mutex
	moves     map[string]*contactMove // by the phone number, as in a Signal address

	newKeysLock sync.Mutex             // never held during a query: a transaction that waits for it can hold rows
	newKeys     map[[32]byte]time.Time // the identity keys of contacts that are new since the start, and when they were used
}

func (s *deviceStore) PutPushName(ctx context.Context, user types.JID, name string) (changed bool, previous string, err error) {
	changed, previous, err = s.SQLStore.PutPushName(ctx, user, pgtext.Clean(name))
	return changed, previous, noteLostWrite(ctx, err)
}

func (s *deviceStore) PutBusinessName(ctx context.Context, user types.JID, name string) (changed bool, previous string, err error) {
	return s.SQLStore.PutBusinessName(ctx, user, pgtext.Clean(name))
}

func (s *deviceStore) PutContactName(ctx context.Context, user types.JID, first, full string) error {
	return s.SQLStore.PutContactName(ctx, user, pgtext.Clean(first), pgtext.Clean(full))
}

func (s *deviceStore) PutAllContactNames(ctx context.Context, contacts []store.ContactEntry) error {
	contacts = slices.Clone(storable("contacts", contacts, func(c store.ContactEntry) bool { return validJID(c.JID) }))
	for i := range contacts {
		contacts[i].FirstName, contacts[i].FullName = pgtext.Clean(contacts[i].FirstName), pgtext.Clean(contacts[i].FullName)
	}
	return s.SQLStore.PutAllContactNames(ctx, contacts)
}

func (s *deviceStore) PutManyRedactedPhones(ctx context.Context, phones []store.RedactedPhoneEntry) error {
	phones = slices.Clone(storable("redacted phones", phones, func(p store.RedactedPhoneEntry) bool { return validJID(p.JID) }))
	for i := range phones {
		phones[i].RedactedPhone = pgtext.Clean(phones[i].RedactedPhone)
	}
	return s.SQLStore.PutManyRedactedPhones(ctx, phones)
}

func (s *deviceStore) PutMessageSecrets(ctx context.Context, secrets []store.MessageSecretInsert) error {
	return noteLostWrite(ctx, s.SQLStore.PutMessageSecrets(ctx, storable("message secrets", secrets, func(m store.MessageSecretInsert) bool {
		return validJID(m.Chat) && validJID(m.Sender) && pgtext.Valid(m.ID)
	})))
}

func (s *deviceStore) PutPrivacyTokens(ctx context.Context, tokens ...store.PrivacyToken) error {
	tokens = storable("privacy tokens", tokens, func(p store.PrivacyToken) bool { return validJID(p.User) })
	if len(tokens) == 0 {
		return nil // whatsmeow would send an INSERT without rows
	}
	return noteLostWrite(ctx, s.SQLStore.PutPrivacyTokens(ctx, newestTokens(tokens)...))
}

// newestTokens returns one token for each user, the newest. PostgreSQL refuses the whole INSERT when it has two for the
// same row. A history batch can have two: whatsmeow stores the token of a phone number chat under the contact's LID, and
// the contact can have a LID chat as well.
func newestTokens(tokens []store.PrivacyToken) []store.PrivacyToken {
	at := make(map[types.JID]int, len(tokens))
	newest := make([]store.PrivacyToken, 0, len(tokens))
	for _, token := range tokens {
		user := token.User.ToNonAD()
		i, found := at[user]
		switch {
		case !found:
			at[user] = len(newest)
			newest = append(newest, token)
		case !token.Timestamp.Before(newest[i].Timestamp):
			newest[i] = token
		}
	}
	return newest
}

func (s *deviceStore) PutNCTSalt(ctx context.Context, salt []byte) error {
	return noteLostWrite(ctx, s.SQLStore.PutNCTSalt(ctx, salt))
}

// GetManySessions gets the sessions of all recipients of a message, so an error here would stop it for all of them.
func (s *deviceStore) GetManySessions(ctx context.Context, addresses []string) (map[string][]byte, error) {
	return s.SQLStore.GetManySessions(ctx, storable("session addresses", addresses, pgtext.Valid))
}

// PutSession keeps the previous states of a session as they are stored: a message changes only the state in use. But
// libsignal's Go version also changes each state that it tried before the one that fits the message. The contact may still
// use those, and then neither side could read the other. A session that moved to the LID often has such states.
func (s *deviceStore) PutSession(ctx context.Context, address string, session []byte) error {
	records := store.SignalProtobufSerializer.Session
	updated, err := records.Deserialize(session)
	if err != nil || len(updated.PreviousStates) == 0 { // mostly there is only the state in use
		return s.SQLStore.PutSession(ctx, address, session)
	}
	raw, err := s.GetSession(ctx, address)
	if err != nil {
		return fmt.Errorf("get the stored session: %w", err)
	}
	if stored, err := records.Deserialize(raw); err == nil && stored.SessionState != nil { // else there is none
		previous := slices.DeleteFunc(slices.Insert(stored.PreviousStates, 0, stored.SessionState), func(state *record.StateStructure) bool {
			return bytes.Equal(state.SenderBaseKey, updated.SessionState.SenderBaseKey)
		})
		updated.PreviousStates = previous[:min(len(previous), maxSessionStates-1)]
		session = records.Serialize(updated)
	}
	return s.SQLStore.PutSession(ctx, address, session)
}

func (s *deviceStore) PutManySessions(ctx context.Context, sessions map[string][]byte) error {
	kept := maps.Clone(sessions)
	maps.DeleteFunc(kept, func(address string, _ []byte) bool { return !pgtext.Valid(address) })
	logLeftOut("sessions", len(sessions)-len(kept))
	return s.SQLStore.PutManySessions(ctx, kept)
}

// lidMap is the LID mappings of all devices. whatsmeow adds a mapping to its cache before the transaction commits, and
// does not write one that is in the cache. So after a failed write only a new cache makes it store the mapping again.
type lidMap struct {
	empty   func() *sqlstore.CachedLIDMap
	cache   atomic.Pointer[sqlstore.CachedLIDMap]
	writing sync.Mutex // so that no write starts with a cache that is about to be replaced
}

func (m *lidMap) write(ctx context.Context, put func(*sqlstore.CachedLIDMap) error) error {
	m.writing.Lock()
	defer m.writing.Unlock()
	err := put(m.cache.Load())
	if err != nil {
		m.cache.Store(m.empty())
	}
	return noteLostWrite(ctx, err)
}

func (m *lidMap) PutManyLIDMappings(ctx context.Context, mappings []store.LIDMapping) error {
	mappings = storable("LID mappings", mappings, func(p store.LIDMapping) bool { return validJID(p.LID) && validJID(p.PN) })
	return m.write(ctx, func(c *sqlstore.CachedLIDMap) error { return c.PutManyLIDMappings(ctx, mappings) })
}

func (m *lidMap) PutLIDMapping(ctx context.Context, lid, pn types.JID) error {
	return m.write(ctx, func(c *sqlstore.CachedLIDMap) error { return c.PutLIDMapping(ctx, lid, pn) })
}

func (m *lidMap) GetPNForLID(ctx context.Context, lid types.JID) (types.JID, error) {
	return m.cache.Load().GetPNForLID(ctx, lid)
}

func (m *lidMap) GetLIDForPN(ctx context.Context, pn types.JID) (types.JID, error) {
	return m.cache.Load().GetLIDForPN(ctx, pn)
}

func (m *lidMap) GetManyLIDsForPNs(ctx context.Context, pns []types.JID) (map[types.JID]types.JID, error) {
	return m.cache.Load().GetManyLIDsForPNs(ctx, storable("phone numbers", pns, validJID))
}

func validJID(jid types.JID) bool { return pgtext.Valid(jid.User) && pgtext.Valid(jid.Server) }

// storable returns the entries whose identifiers PostgreSQL stores. The caller's list stays as it is.
func storable[T any](kind string, list []T, valid func(T) bool) []T {
	refused := func(entry T) bool { return !valid(entry) }
	if !slices.ContainsFunc(list, refused) {
		return list
	}
	kept := slices.DeleteFunc(slices.Clone(list), refused)
	logLeftOut(kind, len(list)-len(kept))
	return kept
}

func logLeftOut(kind string, count int) {
	if count > 0 {
		slog.Warn("whatsmeow entries left out: PostgreSQL refuses their identifiers", "kind", kind, "count", count)
	}
}

// lostWrite is the first write of a call into whatsmeow that failed for a reason that can pass. whatsmeow only logs it.
type lostWrite struct {
	mu  sync.Mutex
	err error
}

type lostWriteKey struct{}

// noteLostWrite tells the caller of whatsmeow about a failed write, if it put a lostWrite into the context. Every write
// of DownloadHistorySync uses it except PutDevice: whatsmeow keeps the new values in memory, so another download would
// not save them, but the next change of the device does.
func noteLostWrite(ctx context.Context, err error) error {
	if lost, ok := ctx.Value(lostWriteKey{}).(*lostWrite); ok && transient(err) {
		lost.mu.Lock()
		defer lost.mu.Unlock()
		if lost.err == nil {
			lost.err = err
		}
	}
	return err
}
