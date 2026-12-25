//go:build !js

package server

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/yldm-ai/kaji/packages/daemon/config"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestIsHostnameAllowed(t *testing.T) {
	cases := []struct {
		host     string
		patterns []string
		want     bool
	}{
		{"localhost:6767", nil, true},
		{"app.localhost:6767", nil, true},
		{"127.0.0.1:6767", nil, true},
		{"[::1]:6767", nil, true},
		{"192.168.1.20:6767", nil, true},
		{"evil.example:6767", nil, false},
		{"rebind.attacker.test", nil, false},
		{"", nil, false},
		{"dev.example.com:6767", []string{".example.com"}, true},
		{"example.com", []string{".example.com"}, true},
		{"notexample.com", []string{".example.com"}, false},
		{"MyHost:80", []string{"myhost"}, true},
	}
	for _, c := range cases {
		if got := isHostnameAllowed(c.host, c.patterns); got != c.want {
			t.Errorf("isHostnameAllowed(%q, %v) = %v, want %v", c.host, c.patterns, got, c.want)
		}
	}
}

func TestIsDaemonOriginAllowed(t *testing.T) {
	cases := []struct {
		origin, host string
		allowed      []string
		want         bool
	}{
		{"http://127.0.0.1:6767", "127.0.0.1:6767", nil, true},
		{"http://localhost:6767", "127.0.0.1:6767", nil, true},
		{"http://localhost:5173", "127.0.0.1:6767", nil, false},
		{"https://evil.example", "127.0.0.1:6767", nil, false},
		{"https://evil.example", "127.0.0.1:6767", []string{"https://evil.example"}, true},
		{"https://anything.test", "127.0.0.1:6767", []string{"*"}, true},
		{"https://tunnel.example", "tunnel.example", nil, true},
		{"null", "127.0.0.1:6767", nil, false},
	}
	for _, c := range cases {
		if got := isDaemonOriginAllowed(c.origin, c.host, c.allowed); got != c.want {
			t.Errorf("isDaemonOriginAllowed(%q, %q, %v) = %v, want %v", c.origin, c.host, c.allowed, got, c.want)
		}
	}
}

func startTestDaemon(t *testing.T, home string) *Daemon {
	t.Helper()
	d, err := Start(Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	return d
}

func TestSecurityMiddlewareRejectsForeignHostAndOrigin(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	base := "http://" + d.Addr()

	req, _ := http.NewRequest(http.MethodGet, base+"/health", nil)
	req.Host = "rebind.attacker.test"
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("foreign Host: status %d, want 403", resp.StatusCode)
	}

	req, _ = http.NewRequest(http.MethodPost, base+"/hooks/activity", strings.NewReader(`{"event":"x"}`))
	req.Header.Set("Origin", "https://evil.example")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("cross-site POST: status %d, want 403", resp.StatusCode)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _, err = websocket.Dial(ctx, d.WSURL(), &websocket.DialOptions{HTTPHeader: http.Header{"Origin": {"https://evil.example"}}})
	if err == nil {
		t.Fatal("cross-site WebSocket upgrade was accepted")
	}

	conn, _, err := websocket.Dial(ctx, d.WSURL(), &websocket.DialOptions{HTTPHeader: http.Header{"Origin": {"http://" + d.Addr()}}})
	if err != nil {
		t.Fatalf("same-origin WebSocket rejected: %v", err)
	}
	conn.CloseNow()

	conn, _, err = websocket.Dial(ctx, d.WSURL(), nil)
	if err != nil {
		t.Fatalf("native client without Origin rejected: %v", err)
	}
	conn.CloseNow()
}

func TestConfiguredHostnamesAndOrigins(t *testing.T) {
	home := t.TempDir()
	mgr, err := config.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.UpdateConfig(func(c *protocol.DaemonConfig) {
		c.Hostnames = []string{".kaji.test"}
		c.CORSAllowedOrigins = []string{"https://app.kaji.test"}
	}); err != nil {
		t.Fatal(err)
	}
	d := startTestDaemon(t, home)

	req, _ := http.NewRequest(http.MethodOptions, "http://"+d.Addr()+"/mcp/sessions", nil)
	req.Host = "box.kaji.test"
	req.Header.Set("Origin", "https://app.kaji.test")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent || resp.Header.Get("Access-Control-Allow-Origin") != "https://app.kaji.test" {
		t.Fatalf("preflight: status %d, ACAO %q", resp.StatusCode, resp.Header.Get("Access-Control-Allow-Origin"))
	}
}

func TestSecondDaemonOnSameHomeIsRefused(t *testing.T) {
	home := t.TempDir()
	first := startTestDaemon(t, home)
	_, err := Start(Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
	if !errors.Is(err, config.ErrDaemonRunning) {
		t.Fatalf("second daemon: err = %v, want ErrDaemonRunning", err)
	}
	var running *config.DaemonRunningError
	if !errors.As(err, &running) || running.Record == nil || running.Record.ListenAddr != first.Addr() {
		t.Fatalf("lock error does not name the running daemon: %v", err)
	}
	if rec, ok := config.RunningDaemon(home); !ok || rec.ListenAddr != first.Addr() {
		t.Fatalf("RunningDaemon = %+v, %v", rec, ok)
	}
	first.Close()
	if _, ok := config.RunningDaemon(home); ok {
		t.Fatal("lock still reported held after Close")
	}
	again, err := Start(Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("restart after close: %v", err)
	}
	again.Close()
}
