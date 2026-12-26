package wa

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"time"

	"github.com/benalexb/zappaz-go/internal/clock"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/types"
	"go.mau.fi/whatsmeow/types/events"
)

// dropOldSessions handles WhatsApp's notice that a contact has a new identity key, mostly from a new installation.
// Before the event, whatsmeow deletes the sessions and identity keys of the user in the notice. It looks for them under
// the phone number only, and since the move to the LID they are under the LID.
func dropOldSessions(ctx context.Context, device *store.Device, evt *events.IdentityChange) {
	stored, ok := device.Sessions.(*deviceStore) // not after a logout
	if !ok || evt.Implicit {                     // whatsmeow found the change in a message, and deleted the right ones
		return
	}
	if err := stored.dropIdentity(ctx, evt.JID, evt.Timestamp); err != nil {
		slog.Warn("sessions of a contact with a new identity key not deleted: the next message to it must be sent again", "error", err)
	}
}

// dropIdentity deletes the sessions and identity keys that a contact had before the time of the change, under the phone
// number and under the LID. A new phone ends the linked devices too, so all of them go. The change of a linked device
// concerns only that one.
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

	s.renewedLock.Lock()
	defer s.renewedLock.Unlock()
	renewed := []string{}
	for address, at := range s.renewed {
		if !at.Before(changed) {
			renewed = append(renewed, address)
		}
	}
	device := ""
	if contact.Device != 0 {
		device = strconv.Itoa(int(contact.Device))
	}
	// Not in one transaction: a message changes the same rows in the other order, and one of the two would fail.
	for _, table := range []string{"whatsmeow_sessions", "whatsmeow_identity_keys"} {
		if _, err := s.db.Exec(ctx, `DELETE FROM `+table+` WHERE our_jid=$1 AND split_part(their_id, ':', 1) = ANY($2)
			AND ($3 = '' OR split_part(their_id, ':', 2) = $3) AND their_id <> ALL($4)`, s.JID, users, device, renewed); err != nil {
			return fmt.Errorf("delete from %s: %w", table, err)
		}
	}
	return nil
}

// DeleteIdentity is called when a message brings a new identity key before WhatsApp's notice. The session of that message
// must survive the notice: the contact goes on with it, and we could not read what follows.
//
// whatsmeow's own method takes the address as a pattern, in which the _ of a LID fits any character.
func (s *deviceStore) DeleteIdentity(ctx context.Context, address string) error {
	s.renewedLock.Lock()
	defer s.renewedLock.Unlock()
	if _, err := s.db.Exec(ctx, `DELETE FROM whatsmeow_identity_keys WHERE our_jid=$1 AND their_id=$2`, s.JID, address); err != nil {
		return err
	}
	s.renewed[address] = clock.Now()
	return nil
}
