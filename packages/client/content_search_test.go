//go:build !js

package client_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestClientSearchFileContents(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "main.go"), []byte("package main\n\nfunc greet() {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ws, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: root, Title: "Search"})
	if err != nil {
		t.Fatal(err)
	}

	// The workspace ID resolves to its checkout.
	res, err := cl.SearchFileContents(ctx, protocol.FileContentSearchRequest{WorkspaceID: ws.Workspace.ID, Query: "GREET"})
	if err != nil || len(res.Matches) != 1 {
		t.Fatalf("search by workspace = %+v, %v", res, err)
	}
	if m := res.Matches[0]; m.Path != "main.go" || m.Line != 3 || m.Column != 5 || m.Ranges[0] != [2]int{5, 10} {
		t.Fatalf("match = %+v", m)
	}

	res, err = cl.SearchFileContents(ctx, protocol.FileContentSearchRequest{Cwd: root, Query: "greet(", Regex: true})
	if err != nil || res.RegexError == "" || len(res.Matches) != 1 {
		t.Fatalf("regex fallback = %+v, %v", res, err)
	}

	if _, err := cl.SearchFileContents(ctx, protocol.FileContentSearchRequest{WorkspaceID: "missing", Query: "greet"}); err == nil {
		t.Fatal("unknown workspace searched")
	}
}
