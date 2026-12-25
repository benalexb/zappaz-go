package chat

import (
	"errors"
	"strings"
	"testing"

	"github.com/benalexb/zappaz-go/internal/apperr"
)

func TestSignTextSessionDefaultAndOverrides(t *testing.T) {
	on := SignatureConfig{Enabled: true, Name: " Alice "}
	off := SignatureConfig{Enabled: false, Name: " Alice "}
	if got, err := SignText("hello\nworld", on, nil, nil); err != nil || got != "*Alice:*\nhello\nworld" {
		t.Fatalf("%q %v", got, err)
	}
	if got, err := SignText("hello", off, nil, nil); err != nil || got != "hello" {
		t.Fatalf("%q %v", got, err)
	}
	yes, no := true, false
	bob := "Bob"
	padded := " Bob "
	if got, err := SignText("hello", off, &yes, nil); err != nil || got != "*Alice:*\nhello" {
		t.Fatalf("%q %v", got, err)
	}
	if got, err := SignText("hello", on, &no, &bob); err != nil || got != "hello" {
		t.Fatalf("%q %v", got, err)
	}
	if got, err := SignText("hello", on, nil, &padded); err != nil || got != "*Bob:*\nhello" {
		t.Fatalf("%q %v", got, err)
	}
	if got, err := SignText("hello", off, nil, &bob); err != nil || got != "hello" {
		t.Fatalf("%q %v", got, err)
	}
}

func TestSignTextBlankNameAndTrim(t *testing.T) {
	blank := SignatureConfig{Enabled: true, Name: "  "}
	_, err := SignText("hello", blank, nil, nil)
	requireBadRequest(t, err, apperr.CodeSignatureNameRequired, "Enter a name to sign the message")
	space := " "
	on := SignatureConfig{Enabled: true, Name: " Alice "}
	_, err = SignText("hello", on, nil, &space)
	requireBadRequest(t, err, apperr.CodeSignatureNameRequired, "Enter a name to sign the message")
	off := false
	if got, err := SignText("hello", blank, &off, nil); err != nil || got != "hello" {
		t.Fatalf("%q %v", got, err)
	}
	bob := "Bob"
	if got, err := SignText("hello", blank, nil, &bob); err != nil || got != "*Bob:*\nhello" {
		t.Fatalf("%q %v", got, err)
	}
	// U+FEFF is JavaScript whitespace and is kept by strings.TrimSpace.
	feff := SignatureConfig{Enabled: true, Name: "\ufeffAlice\ufeff"}
	if got, err := SignText("hello", feff, nil, nil); err != nil || got != "*Alice:*\nhello" {
		t.Fatalf("%q %v", got, err)
	}
	onlyMark := SignatureConfig{Enabled: true, Name: "\ufeff"}
	_, err = SignText("hello", onlyMark, nil, nil)
	requireBadRequest(t, err, apperr.CodeSignatureNameRequired, "Enter a name to sign the message")
}

func TestValidateSignatureName(t *testing.T) {
	got, err := ValidateSignatureName("  Alice  ")
	if err != nil || got != "Alice" {
		t.Fatalf("%q %v", got, err)
	}
	got, err = ValidateSignatureName(strings.Repeat("a", 100))
	if err != nil || got != strings.Repeat("a", 100) {
		t.Fatalf("%q %v", got, err)
	}
	padded := "  " + strings.Repeat("a", 100) + "  "
	got, err = ValidateSignatureName(padded)
	if err != nil || got != strings.Repeat("a", 100) {
		t.Fatalf("%q %v", got, err)
	}
	// 👍 is one rune and two UTF-16 units. 50 is the limit; 51 is over it.
	got, err = ValidateSignatureName(strings.Repeat("👍", 50))
	if err != nil || got != strings.Repeat("👍", 50) {
		t.Fatalf("len %d %v", len(got), err)
	}
	_, err = ValidateSignatureName(strings.Repeat("👍", 51))
	requireSignatureIssue(t, err, "too_big", "Too big: expected string to have <=100 characters")
	_, err = ValidateSignatureName(strings.Repeat("a", 101))
	requireSignatureIssue(t, err, "too_big", "Too big: expected string to have <=100 characters")
	_, err = ValidateSignatureName(strings.Repeat("a", 101) + "\n")
	requireSignatureIssue(t, err, "too_big", "Too big: expected string to have <=100 characters")
	for _, value := range []string{"a\nb", "a\rb", "a\r\nb"} {
		_, err = ValidateSignatureName(value)
		requireSignatureIssue(t, err, "invalid_string", "Use a single line for the signature")
	}
	for _, value := range []string{"", "  ", "\n", "\ufeff"} {
		_, err = ValidateSignatureName(value)
		requireSignatureIssue(t, err, "too_small", "Too small: expected string to have >=1 characters")
	}
}

func requireBadRequest(t *testing.T, err error, code apperr.Code, message string) {
	t.Helper()
	var app *apperr.Error
	if !errors.As(err, &app) || app.Status != 400 || app.Code != code || app.Message != message {
		t.Fatalf("%v", err)
	}
}

func requireSignatureIssue(t *testing.T, err error, code, message string) {
	t.Helper()
	var app *apperr.Error
	if !errors.As(err, &app) || app.Status != 400 || app.Code != apperr.CodeValidationError || app.Message != "Invalid request data" || len(app.Issues) != 1 {
		t.Fatalf("%v", err)
	}
	issue := app.Issues[0]
	if issue.Path != "signatureName" || issue.Code != code || issue.Message != message {
		t.Fatalf("%+v", issue)
	}
}
