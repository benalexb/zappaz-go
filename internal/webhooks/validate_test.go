package webhooks

import (
	"errors"
	"strings"
	"testing"
)

func TestEventNames(t *testing.T) {
	if len(EventNames) != 26 {
		t.Fatalf("events %d", len(EventNames))
	}
	if EventNames[0] != "call" || EventNames[len(EventNames)-1] != "outbound-message.upsert" {
		t.Fatalf("%q %q", EventNames[0], EventNames[len(EventNames)-1])
	}
	for _, name := range []string{"chats.upsert", "chats.phoneNumberShare", "group.join-request"} {
		if !KnownEvent(name) {
			t.Fatal(name)
		}
	}
	if KnownEvent("messages.upsert") {
		t.Fatal("legacy name")
	}
	got, err := NormalizeEvents([]byte(`{"call":true,"nope":true,"messages.send":"yes"}`))
	if !errors.Is(err, errEventBool) || got != nil {
		t.Fatal(err, got)
	}
	got, err = NormalizeEvents([]byte(`{"call":true,"nope":false}`))
	if err != nil || !got["call"] || got["nope"] || got["messages.send"] {
		t.Fatal(err, got)
	}
	encoded := string(EncodeEvents(got))
	if !strings.Contains(encoded, `"call":true`) || !strings.Contains(encoded, `"messages.send":false`) || strings.Contains(encoded, "nope") {
		t.Fatal(encoded)
	}
	if strings.Index(encoded, `"call"`) > strings.Index(encoded, `"blocklist.set"`) {
		t.Fatal(encoded)
	}
}

func TestHeadersAndSecret(t *testing.T) {
	ok := "abc"
	if err := ValidateSecret(&ok); err != nil {
		t.Fatal(err)
	}
	if err := ValidateSecret(nil); err != nil {
		t.Fatal(err)
	}
	bad := "has space"
	if !errors.Is(ValidateSecret(&bad), errSecret) {
		t.Fatal(ValidateSecret(&bad))
	}
	empty := ""
	if !errors.Is(ValidateSecret(&empty), errSecret) {
		t.Fatal(ValidateSecret(&empty))
	}
	headers := map[string]string{"X-Trace": "1"}
	if err := ValidateHeaders(headers); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"Host", "Connection", "Content-Length", "Transfer-Encoding", "Proxy-Authorization", "Upgrade", "X-Zappaz-Webhook-Secret"} {
		if !errors.Is(ValidateHeaders(map[string]string{key: "x"}), errHeaderLimit) {
			t.Fatal(key)
		}
	}
	many := map[string]string{}
	for i := 0; i < 21; i++ {
		many["H"+strings.Repeat("x", i)] = "v"
	}
	if !errors.Is(ValidateHeaders(many), errHeaderLimit) {
		t.Fatal(ValidateHeaders(many))
	}
	if !errors.Is(ValidateHeaders(map[string]string{"bad name": "v"}), errHeaderName) {
		t.Fatal("name")
	}
	if !errors.Is(ValidateHeaders(map[string]string{"X-Ok": "a\nb"}), errHeaderValue) {
		t.Fatal("value")
	}
	merged := MergeSecret(map[string]string{"X-Trace": "1"}, "s3cret")
	if merged[SecretHeader] != "s3cret" || merged["X-Trace"] != "1" {
		t.Fatal(merged)
	}
	public, secret := SplitSecret(merged)
	if secret == nil || *secret != "s3cret" || public[SecretHeader] != "" || public["X-Trace"] != "1" {
		t.Fatal(public, secret)
	}
	kept := MergeSecret(map[string]string{SecretHeader: "keep"}, "")
	if kept[SecretHeader] != "keep" {
		t.Fatal(kept)
	}
}

func TestPage(t *testing.T) {
	echo, n, err := ParsePage("", false)
	if err != nil || echo != "1" || n != 1 {
		t.Fatal(echo, n, err)
	}
	echo, n, err = ParsePage("10000", true)
	if err != nil || echo != "10000" || n != 10000 {
		t.Fatal(echo, n, err)
	}
	if _, _, err = ParsePage("10001", true); !errors.Is(err, errPage) {
		t.Fatal(err)
	}
	if _, _, err = ParsePage("01", true); !errors.Is(err, errPage) {
		t.Fatal(err)
	}
	for raw, want := range map[string]int{"": 1, "1": 1, "10001": 10001, "9007199254740991": 9007199254740991} {
		if _, wide, err := parseListPage(raw); err != nil || wide != want {
			t.Fatal(raw, wide, err)
		}
	}
	for _, raw := range []string{"0", "-1", "01", "1.5", "9007199254740992", "99999999999999999"} {
		if _, _, err := parseListPage(raw); !errors.Is(err, errPage) {
			t.Fatal(raw, err)
		}
	}
	echo, n, err = ParsePageSize("", false)
	if err != nil || echo != "100" || n != 100 {
		t.Fatal(echo, n, err)
	}
	echo, n, err = ParsePageSize("100", true)
	if err != nil || echo != "100" || n != 100 {
		t.Fatal(echo, n, err)
	}
	if _, _, err = ParsePageSize("101", true); !errors.Is(err, errPageSize) {
		t.Fatal(err)
	}
}
