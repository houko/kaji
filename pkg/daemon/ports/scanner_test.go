//go:build unix && !ios && !android

package ports

import (
	"context"
	"net"
	"os"
	"testing"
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
