package chat

import (
	"net/http"
	"regexp"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/benalexb/zappaz-go/internal/jsutil"
)

// SignatureConfig is the session default for signing outbound text.
type SignatureConfig struct {
	Enabled bool
	Name    string
}

// signatureLine is the send-schema rule: one physical line. Trim runs first,
// so a newline that is only padding disappears before this pattern is applied.
var signatureLine = regexp.MustCompile(`^[^\r\n]*$`)

// SignText prefixes text when signing is on. A nil flag or name uses the session default.
// Media captions, edits and the call reply are not passed here.
func SignText(text string, cfg SignatureConfig, signMessage *bool, signatureName *string) (string, error) {
	enabled := cfg.Enabled
	if signMessage != nil {
		enabled = *signMessage
	}
	if !enabled {
		return text, nil
	}
	name := cfg.Name
	if signatureName != nil {
		name = *signatureName
	}
	name = jsutil.Trim(name)
	if name == "" {
		return "", apperr.New(http.StatusBadRequest, apperr.CodeSignatureNameRequired, "Enter a name to sign the message")
	}
	return "*" + name + ":*\n" + text, nil
}

// ValidateSignatureName checks a provided send-schema signature name.
// Order matches zod: trim, then at most 100 UTF-16 units, then one line, then at least 1.
func ValidateSignatureName(name string) (string, error) {
	name = jsutil.Trim(name)
	if jsutil.LenUTF16(name) > 100 {
		return "", validation([]apperr.Issue{{
			Path: "signatureName", Code: "too_big", Message: "Too big: expected string to have <=100 characters",
		}})
	}
	if !signatureLine.MatchString(name) {
		return "", validation([]apperr.Issue{{
			Path: "signatureName", Code: "invalid_string", Message: "Use a single line for the signature",
		}})
	}
	if jsutil.LenUTF16(name) < 1 {
		return "", validation([]apperr.Issue{{
			Path: "signatureName", Code: "too_small", Message: "Too small: expected string to have >=1 characters",
		}})
	}
	return name, nil
}
