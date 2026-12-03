package outbound

import (
	"context"
	"errors"
	"net"
	"net/netip"
	"testing"
	"time"
)

func TestDialerMixedAnswersRejected(t *testing.T) {
	t.Parallel()
	c := New(Options{})
	c.dial.resolve = func(context.Context, string, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("8.8.8.8"), netip.MustParseAddr("10.0.0.1")}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_, err := c.dial.DialContext(ctx, "tcp", "name.test:80")
	if !errors.Is(err, ErrNotPermitted) {
		t.Fatal(err)
	}

	c.dial.resolve = func(context.Context, string, string) ([]netip.Addr, error) {
		return nil, nil
	}
	_, err = c.dial.DialContext(ctx, "tcp", "name.test:80")
	if !errors.Is(err, ErrNotPermitted) {
		t.Fatal(err)
	}
}

func TestDialerFamilyFilter(t *testing.T) {
	t.Parallel()
	c := New(Options{AllowPrivate: true})
	c.dial.resolve = func(context.Context, string, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("::1")}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_, err := c.dial.DialContext(ctx, "tcp4", "name.test:80")
	if !errors.Is(err, errNoFamily) {
		t.Fatal(err)
	}
}

func TestDialerUsesResolvedIP(t *testing.T) {
	t.Parallel()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	_, port, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	accepted := make(chan struct{}, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		_ = conn.Close()
		accepted <- struct{}{}
	}()

	c := New(Options{AllowPrivate: true})
	var saw string
	c.dial.resolve = func(_ context.Context, network, host string) ([]netip.Addr, error) {
		saw = network + " " + host
		return []netip.Addr{netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("::1")}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	conn, err := c.dial.DialContext(ctx, "tcp4", net.JoinHostPort("name.test", port))
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	if saw != "ip name.test" {
		t.Fatalf("lookup %q", saw)
	}
	select {
	case <-accepted:
	case <-time.After(time.Second):
		t.Fatal("listener was not contacted")
	}
}

func TestDialerTCP6UsesResolvedIPv6(t *testing.T) {
	t.Parallel()
	ln, err := net.Listen("tcp", "[::1]:0")
	if err != nil {
		t.Skip(err.Error())
	}
	defer func() { _ = ln.Close() }()
	_, port, err := net.SplitHostPort(ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	accepted := make(chan struct{}, 1)
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		_ = conn.Close()
		accepted <- struct{}{}
	}()

	c := New(Options{AllowPrivate: true})
	c.dial.resolve = func(context.Context, string, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("127.0.0.1"), netip.MustParseAddr("::1")}, nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	conn, err := c.dial.DialContext(ctx, "tcp6", net.JoinHostPort("name.test", port))
	if err != nil {
		t.Fatal(err)
	}
	if err := conn.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-accepted:
	case <-time.After(time.Second):
		t.Fatal("ipv6 listener was not contacted")
	}
}

func TestProductionDialerRefusesLoopback(t *testing.T) {
	t.Parallel()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	c := New(Options{})
	if c.allowPrivate {
		t.Fatal("production client allows private addresses")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_, err = c.dial.DialContext(ctx, "tcp", ln.Addr().String())
	if !errors.Is(err, ErrNotPermitted) {
		t.Fatal(err)
	}
	if err := ln.(*net.TCPListener).SetDeadline(time.Now().Add(50 * time.Millisecond)); err != nil {
		t.Fatal(err)
	}
	conn, accErr := ln.Accept()
	if accErr == nil {
		_ = conn.Close()
		t.Fatal("loopback dial was accepted")
	}
}

func TestDialerControlRechecksAddress(t *testing.T) {
	t.Parallel()
	d := &safeDialer{}
	if err := d.control("tcp", "127.0.0.1:80", nil); !errors.Is(err, ErrNotPermitted) {
		t.Fatal(err)
	}
	if err := d.control("tcp", "8.8.8.8:443", nil); err != nil {
		t.Fatal(err)
	}
	d.allowPrivate = true
	if err := d.control("tcp", "127.0.0.1:80", nil); err != nil {
		t.Fatal(err)
	}
}
