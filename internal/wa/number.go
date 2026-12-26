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

// lookupForms are the numbers to ask for: the given one and, for some countries, the other way to write it.
func lookupForms(user string) []string {
	forms := []string{"+" + user}
	if other := jidutil.OtherForm(user); other != "" {
		forms = append(forms, "+"+other)
	}
	return forms
}

// knownNumber follows up on a failure that says jid is not on WhatsApp. whatsmeow asks for exactly that number, but
// WhatsApp can know the account by another form of it, which this returns. Without one, it returns cause.
func knownNumber(ctx context.Context, cli any, jid types.JID, cause error) (types.JID, error) {
	lookup, ok := cli.(numberLookup)
	if !ok || !errors.Is(cause, whatsmeow.ErrRecipientNotOnWhatsApp) {
		return types.EmptyJID, cause
	}
	rows, err := lookup.IsOnWhatsApp(ctx, lookupForms(jid.User))
	if err != nil {
		return types.EmptyJID, err
	}
	var found types.JID
	for _, row := range rows {
		number := row.PhoneNumber
		if number.IsEmpty() {
			number = row.JID
		}
		number = number.ToNonAD()
		if !row.IsIn || number.Server != types.DefaultUserServer {
			continue
		}
		// Two accounts: only the caller can know which one is meant.
		if !found.IsEmpty() && found != number {
			return types.EmptyJID, cause
		}
		found = number
	}
	if found.IsEmpty() {
		return types.EmptyJID, cause
	}
	return found, nil
}
