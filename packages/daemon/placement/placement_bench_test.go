//go:build !js

package placement

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func BenchmarkGaugeLoad(b *testing.B) {
	c := &clock{time.Unix(1000, 0)}
	g := NewGauge()
	g.now = c.now
	cfg := protocol.PlacementConfig{MaxSessions: 8}
	r := idle()
	// Pre-populate 4 reservations so reservation scan path is exercised.
	for range 4 {
		g.Reserve(r, cfg)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		c.t = c.t.Add(time.Second)
		_ = g.Load(r, cfg)
	}
}

func BenchmarkGaugeReserveRelease(b *testing.B) {
	c := &clock{time.Unix(1000, 0)}
	g := NewGauge()
	g.now = c.now
	cfg := protocol.PlacementConfig{MaxSessions: 8}
	r := idle()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		id, _ := g.Reserve(r, cfg)
		g.Release(id)
	}
}

func benchPlacer(n int) (*clock, *fakeSource, *Placer) {
	c := &clock{time.Unix(1000, 0)}
	ids := make([]string, n)
	ids[0] = ""
	for i := 1; i < n; i++ {
		ids[i] = fmt.Sprintf("host-%02d", i)
	}
	f, p := newFake(c, ids...)
	for i, id := range ids {
		f.set(id, float64(i)/float64(n+1), "")
	}
	p.Refresh(context.Background())
	return c, f, p
}

func BenchmarkPlacerOrder(b *testing.B) {
	_, _, p := benchPlacer(16)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		order := p.Order(ctx, anyWork)
		if len(order) != 16 {
			b.Fatalf("len=%d", len(order))
		}
	}
}

func BenchmarkPlacerNote(b *testing.B) {
	_, _, p := benchPlacer(16)
	load := protocol.HostLoad{Score: 0.35, Accepting: true}
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		p.Note("host-03", load)
	}
}

func BenchmarkPlacerStatus(b *testing.B) {
	_, _, p := benchPlacer(16)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		st := p.Status(ctx)
		if len(st.Hosts) != 16 {
			b.Fatalf("len=%d", len(st.Hosts))
		}
	}
}

func BenchmarkPlacerRefresh(b *testing.B) {
	c, _, p := benchPlacer(8)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		c.t = c.t.Add(Interval)
		p.Refresh(ctx)
	}
}

func TestGaugeInlineReservationSpillAndExpiry(t *testing.T) {
	c := &clock{time.Unix(1000, 0)}
	g := NewGauge()
	g.now = c.now
	cfg := protocol.PlacementConfig{MaxSessions: 20}
	r := idle()

	var ids []string
	// Reserve 12 sessions (> 8 inline capacity) to verify inline -> map spill.
	for i := range 12 {
		id, load := g.Reserve(r, cfg)
		if id == "" || load.Reserved != i+1 {
			t.Fatalf("reserve %d: id=%q reserved=%d", i, id, load.Reserved)
		}
		ids = append(ids, id)
	}
	// Release half, then advance past TTL to verify expiry cleanup.
	for i := range 6 {
		g.Release(ids[i])
	}
	if load := g.Load(r, cfg); load.Reserved != 6 {
		t.Fatalf("after 6 releases: reserved=%d want 6", load.Reserved)
	}
	c.t = c.t.Add(reservationTTL + time.Second)
	if load := g.Load(r, cfg); load.Reserved != 0 {
		t.Fatalf("after TTL expiry: reserved=%d want 0", load.Reserved)
	}
}
