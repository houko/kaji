//go:build !js

package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
)

// installFakeCodex puts a codex stand-in first on PATH, so the host lists Codex as ready without running the real CLI: it answers --version and fails every turn.
func installFakeCodex(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	script := "#!/bin/sh\nif [ \"$1\" = \"--version\" ]; then echo 'codex-cli 0.0.0'; exit 0; fi\nexit 1\n"
	if err := os.WriteFile(filepath.Join(dir, "codex"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// assertNewAgentDraft checks the composer is on a new-agent draft set to provider and mode.
func assertNewAgentDraft(t *testing.T, app *nsgotest.App, provider, mode string) {
	t.Helper()
	app.WaitFor("text:Start a conversation", 5*time.Second)
	app.WaitFor("id:composer-provider >> text:"+provider, 3*time.Second)
	app.WaitFor("id:composer-mode >> text:"+mode, 3*time.Second)
	if app.Exists("id:btn-archive-agent") {
		t.Fatal("the new-agent command left an agent selected")
	}
}

func TestKajiNewAgentUnify(t *testing.T) {
	// Keep the host's own provider settings and sessions out of the test.
	t.Setenv("HOME", t.TempDir())
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	installFakeCodex(t)
	app, _ := startTestApp(t, 1280, 820)

	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", 5*time.Second)
	app.WaitFor("text:Analysis for", 8*time.Second)

	// 1. A new agent in the workspace switches to Codex in Plan mode and sends once.
	app.Press("id:btn-new-agent")
	app.WaitFor("text:Start a conversation", 5*time.Second)
	app.Press("id:composer-provider")
	app.WaitFor("id:composer-provider-codex", 5*time.Second)
	app.Press("id:composer-provider-codex")
	app.WaitFor("id:composer-provider >> text:Codex", 3*time.Second)
	app.Press("id:composer-mode")
	app.Press("id:composer-mode-plan")
	app.WaitFor("id:composer-mode >> text:Plan", 3*time.Second)
	app.Type("id:agent-composer", "Summarize the demo files")
	app.Focus("id:composer")
	app.Key("enter")
	app.WaitFor("id:btn-archive-agent", 8*time.Second)

	// 2. The New Workspace dialog starts with the provider the last agent was created with.
	app.Key("mod+n")
	app.WaitFor("id:new-workspace-dialog", 3*time.Second)
	expireToasts(app)
	app.Settle()
	app.Screenshot("new-workspace/after-pref-default")
	app.WaitFor("id:new-ws-provider >> text:/Codex/", 3*time.Second)
	if app.Exists("id:new-ws-provider >> text:/Kaji Demo Agent/") {
		t.Fatal("the New Workspace dialog still defaults to the demo agent")
	}
	app.Key("escape")
	app.WaitForGone("id:new-workspace-dialog", 3*time.Second)

	// 3. The shortcut and the Agent menu open the same new-agent draft, with the create-agent preferences rather than the agent on screen's settings.
	app.Press("text:Inspect the demo")
	app.WaitFor("id:composer-provider >> text:Kaji Demo Agent", 5*time.Second)
	app.Key("mod+o")
	assertNewAgentDraft(t, app, "Codex", "Plan")

	app.Press("text:Inspect the demo")
	app.WaitFor("id:composer-provider >> text:Kaji Demo Agent", 5*time.Second)
	app.ChooseMenu("Agent", "New agent")
	assertNewAgentDraft(t, app, "Codex", "Plan")
}

func TestKajiNewWorkspaceRemembersWorktreePerProject(t *testing.T) {
	app, _ := startTestApp(t, 1200, 800)
	repo := t.TempDir()
	runGitT(t, repo, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("# demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGitT(t, repo, "add", "-A")
	runGitT(t, repo, "commit", "-m", "initial")
	other := t.TempDir()

	app.WaitFor("id:welcome-open-project", 3*time.Second)
	app.Press("id:welcome-open-project")
	app.WaitFor("id:new-workspace-dialog", 3*time.Second)
	app.Type("id:new-ws-path", repo)
	app.Settle()
	if app.Exists("id:new-ws-branch") {
		t.Fatal("a project never used starts with a worktree")
	}
	app.Press("id:new-ws-worktree-switch")
	app.WaitFor("id:new-ws-branch", 3*time.Second)
	app.Press("id:new-ws-submit")
	app.WaitForGone("id:new-workspace-dialog", 15*time.Second)
	app.WaitFor("id:workspace-surface", 5*time.Second)

	// The same project opens with its worktree switch on again; another folder starts without one.
	app.Key("mod+n")
	app.WaitFor("id:new-workspace-dialog", 3*time.Second)
	app.Type("id:new-ws-path", repo)
	app.WaitFor("id:new-ws-branch", 3*time.Second)
	app.Clear("id:new-ws-path")
	app.Type("id:new-ws-path", other)
	app.WaitForGone("id:new-ws-branch", 3*time.Second)
}
