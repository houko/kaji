//go:build !js

package hub

import (
	"net/http"
	"strings"
	"testing"
)

func TestHostURL(t *testing.T) {
	for in, want := range map[string]string{
		" 192.168.1.20:6767 ":             "ws://192.168.1.20:6767/ws",
		"build-box:6767":                  "ws://build-box:6767/ws",
		"[fd00::1]:6767":                  "ws://[fd00::1]:6767/ws",
		"ws://build-box:6767":             "ws://build-box:6767/ws",
		"ws://build-box:6767/ws":          "ws://build-box:6767/ws",
		"wss://kaji.example.test/kaji/ws": "wss://kaji.example.test/kaji/ws",
		"http://build-box:6767/":          "ws://build-box:6767/ws",
		"https://kaji.example.test":       "wss://kaji.example.test/ws",
		"ssh://me@build-box:22":           "ssh://me@build-box:22",
		"anytls://pw@home.example.test:8443/?daemon=192.168.1.10:6767": "anytls://pw@home.example.test:8443/?daemon=192.168.1.10:6767",
	} {
		if got, err := hostURL(in); err != nil || got != want {
			t.Errorf("hostURL(%q) = %q, %v, want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", " ", "s3cr3t", "s3cr3t.example.test", "ftp://s3cr3t:21", "ws://", "ws:///s3cr3t", "http://s3cr3t:port", "ssh://", "anytls://s3cr3t@home.example.test/", "anytls://s3cr3t@home.example.test:port/?daemon=192.168.1.10"} {
		if got, err := hostURL(in); err == nil || strings.Contains(err.Error(), "s3cr3t") {
			t.Errorf("hostURL(%q) = %q, %v, want an error that does not repeat it", in, got, err)
		}
	}
}

type customRoundTripper struct{}

func (customRoundTripper) RoundTrip(*http.Request) (*http.Response, error) { return nil, nil }

func TestNewManagerCustomDefaultTransport(t *testing.T) {
	prev := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = prev })
	custom := customRoundTripper{}
	http.DefaultTransport = custom
	m := NewManager(nil)
	if m.httpCli == nil || m.httpCli.Transport != custom {
		t.Fatalf("expected custom transport to be preserved, got %#v", m.httpCli)
	}
}
