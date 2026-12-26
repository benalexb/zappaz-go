package wa

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/benalexb/zappaz-go/internal/clock"
	"go.mau.fi/util/dbutil"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

// dropOldSessions handles WhatsApp's notice that a contact has a new identity key, mostly from a new installation.
// Before the event, whatsmeow deletes the sessions and identity keys of the user in the notice. It looks for them under
// the phone number only, and since the move to the LID they are under the LID.
//
// A notice for the phone of our own account is left alone: a new installation there logs us out.
func dropOldSessions(ctx context.Context, sessionID string, device *store.Device, evt *events.IdentityChange) {
	stored, ok := device.Sessions.(*deviceStore) // not after a logout
	if !ok || evt.Implicit {                     // whatsmeow found the change in a message, and deleted the right ones
		return
	}
	if evt.JID.Device == 0 && (evt.JID.User == device.GetJID().User || evt.JID.User == device.GetLID().User) {
		return
	}
	if err := stored.dropIdentity(ctx, evt.JID, evt.Timestamp); err != nil {
		slog.Warn("old encryption sessions of a contact not deleted: WhatsApp will ask again for the next message", "sessionId", sessionID, "error", err)
	}
}

// storedKeysQuery finds the addresses of a contact that have a session or an identity key.
const storedKeysQuery = `
	SELECT address, identity FROM (
		SELECT their_id FROM whatsmeow_sessions
		WHERE our_jid=$1 AND split_part(their_id, ':', 1) = ANY($2) AND ($3 = '' OR split_part(their_id, ':', 2) = $3)
		UNION SELECT their_id FROM whatsmeow_identity_keys
		WHERE our_jid=$1 AND split_part(their_id, ':', 1) = ANY($2) AND ($3 = '' OR split_part(their_id, ':', 2) = $3)
	) stored (address)
	LEFT JOIN whatsmeow_identity_keys ON our_jid=$1 AND their_id=address`

type storedKey struct {
	address string
	key     []byte // nil when there is only a session
}

var scanStoredKey = dbutil.ConvertRowFn[storedKey](func(row dbutil.Scannable) (out storedKey, err error) {
	err = row.Scan(&out.address, &out.key)
	return out, err
})

// dropIdentity deletes the sessions and identity keys that a contact had before the time of the change, under the phone
// number and under the LID. A new phone ends the linked devices too, so all of them go. The change of a linked device
// concerns only that one.
//
// An identity key that the contact used after the change is the one of the new installation, and its session must stay: the
// contact goes on with it, and we could not read what follows. That happens when the notice is handled after a message, or
// once more.
func (s *deviceStore) dropIdentity(ctx context.Context, contact types.JID, changed time.Time) error {
	pn, lid := contact.ToNonAD(), contact.ToNonAD()
	var err error
	switch contact.Server {
	case types.DefaultUserServer:
		lid, err = s.lids.GetLIDForPN(ctx, pn)
	case types.HiddenUserServer:
		pn, err = s.lids.GetPNForLID(ctx, lid)
	default:
		return nil
	}
	if err != nil {
		return fmt.Errorf("look up the other address: %w", err)
	}
	users := make([]string, 0, 2)
	for _, jid := range []types.JID{pn, lid} {
		if !jid.IsEmpty() {
			users = append(users, jid.SignalAddressUser())
		}
	}
	if !pn.IsEmpty() { // a move at the same time could copy an old session to the LID
		_, unlock, err := s.lockMove(ctx, pn.SignalAddressUser())
		if err != nil {
			return err
		}
		defer unlock()
	}
	device := ""
	if contact.Device != 0 {
		device = strconv.Itoa(int(contact.Device))
	}

	stored, err := scanStoredKey.NewRowIter(s.db.Query(ctx, storedKeysQuery, s.JID, users, device)).AsList()
	if err != nil {
		return fmt.Errorf("find the stored identity keys: %w", err)
	}
	for _, old := range stored {
		if s.usedSince(old.key, changed) {
			continue
		}
		// One row at a time, so that this never holds one row and waits for another: a message to a group changes many
		// sessions in one transaction, in any order. And only with the key that was read, because a message can bring the
		// new one in the meantime.
		for _, query := range []string{
			`DELETE FROM whatsmeow_sessions WHERE our_jid=$1 AND their_id=$2
				AND (SELECT identity FROM whatsmeow_identity_keys WHERE our_jid=$1 AND their_id=$2) IS NOT DISTINCT FROM $3`,
			`DELETE FROM whatsmeow_identity_keys WHERE our_jid=$1 AND their_id=$2 AND identity=$3`,
		} {
			if _, err := s.db.Exec(ctx, query, s.JID, old.address, old.key); err != nil {
				return fmt.Errorf("delete the old session: %w", err)
			}
		}
	}
	return nil
}

func (s *deviceStore) usedSince(key []byte, changed time.Time) bool {
	if len(key) != 32 {
		return false
	}
	s.newKeysLock.Lock()
	defer s.newKeysLock.Unlock()
	at, ok := s.newKeys[[32]byte(key)]
	return ok && !at.Before(changed)
}

func (s *deviceStore) noteNewKeys(at time.Time, keys ...[32]byte) {
	s.newKeysLock.Lock()
	defer s.newKeysLock.Unlock()
	for _, key := range keys {
		s.newKeys[key] = at
	}
}

// clockTolerance is how far our clock can be behind that of WhatsApp, which sets the time of a change.
const clockTolerance = time.Minute

// keysOfMessage is the context key for the new identity keys that a message brings: a *[][32]byte.
type keysOfMessage struct{}

func (s *deviceStore) DoDecryptionTxn(ctx context.Context, fn func(context.Context) error) error {
	return s.SQLStore.DoDecryptionTxn(context.WithValue(ctx, keysOfMessage{}, new([][32]byte)), fn)
}

// PutIdentity notices new identity keys. whatsmeow stores the key again with each message.
func (s *deviceStore) PutIdentity(ctx context.Context, address string, key [32]byte) error {
	res, err := s.db.Exec(ctx, `INSERT INTO whatsmeow_identity_keys AS stored (our_jid, their_id, identity) VALUES ($1, $2, $3)
		ON CONFLICT (our_jid, their_id) DO UPDATE SET identity=excluded.identity WHERE stored.identity<>excluded.identity`, s.JID, address, key[:])
	if err != nil {
		return err
	}
	if changed, err := res.RowsAffected(); err != nil || changed == 0 {
		return err
	}
	if keys, ok := ctx.Value(keysOfMessage{}).(*[][32]byte); ok {
		*keys = append(*keys, key)
	} else { // WhatsApp has just given it to us, for a message of ours
		s.noteNewKeys(clock.Now().Add(clockTolerance), key)
	}
	return nil
}

// PutBufferedEvent ends the decryption of a message, and has the time at which WhatsApp got it. Our own clock would not do:
// the message can have waited for us since before the change.
func (s *deviceStore) PutBufferedEvent(ctx context.Context, hash [32]byte, plaintext []byte, sent time.Time) error {
	if keys, ok := ctx.Value(keysOfMessage{}).(*[][32]byte); ok {
		s.noteNewKeys(sent, *keys...)
	}
	return s.SQLStore.PutBufferedEvent(ctx, hash, plaintext, sent)
}

// DeleteIdentity takes the address literally. whatsmeow's own method takes it as a pattern, in which the _ of a LID fits
// any character.
func (s *deviceStore) DeleteIdentity(ctx context.Context, address string) error {
	_, err := s.db.Exec(ctx, `DELETE FROM whatsmeow_identity_keys WHERE our_jid=$1 AND their_id=$2`, s.JID, address)
	return err
}
