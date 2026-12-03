package normalize

import "testing"

func TestHasWhatsAppLink(t *testing.T) {
	cases := []struct {
		text string
		want bool
	}{
		{"https://example.com", true},
		{"Acesse http://example.com e https://example.org", true},
		{"*Veja _https://example.com/a(b)_*", true},
		{"(https://example.com/a[b]).", true},
		{"`https://example.com`", false},
		{"```https://example.com```", false},
		{"*`https://example.com`*", false},
		{"https://user:pass@example.com", false},
		{"javascript:alert(1)", false},
		{"sem links", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := HasWhatsAppLink(tc.text); got != tc.want {
			t.Errorf("%q: got %v", tc.text, got)
		}
	}
}
