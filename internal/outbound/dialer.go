package outbound

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"syscall"
	"time"
)

const dialTimeout = 10 * time.Second

// safeDialer connects only to addresses the policy allows.
// It dials the resolved IPs so the transport cannot resolve the name again.
type safeDialer struct {
	allowPrivate bool
	// resolve is a test hook. Nil uses net.DefaultResolver.
	resolve func(ctx context.Context, network, host string) ([]netip.Addr, error)
}

func (d *safeDialer) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := splitHost(addr)
	if err != nil {
		return nil, fmt.Errorf("outbound dial address: %w", err)
	}
	ips, err := d.lookup(ctx, host)
	if err != nil {
		return nil, err
	}
	ips = filterFamily(ips, network)
	if len(ips) == 0 {
		return nil, errNoFamily
	}
	dialer := &net.Dialer{Timeout: dialTimeout, Control: d.control}
	var first error
	for _, ip := range ips {
		conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if first == nil {
			first = err
		}
	}
	return nil, first
}

func (d *safeDialer) lookup(ctx context.Context, host string) ([]netip.Addr, error) {
	if ip, ok := hostIP(host); ok {
		if !d.permits(ip) {
			return nil, ErrNotPermitted
		}
		return []netip.Addr{ip}, nil
	}
	var (
		ips []netip.Addr
		err error
	)
	if d.resolve != nil {
		ips, err = d.resolve(ctx, "ip", host)
	} else {
		ips, err = net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	}
	if err != nil {
		return nil, err
	}
	if len(ips) == 0 {
		return nil, ErrNotPermitted
	}
	for _, ip := range ips {
		if !d.permits(ip) {
			return nil, ErrNotPermitted
		}
	}
	return ips, nil
}

func (d *safeDialer) permits(ip netip.Addr) bool {
	return addressAllowed(ip, d.allowPrivate)
}

// control runs on the socket address after the name has been replaced by an IP.
func (d *safeDialer) control(_, address string, _ syscall.RawConn) error {
	host, _, err := splitHost(address)
	if err != nil {
		return ErrNotPermitted
	}
	ip, err := netip.ParseAddr(host)
	if err != nil || !d.permits(ip) {
		return ErrNotPermitted
	}
	return nil
}

func filterFamily(ips []netip.Addr, network string) []netip.Addr {
	want4 := network == "tcp4"
	want6 := network == "tcp6"
	if !want4 && !want6 {
		return ips
	}
	out := make([]netip.Addr, 0, len(ips))
	for _, ip := range ips {
		if want4 && ip.Is4() {
			out = append(out, ip)
			continue
		}
		if want6 && ip.Is6() && !ip.Is4In6() {
			out = append(out, ip)
		}
	}
	return out
}
