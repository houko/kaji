//go:build !js

package server

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// heldProvider keeps its turn running until the test lets go of it.
type heldProvider struct {
	*providers.MockProvider
	release chan struct{}
}

func (p heldProvider) RunTurn(ctx context.Context, _ providers.TurnRequest, _ providers.EventSink) (providers.TurnResult, error) {
	select {
	case <-p.release:
		return providers.TurnResult{}, nil
	case <-ctx.Done():
		return providers.TurnResult{}, ctx.Err()
	}
}

// A merged pull request archives its workspace at once, but not under a session that is still working, as the one that merged it, nor when the user pinned it.
func TestMergeLeavesAWorkingSessionAlone(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake gh is a shell script")
	}
	bin := t.TempDir()
	script := `#!/bin/sh
[ "$1 $2" = "pr view" ] || exit 1
printf '{"number":9,"title":"t","state":"MERGED","url":"https://example.test/pr/9","headRefName":"x","headRefOid":"%s","baseRefName":"main"}' "$(git rev-parse HEAD)"
`
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	repo := seedCheckoutRepo(t)
	held := heldProvider{providers.NewMockProvider(), make(chan struct{})}
	d, err := Start(Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", Providers: []providers.Provider{held}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	if _, err := d.cfgMgr.UpdateConfig(func(c *protocol.DaemonConfig) { c.AutoArchiveMerge = true }); err != nil {
		t.Fatal(err)
	}
	create := func(branch string) protocol.Workspace {
		t.Helper()
		resp, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo, Title: branch, CreateWorktree: true, BranchName: branch, BaseBranch: "main"})
		if err != nil {
			t.Fatal(err)
		}
		waitSetupDone(t, d, resp.Workspace.ID)
		return resp.Workspace
	}
	now := func(id string) protocol.Workspace {
		t.Helper()
		ws, ok, err := d.store.GetWorkspace(id)
		if err != nil || !ok {
			t.Fatalf("workspace %s: %v", id, err)
		}
		return ws
	}
	working, pinned, idle := create("feat/working"), create("feat/pinned"), create("feat/idle")
	if _, _, err := d.store.UpdateWorkspace(pinned.ID, func(w *protocol.Workspace) bool { w.Pinned = true; return true }); err != nil {
		t.Fatal(err)
	}
	res, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: working.ID, Cwd: working.Cwd, Config: protocol.SessionConfig{Provider: held.ID()}, Prompt: "merge it and tell me how it went"})
	if err != nil {
		t.Fatal(err)
	}
	status := func() protocol.SessionStatus {
		s, _ := d.sessions.Get(res.ID)
		return s.Status
	}
	for deadline := time.Now().Add(10 * time.Second); status() != protocol.SessionStatusRunning; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the session is %s, want it running", status())
		}
	}

	for _, ws := range []protocol.Workspace{working, pinned, idle} {
		d.autoArchiveIfSafe(ws.Cwd, "https://example.test/pr/9")
	}
	if ws := now(working.ID); ws.Archived || status() != protocol.SessionStatusRunning || !isDir(working.Cwd) {
		t.Errorf("the merge stopped a session at work: archived %v, session %s, worktree there %v", ws.Archived, status(), isDir(working.Cwd))
	}
	if now(pinned.ID).Archived {
		t.Error("the merge archived a pinned workspace")
	}
	if ws := now(idle.ID); !ws.Archived || ws.AutoArchivedPRURL != "https://example.test/pr/9" {
		t.Errorf("the merge left a workspace where nothing happens: %+v", ws)
	}

	// Once the session is done, the daily cleanup takes the workspace.
	close(held.release)
	if _, err := cl.WaitForFinish(ctx, res.ID, 10000); err != nil {
		t.Fatal(err)
	}
	cc, err := d.loadCleanupContext()
	if err != nil {
		t.Fatal(err)
	}
	ws := now(working.ID)
	st := d.git.Status(ctx, ws.Cwd, "")
	ws.CheckoutStatus = &st
	if _, v, _ := d.evaluateWorkspace(ctx, cc, ws, cleanupMode{}, time.Now().Add(2*cleanupGrace)); v.action != protocol.CleanupDelete || v.reason != protocol.CleanupReasonMerged {
		t.Errorf("the daily cleanup of the workspace says %+v", v)
	}
}
