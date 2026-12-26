//go:build !js

package server

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestWorkspaceFolders gives a workspace further folders, which its files and its sessions then know, and refuses those it has already or that are none.
func TestWorkspaceFolders(t *testing.T) {
	d := startTestDaemon(t, t.TempDir())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	cl := dialTestClient(t, ctx, client.Options{URL: d.WSURL(), ClientID: "folders"}, client.EventHandlers{})
	base := t.TempDir()
	root, lib := filepath.Join(base, "shop"), filepath.Join(base, "money")
	inner, rates := filepath.Join(root, "docs"), filepath.Join(lib, "rates")
	for _, dir := range []string{inner, rates} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(lib, "round.go")
	if err := os.WriteFile(file, []byte("package money\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: root, Title: "Shop"})
	if err != nil {
		t.Fatal(err)
	}
	id := res.Workspace.ID
	set := func(dirs ...string) (protocol.Workspace, error) {
		return cl.SetWorkspaceFolders(ctx, protocol.WorkspaceFoldersRequest{WorkspaceID: id, Folders: dirs})
	}
	for what, dirs := range map[string][]string{
		"its own folder":      {root},
		"a folder inside it":  {inner},
		"a folder around it":  {base},
		"a file":              {file},
		"a missing folder":    {filepath.Join(base, "missing")},
		"a relative path":     {"money"},
		"a folder in another": {lib, rates},
		"an empty path":       {""},
	} {
		if ws, err := set(dirs...); err == nil {
			t.Errorf("%s was taken: %v", what, ws.ExtraDirs)
		}
	}
	if _, err := cl.ReadFile(ctx, root, filepath.ToSlash(file)); err == nil {
		t.Fatal("a file outside the workspace was read")
	}
	ws, err := set(lib+string(filepath.Separator), lib)
	if err != nil || !slices.Equal(ws.ExtraDirs, []string{lib}) {
		t.Fatalf("%v %v", ws.ExtraDirs, err)
	}
	if got, err := cl.ReadFile(ctx, root, filepath.ToSlash(file)); err != nil || got.Content != "package money\n" {
		t.Fatalf("%+v %v", got, err)
	}
	if got := d.workspaceFolders(id); !slices.Equal(got, []string{lib}) {
		t.Fatalf("sessions work in %v", got)
	}
	// A folder that is gone stays until it is taken out, and hinders no other change.
	if err := os.RemoveAll(lib); err != nil {
		t.Fatal(err)
	}
	if ws, err = set(lib); err != nil || len(ws.ExtraDirs) != 1 {
		t.Fatalf("%v %v", ws.ExtraDirs, err)
	}
	if ws, err = set(); err != nil || len(ws.ExtraDirs) != 0 {
		t.Fatalf("%v %v", ws.ExtraDirs, err)
	}
}
