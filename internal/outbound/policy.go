package outbound

import (
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"

	"github.com/benalexb/zappaz-go/internal/apperr"
)

// ErrNotPermitted rejects a destination that is not a public address.
// IPv4-mapped and NAT64 addresses stay non-public: unmapping them would hide the embedded address.
var ErrNotPermitted = errorsNewPermitted()

func errorsNewPermitted() error {
	return &permittedError{}
}

// permittedError is a distinct type so staticcheck's error-string rule stays off the TS message.
type permittedError struct{}

func (permittedError) Error() string { return "Outbound destination is not permitted" }

// ErrBodyTooLarge is returned when a response exceeds the caller's byte limit.
// The Response still carries the status and the allowed prefix; webhooks keep the status.
var ErrBodyTooLarge = errBodyTooLarge{}

type errBodyTooLarge struct{}

func (errBodyTooLarge) Error() string { return "outbound response exceeds the size limit" }

var (
	v4Blocked = mustPrefixes(
		"0.0.0.0/8",
		"10.0.0.0/8",
		"100.64.0.0/10",
		"127.0.0.0/8",
		"169.254.0.0/16",
		"172.16.0.0/12",
		"192.0.0.0/24",
		"192.0.2.0/24",
		"192.88.99.0/24",
		"192.168.0.0/16",
		"198.18.0.0/15",
		"198.51.100.0/24",
		"203.0.113.0/24",
		"224.0.0.0/3",
	)
	v6Global  = netip.MustParsePrefix("2000::/3")
	v6Blocked = mustPrefixes("2001::/23", "2001:db8::/32", "2002::/16", "3fff::/20")
)

func mustPrefixes(cidrs ...string) []netip.Prefix {
	out := make([]netip.Prefix, len(cidrs))
	for i, cidr := range cidrs {
		out[i] = netip.MustParsePrefix(cidr)
	}
	return out
}

// IsPublicAddress reports whether ip is a destination the SSRF policy allows.
// It does not unmap IPv4-mapped IPv6 or NAT64 addresses; those fall outside 2000::/3.
func IsPublicAddress(ip netip.Addr) bool {
	if !ip.IsValid() || ip.Zone() != "" {
		return false
	}
	if ip.Is4() {
		return !prefixContains(v4Blocked, ip)
	}
	if !ip.Is6() || !v6Global.Contains(ip) {
		return false
	}
	return !prefixContains(v6Blocked, ip)
}

func prefixContains(prefixes []netip.Prefix, ip netip.Addr) bool {
	for _, prefix := range prefixes {
		if prefix.Contains(ip) {
			return true
		}
	}
	return false
}

// ValidateURL accepts http and https URLs with no user info.
// IP literals must be public. Host names are checked when the dialer resolves them.
func ValidateURL(raw string) (*url.URL, error) {
	return validateURL(raw, false)
}

func validateURL(raw string, allowPrivate bool) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" {
		return nil, invalidURL()
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return nil, notPermitted()
	}
	if u.Host == "" {
		return nil, invalidURL()
	}
	if hasUserInfo(u) {
		return nil, notPermitted()
	}
	if ip, ok := hostIP(u.Hostname()); ok && !addressAllowed(ip, allowPrivate) {
		return nil, notPermitted()
	}
	return u, nil
}

func invalidURL() error { return apperr.BadRequest("Invalid outbound URL") }

func notPermitted() error {
	return &apperr.Error{
		Status:  http.StatusBadRequest,
		Code:    apperr.CodeBadRequest,
		Message: ErrNotPermitted.Error(),
		Cause:   ErrNotPermitted,
	}
}

func hasUserInfo(u *url.URL) bool {
	if u.User == nil {
		return false
	}
	if u.User.Username() != "" {
		return true
	}
	_, set := u.User.Password()
	return set
}

func hostIP(host string) (netip.Addr, bool) {
	ip, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}, false
	}
	return ip, true
}

func addressAllowed(ip netip.Addr, allowPrivate bool) bool {
	if allowPrivate {
		return ip.IsValid() && ip.Zone() == ""
	}
	return IsPublicAddress(ip)
}

// errNoFamily is the dialer's answer when every resolved address is the wrong IP family.
var errNoFamily = familyError{}

type familyError struct{}

func (familyError) Error() string { return "No permitted address for requested family" }

// splitHost is net.SplitHostPort without importing it into policy callers.
func splitHost(addr string) (string, string, error) {
	return net.SplitHostPort(addr)
}
