package wa

import (
	"regexp"
	"strings"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/wa/jidutil"
	"github.com/benalexb/zappaz-go/internal/wa/normalize"
)

// VCardContact is one contact card. A nil DisplayName falls back to
// "first last"; an empty string is kept, including an empty FN line.
type VCardContact struct {
	FirstName    string
	LastName     string
	PhoneNumber  string
	DisplayName  *string
	Organization string
	URL          string
	Email        string
}

// phoneUserJID is the user JID left by CreateJID. Device suffixes and LIDs are rejected
// because CreateJID returns an existing JID unchanged.
var phoneUserJID = regexp.MustCompile(`^(\d+)@s\.whatsapp\.net$`)

// BuildVCard returns the vCard text and the display name stored on the message.
// The URL is copied as given: escaping it would change a value the user typed.
func BuildVCard(contact VCardContact) (string, string, error) {
	wuid := jidutil.CreateJID(contact.PhoneNumber)
	if !phoneUserJID.MatchString(wuid) {
		return "", "", apperr.BadRequest("Contact must have a phone-number WhatsApp JID")
	}
	if strings.ContainsAny(contact.URL, "\r\n") {
		return "", "", apperr.BadRequest("Contact URL must not contain line breaks")
	}
	display := contact.FirstName + " " + contact.LastName
	if contact.DisplayName != nil {
		display = *contact.DisplayName
	}
	text, err := normalize.CreateVCard(normalize.VCardInput{
		FirstName:    contact.FirstName,
		LastName:     contact.LastName,
		WUID:         wuid,
		DisplayName:  &display,
		Organization: contact.Organization,
		Email:        contact.Email,
		URL:          contact.URL,
	})
	if err != nil {
		return "", "", err
	}
	return text, display, nil
}
