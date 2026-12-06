//go:build !js

package nettunnel

import (
	"context"
	"net/netip"
	"testing"
)

func TestDestinationPolicy(t *testing.T) {
	blocked := []string{"169.254.169.254", "100.100.100.200", "fe80::1", "fd00:ec2::254", "::ffff:169.254.169.254"}
	for _, ip := range blocked {
		if !IsBlockedIP(netip.MustParseAddr(ip)) {
			t.Errorf("%s must be blocked", ip)
		}
	}
	for _, ip := range []string{"127.0.0.1", "10.0.0.5", "::1", "100.64.1.2"} {
		if IsBlockedIP(netip.MustParseAddr(ip)) {
			t.Errorf("%s must be allowed", ip)
		}
	}
	fake := func(_ context.Context, host string) ([]netip.Addr, error) {
		if host == "rebind.example" {
			return []netip.Addr{netip.MustParseAddr("10.0.0.1"), netip.MustParseAddr("169.254.169.254")}, nil
		}
		return []netip.Addr{netip.MustParseAddr("10.0.0.2")}, nil
	}
	ctx := context.Background()
	for _, h := range []string{"metadata.google.internal", "foo.metadata.goog", "rebind.example", "[fe80::1]"} {
		if _, err := resolveDestination(ctx, fake, h); err == nil {
			t.Errorf("%s must be denied", h)
		}
	}
	if addrs, err := resolveDestination(ctx, fake, "dev.example"); err != nil || len(addrs) != 1 {
		t.Fatalf("allowed host: %v %v", addrs, err)
	}
	if addrs, err := resolveDestination(ctx, fake, "localhost"); err != nil || !addrs[0].IsLoopback() {
		t.Fatalf("localhost: %v %v", addrs, err)
	}
}

func TestTicketsAreSingleUseAndRevocable(t *testing.T) {
	s := NewService(Options{})
	a := s.IssueTicket("owner-a")
	b := s.IssueTicket("owner-b")
	if owner, ok := s.RedeemTicket(a.Ticket); !ok || owner != "owner-a" {
		t.Fatal("ticket must redeem once")
	}
	if _, ok := s.RedeemTicket(a.Ticket); ok {
		t.Fatal("ticket must not redeem twice")
	}
	s.RevokeOwner("owner-b")
	if _, ok := s.RedeemTicket(b.Ticket); ok {
		t.Fatal("revoked ticket must not redeem")
	}
}
