package outbound

import (
	"errors"
	"net/netip"
	"testing"

	"github.com/benalexb/zappaz-go/internal/apperr"
)

func TestIsPublicAddress(t *testing.T) {
	t.Parallel()
	blocked := []string{
		"0.0.0.0", "0.255.255.255",
		"10.0.0.0", "10.255.255.255",
		"100.64.0.0", "100.127.255.255",
		"127.0.0.0", "127.255.255.255",
		"169.254.0.0", "169.254.255.255",
		"172.16.0.0", "172.31.255.255",
		"192.0.0.0", "192.0.0.255",
		"192.0.2.0", "192.0.2.255",
		"192.88.99.0", "192.88.99.255",
		"192.168.0.0", "192.168.255.255",
		"198.18.0.0", "198.19.255.255",
		"198.51.100.0", "198.51.100.255",
		"203.0.113.0", "203.0.113.255",
		"224.0.0.0", "255.255.255.255",
		"2001::", "2001:1ff:ffff:ffff:ffff:ffff:ffff:ffff",
		"2001:db8::", "2001:db8:ffff:ffff:ffff:ffff:ffff:ffff",
		"2002::", "2002:ffff:ffff:ffff:ffff:ffff:ffff:ffff",
		"3fff::", "3fff:fff:ffff:ffff:ffff:ffff:ffff:ffff",
		"::ffff:127.0.0.1",
		"64:ff9b::1",
		"::1",
	}
	for _, raw := range blocked {
		ip := netip.MustParseAddr(raw)
		if IsPublicAddress(ip) {
			t.Errorf("%s was treated as public", raw)
		}
	}
	if !IsPublicAddress(netip.MustParseAddr("8.8.8.8")) {
		t.Error("8.8.8.8 should be public")
	}
	if !IsPublicAddress(netip.MustParseAddr("2001:4860:4860::8888")) {
		t.Error("2001:4860:4860::8888 should be public")
	}
	zoned := netip.MustParseAddr("2001:4860:4860::8888").WithZone("eth0")
	if IsPublicAddress(zoned) {
		t.Error("zoned address should not be public")
	}
}

func TestValidateURL(t *testing.T) {
	t.Parallel()
	ok := []string{
		"http://8.8.8.8/a",
		"https://1.1.1.1",
		"HTTP://example.com/a",
		"https://example.com",
		"http://[2001:4860:4860::8888]/path",
	}
	for _, raw := range ok {
		if _, err := ValidateURL(raw); err != nil {
			t.Errorf("%s: %v", raw, err)
		}
	}

	notPermitted := []string{
		"ftp://8.8.8.8/",
		"file:///etc/passwd",
		"javascript:alert(1)",
		"http://user:pass@8.8.8.8/",
		"http://user@example.com/",
		"http://127.0.0.1/",
		"http://10.0.0.1/a",
		"http://[::1]/",
		"http://[::ffff:127.0.0.1]/",
		"http://[64:ff9b::1]/",
		"http://[fe80::1%25eth0]/",
	}
	for _, raw := range notPermitted {
		_, err := ValidateURL(raw)
		if !errors.Is(err, ErrNotPermitted) {
			t.Errorf("%s: %v", raw, err)
		}
		requireApp(t, err, 400, apperr.CodeBadRequest, "Outbound destination is not permitted")
	}

	invalid := []string{"", "example.com", "http://", "http://[", "://nope", "http://%zz"}
	for _, raw := range invalid {
		_, err := ValidateURL(raw)
		if errors.Is(err, ErrNotPermitted) {
			t.Errorf("%s should not be the policy error: %v", raw, err)
		}
		requireApp(t, err, 400, apperr.CodeBadRequest, "Invalid outbound URL")
	}
}
