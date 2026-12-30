package ai

import (
	"encoding/hex"
	"errors"
	"testing"
)

func TestSeal(t *testing.T) {
	t.Parallel()
	s, err := newSealer("secret")
	if err != nil {
		t.Fatal(err)
	}
	at := place{id: "id", userID: "user", provider: "compatible", baseURL: "https://ai.example.com"}
	sealed := s.seal(testKey, at)
	if got, err := s.open(sealed, at); err != nil || got != testKey {
		t.Fatalf("%q %v", got, err)
	}
	if string(sealed) == string(s.seal(testKey, at)) {
		t.Fatal("the nonce repeats")
	}
	for name, other := range map[string]place{
		"id":       {"x", at.userID, at.provider, at.baseURL},
		"user":     {at.id, "x", at.provider, at.baseURL},
		"provider": {at.id, at.userID, "openai", at.baseURL},
		"address":  {at.id, at.userID, at.provider, "https://evil.example.com"},
		"shifted":  {at.id + at.userID, "", at.provider, at.baseURL},
	} {
		if _, err := s.open(sealed, other); !errors.Is(err, errUnreadable) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, broken := range [][]byte{nil, sealed[:8], sealed[:len(sealed)-1]} {
		if _, err := s.open(broken, at); !errors.Is(err, errUnreadable) {
			t.Errorf("%d bytes: %v", len(broken), err)
		}
	}
}

// A key that an earlier version stored. When this fails, an upgrade makes the keys of all users unreadable.
func TestStoredFormat(t *testing.T) {
	t.Parallel()
	s, err := newSealer("secret")
	if err != nil {
		t.Fatal(err)
	}
	stored, err := hex.DecodeString("60927ae331a0075ae4b8dea08e127ff6123fd36334d0830c10e7579b02840ef960c1a4faee3472432010a54d2241")
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.open(stored, place{id: "id", userID: "user", provider: "openai"}); err != nil || got != testKey {
		t.Fatalf("%q %v", got, err)
	}
}
