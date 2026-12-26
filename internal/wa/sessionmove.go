package wa

import (
	"context"
	"fmt"
	"slices"

	groupRecord "go.mau.fi/libsignal/groups/state/record"
	"go.mau.fi/libsignal/state/record"
	"go.mau.fi/util/dbutil"
	"go.mau.fi/whatsmeow/store"
	"go.mau.fi/whatsmeow/store/sqlstore"
	"go.mau.fi/whatsmeow/types"
)

// contactMove is the move of the encryption data of one contact, from the addresses of the phone number to those of
// the LID.
type contactMove struct {
	turn chan struct{} // holds one entry while a goroutine moves the contact
	done bool          // needs the turn
}

// MigratePNToLID moves the sessions, identity keys and sender keys of a contact to the LID. whatsmeow calls it for each
// message, and goes on with the LID also after an error.
//
// whatsmeow's own method counts a contact as moved before the transaction commits. This one counts it only when the move
// worked, or can never work. A second caller waits: it would find no session under the LID yet and make a new one.
func (s *deviceStore) MigratePNToLID(ctx context.Context, pn, lid types.JID) error {
	move, unlock, err := s.lockMove(ctx, pn.SignalAddressUser())
	if err != nil {
		return err
	}
	defer unlock()
	if move.done {
		return nil
	}
	err = s.moveToLID(ctx, pn, lid)
	if transient(err) && ctx.Err() == nil {
		// Mostly a connection that was cut, and the next one works. Then the message that needs the move is not lost.
		err = s.moveToLID(ctx, pn, lid)
	}
	move.done = err == nil || ctx.Err() == nil && !transient(err)
	return err
}

// lockMove waits until nobody else moves the contact.
func (s *deviceStore) lockMove(ctx context.Context, contact string) (move *contactMove, unlock func(), err error) {
	s.movesLock.Lock()
	move = s.moves[contact]
	if move == nil {
		move = &contactMove{turn: make(chan struct{}, 1)}
		s.moves[contact] = move
	}
	s.movesLock.Unlock()
	select {
	case move.turn <- struct{}{}:
		return move, func() { <-move.turn }, nil
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	}
}

// anythingQuery finds out if there is something to move. Mostly there is not, and then this one query replaces the six of
// whatsmeow's move. Each of them reads all rows of the device, which adds up in the first message to a large group.
const anythingQuery = `
	SELECT EXISTS (SELECT FROM whatsmeow_sessions WHERE our_jid=$1 AND their_id LIKE $2 || ':%')
		OR EXISTS (SELECT FROM whatsmeow_sender_keys WHERE our_jid=$1 AND sender_id LIKE $2 || ':%')
		OR EXISTS (SELECT FROM whatsmeow_identity_keys WHERE our_jid=$1 AND their_id LIKE $2 || ':%')`

func (s *deviceStore) moveToLID(ctx context.Context, pn, lid types.JID) error {
	var anything bool
	if err := s.db.QueryRow(ctx, anythingQuery, s.JID, pn.SignalAddressUser()).Scan(&anything); err != nil {
		return fmt.Errorf("find data to move to the LID: %w", err)
	}
	if !anything {
		return nil
	}
	return s.db.DoTxn(ctx, nil, func(ctx context.Context) error {
		if err := s.settleContested(ctx, pn.SignalAddressUser(), lid.SignalAddressUser()); err != nil {
			return err
		}
		// A new store, because this one would remember the contact. Nothing else in it is used.
		mover := sqlstore.NewSQLStore(s.Container, types.EmptyJID)
		mover.JID = s.JID
		return mover.MigratePNToLID(ctx, pn, lid)
	})
}

// contestedQuery finds what is stored under both addresses of a device. whatsmeow's move replaces what is under the LID.
// replace and LIKE are those of the move, so that the rows are the same. The rows stay locked, because a message to the
// LID can use the session at the same time, and a session that goes back to an earlier state uses a key twice.
const contestedQuery = `
	SELECT 1 AS step, '' AS chat, sessions.* FROM (
		SELECT pn.their_id AS address, pn.session AS under_pn, lid.session AS under_lid
		FROM whatsmeow_sessions pn
		JOIN whatsmeow_sessions lid ON lid.our_jid=pn.our_jid AND lid.their_id=replace(pn.their_id, $2, $3)
		WHERE pn.our_jid=$1 AND pn.their_id LIKE $2 || ':%' FOR UPDATE
	) sessions
	UNION ALL SELECT 2, sender_keys.* FROM (
		SELECT pn.chat_id, pn.sender_id, pn.sender_key, lid.sender_key
		FROM whatsmeow_sender_keys pn
		JOIN whatsmeow_sender_keys lid ON lid.our_jid=pn.our_jid AND lid.chat_id=pn.chat_id AND lid.sender_id=replace(pn.sender_id, $2, $3)
		WHERE pn.our_jid=$1 AND pn.sender_id LIKE $2 || ':%' FOR UPDATE
	) sender_keys
	UNION ALL SELECT 3, '', identities.* FROM (
		SELECT pn.their_id, pn.identity, lid.identity
		FROM whatsmeow_identity_keys pn
		JOIN whatsmeow_identity_keys lid ON lid.our_jid=pn.our_jid AND lid.their_id=replace(pn.their_id, $2, $3)
		WHERE pn.our_jid=$1 AND pn.their_id LIKE $2 || ':%' AND pn.identity<>lid.identity FOR UPDATE
	) identities
	ORDER BY step`

type contestedRow struct {
	step              int
	chat, address     string
	underPN, underLID []byte
}

var scanContested = dbutil.ConvertRowFn[contestedRow](func(row dbutil.Scannable) (out contestedRow, err error) {
	err = row.Scan(&out.step, &out.chat, &out.address, &out.underPN, &out.underLID)
	return out, err
})

// settleContested changes the rows under the phone number so that the move after it loses nothing that is under the LID.
//
// Usually the LID has the newer ones, from after a failed move. But the phone number can have them too, when the contact
// got a message there before the LID was known. No row says which it is, so both are kept: libsignal tries every state of
// a session (see PutSession for what it does to them), and finds a sender key by its ID.
func (s *deviceStore) settleContested(ctx context.Context, pn, lid string) error {
	rows, err := scanContested.NewRowIter(s.db.Query(ctx, contestedQuery, s.JID, pn, lid)).AsList()
	if err != nil {
		return fmt.Errorf("find data under both addresses: %w", err)
	}
	for _, row := range rows {
		switch row.step {
		case 1:
			err = s.SQLStore.PutSession(ctx, row.address, joinSessions(row.underLID, row.underPN)) // with other states than before
		case 2:
			err = s.PutSenderKey(ctx, row.chat, row.address, joinSenderKeys(row.underLID, row.underPN))
		case 3:
			// The contact has a new identity. libsignal refuses a session with another one than the stored one, and
			// whatsmeow then leaves the device out of a message. Without a session it makes a new one.
			if err = s.DeleteSession(ctx, row.address); err == nil {
				err = s.DeleteIdentity(ctx, row.address)
			}
		}
		if err != nil {
			return fmt.Errorf("settle data under both addresses: %w", err)
		}
	}
	return nil
}

// The limits of libsignal, which does not export them: a session has the state in use and 40 previous ones.
const (
	maxSessionStates   = 1 + 40
	maxSenderKeyStates = 5
)

func joinSessions(underLID, underPN []byte) []byte {
	records := store.SignalProtobufSerializer.Session
	second, err := records.Deserialize(underPN)
	if err != nil || second.SessionState == nil {
		return underLID // libsignal cannot read the other one either
	}
	first, err := records.Deserialize(underLID)
	if err != nil || first.SessionState == nil {
		return underPN
	}
	// The session of the LID stays the one in use. It is mostly the newer one, and the contact can also read it when she has
	// not answered it yet: such a message has all that she needs for a new session.
	states := joinStates(slices.Insert(first.PreviousStates, 0, first.SessionState),
		slices.Insert(second.PreviousStates, 0, second.SessionState))
	states = states[:min(len(states), maxSessionStates)]
	return records.Serialize(&record.SessionStructure{SessionState: states[0], PreviousStates: states[1:]})
}

func joinSenderKeys(underLID, underPN []byte) []byte {
	records := store.SignalProtobufSerializer.SenderKeyRecord
	second, err := records.Deserialize(underPN)
	if err != nil {
		return underLID
	}
	first, err := records.Deserialize(underLID)
	if err != nil {
		return underPN
	}
	// libsignal takes the first state with the ID of a message, and drops a message from before it as already seen. So of
	// two states of one key the earlier stays, which can make all later message keys too. Of a key of our own the later
	// one stays, because the earlier one would use message keys twice.
	states := make([]*groupRecord.SenderKeyStateStructure, 0, maxSenderKeyStates)
	for _, state := range joinStates(first.SenderKeyStates, second.SenderKeyStates) {
		i := slices.IndexFunc(states, func(other *groupRecord.SenderKeyStateStructure) bool { return other.KeyID == state.KeyID })
		if i < 0 {
			states = append(states, state)
			continue
		}
		own := slices.ContainsFunc(state.SigningKeyPrivate, func(b byte) bool { return b != 0 }) // zeros for the key of a contact
		if earlier := state.SenderChainKey.Iteration < states[i].SenderChainKey.Iteration; earlier != own {
			states[i] = state
		}
	}
	first.SenderKeyStates = states[:min(len(states), maxSenderKeyStates)]
	return records.Serialize(first)
}

// joinStates begins with the state in use of each record, which is its first one, so that a limit drops old ones.
func joinStates[S any](first, second []S) []S {
	if len(first) == 0 || len(second) == 0 {
		return append(first, second...)
	}
	return slices.Concat(first[:1], second[:1], first[1:], second[1:])
}
