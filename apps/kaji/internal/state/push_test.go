//go:build !js && !ios && !android

package state

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestValidPushAddress(t *testing.T) {
	for address, want := range map[string]bool{
		"https://ntfy.sh/kaji":        true,
		" http://192.168.1.2:8080/x ": true,
		"HTTPS://example.com":         true,
		"":                            false,
		"ntfy.sh/kaji":                false,
		"ftp://example.com":           false,
		"https://":                    false,
		"https://:443/x":              false,
		"http://bad host/":            false,
	} {
		if got := ValidPushAddress(address); got != want {
			t.Errorf("ValidPushAddress(%q) = %v", address, got)
		}
	}
}

func TestPushDeviceName(t *testing.T) {
	long := strings.Repeat("0123456789", 6)
	for _, tc := range []struct {
		device protocol.PushDevice
		want   string
	}{
		{protocol.PushDevice{Token: long, DeviceName: " Pixel ", EndpointURL: "https://ntfy.sh/a"}, "Pixel"},
		{protocol.PushDevice{Token: long, DeviceName: " ", EndpointURL: "https://user:secret@ntfy.sh:8443/a"}, "ntfy.sh:8443"},
		{protocol.PushDevice{Token: long}, long[:24] + "…"},
		{protocol.PushDevice{Token: "webhook-1a2b3c4d"}, "webhook-1a…"},
		{protocol.PushDevice{Token: "a"}, "…"},
	} {
		got := PushDeviceName(tc.device)
		if got != tc.want {
			t.Errorf("PushDeviceName(%+v) = %q, want %q", tc.device, got, tc.want)
		}
		if strings.Contains(got, tc.device.Token) {
			t.Errorf("%q shows the whole token", got)
		}
	}
}

// Without a connection every call says so, after it has returned.
func TestPushWithoutConnection(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	var s *AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		s = NewAppState(cx, BootOptions{DaemonURL: "ws://127.0.0.1:1", SkipFirstRun: true})
		return core.View{}
	})
	errs := map[string]error{}
	done := func(name string) func(error) { return func(err error) { errs[name] = err } }
	s.Push.Register(protocol.PushDevice{Token: "t"}, done("register"))
	s.Push.RegisterWebhook("t", "n", "https://example.com", done("webhook"))
	s.Push.RegisterWebhook("t", "n", "example.com", done("address"))
	s.Push.Test("a", "b", func(_ int, err error) { errs["test"] = err })
	s.Push.Unregister("t", done("unregister"))
	s.Push.Unregister("t", nil)
	if len(errs) != 0 {
		t.Fatalf("answered before the call returned: %v", errs)
	}
	app.Settle()
	for _, name := range []string{"register", "webhook", "test", "unregister"} {
		if errs[name] != errNotConnected {
			t.Errorf("%s: %v, want %v", name, errs[name], errNotConnected)
		}
	}
	if errs["address"] == nil || errs["address"] == errNotConnected {
		t.Errorf("a bad address: %v", errs["address"])
	}
}

func TestPushWebhook(t *testing.T) {
	got := make(chan struct{}, 8)
	hook := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { got <- struct{}{} }))
	defer hook.Close()
	app, s, _ := startUsageApp(t, func(*core.Scope, *AppState) {})
	// A pause of this device does not pause the address, which takes its choice of events.
	s.UpdateNotifications(func(p *protocol.NotificationPreferences) { p.Enabled, p.Events.SessionFinished = false, false })
	token := NewWebhookToken()
	wait := func(call func(done func(error))) {
		t.Helper()
		answered := false
		call(func(err error) {
			if err != nil {
				t.Error(err)
			}
			answered = true
		})
		app.WaitUntil(15*time.Second, func() bool { return answered })
	}
	// The second try replaces the first instead of adding the address again.
	for range 2 {
		wait(func(done func(error)) { s.Push.RegisterWebhook(token, " Home ", " "+hook.URL+" ", done) })
	}
	s.PushDevices.Set(nil)
	wait(s.Push.Refresh)
	app.WaitUntil(15*time.Second, func() bool { return len(s.PushDevices.GetUntracked()) == 1 })
	d := s.PushDevices.GetUntracked()[0]
	if d.DeviceName != "Home" || d.EndpointURL != hook.URL || d.Platform != "webhook" || d.Token != token {
		t.Fatalf("registered %+v", d)
	}
	if d.Preferences == nil || !d.Preferences.Enabled || d.Preferences.Events.SessionFinished || !d.Preferences.Events.SessionPermission {
		t.Fatalf("preferences %+v, want this device's events, not paused", d.Preferences)
	}
	sent := 0
	wait(func(done func(error)) {
		s.Push.Test("title", "body", func(n int, err error) { sent = n; done(err) })
	})
	if sent != 1 || len(got) != 1 {
		t.Fatalf("sent %d, received %d", sent, len(got))
	}
	wait(func(done func(error)) { s.Push.Unregister(d.Token, done) })
	app.WaitUntil(15*time.Second, func() bool { return len(s.PushDevices.GetUntracked()) == 0 })
}

func TestNotificationEventKinds(t *testing.T) {
	seen := map[string]bool{}
	for _, kind := range NotificationEventKinds {
		var e protocol.NotificationEventPreferences
		kind.Set(&e, true)
		for _, other := range NotificationEventKinds {
			if other.Get(e) != (other.ID == kind.ID) {
				t.Errorf("turning on %s: %s = %v", kind.ID, other.ID, other.Get(e))
			}
		}
		seen[kind.ID] = true
	}
	if len(seen) != len(NotificationEventKinds) {
		t.Error("two events have the same ID")
	}
}
