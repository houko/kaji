package state

import "testing"

func TestReadableHostName(t *testing.T) {
	for _, c := range []struct{ name, address, want string }{
		{"Study", "ws://192.168.1.5:6767/ws", "Study"},
		{"842f574b78da", "ws://192.168.1.5:6767/ws", "192.168.1.5"},
		{"", "ws://100.64.0.7:6767/relay/ws", "100.64.0.7"},
		{"842f574b78da", "", "842f574b78da"},
		{"cafe-mac-mini", "ws://192.168.1.5:6767/ws", "cafe-mac-mini"},
	} {
		if got := ReadableHostName(c.name, c.address); got != c.want {
			t.Errorf("ReadableHostName(%q, %q) = %q, want %q", c.name, c.address, got, c.want)
		}
	}
}
