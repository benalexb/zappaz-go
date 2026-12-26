package pgtext

import (
	"encoding/json"
	"testing"

	"github.com/benalexb/zappaz-go/internal/testutil/testdb"
)

var samples = map[string]struct{ in, want string }{
	"plain":                   {"olá 👋\n\t\x01\x7f", "olá 👋\n\t\x01\x7f"},
	"empty":                   {"", ""},
	"NUL":                     {"a\x00b", "a\uFFFDb"},
	"only NUL":                {"\x00\x00", "\uFFFD\uFFFD"},
	"bytes that are not text": {"a\xff\xfeb", "a\uFFFD\uFFFDb"},
	"cut character":           {"a\xf0\x9f\x91", "a\uFFFD\uFFFD\uFFFD"},
	"surrogate":               {"\xed\xa0\x80", "\uFFFD\uFFFD\uFFFD"},
	"overlong NUL":            {"\xc0\x80", "\uFFFD\uFFFD"},
	"beyond Unicode":          {"\xf4\x90\x80\x80", "\uFFFD\uFFFD\uFFFD\uFFFD"},
	"replacement character":   {"\uFFFD", "\uFFFD"},
	"noncharacter":            {"\uFFFF", "\uFFFF"},
	"written escape":          {`a\u0000b`, `a\u0000b`},
	"backslashes":             {`\\u0000 \\\u0000`, `\\u0000 \\\u0000`},
	"backslash and NUL":       {"\\\x00\\\\\x00u0000", "\\\uFFFD\\\\\uFFFDu0000"},
	"quote and NUL":           {"\"\x00\"", "\"\uFFFD\""},
}

// The samples are what PostgreSQL itself accepts and refuses.
func TestClean(t *testing.T) {
	pool := testdb.New(t)
	for name, tt := range samples {
		t.Run(name, func(t *testing.T) {
			if got := Clean(tt.in); got != tt.want {
				t.Errorf("Clean = %q, want %q", got, tt.want)
			}
			if got := Valid(tt.in); got != (tt.in == tt.want) {
				t.Errorf("Valid = %v", got)
			}
			var stored string
			if err := pool.QueryRow(t.Context(), `SELECT $1::text`, tt.in).Scan(&stored); (err == nil) != Valid(tt.in) {
				t.Errorf("Valid = %v, and PostgreSQL says %v", Valid(tt.in), err)
			}
			if err := pool.QueryRow(t.Context(), `SELECT $1::text`, tt.want).Scan(&stored); err != nil || stored != tt.want {
				t.Errorf("PostgreSQL returned %q, %v", stored, err)
			}

			raw, err := json.Marshal(map[string]any{"k" + tt.in: []string{tt.in}, "n": 12345678901234567})
			if err != nil {
				t.Fatal(err)
			}
			before := string(raw)
			var doc json.RawMessage
			if err := pool.QueryRow(t.Context(), `SELECT $1::jsonb`, CleanJSON(raw)).Scan(&doc); err != nil {
				t.Fatal(err)
			}
			if string(raw) != before {
				t.Error("CleanJSON changed its argument")
			}
			var got map[string]json.RawMessage
			var list []string
			if err := json.Unmarshal(doc, &got); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(got["k"+tt.want], &list); err != nil || len(list) != 1 || list[0] != tt.want || string(got["n"]) != "12345678901234567" {
				t.Errorf("stored %s", doc)
			}
		})
	}
}

func TestCleanPtr(t *testing.T) {
	if CleanPtr(nil) != nil {
		t.Error("nil became a value")
	}
	in := "a\x00"
	if got := CleanPtr(&in); *got != "a\uFFFD" || in != "a\x00" {
		t.Errorf("got %q, and the original is %q", *got, in)
	}
}
