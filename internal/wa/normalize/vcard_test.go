package normalize

import (
	"errors"
	"strings"
	"testing"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/google/go-cmp/cmp"
)

func str(v string) *string { return &v }

const (
	sentVCard     = "BEGIN:VCARD\nVERSION:3.0\nN:de teste Zappaz;Contato;;;\nFN:undefined\nTEL;type=CELL;type=VOICE;waid=5511999999999:+5511999999999\nEND:VCARD"
	receivedVCard = "BEGIN:VCARD\nVERSION:3.0\nN:;Maria;;;\nFN:Maria\nTEL;type=CELL;type=VOICE;waid=5511900000000:+55 11 90000-0000\nEND:VCARD"
)

func TestCreateVCardMatchesBaileys(t *testing.T) {
	contact := VCardInput{FirstName: "Ana Maria", LastName: "Silva Santos", WUID: "5511999999999@s.whatsapp.net"}
	got, err := CreateVCard(contact)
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
	if got != want {
		t.Fatalf("%s", got)
	}
	blank := contact
	blank.DisplayName = str("")
	got, err = CreateVCard(blank)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "\nFN:\n") {
		t.Fatal(got)
	}
	empty := contact
	got2, err := CreateVCard(empty)
	if err != nil || got2 != want {
		t.Fatal(got2, err)
	}
}

func TestCreateVCardEscapesAndRoundTrips(t *testing.T) {
	display := "Ana\r\nMaria\rSilva\nSantos;\\,"
	contact := VCardInput{
		FirstName:    "Ana; Maria",
		LastName:     `Silva, Santos\Filho`,
		WUID:         "5511999999999@s.whatsapp.net",
		DisplayName:  &display,
		Organization: `Empresa; Brasil, \ Suporte`,
		Email:        `ana;,\@example.test`,
		URL:          "https://example.test/a;b,c?q=one,two;three",
	}
	got, err := CreateVCard(contact)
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
	if got != want {
		t.Fatalf("%s", got)
	}
	parsed := ParseVCard(got)
	wantParsed := &ParsedVCard{
		Name:         str("Ana\nMaria\nSilva\nSantos;\\,"),
		FirstName:    str("Ana; Maria"),
		LastName:     str(`Silva, Santos\Filho`),
		Phones:       []VCardPhone{{Number: "+5511999999999", WAID: str("5511999999999"), Types: []string{"CELL", "VOICE"}}},
		Emails:       []string{`ana;,\@example.test`},
		Organization: str(`Empresa; Brasil, \ Suporte`),
	}
	if diff := cmp.Diff(wantParsed, parsed); diff != "" {
		t.Fatal(diff)
	}
}

func TestCreateVCardRejectsInjection(t *testing.T) {
	base := VCardInput{FirstName: "Ana Maria", LastName: "Silva Santos", WUID: "5511999999999@s.whatsapp.net"}
	for _, url := range []string{"https://example.test/\rX:bad", "https://example.test/\nX:bad", "https://example.test/\r\nX:bad"} {
		item := base
		item.URL = url
		_, err := CreateVCard(item)
		var app *apperr.Error
		if !errors.As(err, &app) || app.Status != 400 || app.Message != "Contact URL must not contain line breaks" {
			t.Fatal(err)
		}
	}
	for _, wuid := range []string{"123@lid", "123@g.us", "123:4@s.whatsapp.net", "123@s.whatsapp.net\nTEL:bad", "@s.whatsapp.net", "abc@s.whatsapp.net"} {
		item := base
		item.WUID = wuid
		_, err := CreateVCard(item)
		var app *apperr.Error
		if !errors.As(err, &app) || app.Status != 400 || app.Message != "Contact must have a phone-number WhatsApp JID" {
			t.Fatal(wuid, err)
		}
	}
}

func TestNormalizeVCardContactPortsSharedCards(t *testing.T) {
	got := NormalizeVCardContact(nil, str(sentVCard))
	want := SharedContact{
		Name:  str("Contato de teste Zappaz"),
		VCard: str(sentVCard),
		Parsed: &ParsedVCard{
			Name:      str("Contato de teste Zappaz"),
			FirstName: str("Contato"),
			LastName:  str("de teste Zappaz"),
			Phones:    []VCardPhone{{Number: "+5511999999999", WAID: str("5511999999999"), Types: []string{"CELL", "VOICE"}}},
			Emails:    []string{},
		},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatal(diff)
	}
	local := "Nome local ao compartilhamento"
	got = NormalizeVCardContact(&local, str(receivedVCard))
	if deref(got.Name) != local || deref(got.Parsed.Name) != "Maria" || deref(got.Parsed.FirstName) != "Maria" || got.Parsed.LastName != nil {
		t.Fatalf("%+v", got.Parsed)
	}
	if got.Parsed.Phones[0].Number != "+55 11 90000-0000" || deref(got.Parsed.Phones[0].WAID) != "5511900000000" {
		t.Fatal(got.Parsed.Phones)
	}
	undefined := "undefined"
	if deref(NormalizeVCardContact(&undefined, str(receivedVCard)).Name) != "Maria" {
		t.Fatal("undefined display name")
	}
}

func TestParseVCardFoldingAndRejection(t *testing.T) {
	vcard := "BEGIN:VCARD\r\nVERSION:3.0\r\nN:Silva;Ana;;;\r\nFN:Ana\\, Silva\\nSuporte\r\nORG:Empresa\\; Brasil;Aten\r\n dimento\r\nitem1.TEL;TYPE=\"CELL,VOICE\";TYPE=CELL;waid=123:tel:+123\r\nTEL;HOME:+456\r\nEMAIL:ana@example.com\r\nEMAIL:mailto:suporte@example.com\r\nEND:VCARD\r\n"
	got := NormalizeVCardContact(nil, &vcard)
	want := SharedContact{
		Name:  str("Ana, Silva\nSuporte"),
		VCard: &vcard,
		Parsed: &ParsedVCard{
			Name:         str("Ana, Silva\nSuporte"),
			FirstName:    str("Ana"),
			LastName:     str("Silva"),
			Phones:       []VCardPhone{{Number: "+123", WAID: str("123"), Types: []string{"CELL", "VOICE"}}, {Number: "+456", Types: []string{"HOME"}}},
			Emails:       []string{"ana@example.com", "suporte@example.com"},
			Organization: str("Empresa; Brasil / Atendimento"),
		},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatal(diff)
	}
	for _, card := range []string{"", "BEGIN:VCARD", "not a vcard", "BEGIN:VCARD\nVERSION:3.0\nEND:VCARD", "BEGIN:VCARD\nFN;ENCODING=QUOTED-PRINTABLE:Jos=C3=A9\nEND:VCARD"} {
		got := NormalizeVCardContact(str("Contato"), &card)
		if deref(got.Name) != "Contato" || deref(got.VCard) != card || got.Parsed != nil {
			t.Fatalf("%q %+v", card, got)
		}
	}
	empty := NormalizeVCardContact(nil, nil)
	if empty.Name != nil || empty.VCard != nil || empty.Parsed != nil {
		t.Fatal(empty)
	}
	if ParseVCard("BEGIN:VCARD\nFN:Um\nBEGIN:VCARD\nFN:Dois\nEND:VCARD\nEND:VCARD") != nil {
		t.Fatal("nested")
	}
	phones := ParseVCard("BEGIN:VCARD\nVERSION:4.0\nFN:Contato\nTEL;VALUE=uri;TYPE=cell:tel:+5511999999999\nEND:VCARD")
	if phones == nil || len(phones.Phones) != 1 || phones.Phones[0].WAID != nil || phones.Phones[0].Number != "+5511999999999" || phones.Phones[0].Types[0] != "CELL" {
		t.Fatalf("%+v", phones)
	}
}
