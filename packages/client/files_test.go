//go:build !js

package client_test

import (
	"bytes"
	"context"
	"os"
	"os/exec"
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

	// An outside edit (a session writing the file) is pushed to the subscriber.
	if err := os.WriteFile(filepath.Join(root, "doc.md"), []byte("# v2 from session\n"), 0o644); err != nil {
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

// The marks of a listing follow what a client stages and commits right away, although nobody watches the checkout.
func TestClientListingMarksFollowCheckout(t *testing.T) {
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

	repo := t.TempDir()
	for _, args := range [][]string{{"init", "-b", "main"}, {"config", "user.name", "Kaji"}, {"config", "user.email", "kaji@example.com"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(repo, "说明.md"), []byte("# 说明\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mark := func(step, want string) {
		t.Helper()
		list, err := cl.ListFiles(ctx, repo, "")
		if err != nil || len(list) != 1 {
			t.Fatalf("%s: list = %+v, %v", step, list, err)
		}
		if list[0].GitState != want {
			t.Fatalf("%s: mark = %q, want %q", step, list[0].GitState, want)
		}
	}
	mark("new file", "?")
	if err := cl.StageFiles(ctx, repo, []string{"说明.md"}); err != nil {
		t.Fatal(err)
	}
	mark("staged", "A")
	if err := cl.Commit(ctx, repo, "docs: add a guide"); err != nil {
		t.Fatal(err)
	}
	mark("committed", "")
}

// A file that is not text is saved over the version it was read from only, whatever its size.
func TestClientSaveFileData(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	root := t.TempDir()
	path := filepath.Join(root, "book.xlsx")
	first, second := bytes.Repeat([]byte("PK\x00\xff"), 200_000), bytes.Repeat([]byte("PK\x00\xfe"), 700_000)
	if err := os.WriteFile(path, first, 0o600); err != nil {
		t.Fatal(err)
	}
	v, err := cl.FileVersion(ctx, root, "book.xlsx")
	if err != nil {
		t.Fatal(err)
	}
	res, err := cl.SaveFileData(ctx, root, "book.xlsx", second, v.Revision)
	if err != nil || res.Status != protocol.FileSaveWritten || res.Version.Revision == v.Revision {
		t.Fatalf("save = %+v, %v", res, err)
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, second) {
		t.Fatalf("%d bytes on disk of %d", len(got), len(second))
	}
	if info, _ := os.Stat(path); info.Mode().Perm() != 0o600 {
		t.Fatalf("mode not preserved: %v", info.Mode())
	}
	stale, err := cl.SaveFileData(ctx, root, "book.xlsx", first, v.Revision)
	if err != nil || stale.Status != protocol.FileSaveConflict || stale.Version.Revision != res.Version.Revision {
		t.Fatalf("stale save = %+v, %v", stale, err)
	}
	if got, _ := os.ReadFile(path); !bytes.Equal(got, second) {
		t.Fatal("a stale save overwrote the file")
	}
}
