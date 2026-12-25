//go:build !js

package tunnels

import (
	"strings"
	"testing"
)

func BenchmarkTunnels_ValidTargetHost(b *testing.B) {
	hosts := []string{"127.0.0.1", "localhost", "api.staging.example.com", "[::1]", "bad host"}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		for _, h := range hosts {
			_ = validTargetHost(h)
		}
	}
}

func TestValidTargetHostEdgeCases(t *testing.T) {
	for host, want := range map[string]bool{
		"127.0.0.1":                      true,
		"::1":                            true,
		"[::1]":                          true,
		"localhost":                      true,
		"a":                              true,
		"a.b.c.":                         true,
		"sub-1.example.com":              true,
		strings.Repeat("a", 63) + ".com": true,
		strings.Repeat("a", 64) + ".com": false,
		"-bad.example.com":               false,
		"bad-.example.com":               false,
		"a..b.com":                       false,
		".":                              false,
		"":                               false,
		"host name":                      false,
		"host/path":                      false,
		"[127.0.0.1]":                    false,
	} {
		if got := validTargetHost(host); got != want {
			t.Errorf("validTargetHost(%q) = %v, want %v", host, got, want)
		}
	}
}
