//go:build !js

package server_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestDaemonPhaseADFullBackendSuite(t *testing.T) {
	home := t.TempDir()
	wsDir := t.TempDir()

	// Seed a workspace skill so DiscoverSkills finds it.
	skillDir := filepath.Join(wsDir, ".agents", "skills", "custom-audit")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, "SKILL.md"), []byte("---\nname: custom-audit\ndescription: Custom workspace audit skill\n---\nRun security checks.\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Seed a git repo with .worktreeinclude + gitignored .env to test worktree-include hook.
	repoDir := filepath.Join(t.TempDir(), "demo-repo")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	runGitCmd := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = repoDir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@kaji.local",
			"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@kaji.local",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %s (%v)", args, string(out), err)
		}
	}
	runGitCmd("init", "-b", "main")
	_ = os.WriteFile(filepath.Join(repoDir, ".gitignore"), []byte(".env\n"), 0o644)
	_ = os.WriteFile(filepath.Join(repoDir, ".worktreeinclude"), []byte(".env\n"), 0o644)
	_ = os.WriteFile(filepath.Join(repoDir, ".env"), []byte("SECRET_KEY=ok\n"), 0o644)
	_ = os.WriteFile(filepath.Join(repoDir, "README.md"), []byte("# Demo\n"), 0o644)
	runGitCmd("add", ".gitignore", ".worktreeinclude", "README.md")
	runGitCmd("commit", "-m", "initial")

	d, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("start daemon: %v", err)
	}
	defer d.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatalf("connect: %v", err)
	}
	defer cl.Close()

	// 1. Providers: confirm no copilot/trae/kiro and confirm opencode/cursor/kimi/pi/omp exist.
	provs, err := cl.ListProviders(ctx)
	if err != nil {
		t.Fatalf("list providers: %v", err)
	}
	provMap := make(map[string]bool)
	for _, p := range provs {
		provMap[p.Provider] = true
	}
	for _, forbidden := range []string{"copilot", "trae", "kiro"} {
		if provMap[forbidden] {
			t.Fatalf("forbidden provider %q should not be registered", forbidden)
		}
	}
	for _, expected := range []string{"claude", "codex", "opencode", "cursor", "kimi", "pi", "omp", "gemini", "kaji", "everyapi-claude", "everyapi-codex", "everyapi-antigravity", "demo"} {
		if !provMap[expected] {
			t.Fatalf("expected provider %q to be registered", expected)
		}
	}

	// 2. Builtin plugins seeded (18) + enabling antigravity-provider dynamically registers antigravity provider + plugin settings!
	plugs, err := cl.ListPlugins(ctx)
	if err != nil || len(plugs) < 18 {
		t.Fatalf("expected >=18 seeded plugins, got %d (err=%v)", len(plugs), err)
	}
	if _, err := cl.TogglePlugin(ctx, "antigravity-provider", true); err != nil {
		t.Fatalf("toggle antigravity-provider: %v", err)
	}
	provsAfter, _ := cl.ListProviders(ctx)
	hasAgy := false
	for _, p := range provsAfter {
		if p.Provider == "antigravity" {
			hasAgy = true
		}
	}
	if !hasAgy {
		t.Fatal("enabling antigravity-provider did not register antigravity provider")
	}
	if err := cl.SavePluginSettings(ctx, "cloudflared-tunnel", map[string]any{"binaryPath": "/usr/local/bin/cloudflared"}); err != nil {
		t.Fatalf("save plugin settings: %v", err)
	}
	gotSettings, err := cl.GetPluginSettings(ctx, "cloudflared-tunnel")
	if err != nil || gotSettings["binaryPath"] != "/usr/local/bin/cloudflared" {
		t.Fatalf("plugin settings round-trip failed: %v %v", gotSettings, err)
	}

	// 3. Profiles CRUD + Skills discovery
	profiles, err := cl.ListProfiles(ctx)
	if err != nil || len(profiles) < 4 {
		t.Fatalf("expected builtin profiles, got %d (err=%v)", len(profiles), err)
	}
	savedProf, err := cl.SaveProfile(ctx, protocol.SessionProfile{
		Name:         "Go Refactorer",
		Provider:     "demo",
		Mode:         "default",
		SystemPrompt: "Keep interfaces small.",
	})
	if err != nil || savedProf.ID == "" {
		t.Fatalf("save profile: %v", err)
	}
	if err := cl.DeleteProfile(ctx, savedProf.ID); err != nil {
		t.Fatalf("delete profile: %v", err)
	}
	skills, err := cl.ListSkills(ctx, wsDir)
	if err != nil {
		t.Fatalf("list skills: %v", err)
	}
	foundSkill := false
	for _, sk := range skills {
		if sk.Name == "custom-audit" && sk.Source == "workspace" {
			foundSkill = true
		}
	}
	if !foundSkill {
		t.Fatalf("expected workspace custom-audit skill, got %+v", skills)
	}

	// 4. Worktree + .worktreeinclude hook
	wtResp, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
		Cwd:            repoDir,
		Title:          "Feature WT",
		CreateWorktree: true,
		BranchName:     "feat/wt-include",
		InitialSession: &protocol.SessionConfig{Provider: "demo"},
		InitialPrompt:  "Inspect architecture token_search_needle_987",
	})
	if err != nil {
		t.Fatalf("create worktree workspace: %v", err)
	}
	envBytes, err := os.ReadFile(filepath.Join(wtResp.Workspace.Cwd, ".env"))
	if err != nil || !strings.Contains(string(envBytes), "SECRET_KEY=ok") {
		t.Fatalf(".worktreeinclude did not copy .env into worktree: %v %q", err, string(envBytes))
	}
	wts, err := cl.ListWorktrees(ctx, repoDir)
	if err != nil || len(wts) < 2 {
		t.Fatalf("expected >=2 worktrees, got %d (err=%v)", len(wts), err)
	}

	// Wait for initial session turn and test Full-Text Chat Search
	if wtResp.Session == nil {
		t.Fatal("expected initial session")
	}
	if _, err := cl.WaitForFinish(ctx, wtResp.Session.ID, 5000); err != nil {
		t.Fatalf("wait session: %v", err)
	}
	searchRes, err := cl.SearchChats(ctx, protocol.SearchSessionsRequest{Query: "token_search_needle_987"})
	if err != nil || len(searchRes.Matches) == 0 {
		t.Fatalf("expected search match, got %+v (err=%v)", searchRes, err)
	}

	// 5. YAML Workflow Engine (shell + condition + parallel + session)
	yamlWF := `
id: wf-verify
name: Verify Build Pipeline
variables:
  greeting: hello_kaji
steps:
  - id: check
    name: Shell Check
    kind: shell
    command: echo "{{greeting}}"
  - id: branch
    name: Conditional Branch
    kind: condition
    condition: "{{steps.check.exitCode}} == 0"
    then:
      - id: ok_step
        name: Echo OK
        kind: shell
        command: echo "passed:{{steps.check.output}}"
`
	wf, err := cl.SaveWorkflow(ctx, protocol.WorkflowSpec{YAMLSource: yamlWF, Cwd: wsDir})
	if err != nil {
		t.Fatalf("save workflow: %v", err)
	}
	run, err := cl.RunWorkflow(ctx, wf.ID, wsDir, nil)
	if err != nil {
		t.Fatalf("run workflow: %v", err)
	}
	// Poll until workflow finishes
	deadline := time.Now().Add(8 * time.Second)
	var finalRun protocol.WorkflowRun
	for time.Now().Before(deadline) {
		runs, _ := cl.ListWorkflowRuns(ctx, wf.ID, 5)
		for _, r := range runs {
			if r.ID == run.ID {
				finalRun = r
			}
		}
		if finalRun.Status == "completed" || finalRun.Status == "failed" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if finalRun.Status != "completed" {
		t.Fatalf("expected completed workflow run, got %+v", finalRun)
	}
	if len(finalRun.Steps) < 2 || !strings.Contains(finalRun.Steps[1].Output, "passed:hello_kaji") {
		t.Fatalf("unexpected workflow step outputs: %+v", finalRun.Steps)
	}

	// 6. Usage Dashboard Snapshot
	usageSnaps, err := cl.UsageSnapshot(ctx, true)
	if err != nil || len(usageSnaps) == 0 {
		t.Fatalf("usage snapshot failed: %v", err)
	}

	// 7. Tunnels Status
	tunnels, err := cl.TunnelStatus(ctx)
	if err != nil || len(tunnels) != 2 {
		t.Fatalf("expected 2 tunnel providers, got %+v (err=%v)", tunnels, err)
	}

	// 8. Hub Connected Hosts + Probe + Directory Sync
	addedHost, err := cl.AddHubHost(ctx, protocol.ConnectedHost{Name: "Self Daemon", URL: d.WSURL()})
	if err != nil {
		t.Fatalf("add hub host: %v", err)
	}
	probed, err := cl.ProbeHubHosts(ctx)
	if err != nil || len(probed) == 0 || probed[0].Status != "online" {
		t.Fatalf("expected probed self host online, got %+v (err=%v)", probed, err)
	}
	_ = cl.RemoveHubHost(ctx, addedHost.ID)

	syncSrc := t.TempDir()
	syncDst := t.TempDir()
	_ = os.WriteFile(filepath.Join(syncSrc, "hello.txt"), []byte("sync-payload"), 0o644)
	syncRes, err := cl.SyncDirectory(ctx, protocol.DirectorySyncRequest{SourceDir: syncSrc, TargetDir: syncDst})
	if err != nil || len(syncRes.Copied) != 1 {
		t.Fatalf("directory sync failed: %+v (err=%v)", syncRes, err)
	}
	if b, err := os.ReadFile(filepath.Join(syncDst, "hello.txt")); err != nil || string(b) != "sync-payload" {
		t.Fatalf("synced file mismatch: %v %q", err, string(b))
	}

	// 9. Push Devices + Speech Status
	if _, err := cl.RegisterPushDevice(ctx, protocol.PushDevice{Token: "dev-tok-1", Platform: "macos", DeviceName: "MacBook"}); err != nil {
		t.Fatalf("register push: %v", err)
	}
	devs, err := cl.ListPushDevices(ctx)
	if err != nil || len(devs) != 1 {
		t.Fatalf("expected 1 push device, got %+v (err=%v)", devs, err)
	}
	_ = cl.UnregisterPushDevice(ctx, "dev-tok-1")

	speechSt, err := cl.SpeechStatus(ctx)
	if err != nil || speechSt.STTProvider == "" {
		t.Fatalf("speech status failed: %+v (err=%v)", speechSt, err)
	}
}

func TestCrossHostRemoteDirectorySyncPushAndPull(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	// Start two independent daemons (Daemon A = local, Daemon B = remote host).
	daemonA, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("start daemon A: %v", err)
	}
	defer daemonA.Close()

	daemonB, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("start daemon B: %v", err)
	}
	defer daemonB.Close()

	clA := client.New(client.Options{
		URL:        daemonA.WSURL(),
		ClientType: protocol.ClientCLI,
	}, client.EventHandlers{})
	if err := clA.Connect(ctx); err != nil {
		t.Fatalf("dial daemon A: %v", err)
	}
	defer clA.Close()

	remoteHost, err := clA.AddHubHost(ctx, protocol.ConnectedHost{
		Name: "Build Box B",
		URL:  daemonB.WSURL(),
	})
	if err != nil {
		t.Fatalf("register remote host: %v", err)
	}

	dirA := t.TempDir()
	dirB := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dirA, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirA, "sub", "app.go"), []byte("package main\n// v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirB, "stale.txt"), []byte("remove-me"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Push A -> B with DeleteExtra.
	pushRes, err := clA.SyncDirectory(ctx, protocol.DirectorySyncRequest{
		SourceDir:    dirA,
		TargetDir:    dirB,
		TargetHostID: remoteHost.ID,
		Direction:    "push",
		DeleteExtra:  true,
	})
	if err != nil {
		t.Fatalf("remote push failed: %v", err)
	}
	if !pushRes.Remote || pushRes.HostName != "Build Box B" || len(pushRes.Copied) != 1 || len(pushRes.Deleted) != 1 {
		t.Fatalf("unexpected remote push result: %+v", pushRes)
	}
	gotB, err := os.ReadFile(filepath.Join(dirB, "sub", "app.go"))
	if err != nil || string(gotB) != "package main\n// v1\n" {
		t.Fatalf("remote pushed file mismatch: %q err=%v", string(gotB), err)
	}
	if _, err := os.Stat(filepath.Join(dirB, "stale.txt")); !os.IsNotExist(err) {
		t.Fatalf("expected stale.txt deleted on remote host")
	}

	// 2. Second push with identical content should skip via SHA-256 match.
	pushRes2, err := clA.SyncDirectory(ctx, protocol.DirectorySyncRequest{
		SourceDir:    dirA,
		TargetDir:    dirB,
		TargetHostID: remoteHost.ID,
		Direction:    "push",
	})
	if err != nil || pushRes2.Skipped != 1 || len(pushRes2.Copied) != 0 || len(pushRes2.Updated) != 0 {
		t.Fatalf("expected SHA-256 skip on second push, got %+v err=%v", pushRes2, err)
	}

	// 3. Edit on remote B and Pull B -> A.
	if err := os.WriteFile(filepath.Join(dirB, "sub", "app.go"), []byte("package main\n// v2 from remote\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dirB, "remote_only.md"), []byte("# Remote"), 0o644); err != nil {
		t.Fatal(err)
	}
	pullRes, err := clA.SyncDirectory(ctx, protocol.DirectorySyncRequest{
		SourceDir:    dirA,
		TargetDir:    dirB,
		TargetHostID: remoteHost.ID,
		Direction:    "pull",
	})
	if err != nil {
		t.Fatalf("remote pull failed: %v", err)
	}
	if len(pullRes.Updated) != 1 || len(pullRes.Copied) != 1 {
		t.Fatalf("unexpected remote pull result: %+v", pullRes)
	}
	gotA, _ := os.ReadFile(filepath.Join(dirA, "sub", "app.go"))
	if string(gotA) != "package main\n// v2 from remote\n" {
		t.Fatalf("pulled file mismatch: %q", string(gotA))
	}
}
