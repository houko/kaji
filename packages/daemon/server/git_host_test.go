//go:build !js

package server

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestGitHostPermission(t *testing.T) {
	viewerPerms, _ := protocol.PresetPermissions(protocol.PresetViewer)
	viewer, writer := newSessionPermissions(viewerPerms), newSessionPermissions([]protocol.DaemonPermission{protocol.PermWorkspaceRead, protocol.PermWorkspaceWrite})
	for _, request := range []string{protocol.MsgGitHostRunReq, protocol.MsgGitHostReadReq, protocol.MsgGitHostCancelReq, protocol.MsgGitHostFileReq} {
		if viewer.allowsInbound(request) {
			t.Errorf("a viewer may send %s", request)
		}
		if writer.allowsInbound(request) != writer.allowsInbound(protocol.MsgTerminalCreateReq) {
			t.Errorf("%s needs other permissions than a terminal", request)
		}
	}
}

func TestGitHostRPC(t *testing.T) {
	d, cl, ctx := startCheckoutDaemon(t)
	repo := t.TempDir()
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "-q", "--allow-empty", "-m", "first"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ws := protocol.Workspace{ID: "ws-git-host", Title: "app", Cwd: repo}
	if _, err := d.store.SaveWorkspace(ws); err != nil {
		t.Fatal(err)
	}
	if !cl.ServerInfo().Features.GitHost {
		t.Fatal("the daemon does not advertise the git host")
	}

	var out, stderr bytes.Buffer
	code, err := cl.GitHostRun(ctx, protocol.GitHostRunRequest{WorkspaceID: ws.ID, Program: "git", Args: []string{"log", "--format=%s"}}, &out, &stderr)
	if err != nil || code != 0 || out.String() != "first\n" {
		t.Fatalf("log = %q, %q, %d, %v", out.String(), stderr.String(), code, err)
	}
	if data, err := cl.GitHostReadFile(ctx, ws.ID, filepath.Join(repo, "a.txt")); err != nil || string(data) != "one\n" {
		t.Fatalf("read = %q, %v", data, err)
	}
	if _, err := cl.GitHostReadFile(ctx, ws.ID, filepath.Join(repo, "missing")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a missing file: %v", err)
	}
	if _, err := cl.GitHostRun(ctx, protocol.GitHostRunRequest{WorkspaceID: ws.ID, Program: "sh", Args: []string{"-c", "true"}}, nil, nil); err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Fatalf("a shell: %v", err)
	}

	ended, end := context.WithCancel(ctx)
	end()
	if _, err := cl.GitHostRun(ended, protocol.GitHostRunRequest{WorkspaceID: ws.ID, Program: "git", Args: []string{"status"}}, nil, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("an ended context: %v", err)
	}

	ws.Archived = true
	if _, err := d.store.SaveWorkspace(ws); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.GitHostRun(ctx, protocol.GitHostRunRequest{WorkspaceID: ws.ID, Program: "git", Args: []string{"status"}}, nil, nil); err == nil {
		t.Fatal("an archived workspace ran a command")
	}
}
