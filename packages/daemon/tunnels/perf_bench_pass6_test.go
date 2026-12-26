//go:build !js

package tunnels

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

type benchExternalProvider struct {
	id string
}

func (p benchExternalProvider) ID() string                                       { return p.id }
func (p benchExternalProvider) Open(_ context.Context, _ string) (string, error) { return "", nil }
func (p benchExternalProvider) Close() error                                     { return nil }

func BenchmarkTunnels_StatusWithExposuresAndExternal(b *testing.B) {
	m := NewManager()
	now := time.Now().UTC()
	m.mu.Lock()
	for i := range m.slots {
		m.slots[i].binOk = true
		m.slots[i].binCheckedAt = now.UnixNano() + int64(time.Hour)
	}
	m.exposures[daemonCloudflaredID] = &exposure{
		snap: protocol.TunnelExposure{
			ID:         daemonCloudflaredID,
			ProviderID: "cloudflared",
			Target:     protocol.TunnelExposureTarget{Host: "127.0.0.1", Port: 6767},
			State:      protocol.TunnelStateReady,
			URL:        "https://happy-cat.trycloudflare.com",
			CreatedAt:  now,
			UpdatedAt:  now,
		},
	}
	m.mu.Unlock()
	extProvs := []ExternalProvider{benchExternalProvider{id: "ngrok"}}
	m.SetExternalProviders(func() []ExternalProvider { return extProvs })

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		st := m.Status()
		if len(st) != 3 {
			b.Fatalf("len=%d", len(st))
		}
	}
}

func BenchmarkTunnels_ExposureID(b *testing.B) {
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		id := ExposureID("cloudflared", "127.0.0.1", 6767)
		if id == "" {
			b.Fatal("empty")
		}
	}
}

func BenchmarkTunnels_List16(b *testing.B) {
	m := NewManager()
	base := time.Now().UTC()
	m.mu.Lock()
	for i := range 16 {
		id := fmt.Sprintf("cloudflared:127.0.0.1:%d", 3000+i)
		m.exposures[id] = &exposure{
			snap: protocol.TunnelExposure{
				ID:         id,
				ProviderID: "cloudflared",
				Target:     protocol.TunnelExposureTarget{Host: "127.0.0.1", Port: 3000 + i},
				State:      protocol.TunnelStateReady,
				CreatedAt:  base.Add(time.Duration(16-i) * time.Second),
			},
		}
	}
	m.mu.Unlock()

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		list := m.List()
		if len(list) != 16 {
			b.Fatalf("len=%d", len(list))
		}
	}
}

func TestExposureIDIPv4AndIPv6(t *testing.T) {
	if got := ExposureID("cloudflared", "127.0.0.1", 6767); got != "cloudflared:127.0.0.1:6767" {
		t.Fatalf("ipv4 ExposureID = %q", got)
	}
	if got := ExposureID("tailscale", "::1", 6767); got != "tailscale:[::1]:6767" {
		t.Fatalf("ipv6 ExposureID = %q", got)
	}
}
