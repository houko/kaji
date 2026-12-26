//go:build !js

package tunnels

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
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

// Two requests for one exposure at the same time must not start two tunnels: only one would be listed, and nothing could close the other.
func TestExposeAtOnceStartsOneTunnel(t *testing.T) {
	m := NewManager()
	defer m.CloseAll()
	var started atomic.Int32
	if err := m.RegisterProvider(Provider{ID: "fake", Binary: "sh", Args: func(string, protocol.TunnelExposureTarget) []string {
		started.Add(1)
		return []string{"-c", "echo https://web.example.test; exec sleep 30"}
	}}); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	begin := make(chan struct{})
	for range 8 {
		wg.Go(func() {
			<-begin
			if _, err := m.Expose(protocol.TunnelExposureOpenRequest{ProviderID: "fake", Port: 3000}); err != nil {
				t.Error(err)
			}
		})
	}
	close(begin)
	wg.Wait()
	if n := started.Load(); n != 1 {
		t.Fatalf("%d tunnels were started, want 1", n)
	}
}

// tailscaleSays returns a manager whose tailscale command runs script.
func tailscaleSays(t *testing.T, script string) *Manager {
	t.Helper()
	path := filepath.Join(t.TempDir(), "tailscale")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	m := NewManager()
	m.SetBinaryPath("tailscale", path)
	t.Cleanup(m.CloseAll)
	return m
}

func TestTailscaleFunnelAddress(t *testing.T) {
	m := tailscaleSays(t, "printf 'Available on the internet:\\n\\nhttps://mac.example.ts.net/\\n|-- proxy http://127.0.0.1:6767\\n'; exec sleep 30")
	st, err := m.Start("tailscale", "http://127.0.0.1:6767")
	if err != nil || !st.Running || st.PublicURL != "https://mac.example.ts.net/" {
		t.Fatalf("Start = %+v, %v", st, err)
	}
}

// Without Funnel, tailscale prints where to turn it on and waits. That page is no address of this computer.
func TestTailscaleFunnelThatIsNotTurnedOn(t *testing.T) {
	const page = "https://login.tailscale.com/f/funnel?node=nExample"
	m := tailscaleSays(t, "printf 'Funnel is not enabled on your tailnet.\\nTo enable, visit:\\n\\n         "+page+"\\n\\n'; exec sleep 30")
	st, err := m.Start("tailscale", "http://127.0.0.1:6767")
	if err == nil || !strings.Contains(err.Error(), page) {
		t.Fatalf("Start = %+v, %v, want an error that names %s", st, err, page)
	}
	for _, st := range m.Status() {
		if st.Running || st.PublicURL != "" {
			t.Errorf("status %+v", st)
		}
	}
}

func TestTunnelCommandThatFails(t *testing.T) {
	m := tailscaleSays(t, "exit 3")
	if st, err := m.Start("tailscale", "http://127.0.0.1:6767"); err == nil {
		t.Fatalf("Start = %+v, want an error", st)
	}
}
