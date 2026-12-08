package state

import "testing"

func TestLanHostIsTheAddressLocalNetworkAccessGuards(t *testing.T) {
	for raw, want := range map[string]string{
		"ws://192.168.88.168:6767/ws": "192.168.88.168",
		"ws://10.0.0.5:6767/ws":       "10.0.0.5",
		"ws://[fe80::1]:6767/ws":      "fe80::1",
		"ws://studio.local:6767/ws":   "studio.local",
		"ws://127.0.0.1:6767/ws":      "",
		"ws://[::1]:6767/ws":          "",
		"ws://100.101.102.103/ws":     "",
		"wss://relay.example.com/ws":  "",
		"%":                           "",
	} {
		if got := lanHost(raw); got != want {
			t.Errorf("lanHost(%q) = %q, want %q", raw, got, want)
		}
	}
}
