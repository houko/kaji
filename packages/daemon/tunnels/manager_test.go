//go:build !js

package tunnels

import (
	"regexp"
	"sync"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestExposuresAreKeyedByIDAndReportChanges(t *testing.T) {
	m := NewManager()
	var mu sync.Mutex
	var events []protocol.TunnelExposure
	m.OnChange(func(e protocol.TunnelExposure) {
		mu.Lock()
		events = append(events, e)
		mu.Unlock()
	})
	if err := m.RegisterProvider(Provider{
		ID:         "fake",
		Label:      "Fake",
		Binary:     "sh",
		Stability:  "ephemeral",
		URLPattern: regexp.MustCompile(`https://\S+`),
		Args: func(localURL string, target protocol.TunnelExposureTarget) []string {
			return []string{"-c", "echo https://" + target.Slug + ".example.test; exec sleep 30"}
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := m.RegisterProvider(Provider{ID: "fake", Binary: "sh", Args: func(string, protocol.TunnelExposureTarget) []string { return nil }}); err == nil {
		t.Fatal("duplicate provider ids must be rejected")
	}

	a, err := m.Expose(protocol.TunnelExposureOpenRequest{ProviderID: "fake", Port: 3000, Slug: "web"})
	if err != nil {
		t.Fatal(err)
	}
	b, err := m.Expose(protocol.TunnelExposureOpenRequest{ProviderID: "fake", Port: 4000, Slug: "api"})
	if err != nil {
		t.Fatal(err)
	}
	if a.State != protocol.TunnelStateReady || a.URL != "https://web.example.test" || a.ID != "fake:127.0.0.1:3000" {
		t.Fatalf("exposure a %+v", a)
	}
	if b.URL != "https://api.example.test" {
		t.Fatalf("exposure b %+v", b)
	}
	if len(m.List()) != 2 {
		t.Fatalf("two exposures expected, got %+v", m.List())
	}
	again, err := m.Expose(protocol.TunnelExposureOpenRequest{ProviderID: "fake", Port: 3000, Slug: "web"})
	if err != nil || again.CreatedAt != a.CreatedAt {
		t.Fatalf("re-exposing the same target must return the running exposure: %v %+v", err, again)
	}
	if !m.Close(a.ID) || m.Close(a.ID) {
		t.Fatal("close must report whether the exposure existed")
	}
	m.CloseAll()
	if len(m.List()) != 0 {
		t.Fatal("CloseAll must stop every exposure")
	}
	mu.Lock()
	defer mu.Unlock()
	closed := 0
	for _, e := range events {
		if e.State == protocol.TunnelStateClosed {
			closed++
		}
	}
	if closed != 2 {
		t.Fatalf("expected two closed events, got %d in %+v", closed, events)
	}
}

func TestExposeValidatesTarget(t *testing.T) {
	m := NewManager()
	for _, req := range []protocol.TunnelExposureOpenRequest{
		{ProviderID: "cloudflared", Port: 0},
		{ProviderID: "cloudflared", Host: "evil host", Port: 80},
		{ProviderID: "cloudflared", Host: "a/b", Port: 80},
		{ProviderID: "unknown", Port: 80},
	} {
		if _, err := m.Expose(req); err == nil {
			t.Fatalf("expected error for %+v", req)
		}
	}
}
