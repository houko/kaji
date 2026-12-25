//go:build !js

package server_test

import (
	"context"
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

	ag, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{Cwd: repoDir, Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}
	row, err := cl.AppendPluginTimeline(ctx, protocol.SessionTimelineAppendRequest{SessionID: ag.ID, PluginID: "placement", Title: "Placed", Text: "Worktree placed"})
	if err != nil || row.Item.Type != protocol.TimelinePlugin || row.Item.PluginID != "placement" {
		t.Fatalf("timeline append: %+v %v", row, err)
	}
	if _, err := cl.AppendPluginTimeline(ctx, protocol.SessionTimelineAppendRequest{SessionID: ag.ID, PluginID: "not-installed", Title: "x"}); err == nil {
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

// TestWorktreeManagerPluginGetsOriginsBase covers a plugin that creates the worktrees itself: it is asked to start from what origin has, while the base branch keeps its name for the user and for the hooks after it.
func TestWorktreeManagerPluginGetsOriginsBase(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	repo, _, latest := staleRepo(t)
	pluginDir := t.TempDir()
	manager := `#!/bin/sh
field() { printf '%s\n' "$line" | sed "s/.*\"$1\":\"\([^\"]*\)\".*/\1/"; }
while IFS= read -r line; do
	case "$line" in
	*'"type":"initialize"'*) echo '{"type":"ready","worktreeManager":{"hasRemove":false}}' ;;
	*'"type":"worktree.create"'*)
		git -C "$(field repoRoot)" worktree add -q -b "$(field branch)" "$(field path)" "$(field baseRef)" >&2 && echo "created by the manager" >&2
		echo "{\"type\":\"result\",\"requestId\":\"$(field requestId)\",\"output\":{\"path\":\"$(field path)\"}}" ;;
	esac
done
`
	if err := os.WriteFile(filepath.Join(pluginDir, "manager.sh"), []byte(manager), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pluginDir, "kaji-plugin.yaml"), []byte("id: manager\nname: Manager\nversion: 1.0.0\nserver:\n  command: [\"./manager.sh\"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := cl.SetPluginsEnabled(ctx, true); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.InstallPluginSource(ctx, protocol.PluginSourceInstallRequest{Source: pluginDir}); err != nil {
		t.Fatalf("install: %v", err)
	}
	waitFor(t, "worktree manager plugin", func() bool {
		list, err := cl.ListPlugins(ctx)
		return err == nil && slices.ContainsFunc(list, func(p protocol.PluginManifest) bool {
			return p.ID == "manager" && p.Status == protocol.PluginStatusRunning
		})
	})

	proj, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: repo})
	if err != nil {
		t.Fatal(err)
	}
	created, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{ProjectID: proj.ID, CreateWorktree: true, BranchName: "feat/managed"})
	if err != nil {
		t.Fatal(err)
	}
	if got := revParse(t, created.Workspace.Cwd, "HEAD"); got != latest || created.Workspace.BaseBranch != "main" {
		t.Fatalf("managed worktree head = %s on base %q, want origin's %s on main", got, created.Workspace.BaseBranch, latest)
	}
	logs, err := cl.PluginLogs(ctx, "manager", 0)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(logs, func(l protocol.PluginLogEntry) bool { return l.Text == "created by the manager" }) {
		t.Fatalf("the plugin did not create the worktree: %+v", logs)
	}
}
