//go:build unix && !ios && !android

package ports

import (
	"context"
	"net"
	"os"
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
