package chat

import (
	"fmt"

	"github.com/benalexb/zappaz-go/internal/wa/jidutil"
	"github.com/google/uuid"
)

type sqlArgs struct{ values []any }

func (a *sqlArgs) add(value any) string {
	a.values = append(a.values, value)
	return fmt.Sprintf("$%d", len(a.values))
}

func identityClause(a *sqlArgs, remote string) (string, error) {
	normalized := jidutil.NormalizedUser(remote)
	if !jidutil.IsPrivate(normalized) {
		return "c.jid = " + a.add(normalized), nil
	}
	phone, lid, err := jidutil.ContactIdentifiers(normalized)
	if err != nil {
		return "", err
	}
	clause := "c.jid = " + a.add(normalized) + " OR ct.jid = " + a.add(normalized)
	if phone != "" {
		clause += " OR ct.phone_number = " + a.add(phone)
	}
	if lid != "" {
		clause += " OR ct.lid = " + a.add(lid)
	}
	return "(" + clause + ")", nil
}

func newID() (string, error) {
	id, err := uuid.NewV7()
	if err != nil {
		return "", fmt.Errorf("new id: %w", err)
	}
	return id.String(), nil
}
