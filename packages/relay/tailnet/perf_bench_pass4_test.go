//go:build !js

package tailnet

import "testing"

func TestTailnetPass4Parity(t *testing.T) {
	for raw, want := range map[string]bool{
		"":                                    true,
		"https://headscale.example.com":       true,
		"https://headscale.example.com:8443/": true,
		"https://[2001:db8::1]:8443":          true,
		"http://localhost":                    true,
		"http://localhost:8080":               true,
		"http://127.0.0.1:8080":               true,
		"http://[::1]:8080":                   true,
		"http://headscale.example.com":        false,
		"http://192.168.1.10:8080":            false,
		"https://user@headscale.example.com":  false,
		"https://headscale.example.com?a=1":   false,
		"https://headscale.example.com#frag":  false,
		"ftp://headscale.example.com":         false,
		"https://":                            false,
		"https://headscale.example.com:abc":   false,
	} {
		if got := validControl(raw); got != want {
			t.Errorf("validControl(%q) = %v, want %v", raw, got, want)
		}
	}

	for raw, want := range map[string]bool{
		"ws://100.64.0.1:6767/relay/ws":          true,
		"ws://100.127.255.254:6767/relay/ws":     true,
		"ws://100.115.92.1:6767/relay/ws":        false, // ChromeOSVM range excluded by tsaddr.IsTailscaleIP
		"ws://100.115.93.254:6767/relay/ws":      false, // ChromeOSVM range excluded
		"ws://100.115.94.1:6767/relay/ws":        true,
		"ws://100.63.255.255:6767/relay/ws":      false,
		"ws://100.128.0.1:6767/relay/ws":         false,
		"ws://100.064.0.1:6767/relay/ws":         false, // leading zero invalid
		"ws://[fd7a:115c:a1e0::1]:6767/relay/ws": true,
		"ws://100.64.0.1:6768/relay/ws":          false,
		"ws://192.168.1.1:6767/relay/ws":         false,
	} {
		if got := ValidEndpoint(raw); got != want {
			t.Errorf("ValidEndpoint(%q) = %v, want %v", raw, got, want)
		}
	}
}
