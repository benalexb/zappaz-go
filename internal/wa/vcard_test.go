package wa

import (
	"errors"
	"strings"
	"testing"

	"github.com/benalexb/zappaz-go/internal/apperr"
)

func TestBuildVCardFixtures(t *testing.T) {
	contact := VCardContact{FirstName: "Ana Maria", LastName: "Silva Santos", PhoneNumber: "5511999999999"}
	got, display, err := BuildVCard(contact)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		"BEGIN:VCARD",
		"VERSION:3.0",
		"N:Silva Santos;Ana Maria;;;",
		"FN:Ana Maria Silva Santos",
		"TEL;type=CELL;type=VOICE;waid=5511999999999:+5511999999999",
		"END:VCARD",
	}, "\n")
	if got != want || display != "Ana Maria Silva Santos" {
		t.Fatalf("display %q\n%s", display, got)
	}
	blank := ""
	contact.DisplayName = &blank
	got, display, err = BuildVCard(contact)
	if err != nil || display != "" || !strings.Contains(got, "\nFN:\n") {
		t.Fatalf("%q %s %v", display, got, err)
	}
	contact.DisplayName = nil
	contact.Organization, contact.Email, contact.URL = "", "", ""
	got, _, err = BuildVCard(contact)
	if err != nil || got != want {
		t.Fatal(got, err)
	}
	formatted, display, err := BuildVCard(VCardContact{FirstName: "Ana", LastName: "Maria", PhoneNumber: "+55 (11) 99999-9999"})
	if err != nil || display != "Ana Maria" || !strings.Contains(formatted, "waid=5511999999999:+5511999999999") {
		t.Fatal(formatted, display, err)
	}
}

func TestBuildVCardEscaping(t *testing.T) {
	for _, tc := range []struct{ in, escaped string }{
		{`\`, `\\`},
		{"a\r\nb", `a\nb`},
		{"a\rb", `a\nb`},
		{"a\nb", `a\nb`},
		{"a;b", `a\;b`},
		{"a,b", `a\,b`},
		{`,\`, `\,\\`},
	} {
		text, _, err := BuildVCard(VCardContact{FirstName: tc.in, LastName: "L", PhoneNumber: "5511999999999"})
		if err != nil {
			t.Fatal(err)
		}
		needle := "N:L;" + tc.escaped + ";;;"
		if !strings.Contains(text, needle) {
			t.Fatalf("%q → %s", tc.in, text)
		}
	}

	display := "Ana\r\nMaria\rSilva\nSantos;\\,"
	text, gotName, err := BuildVCard(VCardContact{
		FirstName:    "Ana; Maria",
		LastName:     `Silva, Santos\Filho`,
		PhoneNumber:  "5511999999999",
		DisplayName:  &display,
		Organization: `Empresa; Brasil, \ Suporte`,
		Email:        `ana;,\@example.test`,
		URL:          "https://example.test/a;b,c?q=one,two;three",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		"BEGIN:VCARD",
		"VERSION:3.0",
		`N:Silva\, Santos\\Filho;Ana\; Maria;;;`,
		`FN:Ana\nMaria\nSilva\nSantos\;\\\,`,
		`ORG:Empresa\; Brasil\, \\ Suporte;`,
		`EMAIL:ana\;\,\\@example.test`,
		"URL:https://example.test/a;b,c?q=one,two;three",
		"TEL;type=CELL;type=VOICE;waid=5511999999999:+5511999999999",
		"END:VCARD",
	}, "\n")
	if text != want || gotName != display {
		t.Fatalf("name %q\n%s", gotName, text)
	}
}

func TestBuildVCardRejectsURLAndJID(t *testing.T) {
	base := VCardContact{FirstName: "Ana Maria", LastName: "Silva Santos", PhoneNumber: "5511999999999"}
	for _, url := range []string{"https://example.test/\rX:bad", "https://example.test/\nX:bad", "https://example.test/\r\nX:bad"} {
		item := base
		item.URL = url
		_, _, err := BuildVCard(item)
		requireVCardRequest(t, err, "Contact URL must not contain line breaks")
	}
	for _, phone := range []string{"123@lid", "123@g.us", "123:4@s.whatsapp.net", "123@s.whatsapp.net\nTEL:bad", "@s.whatsapp.net", "abc@s.whatsapp.net"} {
		item := base
		item.PhoneNumber = phone
		_, _, err := BuildVCard(item)
		requireVCardRequest(t, err, "Contact must have a phone-number WhatsApp JID")
	}
	item := base
	item.PhoneNumber = "123@lid"
	item.URL = "https://example.test/\nX:bad"
	_, _, err := BuildVCard(item)
	requireVCardRequest(t, err, "Contact must have a phone-number WhatsApp JID")
}

func requireVCardRequest(t *testing.T, err error, message string) {
	t.Helper()
	var app *apperr.Error
	if !errors.As(err, &app) || app.Status != 400 || app.Code != apperr.CodeBadRequest || app.Message != message {
		t.Fatalf("%v", err)
	}
}
