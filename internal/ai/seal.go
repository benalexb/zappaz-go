package ai

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"
)

// keyInfo separates this key from anything else that is derived from CLIENT_SECRET.
const keyInfo = "zappaz ai connection keys v1"

var errUnreadable = errors.New("the stored key cannot be decrypted")

// sealer encrypts the keys of the providers, so that a copy of the database alone does not reveal them.
type sealer struct{ aead cipher.AEAD }

func newSealer(secret string) (*sealer, error) {
	key, err := hkdf.Key(sha256.New, []byte(secret), nil, keyInfo, 32)
	if err != nil {
		return nil, fmt.Errorf("derive the key for provider keys: %w", err)
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("cipher for provider keys: %w", err)
	}
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, fmt.Errorf("cipher for provider keys: %w", err)
	}
	return &sealer{aead: aead}, nil
}

// place is where a key belongs. A key that somebody copies to another row, or whose address somebody changes in the
// database, cannot be decrypted there.
type place struct{ id, userID, provider, baseURL string }

func (p place) bytes() []byte {
	// An address has no NUL, and neither do the others.
	return []byte(strings.Join([]string{p.id, p.userID, p.provider, p.baseURL}, "\x00"))
}

func (s *sealer) seal(key string, at place) []byte {
	return s.aead.Seal(nil, nil, []byte(key), at.bytes()) //nolint:gosec // G407: this AEAD makes a random nonce itself
}

// open fails with errUnreadable, most likely because CLIENT_SECRET has changed.
func (s *sealer) open(sealed []byte, at place) (string, error) {
	key, err := s.aead.Open(nil, nil, sealed, at.bytes())
	if err != nil {
		return "", errUnreadable
	}
	return string(key), nil
}
