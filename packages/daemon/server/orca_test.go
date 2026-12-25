//go:build !js

package server_test

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestOrcaADEBackendSuite(t *testing.T) {
	d, err := server.Start(server.Options{
		HomeDir:    t.TempDir(),
		ListenAddr: "127.0.0.1:0",
	})
	if err != nil {
		t.Fatalf("daemon start failed: %v", err)
	}
	defer d.Close()

	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := cl.Connect(ctx); err != nil {
		t.Fatalf("client connect failed: %v", err)
	}
	defer cl.Close()

	// Create a real git repo for worktree arena + winner merge testing.
	repoDir := t.TempDir()
	runGitCmd := func(dir string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Kaji Test",
			"GIT_AUTHOR_EMAIL=test@kaji.dev",
			"GIT_COMMITTER_NAME=Kaji Test",
			"GIT_COMMITTER_EMAIL=test@kaji.dev",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
		}
	}
	runGitCmd(repoDir, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repoDir, "README.md"), []byte("# Kaji Orca Test\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitCmd(repoDir, "add", ".")
	runGitCmd(repoDir, "commit", "-m", "initial commit")

	// 1. Base workspace + Kanban Board Status round-trip
	baseResp, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
		Cwd:   repoDir,
		Title: "BaseRepo",
	})
	if err != nil {
		t.Fatalf("CreateWorkspace failed: %v", err)
	}
	updatedWS, err := cl.SetWorkspaceBoardStatus(ctx, baseResp.Workspace.ID, protocol.BoardInReview)
	if err != nil {
		t.Fatalf("SetWorkspaceBoardStatus failed: %v", err)
	}
	if updatedWS.BoardStatus != protocol.BoardInReview {
		t.Fatalf("expected boardStatus=in_review, got %q", updatedWS.BoardStatus)
	}

	// 2. Per-workspace .env persistence + disk sync + injection into Scripts
	envResp, err := cl.SetWorkspaceEnv(ctx, protocol.WorkspaceEnvRequest{
		WorkspaceID: baseResp.Workspace.ID,
		Env:         map[string]string{"KAJI_ORCA_TOKEN": "secret-42", "APP_ENV": "staging"},
		SyncDotEnv:  true,
	})
	if err != nil {
		t.Fatalf("SetWorkspaceEnv failed: %v", err)
	}
	if envResp.Env["KAJI_ORCA_TOKEN"] != "secret-42" {
		t.Fatalf("unexpected env response: %+v", envResp.Env)
	}
	dotEnvBytes, err := os.ReadFile(filepath.Join(repoDir, ".env"))
	if err != nil || !strings.Contains(string(dotEnvBytes), "KAJI_ORCA_TOKEN=secret-42") {
		t.Fatalf("expected .env synced to disk, err=%v content=%q", err, string(dotEnvBytes))
	}
	fetchedEnv, err := cl.GetWorkspaceEnv(ctx, baseResp.Workspace.ID)
	if err != nil || fetchedEnv.Env["APP_ENV"] != "staging" {
		t.Fatalf("GetWorkspaceEnv failed: err=%v env=%+v", err, fetchedEnv.Env)
	}

	// 3. Live Listening Ports scanner RPC
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	testPort := ln.Addr().(*net.TCPAddr).Port
	portsList, err := cl.ListListeningPorts(ctx, baseResp.Workspace.ID, repoDir)
	if err != nil {
		t.Fatalf("ListListeningPorts failed: %v", err)
	}
	foundPort := false
	for _, p := range portsList {
		if p.Port == testPort {
			foundPort = true
			break
		}
	}
	if !foundPort {
		t.Errorf("expected ListListeningPorts to include live port %d (got %d ports)", testPort, len(portsList))
	}

	// 4. Parallel Multi-Session Git Worktree Arena Launch + Winner Adoption & Merge
	req := protocol.ArenaLaunchRequest{
		IdempotencyKey:  "test-arena-replay",
		BaseWorkspaceID: baseResp.Workspace.ID,
		Prompt:          "Implement dark mode toggle",
		Slots: []protocol.ArenaSlot{
			{Provider: "demo", Model: "kaji-fast", Label: "Fast Lane"},
			{Provider: "demo", Model: "kaji-pro", Label: "Pro Lane"},
		},
	}
	// Occupy the first branch. The second lane must still start, and never restart on replay.
	digest := sha256.Sum256([]byte(`"test-arena-replay"`))
	branch := fmt.Sprintf("arena/%x-1", digest[:8])
	busy := filepath.Join(t.TempDir(), "busy")
	runGitCmd(repoDir, "worktree", "add", "-b", branch, busy)
	partial, err := cl.LaunchArena(ctx, req)
	if err != nil || len(partial.Failures) != 1 || len(partial.Lanes) != 1 || partial.Failures[0].Index != 0 {
		t.Fatalf("partial launch: %v failures=%v lanes=%d", err, partial.Failures, len(partial.Lanes))
	}
	runGitCmd(repoDir, "worktree", "remove", busy)
	arenaResp, err := cl.LaunchArena(ctx, req)
	if err != nil {
		t.Fatalf("LaunchArena failed: %v", err)
	}
	if arenaResp.GroupID == "" || len(arenaResp.Lanes) != 2 {
		t.Fatalf("expected 2 arena lanes, got group=%q lanes=%d", arenaResp.GroupID, len(arenaResp.Lanes))
	}
	again, err := cl.LaunchArena(ctx, req)
	if err != nil || len(again.Lanes) != 2 || again.GroupID != partial.GroupID || again.Lanes[1].Workspace.ID != partial.Lanes[0].Workspace.ID || again.Lanes[1].Session.ID != partial.Lanes[0].Session.ID || again.Lanes[0].Session.ID != arenaResp.Lanes[0].Session.ID {
		t.Fatalf("replay changed lane identity: %v", err)
	}
	lane1 := arenaResp.Lanes[0].Workspace
	lane2 := arenaResp.Lanes[1].Workspace
	if lane1.Cwd == lane2.Cwd || lane1.Branch == lane2.Branch {
		t.Fatalf("expected isolated worktrees & branches, got lane1=(%s,%s) lane2=(%s,%s)", lane1.Cwd, lane1.Branch, lane2.Cwd, lane2.Branch)
	}
	if lane1.ArenaGroupID != arenaResp.GroupID || lane2.ArenaGroupID != arenaResp.GroupID {
		t.Fatalf("expected shared ArenaGroupID %q", arenaResp.GroupID)
	}

	// Commit a real winning change inside lane1 worktree, then adopt lane1 as winner!
	if err := os.WriteFile(filepath.Join(lane1.Cwd, "winner.txt"), []byte("adopted from arena lane 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.AdoptArenaWinner(ctx, lane1.ID, true); err == nil || !strings.Contains(err.Error(), "uncommitted changes") {
		t.Fatalf("adopting uncommitted work = %v, want it refused", err)
	}
	if list, err := cl.ListWorkspaces(ctx, false); err != nil || !slices.ContainsFunc(list, func(w protocol.Workspace) bool { return w.ID == lane2.ID }) {
		t.Fatalf("a refused adoption archived the other lane: %v", err)
	}
	runGitCmd(lane1.Cwd, "add", "winner.txt")
	runGitCmd(lane1.Cwd, "commit", "-m", "feat: winner implementation")

	adoptResp, err := cl.AdoptArenaWinner(ctx, lane1.ID, true)
	if err != nil {
		t.Fatalf("AdoptArenaWinner failed: %v", err)
	}
	if len(adoptResp.ArchivedIDs) != 1 || adoptResp.ArchivedIDs[0] != lane2.ID {
		t.Fatalf("expected loser lane2 archived, got %+v", adoptResp.ArchivedIDs)
	}
	mergedContent, err := os.ReadFile(filepath.Join(repoDir, "winner.txt"))
	if err != nil || !strings.Contains(string(mergedContent), "adopted from arena lane 1") {
		t.Fatalf("expected winning branch merged into base repo, err=%v content=%q", err, string(mergedContent))
	}
}
