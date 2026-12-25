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
