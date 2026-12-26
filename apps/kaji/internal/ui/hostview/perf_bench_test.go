package hostview

import (
	"fmt"
	"net/url"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func newBenchHostApp(b *testing.B) (*state.AppState, *core.Scope) {
	b.Helper()
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	s := state.NewAppState(cx, state.BootOptions{
		DaemonURL:    "ws://127.0.0.1:1/ws",
		SkipFirstRun: true,
	})
	b.Cleanup(cx.Dispose)
	return s, cx
}

func makeBenchHosts(n int, withDups bool) []state.HostEntry {
	hosts := make([]state.HostEntry, n)
	for i := range n {
		h := state.HostEntry{
			ID:   fmt.Sprintf("host-%02d", i),
			Name: fmt.Sprintf("Studio-%02d", i),
			URL:  fmt.Sprintf("ws://192.168.1.%d:6767/ws", 10+i),
		}
		switch i % 7 {
		case 0:
			h.IsLocal = true
		case 1:
			h.Transport = state.HostTransportSSH
			h.SSHTarget = fmt.Sprintf("dev@build-%02d.internal", i)
		case 2:
			h.Transport = protocol.SessionTransportTailscale
			h.URL = fmt.Sprintf("ws://100.64.0.%d:6767/ws", 10+i)
		case 3:
			h.Transport = state.HostTransportAnyTLS
			h.URL = fmt.Sprintf("anytls://edge-%02d.example.com:443?daemon=10.0.0.%d:6767", i, 10+i)
		case 4:
			h.URL = fmt.Sprintf("ws://mac-mini-%02d.local:6767/ws", i)
		case 5:
			h.URL = fmt.Sprintf("wss://daemon-%02d.example.com:8443/ws", i)
			h.Name = ""
		case 6:
			h.Name = fmt.Sprintf("a1b2c3d4e5%02x", i)
			h.URL = fmt.Sprintf("wss://box-%02d.example.com:8443/ws", i)
		}
		if withDups && i < 6 {
			h.Name = fmt.Sprintf("shared-%d", i/2)
		}
		hosts[i] = h
	}
	return hosts
}

func BenchmarkAddress_50Hosts_Unique(b *testing.B) {
	s, _ := newBenchHostApp(b)
	hosts := makeBenchHosts(50, false)
	s.Hosts.Set(hosts)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		nonEmpty := 0
		for i := range hosts {
			if Address(s, hosts[i]) != "" {
				nonEmpty++
			}
		}
		if nonEmpty != 0 {
			b.Fatalf("expected 0 duplicate addresses, got %d", nonEmpty)
		}
	}
}

func BenchmarkAddress_50Hosts_WithDups(b *testing.B) {
	s, _ := newBenchHostApp(b)
	hosts := makeBenchHosts(50, true)
	s.Hosts.Set(hosts)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		nonEmpty := 0
		for i := range hosts {
			if Address(s, hosts[i]) != "" {
				nonEmpty++
			}
		}
		if nonEmpty != 6 {
			b.Fatalf("expected 6 duplicate addresses, got %d", nonEmpty)
		}
	}
}

func BenchmarkVia_50Hosts(b *testing.B) {
	_, cx := newBenchHostApp(b)
	hosts := makeBenchHosts(50, false)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		n := 0
		for i := range hosts {
			if Via(cx, hosts[i]) != "" {
				n++
			}
		}
		if n != len(hosts) {
			b.Fatalf("got %d", n)
		}
	}
}

func BenchmarkName_50Hosts(b *testing.B) {
	hosts := makeBenchHosts(50, false)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		n := 0
		for i := range hosts {
			if Name(hosts[i]) != "" {
				n++
			}
		}
		if n != len(hosts) {
			b.Fatalf("got %d", n)
		}
	}
}

func BenchmarkSince_OlderThanYesterday(b *testing.B) {
	_, cx := newBenchHostApp(b)
	now := time.Date(2026, 12, 26, 15, 30, 0, 0, time.UTC)
	older := now.AddDate(0, 0, -5)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if Since(cx, older, now) == "" {
			b.Fatal("empty")
		}
	}
}

func BenchmarkAbout_50Nodes(b *testing.B) {
	_, cx := newBenchHostApp(b)
	nodes := make([]state.Node, 50)
	for i := range nodes {
		ver := "v1.4.2"
		if i%2 == 1 {
			ver = "1.4.2"
		}
		nodes[i] = state.Node{
			ID:          fmt.Sprintf("node-%02d", i),
			Version:     ver,
			Status:      &protocol.DaemonStatus{UptimeSec: int64(3600 + i*120)},
			NeedsUpdate: i%5 == 0,
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		n := 0
		for i := range nodes {
			if About(cx, nodes[i]) != "" {
				n++
			}
		}
		if n != len(nodes) {
			b.Fatalf("got %d", n)
		}
	}
}

func BenchmarkPressureShown_NoPressure(b *testing.B) {
	s, _ := newBenchHostApp(b)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		if PressureShown(s) {
			b.Fatal("unexpected pressure")
		}
	}
}

func TestPass1HostviewParity(t *testing.T) {
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	t.Cleanup(cx.Dispose)
	s := state.NewAppState(cx, state.BootOptions{DaemonURL: "ws://127.0.0.1:1/ws", SkipFirstRun: true})

	// 1. Address duplicate detection including synthetic host and URL host extraction.
	hosts := []state.HostEntry{
		{ID: "a", Name: "studio", URL: "ws://192.168.1.20:6767/ws"},
		{ID: "b", Name: "studio", URL: "ws://100.64.0.2:6767/ws", Transport: protocol.SessionTransportTailscale},
		{ID: "c", Name: "laptop", URL: "wss://laptop.example.com:8443/ws"},
		{ID: "d", Name: "a1b2c3d4e5f6", URL: "ws://[::1]:6767/ws"},
	}
	s.Hosts.Set(hosts)
	if got := Address(s, hosts[0]); got != "192.168.1.20:6767" {
		t.Fatalf("Address(a) = %q, want 192.168.1.20:6767", got)
	}
	if got := Address(s, hosts[1]); got != "100.64.0.2:6767" {
		t.Fatalf("Address(b) = %q, want 100.64.0.2:6767", got)
	}
	if got := Address(s, hosts[2]); got != "" {
		t.Fatalf("Address(c) = %q, want empty", got)
	}
	// Synthetic host colliding with laptop.
	if got := Address(s, state.HostEntry{ID: "ext", Name: "laptop", URL: "wss://other.example.com:9000/ws"}); got != "other.example.com:9000" {
		t.Fatalf("Address(synthetic dup) = %q", got)
	}
	if got := Name(hosts[3]); got != "::1" {
		t.Fatalf("Name(container+ipv6) = %q, want ::1", got)
	}

	// 2. Via hostname parity vs url.Parse.
	for _, raw := range []string{
		"wss://daemon.example.com:8443/ws",
		"ws://[::1]:6767/ws",
		"ws://user:pass@box.example.com:8080/ws",
		"http://host.example.com",
	} {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatalf("url.Parse(%q): %v", raw, err)
		}
		if got := Via(cx, state.HostEntry{ID: "x", URL: raw}); got != u.Hostname() {
			t.Errorf("Via(%q) = %q, want %q", raw, got, u.Hostname())
		}
	}

	// 3. About formatting parity with and without leading "v".
	a1 := About(cx, state.Node{Version: "v1.2.3", Status: &protocol.DaemonStatus{UptimeSec: 120}, NeedsUpdate: true})
	a2 := About(cx, state.Node{Version: "1.2.3", Status: &protocol.DaemonStatus{UptimeSec: 120}, NeedsUpdate: true})
	if a1 != a2 || a1 == "" {
		t.Fatalf("About mismatch: %q vs %q", a1, a2)
	}

	// 4. Since today / yesterday / older all return non-empty formatted dates.
	now := time.Date(2026, 12, 26, 15, 30, 0, 0, time.UTC)
	for _, at := range []time.Time{now.Add(-time.Hour), now.AddDate(0, 0, -1), now.AddDate(0, 0, -5)} {
		if got := Since(cx, at, now); got == "" {
			t.Errorf("Since(%v) returned empty", at)
		}
	}
}
