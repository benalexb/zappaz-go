package chat

import (
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/benalexb/zappaz-go/internal/wa/normalize"
	"golang.org/x/net/idna"
)

// The sender of a message controls most of its values, and the web app refuses a whole page for one that its schemas do
// not allow (web/src/lib/chat/schemas.ts). So the functions here leave such a value out when a stored message is read,
// which also covers the messages from before this check. The stored document and the webhooks keep what WhatsApp sent.

func readablePreview(preview *normalize.LinkPreview) *normalize.LinkPreview {
	if preview == nil || !webURL(preview.URL) {
		return nil
	}
	preview.Thumbnail = readableThumbnail(preview.Thumbnail)
	return preview
}

func readableInteractive(msg *normalize.Interactive) *normalize.Interactive {
	if msg == nil {
		return nil
	}
	if msg.Buttons == nil {
		msg.Buttons = []normalize.InteractiveButton{}
	}
	for i := range msg.Buttons {
		if button := &msg.Buttons[i]; button.URL != nil && !webURL(*button.URL) {
			button.URL = nil
			button.Kind = "unsupported" // as a button whose link the normalizer refuses
		}
	}
	if msg.Payment != nil && !readablePayment(*msg.Payment) {
		msg.Payment = nil
	}
	return msg
}

// readablePayment reports whether JavaScript has the exact numbers. An amount that is slightly wrong is worse than none.
func readablePayment(payment normalize.Payment) bool {
	safe := payment.TotalAmount.Value <= maxSafeInteger && payment.TotalAmount.Offset <= maxSafeInteger
	for _, item := range payment.Items {
		safe = safe && item.Quantity <= maxSafeInteger
	}
	return safe
}

func readableInvite(invite *normalize.GroupInvite) *normalize.GroupInvite {
	if invite == nil {
		return nil
	}
	invite.ExpiresAt = readableTime(invite.ExpiresAt)
	invite.Thumbnail = readableThumbnail(invite.Thumbnail)
	return invite
}

func readableSystem(system *normalize.System) *normalize.System {
	if system != nil && system.Duration != nil && (*system.Duration < 0 || *system.Duration > maxSafeInteger) {
		system.Duration = nil
	}
	return system
}

// readableThumbnail leaves out a thumbnail without a size.
func readableThumbnail(thumb *normalize.Thumbnail) *normalize.Thumbnail {
	if thumb == nil || thumb.Width < 1 || thumb.Height < 1 {
		return nil
	}
	return thumb
}

// readableDegrees leaves out a coordinate that is not on the globe.
func readableDegrees(value *float64, limit float64) *float64 {
	if value == nil || *value < -limit || *value > limit {
		return nil
	}
	return value
}

// readableTime leaves out a time whose year does not have four digits. ISO 8601 has no other years without an agreement.
func readableTime(value *string) *string {
	if value == nil {
		return nil
	}
	if _, err := time.Parse(dtoTime, *value); err != nil {
		return nil
	}
	return value
}

// webURL reports whether a browser can open the link. Go parses many that a browser refuses. Browsers of different ages
// disagree about rare characters, so the web app also checks each link.
func webURL(raw string) bool {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Opaque != "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return false
	}
	if port := parsed.Port(); port != "" {
		if number, err := strconv.ParseUint(port, 10, 64); err != nil || number > 65535 {
			return false
		}
	}
	host := parsed.Hostname()
	if strings.HasPrefix(parsed.Host, "[") {
		addr, err := netip.ParseAddr(host)
		return err == nil && addr.Is6() && addr.Zone() == ""
	}
	encoded, err := browserHost.ToASCII(host)
	if err != nil || !hostName.MatchString(encoded) {
		return false
	}
	if encoded != strings.ToLower(host) && strings.Contains(host, "--") { // "xn--é" is encoded twice, which idna takes
		return false
	}
	host = encoded
	labels := strings.Split(strings.TrimSuffix(host, "."), ".")
	if last := labels[len(labels)-1]; numericLabel.MatchString(last) { // a browser reads it as an IPv4 address
		addr, err := netip.ParseAddr(host)
		return err == nil && addr.Is4()
	}
	return true
}

var (
	// Browsers do not check the hyphens, and hosts such as "r3---sn-a5m7zu7e.googlevideo.com" are in use.
	browserHost  = idna.New(idna.MapForLookup(), idna.BidiRule(), idna.Transitional(false), idna.StrictDomainName(false), idna.CheckHyphens(false))
	hostName     = regexp.MustCompile(`^[a-z0-9_-]+(\.[a-z0-9_-]+)*\.?$`)
	numericLabel = regexp.MustCompile(`^([0-9]+|0x[0-9a-f]*)$`)
)
