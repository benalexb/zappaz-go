package chat

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/google/uuid"
)

func TestCursorRoundTrip(t *testing.T) {
	secret := "test-secret"
	scope := []any{"messages", "sess", "conv"}
	id := uuid.Must(uuid.NewV7()).String()
	value := "1700000000"
	encoded, err := EncodeCursor(secret, scope, id, &value)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(encoded, "=") || strings.Count(encoded, ".") != 1 {
		t.Fatalf("token %s", encoded)
	}
	gotID, gotValue, err := DecodeCursor(secret, encoded, scope)
	if err != nil || gotID != id || gotValue == nil || *gotValue != value {
		t.Fatalf("%s %v %v", gotID, gotValue, err)
	}
	blank := ""
	encoded, err = EncodeCursor(secret, scope, id, &blank)
	if err != nil {
		t.Fatal(err)
	}
	_, gotValue, err = DecodeCursor(secret, encoded, scope)
	if err != nil || gotValue == nil || *gotValue != "" {
		t.Fatal(gotValue, err)
	}
	encoded, err = EncodeCursor(secret, []any{"conversations", "sess", "ada", nil}, id, nil)
	if err != nil {
		t.Fatal(err)
	}
	data, _, _ := strings.Cut(encoded, ".")
	raw, err := base64.RawURLEncoding.DecodeString(data)
	if err != nil {
		t.Fatal(err)
	}
	var body cursorBody
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	if body.Scope != `["conversations","sess","ada",null]` || body.Value != nil {
		t.Fatalf("%s %v", body.Scope, body.Value)
	}
	gotID, gotValue, err = DecodeCursor(secret, "", scope)
	if err != nil || gotID != "" || gotValue != nil {
		t.Fatal(gotID, gotValue, err)
	}
}

func TestCursorRejects(t *testing.T) {
	secret := "test-secret"
	scope := []any{"messages", "sess"}
	id := uuid.Must(uuid.NewV7()).String()
	encoded, err := EncodeCursor(secret, scope, id, nil)
	if err != nil {
		t.Fatal(err)
	}
	data, sig, _ := strings.Cut(encoded, ".")
	// Change the first character: all 6 of its bits are data. The last one of
	// a 43-character MAC carries 2 padding bits, so swapping A for B there
	// (1 run in 16) decoded to the same MAC and the cursor was accepted.
	flipped := "A" + sig[1:]
	if flipped == sig {
		flipped = "B" + sig[1:]
	}
	cases := []string{
		strings.Repeat("a", 4097),
		"no-dot",
		data + "." + sig + ".extra",
		data + ".",
		"." + sig,
		data + "." + flipped,
		encoded + " ",
	}
	for _, cursor := range cases {
		if _, _, err := DecodeCursor(secret, cursor, scope); !isInvalidCursor(err) {
			t.Fatalf("%q: %v", cursor, err)
		}
	}
	if _, _, err := DecodeCursor("other-secret", encoded, scope); !isInvalidCursor(err) {
		t.Fatal(err)
	}
	if _, _, err := DecodeCursor(secret, encoded, []any{"messages", "other"}); !isInvalidCursor(err) {
		t.Fatal(err)
	}
	badID, err := EncodeCursor(secret, scope, "not-a-uuid", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := DecodeCursor(secret, badID, scope); !isInvalidCursor(err) {
		t.Fatal(err)
	}
	if _, err := EncodeCursor(secret, []any{make(chan int)}, id, nil); err == nil {
		t.Fatal("expected scope error")
	}
}

func isInvalidCursor(err error) bool {
	var app *apperr.Error
	return errors.As(err, &app) && app.Status == 400 && app.Code == apperr.CodeBadRequest && app.Message == "Invalid pagination cursor"
}
