package jidutil

import (
	"errors"
	"testing"

	"github.com/benalexb/zappaz-go/internal/apperr"
)

func TestNormalizedUser(t *testing.T) {
	t.Parallel()
	cases := []struct{ in, want string }{
		{"", ""},
		{"15551234567", ""},
		{"15551234567:4@s.whatsapp.net", "15551234567@s.whatsapp.net"},
		{"15551234567:4_1@s.whatsapp.net", "15551234567@s.whatsapp.net"},
		{"123@c.us", "123@s.whatsapp.net"},
		{"987654321:2@lid", "987654321@lid"},
		{"123@g.us", "123@g.us"},
	}
	for _, tc := range cases {
		if got := NormalizedUser(tc.in); got != tc.want {
			t.Fatalf("%q: got %q want %q", tc.in, got, tc.want)
		}
	}
}

func TestContactIdentifiers(t *testing.T) {
	t.Parallel()
	pn := "15551234567@s.whatsapp.net"
	lid := "987654321@lid"
	phone, gotLID, err := ContactIdentifiers(pn, "15551234567:2@s.whatsapp.net", lid, lid)
	if err != nil || phone != "15551234567" || gotLID != lid {
		t.Fatalf("%s %s %v", phone, gotLID, err)
	}
	phone, gotLID, err = ContactIdentifiers("123@g.us", "", "abc@lid")
	if err != nil || phone != "" || gotLID != "" {
		t.Fatalf("ignored %s %s %v", phone, gotLID, err)
	}
	if _, _, err = ContactIdentifiers(pn, "15550000000@s.whatsapp.net"); !conflict(err) {
		t.Fatalf("phone conflict %v", err)
	}
	if _, _, err = ContactIdentifiers(lid, "111@lid"); !conflict(err) {
		t.Fatalf("lid conflict %v", err)
	}
}

func TestMessageContactIdentifiers(t *testing.T) {
	t.Parallel()
	pn := "15551234567@s.whatsapp.net"
	lid := "987654321@lid"
	got, err := MessageContactIdentifiers(MessageKey{
		RemoteJID: "15551234567:4@s.whatsapp.net", RemoteJIDAlt: "987654321:2@lid", AddressingMode: "pn",
	})
	if err != nil || len(got) != 2 || got[0] != pn || got[1] != lid {
		t.Fatalf("%v %v", got, err)
	}
	got, err = MessageContactIdentifiers(MessageKey{
		RemoteJID: "987654321:2@lid", RemoteJIDAlt: "15551234567:4@s.whatsapp.net", AddressingMode: "lid",
	})
	if err != nil || got[0] != lid || got[1] != pn {
		t.Fatalf("%v %v", got, err)
	}
	ids, err := MessageContactIdentifiers(MessageKey{RemoteJID: lid, AddressingMode: "lid"})
	if err != nil {
		t.Fatal(err)
	}
	phone, gotLID, err := ContactIdentifiers(ids...)
	if err != nil || phone != "" || gotLID != lid {
		t.Fatalf("missing alt %s %s %v", phone, gotLID, err)
	}
	ids, err = MessageContactIdentifiers(MessageKey{RemoteJID: pn, RemoteJIDAlt: "123@g.us"})
	if err != nil {
		t.Fatal(err)
	}
	phone, gotLID, err = ContactIdentifiers(ids...)
	if err != nil || phone != "15551234567" || gotLID != "" {
		t.Fatalf("bad alt %s %s %v", phone, gotLID, err)
	}
	if _, err = MessageContactIdentifiers(MessageKey{RemoteJID: "123@g.us", RemoteJIDAlt: pn}); err != nil {
		t.Fatal(err)
	}
	if ids, _ := MessageContactIdentifiers(MessageKey{RemoteJID: "123@g.us"}); len(ids) != 0 {
		t.Fatalf("%v", ids)
	}
	if _, err = MessageContactIdentifiers(MessageKey{RemoteJID: pn, AddressingMode: "lid"}); !conflict(err) {
		t.Fatalf("mode %v", err)
	}
	ids, err = MessageContactIdentifiers(MessageKey{RemoteJID: pn, RemoteJIDAlt: "15550000000@s.whatsapp.net"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = ContactIdentifiers(ids...); !conflict(err) {
		t.Fatalf("alt conflict %v", err)
	}
}

func TestCreateJID(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"5511999999999@s.whatsapp.net": "5511999999999@s.whatsapp.net",
		"abc@lid":                      "abc@lid",
		"867051314767696@bot":          "867051314767696@bot",
		"5511987654321@botx":           "5511987654321@s.whatsapp.net",
		"1203630@g.us":                 "1203630@g.us",
		"status@broadcast":             "status@broadcast",
		"+55 (11) 98765-4321":          "5511987654321@s.whatsapp.net",
		"5511987654321":                "5511987654321@s.whatsapp.net",
		"5531987654321":                "553187654321@s.whatsapp.net",
		"5531912345678":                "5531912345678@s.whatsapp.net",
		"5215512345678":                "525512345678@s.whatsapp.net",
		"5491112345678":                "541112345678@s.whatsapp.net",
		"14155552671":                  "14155552671@s.whatsapp.net",
		"123456789012345678":           "123456789012345678@g.us",
		"123456789012345678901234-99":  "123456789012345678901234-99@g.us",
		"user:4@example.com":           "@s.whatsapp.net",
	}
	for in, want := range cases {
		if got := CreateJID(in); got != want {
			t.Fatalf("%q: got %q want %q", in, got, want)
		}
	}
}

func TestOtherForm(t *testing.T) {
	t.Parallel()
	for short, long := range map[string]string{
		"525512345678": "5215512345678",
		"541112345678": "5491112345678",
		"553187654321": "5531987654321",
	} {
		if OtherForm(short) != long || OtherForm(long) != short || CreateJID(long) != short+"@s.whatsapp.net" {
			t.Fatal(short, OtherForm(short), OtherForm(long), CreateJID(long))
		}
	}
	// Other countries, a landline, area codes that keep the digit, and a digit that is not the one of mobile numbers.
	for _, number := range []string{"", "14155552671", "553133334444", "5531933334444", "551187654321", "5511987654321", "5527912345678", "5531587654321", "5495512345678901"} {
		if got := OtherForm(number); got != "" {
			t.Fatal(number, got)
		}
	}
}

func TestJIDKinds(t *testing.T) {
	t.Parallel()
	if !IsStatusBroadcast("status@broadcast") || IsStatusBroadcast("other@broadcast") {
		t.Fatal("status")
	}
	if !IsGroup("1@g.us") || !IsNewsletter("1@newsletter") || !IsPrivate("1@s.whatsapp.net") || !IsPrivate("1@lid") {
		t.Fatal("kind")
	}
	if IsPrivate("1@g.us") {
		t.Fatal("group is not private")
	}
}

func conflict(err error) bool {
	var app *apperr.Error
	return errors.As(err, &app) && app.Code == apperr.CodeContactIdentityConflict && app.Status == 409
}
