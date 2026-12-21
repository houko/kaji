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

func TestClientFileObservationFlow(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	updates := make(chan protocol.FileUpdatePayload, 16)
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{
		OnFileUpdate: func(ev protocol.FileUpdatePayload) { updates <- ev },
	})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "doc.md"), []byte("# v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	read, err := cl.ReadFile(ctx, root, "doc.md")
	if err != nil || read.Revision == "" || read.Kind != protocol.FileKindText {
		t.Fatalf("read = %+v, %v", read, err)
	}

	sub, err := cl.SubscribeFile(ctx, root, "doc.md")
	if err != nil || sub.SubscriptionID == "" || sub.Initial.Revision != read.Revision {
		t.Fatalf("subscribe = %+v, %v", sub, err)
	}

	// An outside edit (an agent writing the file) is pushed to the subscriber.
	if err := os.WriteFile(filepath.Join(root, "doc.md"), []byte("# v2 from agent\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var pushed protocol.FileUpdatePayload
	select {
	case pushed = <-updates:
	case <-ctx.Done():
		t.Fatal("no file.update pushed")
	}
	if pushed.SubscriptionID != sub.SubscriptionID || pushed.Version.Revision == read.Revision {
		t.Fatalf("pushed = %+v", pushed)
	}

	// Saving against the stale revision is rejected with the on-disk version.
	res, err := cl.SaveFile(ctx, root, "doc.md", "# stale\n", read.Revision)
	if err != nil || res.Status != protocol.FileSaveConflict || res.Version.Revision != pushed.Version.Revision {
		t.Fatalf("stale save = %+v, %v", res, err)
	}
	res, err = cl.SaveFile(ctx, root, "doc.md", "# v3\n", pushed.Version.Revision)
	if err != nil || res.Status != protocol.FileSaveWritten {
		t.Fatalf("save = %+v, %v", res, err)
	}
	if err := cl.UnsubscribeFile(ctx, sub.SubscriptionID); err != nil {
		t.Fatal(err)
	}

	dir, err := cl.CreateFileEntry(ctx, root, "", "assets", "directory")
	if err != nil || dir != "assets" {
		t.Fatalf("create dir = %q, %v", dir, err)
	}
	dup, err := cl.DuplicateFileEntry(ctx, root, "doc.md")
	if err != nil || dup != "doc copy.md" {
		t.Fatalf("duplicate = %q, %v", dup, err)
	}
	found, err := cl.SearchFiles(ctx, root, "copy", 10)
	if err != nil || len(found) != 1 || found[0].Path != "doc copy.md" {
		t.Fatalf("search = %+v, %v", found, err)
	}

	// Directory changes: a snapshot first, then only what changed.
	mirror := client.NewDirectoryMirror()
	first, err := mirror.Sync(ctx, cl)
	if err != nil || first.Mode != protocol.DirectoryModeSnapshot {
		t.Fatalf("first sync = %+v, %v", first, err)
	}
	if _, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: root, Title: "Observed"}); err != nil {
		t.Fatal(err)
	}
	second, err := mirror.Sync(ctx, cl)
	if err != nil || second.Mode != protocol.DirectoryModeChanges || len(second.Workspaces) != 1 || second.Workspaces[0].Title != "Observed" {
		t.Fatalf("second sync = %+v, %v", second, err)
	}
	if ws := mirror.Workspaces(); len(ws) != len(first.Workspaces)+1 {
		t.Fatalf("mirror workspaces = %d", len(ws))
	}
}
