//go:build !js

package tunnels

import "testing"

func BenchmarkTunnels_Status(b *testing.B) {
	m := NewManager()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		st := m.Status()
		if len(st) < 2 {
			b.Fatalf("len=%d", len(st))
		}
	}
}

func BenchmarkTunnels_Providers(b *testing.B) {
	m := NewManager()
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		p := m.Providers()
		if len(p) < 2 {
			b.Fatalf("len=%d", len(p))
		}
	}
}
