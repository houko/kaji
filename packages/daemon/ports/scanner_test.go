//go:build unix && !ios && !android

package ports

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestScanDiscoversLiveLocalListenerAndMatchesWorkspace(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen failed: %v", err)
	}
	defer ln.Close()

	tcpAddr := ln.Addr().(*net.TCPAddr)
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}

	found := Scan(context.Background(), []WorkspaceHint{
		{ID: "ws-self", Cwd: cwd},
	})
	var matched bool
	for _, p := range found {
		if p.Port == tcpAddr.Port {
			matched = true
			if p.PID != os.Getpid() {
				t.Errorf("expected PID %d, got %d", os.Getpid(), p.PID)
			}
			if p.WorkspaceID != "ws-self" {
				t.Errorf("expected WorkspaceID ws-self for cwd %q, got %q (proc cwd=%q)", cwd, p.WorkspaceID, p.Cwd)
			}
			if p.URL == "" {
				t.Errorf("expected non-empty preview URL")
			}
		}
	}
	if !matched {
		t.Fatalf("expected scanner to discover live listener on port %d, got %d ports", tcpAddr.Port, len(found))
	}
}

func BenchmarkMatchWorkspaceBatch(b *testing.B) {
	base := b.TempDir()
	hints := make([]WorkspaceHint, 40)
	for i := range hints {
		dir := base + "/ws-" + string(rune('a'+i%26)) + "-" + string(rune('0'+i/26))
		if err := os.MkdirAll(dir+"/sub", 0o755); err != nil {
			b.Fatal(err)
		}
		hints[i] = WorkspaceHint{ID: "ws-" + string(rune('a'+i%26)), Cwd: dir}
	}
	ports := make([]protocol.ListeningPort, 30)
	cwds := make(map[int]string, 30)
	for i := range ports {
		pid := 1000 + i
		ports[i] = protocol.ListeningPort{Port: 3000 + i, PID: pid}
		cwds[pid] = hints[i%len(hints)].Cwd + "/sub"
	}

	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		assignWorkspaces(ports, cwds, hints)
		if ports[0].WorkspaceID == "" {
			b.Fatal("expected match")
		}
	}
}

func TestMatchWorkspaceSymlinksAndNested(t *testing.T) {
	base := t.TempDir()
	wsOuter := filepath.Join(base, "outer")
	wsInner := filepath.Join(wsOuter, "inner")
	wsOther := filepath.Join(base, "other")
	for _, d := range []string{wsInner, filepath.Join(wsOuter, "sub"), wsOther} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// Symlink inside outer pointing to other must resolve to other, not outer.
	escapeLink := filepath.Join(wsOuter, "link-to-other")
	if err := os.Symlink(wsOther, escapeLink); err != nil {
		t.Skip(err)
	}
	// Symlink workspace hint pointing to wsInner.
	wsLink := filepath.Join(base, "link-inner")
	if err := os.Symlink(wsInner, wsLink); err != nil {
		t.Fatal(err)
	}

	hints := []WorkspaceHint{
		{ID: "outer", Cwd: wsOuter},
		{ID: "inner-first", Cwd: wsLink},
		{ID: "inner-dup", Cwd: wsInner},
		{ID: "other", Cwd: wsOther},
	}
	ports := []protocol.ListeningPort{
		{Port: 3001, PID: 1},
		{Port: 3002, PID: 2},
		{Port: 3003, PID: 3},
		{Port: 3004, PID: 4},
	}
	cwds := map[int]string{
		1: filepath.Join(wsOuter, "sub"),
		2: wsInner,
		3: escapeLink,
		4: filepath.Join(base, "nonexistent", "dir"),
	}
	assignWorkspaces(ports, cwds, hints)
	want := []string{"outer", "inner-first", "other", ""}
	for i, w := range want {
		if ports[i].WorkspaceID != w {
			t.Errorf("port %d (cwd=%s): got %q, want %q", i, cwds[i+1], ports[i].WorkspaceID, w)
		}
	}
}

func TestSortAndDedupeAndLsofParsing(t *testing.T) {
	raw := []byte("p101\ncnode\nn127.0.0.1:3000 (LISTEN)\nn[::1]:3000\np202\ncgo\nn*:8080\n")
	parsed := parseLsofPorts(raw)
	if len(parsed) != 3 {
		t.Fatalf("parsed %d ports, want 3: %+v", len(parsed), parsed)
	}
	deduped := SortAndDedupe(append(parsed, protocol.ListeningPort{Port: 0, PID: 1}))
	if len(deduped) != 2 || deduped[0].Port != 3000 || deduped[0].PID != 101 || deduped[1].Port != 8080 {
		t.Fatalf("unexpected deduped: %+v", deduped)
	}
	cwds := make(map[int]string)
	parseLsofCwds([]byte("p101\nn/tmp/app\np202\nn/tmp/api\n"), cwds)
	if cwds[101] != "/tmp/app" || cwds[202] != "/tmp/api" {
		t.Fatalf("unexpected cwds: %+v", cwds)
	}

	ssRaw := []byte("LISTEN 0 511 127.0.0.1:3000 0.0.0.0:* users:((\"node\",pid=101,fd=20))\nLISTEN 0 128 [::]:8080 [::]:* users:((\"kaji\",pid=202,fd=5))\n")
	ssParsed := parseSSPorts(ssRaw)
	if len(ssParsed) != 2 || ssParsed[0].Port != 3000 || ssParsed[0].PID != 101 || ssParsed[0].Process != "node" || ssParsed[1].Port != 8080 || ssParsed[1].PID != 202 || ssParsed[1].Process != "kaji" {
		t.Fatalf("unexpected ssParsed: %+v", ssParsed)
	}

	// Verify SortAndDedupe keeps the first duplicate stably.
	stable := SortAndDedupe([]protocol.ListeningPort{
		{Port: 3000, PID: 10, Process: "first"},
		{Port: 3000, PID: 10, Process: "second"},
		{Port: 2000, PID: 5, Process: "low"},
	})
	if len(stable) != 2 || stable[0].Port != 2000 || stable[1].Process != "first" {
		t.Fatalf("SortAndDedupe stability failed: %+v", stable)
	}
}

func BenchmarkSortAndDedupe(b *testing.B) {
	in := make([]protocol.ListeningPort, 64)
	for i := range in {
		in[i] = protocol.ListeningPort{Port: 3000 + (63-i)%32, PID: 1000 + i%16, Process: "node"}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := SortAndDedupe(in)
		if len(out) == 0 {
			b.Fatal("empty")
		}
	}
}

func BenchmarkParseLsofPorts(b *testing.B) {
	var raw []byte
	for i := 0; i < 40; i++ {
		raw = append(raw, "p12345\ncnode\nn127.0.0.1:3000 (LISTEN)\n"...)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		out := parseLsofPorts(raw)
		if len(out) != 40 {
			b.Fatalf("got %d", len(out))
		}
	}
}
