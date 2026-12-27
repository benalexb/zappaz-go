package wa

import (
	"context"
	"errors"

	"github.com/benalexb/zappaz-go/internal/wa/jidutil"
	"go.mau.fi/whatsmeow"
	"go.mau.fi/whatsmeow/types"
)

// numberLookup asks WhatsApp which accounts phone numbers have.
type numberLookup interface {
	IsOnWhatsApp(ctx context.Context, phones []string) ([]types.IsOnWhatsAppResponse, error)
}

// learnedNumber returns the other form of a number when whatsmeow knows an account only for that one, for example from an
// incoming message. Otherwise every send to the number would ask WhatsApp again. The send itself reports a failure of
// the database.
func (rt *Runtime) learnedNumber(ctx context.Context, given types.JID) types.JID {
	other := jidutil.OtherForm(given.User)
	if given.Server != types.DefaultUserServer || other == "" {
		return given
	}
	known := types.NewJID(other, types.DefaultUserServer)
	if lid, err := rt.lidForPN(ctx, given.String()); err != nil || lid != "" {
		return given
	}
	if lid, err := rt.lidForPN(ctx, known.String()); err != nil || lid == "" {
		return given
	}
	return known
}

// lookupForms are the numbers to ask for: the given one and, for some countries, the other way to write it.
func lookupForms(user string) []string {
	forms := []string{"+" + user}
	if other := jidutil.OtherForm(user); other != "" {
		forms = append(forms, "+"+other)
	}
	return forms
}

// knownNumber follows up on a failure that says jid is not on WhatsApp. whatsmeow asks for exactly that number, but
// WhatsApp can know the account by the other form of it, which this returns. Without one, it returns cause.
func knownNumber(ctx context.Context, cli any, jid types.JID, cause error) (types.JID, error) {
	lookup, ok := cli.(numberLookup)
	other := jidutil.OtherForm(jid.User)
	if !ok || other == "" || !errors.Is(cause, whatsmeow.ErrRecipientNotOnWhatsApp) {
		return types.EmptyJID, cause
	}
	rows, err := lookup.IsOnWhatsApp(ctx, lookupForms(jid.User))
	if err != nil {
		return types.EmptyJID, err
	}
	accounts := map[string]types.JID{}
	for _, row := range rows {
		number := row.PhoneNumber
		if number.IsEmpty() {
			number = row.JID
		}
		if row.IsIn && number.Server == types.DefaultUserServer {
			accounts[number.User] = row.JID.ToNonAD()
		}
	}
	given, hasGiven := accounts[jid.User]
	known, hasOther := accounts[other]
	switch {
	case hasOther && (!hasGiven || given == known):
		return types.NewJID(other, types.DefaultUserServer), nil
	case hasGiven:
		// WhatsApp has an account for the given number after all, so nobody else gets the message.
		return jid, nil
	}
	return types.EmptyJID, cause
}
