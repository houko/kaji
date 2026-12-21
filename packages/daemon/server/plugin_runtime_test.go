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

func TestDaemonPluginRuntimeRPCs(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	home := t.TempDir()
	repoDir := filepath.Join(t.TempDir(), "demo-repo")
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = repoDir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Demo", "GIT_AUTHOR_EMAIL=demo@example.test", "GIT_COMMITTER_NAME=Demo", "GIT_COMMITTER_EMAIL=demo@example.test")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s (%v)", args, out, err)
		}
	}
	git("init", "-q", "-b", "main")
	_ = os.WriteFile(filepath.Join(repoDir, "README.md"), []byte("# Demo\n"), 0o644)
	git("add", "README.md")
	git("commit", "-q", "-m", "initial")

	// A script-only plugin: worktree.create.before moves the worktree, worktree.create.after writes a file into it.
	pluginDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(pluginDir, "hooks"), 0o755); err != nil {
		t.Fatal(err)
	}
	chosen := filepath.Join(t.TempDir(), "placed", "demo-feature")
	before := "#!/bin/sh\ncat >/dev/null\nprintf '{\"kind\":\"branch-off\",\"branch\":\"feat/placed\",\"baseRef\":\"main\",\"path\":\"%s\"}' '" + chosen + "'\n"
	after := "#!/bin/sh\ncat >/dev/null\necho placed > \"$KAJI_CWD/.after-hook\"\n"
	for name, body := range map[string]string{"worktree.create.before.sh": before, "worktree.create.after.sh": after} {
		if err := os.WriteFile(filepath.Join(pluginDir, "hooks", name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(pluginDir, "kaji-plugin.yaml"), []byte("id: placement\nname: Placement\nversion: 1.0.0\nthemes:\n  - id: dusk\n    name: Dusk\n    dark:\n      background: \"#101820\"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	d, err := server.Start(server.Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("start daemon: %v", err)
	}
	defer d.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	p, err := cl.InstallPluginSource(ctx, protocol.PluginSourceInstallRequest{Source: pluginDir})
	if err != nil {
		t.Fatalf("install: %v", err)
	}
	if p.ID != "placement" || p.Status != protocol.PluginStatusDisabled || len(p.Themes) != 1 || p.Themes[0].Dark["background"] != "#101820" {
		t.Fatalf("unexpected installed plugin: %+v", p)
	}

	// While plugins are globally off, worktree hooks do not run.
	plain, err := cl.CreateWorktree(ctx, repoDir, "feat/plain", "main", "")
	if err != nil {
		t.Fatalf("create worktree: %v", err)
	}
	if plain == chosen {
		t.Fatal("hook ran while plugins were globally disabled")
	}

	if err := cl.SetPluginsEnabled(ctx, true); err != nil {
		t.Fatalf("global on: %v", err)
	}
	cfg, err := cl.GetDaemonConfig(ctx)
	if err != nil || !cfg.PluginsEnabled {
		t.Fatalf("pluginsEnabled not persisted: %+v %v", cfg.PluginsEnabled, err)
	}
	wt, err := cl.CreateWorktree(ctx, repoDir, "feat/requested", "main", "")
	if err != nil {
		t.Fatalf("create worktree with hooks: %v", err)
	}
	if wt != chosen {
		t.Fatalf("worktree.create.before path not applied: got %q want %q", wt, chosen)
	}
	if b, err := os.ReadFile(filepath.Join(chosen, ".after-hook")); err != nil || strings.TrimSpace(string(b)) != "placed" {
		t.Fatalf("worktree.create.after did not run: %q %v", b, err)
	}

	logs, err := cl.PluginLogs(ctx, "placement", 0)
	if err != nil || len(logs) == 0 || !strings.Contains(logs[0].Text, "installed (directory)") {
		t.Fatalf("unexpected logs: %+v %v", logs, err)
	}
	if _, err := cl.SubscribePluginRPC(ctx, "placement", "ticks", nil); err == nil || !strings.Contains(err.Error(), "not running") {
		t.Fatalf("expected subscribe to fail without a server process, got %v", err)
	}
	previews, err := cl.PreviewPluginUpdates(ctx, protocol.PluginUpdatePreviewRequest{PluginID: "placement"})
	if err != nil || len(previews) != 1 || previews[0].Outcome != "unsupported" {
		t.Fatalf("directory sources cannot update: %+v %v", previews, err)
	}

	ag, err := cl.CreateAgent(ctx, protocol.CreateAgentRequest{Cwd: repoDir, Config: protocol.AgentConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	row, err := cl.AppendPluginTimeline(ctx, protocol.AgentTimelineAppendRequest{AgentID: ag.ID, PluginID: "placement", Title: "Placed", Text: "Worktree placed"})
	if err != nil || row.Item.Type != protocol.TimelinePlugin || row.Item.PluginID != "placement" {
		t.Fatalf("timeline append: %+v %v", row, err)
	}
	if _, err := cl.AppendPluginTimeline(ctx, protocol.AgentTimelineAppendRequest{AgentID: ag.ID, PluginID: "not-installed", Title: "x"}); err == nil {
		t.Fatal("expected an unknown plugin to be rejected")
	}

	if _, err := cl.ReloadPlugin(ctx, "placement"); err != nil {
		t.Fatalf("reload: %v", err)
	}
	if err := cl.RemovePlugin(ctx, "placement"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(pluginDir); err != nil {
		t.Fatalf("removing a directory source must keep the directory: %v", err)
	}
}
