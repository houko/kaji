package anytls

import (
	"strings"
	"testing"
)

func TestParseURI(t *testing.T) {
	pin := strings.Repeat("ab", 32)
	for raw, want := range map[string]Target{
		"anytls://letmein@home.example.com:8443/?daemon=192.168.1.10":                                   {Server: "home.example.com:8443", Password: "letmein", Daemon: "192.168.1.10:6767"},
		" AnyTLS://p%40ss%2Fw@home.example.com?sni=other.example&daemon=box.lan:7000 ":                  {Server: "home.example.com:443", Password: "p@ss/w", SNI: "other.example", Daemon: "box.lan:7000"},
		"anytls://a:b@[2001:db8::1]:8443/?daemon=[fd00::2]:6767":                                        {Server: "[2001:db8::1]:8443", Password: "a:b", Daemon: "[fd00::2]:6767"},
		"anytls://x@h/?daemon=fd00::2&pinSHA256=" + strings.ToUpper(pin):                                {Server: "h:443", Password: "x", PinSHA256: pin, Daemon: "[fd00::2]:6767"},
		"anytls://h:8443/?daemon=10.0.0.2#Home%20server":                                                {Server: "h:8443", Daemon: "10.0.0.2:6767"},
		"anytls://x@h/?daemon=10.0.0.2&pinSHA256=" + strings.TrimSuffix(strings.Repeat("AB:", 32), ":"): {Server: "h:443", Password: "x", PinSHA256: pin, Daemon: "10.0.0.2:6767"},
	} {
		got, err := ParseURI(raw)
		if err != nil || got != want {
			t.Errorf("ParseURI(%q) = %+v, %v", raw, got, err)
			continue
		}
		if again, err := ParseURI(got.URI()); err != nil || again != got {
			t.Errorf("%q does not survive a round trip: %+v, %v", got.URI(), again, err)
		}
	}
}

func TestIncompleteTargets(t *testing.T) {
	for raw, complete := range map[string]bool{"anytls://x@h": false, "anytls://h/?daemon=10.0.0.2": false, "anytls://x@h/?daemon=10.0.0.2": true} {
		target, err := ParseURI(raw)
		if err != nil {
			t.Fatal(err)
		}
		if err := target.Check(); (err == nil) != complete {
			t.Errorf("%q: %v", raw, err)
		}
		if again, err := ParseURI(target.URI()); err != nil || again != target {
			t.Errorf("%q does not survive a round trip: %+v, %v", target.URI(), again, err)
		}
	}
}

func TestDaemonAddress(t *testing.T) {
	for raw, want := range map[string]string{
		"ws://192.168.1.10:6767/ws": "192.168.1.10:6767", "ws://box.lan:7000/ws": "box.lan:7000", "ws://[fd00::2]:6767/ws": "[fd00::2]:6767",
		"ws://127.0.0.1:6767/ws": "", "ws://localhost:6767/ws": "", "ws://0.0.0.0:6767/ws": "", "ws://[::]:6767/ws": "", "ws://:6767/ws": "", "wss://h/ws": "", "": "",
	} {
		if got := DaemonAddress(raw); got != want {
			t.Errorf("DaemonAddress(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestInvalidURIsDoNotLeakThePassword(t *testing.T) {
	for _, raw := range []string{
		"", "ws://h/ws", "anytls://hunter2@", "anytls://hunter2@h:0/?daemon=10.0.0.2", "anytls://hunter2@h:99999/?daemon=10.0.0.2",
		"anytls://hunter2@h/path?daemon=10.0.0.2", "anytls://hunter2@h/?daemon=10.0.0.2:x", "anytls://hunter2@h/?daemon=a%20b", "anytls://hunter2@h/?daemon=10.0.0.2&pinSHA256=beef",
		"anytls://hunter2%zz@h/?daemon=10.0.0.2", "anytls://hunter2@h/?daemon=%zz", "anytls://hunter2@h/?daemon=a:b:c",
	} {
		if _, err := ParseURI(raw); err == nil {
			t.Errorf("ParseURI(%q) succeeded", raw)
		} else if strings.Contains(err.Error(), "hunter2") {
			t.Errorf("the error of %q holds the password: %v", raw, err)
		}
		if IsURI(raw) && strings.Contains(Redact(raw), "hunter2") {
			t.Errorf("Redact(%q) = %q", raw, Redact(raw))
		}
	}
	if got := Redact("anytls://hunter2@h:8443/?daemon=10.0.0.2"); got != "anytls://h:8443/?daemon=10.0.0.2%3A6767" {
		t.Errorf("Redact = %q", got)
	}
	if got := Redact("ws://h/ws"); got != "ws://h/ws" {
		t.Errorf("Redact = %q", got)
	}
}
