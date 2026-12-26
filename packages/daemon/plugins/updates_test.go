//go:build unix && !js

package plugins

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// pluginRepo is a git repository that holds one plugin; release commits a version of it and returns the commit.
func pluginRepo(t *testing.T) (repo string, release func(version string) string) {
	t.Helper()
	repo = t.TempDir()
	gitRun(t, repo, "init", "-q", "-b", "main")
	release = func(version string) string {
		t.Helper()
		manifest := "id: review\nname: Review\nversion: " + version + "\nserver:\n  command: [\"sh\", \"-c\", \"exit 0\"]\n"
		if err := os.WriteFile(filepath.Join(repo, "kaji-plugin.yaml"), []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}
		gitRun(t, repo, "add", "-A")
		gitRun(t, repo, "commit", "-q", "-m", "v"+version)
		return gitRun(t, repo, "rev-parse", "HEAD")
	}
	return repo, release
}

func update(t *testing.T, mgr *Manager, req protocol.PluginUpdatePreviewRequest) protocol.PluginManifest {
	t.Helper()
	previews, err := mgr.PreviewUpdates(t.Context(), req)
	if err != nil || len(previews) != 1 || previews[0].Proposal == nil {
		t.Fatalf("preview = %+v, err=%v, want an available update", previews, err)
	}
	res := mgr.ApplyUpdates(t.Context(), []protocol.PluginUpdateProposal{*previews[0].Proposal})
	if res[0].Outcome != "updated" || res[0].Plugin == nil {
		t.Fatalf("update = %+v", res[0])
	}
	return *res[0].Plugin
}

func TestUpdateToAnAnnotatedTag(t *testing.T) {
	mgr, _ := newTestManager(t)
	repo, release := pluginRepo(t)
	release("1.0.0")
	if _, err := mgr.installGitForTest(repo, ""); err != nil {
		t.Fatal(err)
	}
	commit := release("1.1.0")
	gitRun(t, repo, "tag", "-a", "v1.1.0", "-m", "Release 1.1.0")

	req := protocol.PluginUpdatePreviewRequest{PluginID: "review", Ref: "v1.1.0"}
	if p := update(t, mgr, req); p.Version != "1.1.0" || p.Installation.Revision != commit {
		t.Fatalf("updated to %s at %s, want 1.1.0 at %s", p.Version, p.Installation.Revision, commit)
	}
	if previews, err := mgr.PreviewUpdates(t.Context(), req); err != nil || previews[0].Outcome != "up_to_date" {
		t.Fatalf("preview of the installed tag = %+v, err=%v", previews, err)
	}
}

func TestUpdatingADisabledPluginDoesNotStartIt(t *testing.T) {
	mgr, _ := newTestManager(t)
	repo, release := pluginRepo(t)
	release("1.0.0")
	if _, err := mgr.installGitForTest(repo, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.SetEnabled("review", false); err != nil {
		t.Fatal(err)
	}
	mgr.SetGlobalEnabled(true)
	release("1.1.0")
	if p := update(t, mgr, protocol.PluginUpdatePreviewRequest{PluginID: "review"}); p.Enabled || p.Version != "1.1.0" {
		t.Fatalf("updated plugin = %s, enabled=%v", p.Version, p.Enabled)
	}
	logs, err := mgr.Logs("review", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range logs {
		if strings.HasPrefix(l.Text, "loading: ") {
			t.Fatalf("the update ran the disabled plugin: %q", l.Text)
		}
	}
}

func TestPluginListIsCurrentAfterAChangeDuringARead(t *testing.T) {
	mgr, _ := newTestManager(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "kaji-plugin.yaml"), []byte("id: toggle\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.InstallFromDirectory(dir); err != nil {
		t.Fatal(err)
	}
	for i := range 2000 {
		enabled := i%2 == 1
		var wg sync.WaitGroup
		for range 4 {
			wg.Go(func() {
				mgr.invalidatePluginCache()
				if _, _, err := mgr.listPluginsCached(); err != nil {
					t.Error(err)
				}
			})
		}
		if _, err := mgr.SetEnabled("toggle", enabled); err != nil {
			t.Fatal(err)
		}
		wg.Wait()
		if p, ok := mgr.get("toggle"); !ok || p.Enabled != enabled {
			t.Fatalf("round %d: the plugin is listed as enabled=%v after it was set to %v", i, p.Enabled, enabled)
		}
	}
}

func TestRunToolStopsWithWhatItStarted(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	// The background child keeps the output pipe open after the shell is gone.
	_, err := runTool(ctx, t.TempDir(), "sh", "-c", "sleep 30 & wait")
	if took := time.Since(start); err == nil || took > 20*time.Second {
		t.Fatalf("returned after %s with %v", took, err)
	}
}

func TestExitOfAPluginServerIsSeenWhileItsChildRuns(t *testing.T) {
	mgr, _ := newTestManager(t)
	mgr.SetGlobalEnabled(true)
	dir := t.TempDir()
	for name, body := range map[string]string{
		"kaji-plugin.yaml": "id: lingering\nname: Lingering\nversion: 1.0.0\nserver:\n  command: [\"sh\", \"server.sh\"]\n",
		"server.sh":        "read -r init\necho '{\"type\":\"ready\"}'\nread -r go\nsleep 30 &\nexit 3\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := mgr.InstallFromDirectory(dir); err != nil {
		t.Fatal(err)
	}
	proc := mgr.process("lingering")
	if proc == nil {
		t.Fatal("the plugin server is not running")
	}
	t.Cleanup(func() { killProcessGroup(proc.cmd) })
	if err := proc.send(map[string]any{"type": "settings.changed"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-proc.done:
	case <-time.After(20 * time.Second):
		t.Fatal("the plugin still counts as running after its server exited")
	}
	if status, reason := proc.currentStatus(); status != protocol.PluginStatusFailed || !strings.Contains(reason, "exit status 3") {
		t.Fatalf("status = %q, %q", status, reason)
	}
}
