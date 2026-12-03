package chat

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/benalexb/zappaz-go/internal/apperr"
	"github.com/google/uuid"
)

const cursorLimit = 4096

type cursorBody struct {
	Scope string  `json:"scope"`
	ID    string  `json:"id"`
	Value *string `json:"value"`
}

// EncodeCursor signs a keyset position. scope is the JSON array the list uses,
// so a cursor from one filter cannot walk another.
func EncodeCursor(secret string, scope []any, id string, value *string) (string, error) {
	raw, err := json.Marshal(scope)
	if err != nil {
		return "", fmt.Errorf("chat cursor scope: %w", err)
	}
	payload, err := json.Marshal(cursorBody{Scope: string(raw), ID: id, Value: value})
	if err != nil {
		return "", fmt.Errorf("chat cursor: %w", err)
	}
	data := base64.RawURLEncoding.EncodeToString(payload)
	mac := base64.RawURLEncoding.EncodeToString(cursorMAC(secret, data))
	return data + "." + mac, nil
}

// DecodeCursor checks the signature and scope. An empty cursor is the first page.
func DecodeCursor(secret, cursor string, scope []any) (string, *string, error) {
	if cursor == "" {
		return "", nil, nil
	}
	if len(cursor) > cursorLimit || strings.Count(cursor, ".") != 1 {
		return "", nil, invalidCursor()
	}
	data, sig, _ := strings.Cut(cursor, ".")
	if data == "" || sig == "" {
		return "", nil, invalidCursor()
	}
	actual, err := base64.RawURLEncoding.DecodeString(sig)
	if err != nil {
		return "", nil, invalidCursor()
	}
	if subtle.ConstantTimeCompare(actual, cursorMAC(secret, data)) != 1 {
		return "", nil, invalidCursor()
	}
	payload, err := base64.RawURLEncoding.DecodeString(data)
	if err != nil {
		return "", nil, invalidCursor()
	}
	var body cursorBody
	if err := json.Unmarshal(payload, &body); err != nil {
		return "", nil, invalidCursor()
	}
	if _, err := uuid.Parse(body.ID); err != nil {
		return "", nil, invalidCursor()
	}
	want, err := json.Marshal(scope)
	if err != nil {
		return "", nil, fmt.Errorf("chat cursor scope: %w", err)
	}
	if body.Scope != string(want) {
		return "", nil, invalidCursor()
	}
	return body.ID, body.Value, nil
}

func cursorMAC(secret, data string) []byte {
	mac := hmac.New(sha256.New, []byte(secret))
	_, _ = mac.Write([]byte(data))
	return mac.Sum(nil)
}

func invalidCursor() error {
	return apperr.BadRequest("Invalid pagination cursor")
}
