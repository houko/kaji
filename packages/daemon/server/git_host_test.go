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
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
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

// gitHostWorkspaceT is a workspace of d on a repository with one commit and an untracked file.
func gitHostWorkspaceT(t *testing.T, d *Daemon) protocol.Workspace {
	t.Helper()
	repo := t.TempDir()
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"config", "user.name", "Test"}, {"config", "user.email", "test@example.com"}, {"commit", "-q", "--allow-empty", "-m", "first"}} {
		gitHostGitT(t, repo, args...)
	}
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ws := protocol.Workspace{ID: "ws-git-host", Title: "app", Cwd: repo}
	if _, err := d.store.SaveWorkspace(ws); err != nil {
		t.Fatal(err)
	}
	return ws
}

func gitHostGitT(t *testing.T, repo string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = repo
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestGitHostRPC(t *testing.T) {
	d, cl, ctx := startCheckoutDaemon(t)
	ws := gitHostWorkspaceT(t, d)
	repo := ws.Cwd
	if !cl.ServerInfo().Features.GitHost {
		t.Fatal("the daemon does not advertise the git host")
	}

	var out, stderr bytes.Buffer
	code, err := cl.GitHostRun(ctx, protocol.GitHostRunRequest{WorkspaceID: ws.ID, Program: "git", Args: []string{"log", "--format=%s"}}, &out, &stderr)
	if err != nil || code != 0 || out.String() != "first\n" {
		t.Fatalf("log = %q, %q, %d, %v", out.String(), stderr.String(), code, err)
	}
	if data, err := cl.GitHostReadFile(ctx, ws.ID, filepath.Join(repo, "a.txt"), nil); err != nil || string(data) != "one\n" {
		t.Fatalf("read = %q, %v", data, err)
	}
	known := []byte("one\n")
	if data, err := cl.GitHostReadFile(ctx, ws.ID, filepath.Join(repo, "a.txt"), known); err != nil || &data[0] != &known[0] {
		t.Fatalf("a file read before was sent again: %q, %v", data, err)
	}
	if data, err := cl.GitHostReadFile(ctx, ws.ID, filepath.Join(repo, "a.txt"), []byte("two\n")); err != nil || string(data) != "one\n" {
		t.Fatalf("a changed file = %q, %v", data, err)
	}
	if _, err := cl.GitHostReadFile(ctx, ws.ID, filepath.Join(repo, "missing"), nil); !errors.Is(err, fs.ErrNotExist) {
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

// gitHostHook makes the repository's commits wait until release. started waits for one to get there.
func gitHostHook(t *testing.T, repo string) (started, release func()) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("needs a shell hook")
	}
	dir := t.TempDir()
	hook := filepath.Join(repo, ".git", "hooks", "pre-commit")
	if err := os.MkdirAll(filepath.Dir(hook), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hook, []byte("#!/bin/sh\necho $$ > '"+dir+"/started'\nwhile [ ! -e '"+dir+"/go' ]; do sleep 0.05; done\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	release = func() { _ = os.WriteFile(filepath.Join(dir, "go"), nil, 0o644) }
	t.Cleanup(release)
	return func() {
		t.Helper()
		waitFor(t, 20*time.Second, "the commit's hook", func() bool {
			data, _ := os.ReadFile(filepath.Join(dir, "started"))
			return len(data) > 0
		})
	}, release
}

// TestGitHostRunSurvivesReconnect loses the connection in the middle of a commit and reads its end on the next one.
func TestGitHostRunSurvivesReconnect(t *testing.T) {
	d, cl, ctx := startCheckoutDaemon(t)
	ws := gitHostWorkspaceT(t, d)
	started, release := gitHostHook(t, ws.Cwd)
	commit := protocol.GitHostRunRequest{WorkspaceID: ws.ID, Program: "git", Args: []string{"commit", "--allow-empty", "-m", "second"}}
	type outcome struct {
		code int
		err  error
	}
	run := func(ctx context.Context, connect client.GitHostConnect) <-chan outcome {
		done := make(chan outcome, 1)
		go func() {
			code, err := client.GitHostRunOver(ctx, connect, commit, nil, nil)
			done <- outcome{code, err}
		}()
		started()
		return done
	}
	next := func(d *Daemon) *client.Client {
		return dialTestClient(t, ctx, client.Options{URL: d.WSURL()}, client.EventHandlers{})
	}
	done := run(ctx, func(_ context.Context, lost *client.Client) (*client.Client, error) {
		if lost == nil {
			return cl, nil
		}
		return next(d), nil
	})
	if b := d.daemonBusy(); !b.Busy || b.GitCommands != 1 || b.Work[0].Title != "git commit" {
		t.Fatalf("a commit does not hold back a restart: %+v", b)
	}
	_ = cl.Close()
	release()
	if got := <-done; got.err != nil || got.code != 0 {
		t.Fatalf("the commit = %+v", got)
	}
	if got := gitHostGitT(t, ws.Cwd, "log", "--format=%s"); got != "second\nfirst" {
		t.Fatalf("history = %q", got)
	}

	// Cancelled while there is no connection, the command ends as soon as there is one.
	started, _ = gitHostHook(t, ws.Cwd)
	cl = next(d)
	cancelled, cancel := context.WithCancel(ctx)
	back := make(chan *client.Client, 1)
	done = run(cancelled, func(ctx context.Context, lost *client.Client) (*client.Client, error) {
		if lost == nil {
			return cl, nil
		}
		select {
		case cl := <-back:
			return cl, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	})
	_ = cl.Close()
	cancel()
	if got := <-done; !errors.Is(got.err, context.Canceled) {
		t.Fatalf("the cancelled commit = %+v", got)
	}
	back <- next(d)
	waitFor(t, 20*time.Second, "the cancelled commit to end", func() bool { return d.daemonBusy().GitCommands == 0 })
	if got := gitHostGitT(t, ws.Cwd, "log", "--format=%s"); got != "second\nfirst" {
		t.Fatalf("history after the cancelled commit = %q", got)
	}

	// Another daemon process knows nothing of the command and must not be asked to run it again.
	started, _ = gitHostHook(t, ws.Cwd)
	cl = next(d)
	other, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(other.Close)
	done = run(ctx, func(_ context.Context, lost *client.Client) (*client.Client, error) {
		if lost == nil {
			return cl, nil
		}
		return next(other), nil
	})
	_ = cl.Close()
	if got := <-done; got.err == nil || !strings.Contains(got.err.Error(), "restarted") {
		t.Fatalf("on another daemon = %+v", got)
	}
}

// TestGitHostWaitsForRestart refuses a new change while the daemon settles for a restart.
func TestGitHostWaitsForRestart(t *testing.T) {
	d, cl, ctx := startCheckoutDaemon(t)
	ws := gitHostWorkspaceT(t, d)
	run := func(args ...string) error {
		_, err := cl.GitHostRun(ctx, protocol.GitHostRunRequest{WorkspaceID: ws.ID, Program: "git", Args: args}, nil, nil)
		return err
	}
	d.holdForRestart()
	if err := run("tag", "v1"); err == nil || !strings.Contains(err.Error(), errRestartHold.Error()) {
		t.Fatalf("a change before a restart: %v", err)
	}
	if err := run("status"); err != nil {
		t.Fatalf("reading before a restart: %v", err)
	}
	d.releaseRestartHold("test")
	if err := run("tag", "v1"); err != nil {
		t.Fatal(err)
	}
}
