//go:build !js

package server

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestCreateDemoWorkspaceRPC(t *testing.T) {
	home := t.TempDir()
	d, err := Start(Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	cl := client.New(client.Options{URL: d.WSURL(), AuthToken: d.localCredential}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	resp, err := cl.CreateDemoWorkspace(ctx)
	if err != nil {
		t.Fatalf("CreateDemoWorkspace: %v", err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(resp.Workspace.Cwd) })

	if resp.Workspace.Title != "kaji-demo" {
		t.Fatalf("workspace title = %q, want kaji-demo", resp.Workspace.Title)
	}
	if resp.Session == nil || resp.Session.Provider != "demo" {
		t.Fatalf("expected demo agent, got %+v", resp.Session)
	}
	for _, name := range []string{"go.mod", "main.go", "README.md", "notes.md"} {
		if _, err := os.Stat(filepath.Join(resp.Workspace.Cwd, name)); err != nil {
			t.Fatalf("missing seeded file %s: %v", name, err)
		}
	}
	if resp.Workspace.Kind != protocol.WorkspaceKindLocalCheckout {
		t.Fatalf("expected seeded git repo checkout, got kind=%q", resp.Workspace.Kind)
	}
	commits, err := d.git.Commits(ctx, protocol.CheckoutCommitsRequest{Cwd: resp.Workspace.Cwd, Limit: 10})
	if err != nil || len(commits) < 2 {
		t.Fatalf("expected at least 2 seeded commits, got %d err=%v", len(commits), err)
	}
	if resp.Workspace.CheckoutStatus == nil || !resp.Workspace.CheckoutStatus.Dirty {
		t.Fatalf("expected unstaged demo changes (dirty checkout), got %+v", resp.Workspace.CheckoutStatus)
	}
}
