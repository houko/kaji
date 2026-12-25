//go:build !js

package nettunnel

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"strings"
)

// Resolver resolves a hostname to IP addresses; tests replace it.
type Resolver func(ctx context.Context, host string) ([]netip.Addr, error)

func defaultResolver(ctx context.Context, host string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
}

var (
	awsIMDSv6     = netip.MustParseAddr("fd00:ec2::254")
	metadataHosts = map[string]bool{"metadata.google.internal": true, "metadata.goog": true}
)

// IsBlockedIP reports whether an address is a link-local or cloud metadata endpoint that tunnels must never reach (Paseo destination-policy.ts).
func IsBlockedIP(a netip.Addr) bool {
	if a.Is4In6() {
		a = a.Unmap()
	}
	if a.Is4() {
		b := a.As4()
		return (b[0] == 169 && b[1] == 254) || (b[0] == 100 && b[1] == 100 && b[2] == 100 && b[3] == 200)
	}
	if a.Is6() {
		b := a.As16()
		if b[0] == 0xfe && (b[1]&0xc0) == 0x80 {
			return true
		}
		return a == awsIMDSv6
	}
	return false
}

func isBlockedHostname(host string) bool {
	return metadataHosts[host] || strings.HasSuffix(host, ".metadata.google.internal") || strings.HasSuffix(host, ".metadata.goog")
}

// policyError carries the close reason for a denied or unresolvable destination.
type policyError struct {
	dns bool
	msg string
}

func (e *policyError) Error() string { return e.msg }

// resolveDestination validates host and returns the addresses to dial. Every resolved address must pass the policy, and callers dial the returned IPs so a later DNS answer cannot redirect the stream.
func resolveDestination(ctx context.Context, resolve Resolver, host string) ([]netip.Addr, error) {
	h := strings.TrimSpace(host)
	hasUpper := false
	for i := 0; i < len(h); i++ {
		if h[i] >= 'A' && h[i] <= 'Z' || h[i] >= 0x80 {
			hasUpper = true
			break
		}
	}
	if hasUpper {
		h = strings.ToLower(h)
	}
	h = strings.TrimSuffix(h, ".")
	h = strings.TrimSuffix(strings.TrimPrefix(h, "["), "]")
	if h == "" {
		return nil, &policyError{msg: "empty destination host"}
	}
	if ip, err := netip.ParseAddr(h); err == nil {
		if IsBlockedIP(ip) {
			return nil, &policyError{msg: fmt.Sprintf("destination %s is blocked by tunnel policy", host)}
		}
		return []netip.Addr{ip.Unmap()}, nil
	}
	if isBlockedHostname(h) {
		return nil, &policyError{msg: fmt.Sprintf("destination %s is blocked by tunnel policy", host)}
	}
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return []netip.Addr{netip.MustParseAddr("127.0.0.1"), netip.IPv6Loopback()}, nil
	}
	addrs, err := resolve(ctx, h)
	if err != nil || len(addrs) == 0 {
		return nil, &policyError{dns: true, msg: fmt.Sprintf("resolve %s failed", host)}
	}
	for _, a := range addrs {
		if IsBlockedIP(a) {
			return nil, &policyError{msg: fmt.Sprintf("destination %s resolves to a blocked address", host)}
		}
	}
	return addrs, nil
}
