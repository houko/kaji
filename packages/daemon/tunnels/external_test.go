//go:build !js

package tunnels

import (
	"context"
	"testing"
)

type stubTunnel struct {
	opened, closed int
	target         string
}

func (s *stubTunnel) ID() string { return "Demo-Tunnel" }
func (s *stubTunnel) Open(ctx context.Context, target string) (string, error) {
	s.opened++
	s.target = target
	return "https://demo.example.test", nil
}
func (s *stubTunnel) Close() error {
	s.closed++
	return nil
}

func TestExternalTunnelProviders(t *testing.T) {
	m := NewManager()
	stub := &stubTunnel{}
	m.SetExternalProviders(func() []ExternalProvider { return []ExternalProvider{stub} })

	st, err := m.Start("demo-tunnel", "127.0.0.1:3000")
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if !st.Running || st.PublicURL != "https://demo.example.test" || stub.target != "http://127.0.0.1:3000" {
		t.Fatalf("unexpected status %+v target %q", st, stub.target)
	}
	found := false
	for _, s := range m.Status() {
		if s.Provider == "Demo-Tunnel" && s.Running {
			found = true
		}
	}
	if !found {
		t.Fatalf("plugin tunnel missing from status: %+v", m.Status())
	}
	if err := m.Stop("demo-tunnel"); err != nil || stub.closed != 1 {
		t.Fatalf("stop: %v closed=%d", err, stub.closed)
	}
	if _, err := m.Start("unknown-provider", "127.0.0.1:1"); err == nil {
		t.Fatal("expected unknown provider to fail")
	}
}
