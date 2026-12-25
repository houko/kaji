//go:build !js

package tailnet

import "testing"

func BenchmarkTailnet_ValidEndpoint(b *testing.B) {
	endpoints := []string{
		"ws://100.85.44.13:6767/relay/ws",
		"ws://[fd7a:115c:a1e0::1]:6767/relay/ws",
		"ws://192.168.0.4:6767/relay/ws",
		"ws://100.85.44.13:6767/relay/ws?foo",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		for _, e := range endpoints {
			_ = ValidEndpoint(e)
		}
	}
}

func BenchmarkTailnet_ValidControl(b *testing.B) {
	urls := []string{
		"https://headscale.example.com",
		"http://127.0.0.1:8080",
		"http://headscale.example.com",
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		for _, u := range urls {
			_ = validControl(u)
		}
	}
}
