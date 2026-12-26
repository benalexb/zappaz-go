package chat

import (
	"context"
	"fmt"
	"net/http"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/wa"
	"github.com/benalexb/zappaz-go/internal/wa/jidutil"
	"github.com/jackc/pgx/v5"
)

// GroupDirectory asks WhatsApp for a group. *wa.Engine implements it.
type GroupDirectory interface {
	GroupRoster(ctx context.Context, sessionID, groupJID string) (wa.GroupRoster, error)
}

// MemberDTO is one member of a group. JID is the identifier a mention of the member uses in that group.
// Name is null when the session's contacts have no name for the member.
type MemberDTO struct {
	JID         string  `json:"jid"`
	PhoneNumber *string `json:"phoneNumber"`
	LID         *string `json:"lid"`
	Name        *string `json:"name"`
	IsAdmin     bool    `json:"isAdmin"`
	IsMe        bool    `json:"isMe"`
}

// ListMembers returns the members WhatsApp lists for a group now, with the names of the session's contacts.
func (s *Store) ListMembers(ctx context.Context, sessionID, conversationID string, groups GroupDirectory) ([]MemberDTO, error) {
	if !zodUUID.MatchString(conversationID) {
		return nil, invalidID("conversationId")
	}
	jid, err := s.listedChatJID(ctx, sessionID, conversationID)
	if err != nil {
		return nil, err
	}
	if !jidutil.IsGroup(jid) {
		return nil, apperr.BadRequest("The conversation is not a group")
	}
	if groups == nil {
		return nil, apperr.New(http.StatusConflict, apperr.CodeSessionNotConnected, "Session is disconnected")
	}
	roster, err := groups.GroupRoster(ctx, sessionID, jid)
	if err != nil {
		return nil, passSend(err, "list group members")
	}
	if err := s.StoreGroupNames(ctx, sessionID, []GroupName{{JID: jid, Name: roster.Name}}); err != nil {
		return nil, err
	}
	contacts, err := s.memberContacts(ctx, sessionID, roster.Members)
	if err != nil {
		return nil, err
	}
	out := make([]MemberDTO, len(roster.Members))
	for i, member := range roster.Members {
		out[i] = memberDTO(member, contacts)
	}
	return out, nil
}

type memberContact struct {
	JID   string
	Phone *string
	LID   *string
	Name  *string
}

func memberDTO(member wa.GroupMember, contacts map[string]memberContact) MemberDTO {
	out := MemberDTO{JID: member.JID, IsAdmin: member.Admin, IsMe: member.Me}
	for _, jid := range []string{member.JID, member.LID, member.PhoneJID} {
		contact, ok := contacts[jid]
		if !ok || jid == "" {
			continue
		}
		if out.Name == nil {
			out.Name = contact.Name
		}
		// A group that hides phone numbers lists only the LID, and the session can know the number from elsewhere.
		if out.PhoneNumber == nil {
			out.PhoneNumber = contact.Phone
		}
		if out.LID == nil {
			out.LID = contact.LID
		}
	}
	if phone, lid, err := jidutil.ContactIdentifiers(member.PhoneJID, member.LID); err == nil {
		if phone != "" {
			out.PhoneNumber = &phone
		}
		if lid != "" {
			out.LID = &lid
		}
	}
	return out
}

// memberContacts indexes the contacts of the members by each identifier they have.
func (s *Store) memberContacts(ctx context.Context, sessionID string, members []wa.GroupMember) (map[string]memberContact, error) {
	jids := make([]string, 0, 2*len(members))
	for _, member := range members {
		jids = append(jids, member.JID)
		for _, alias := range []string{member.PhoneJID, member.LID} {
			if alias != "" && alias != member.JID {
				jids = append(jids, alias)
			}
		}
	}
	rows, err := s.pool.Query(ctx, `
		SELECT jid, phone_number, lid, COALESCE(NULLIF(local_name, ''), NULLIF(name, ''), NULLIF(push_name, ''))
		FROM wa_contacts
		WHERE session_id = $1 AND (jid = ANY($2::text[]) OR lid = ANY($2::text[])
			OR phone_number IN (SELECT split_part(given, '@', 1) FROM unnest($2::text[]) AS given WHERE given LIKE '%@s.whatsapp.net'))`,
		sessionID, jids)
	if err != nil {
		return nil, fmt.Errorf("list member contacts: %w", err)
	}
	found, err := pgx.CollectRows(rows, pgx.RowToStructByPos[memberContact])
	if err != nil {
		return nil, fmt.Errorf("list member contacts: %w", err)
	}
	out := make(map[string]memberContact, 2*len(found))
	for _, contact := range found {
		out[contact.JID] = contact
		if contact.LID != nil {
			out[*contact.LID] = contact
		}
		if contact.Phone != nil {
			out[*contact.Phone+"@s.whatsapp.net"] = contact
		}
	}
	return out, nil
}
