//go:build !js

package anytls

import (
	"strings"
	"testing"
)

func BenchmarkAnyTLS_ParseURI(b *testing.B) {
	raw := "anytls://letmein@home.example.com:8443/?daemon=192.168.1.10:6767&sni=tls.example.com&pinSHA256=" + strings.Repeat("ab", 32)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		t, err := ParseURI(raw)
		if err != nil || t.Server == "" {
			b.Fatalf("err=%v", err)
		}
	}
}

func BenchmarkAnyTLS_TargetURI(b *testing.B) {
	t := Target{
		Server:    "home.example.com:8443",
		Password:  "letmein",
		SNI:       "tls.example.com",
		PinSHA256: strings.Repeat("ab", 32),
		Daemon:    "192.168.1.10:6767",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		u := t.URI()
		if len(u) == 0 {
			b.Fatal("empty uri")
		}
	}
}

func BenchmarkAnyTLS_DaemonAddress(b *testing.B) {
	urls := []string{"ws://192.168.1.10:6767/ws", "ws://127.0.0.1:6767/ws", "ws://[fd00::2]:6767/ws", "wss://example.com/ws"}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		for _, u := range urls {
			_ = DaemonAddress(u)
		}
	}
}
