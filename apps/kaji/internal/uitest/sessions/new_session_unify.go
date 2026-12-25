//go:build !js

package sessions

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
)

// assertNewSessionDraft checks the composer is on a new-session draft set to provider and mode.
func assertNewSessionDraft(t *testing.T, app *nsgotest.App, provider, mode string) {
	t.Helper()
	app.WaitFor("text:Start a conversation", 5*time.Second)
	app.WaitFor("id:composer-config-face >> text:/"+provider+"/", 3*time.Second)
	app.WaitFor("id:composer-config-face >> text:/"+mode+"/", 3*time.Second)
	if app.Exists("id:chat-more") {
		t.Fatal("the new-session command left a session selected")
	}
}

func NewSessionUnify(t *testing.T) {
	// Keep the host's own provider settings and sessions out of the test.
	t.Setenv("HOME", t.TempDir())
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	fixture.InstallFakeCodex(t)
	// Headless, the app sets its application menu only on a desktop OS, so the Session menu can be chosen.
	app := fixture.StartShellTestApp(t, state.BootOptions{SkipFirstRun: true}, nsgotest.Environment(core.Environment{OS: core.OSMacOS}))

	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 8*time.Second)

	// 1. A new session in the workspace switches to Codex in Plan mode and sends once.
	fixture.NewSessionDraft(app)
	app.WaitFor("text:Start a conversation", 5*time.Second)
	app.Press("id:composer-config")
	app.WaitFor("id:composer-provider-codex", 5*time.Second)
	app.Press("id:composer-provider-codex")
	app.WaitFor("id:composer-config-face >> text:/Codex/", 3*time.Second)
	app.Press("id:composer-config")
	app.Press("id:composer-mode")
	app.Press("id:composer-mode-plan")
	app.WaitFor("id:composer-config-face >> text:/Plan/", 3*time.Second)
	app.Type("id:session-composer", "Summarize the demo files")
	app.Focus("id:session-composer-input")
	app.Key("enter")
	app.WaitFor("id:chat-more", 8*time.Second)

	// 2. The New Workspace dialog starts with the provider the last session was created with. Home's project menu opens it, and mod+1 goes back to the workspace, which the next step goes on in.
	fixture.OpenNewWorkspaceDialog(app)
	fixture.ExpireToasts(app)
	app.Settle()
	app.Screenshot("new-workspace/after-pref-default")
	app.WaitFor("id:new-ws-provider >> text:/Codex/", 3*time.Second)
	if app.Exists("id:new-ws-provider >> text:/Kaji Demo Agent/") {
		t.Fatal("the New Workspace dialog still defaults to the demo agent")
	}
	app.Key("escape")
	app.WaitForGone("id:new-workspace-dialog", 3*time.Second)
	// The scripted codex exits at once, which moves the workspace to Failed when the daemon says so: wait for it, or mod+1 can land on the list mid-move.
	app.WaitFor("id:sidebar-section-inbox:failed", 5*time.Second)
	app.Key("mod+1")
	app.WaitFor("id:workspace-surface", 5*time.Second)

	// 3. The shortcut and the Session menu open the same new-session draft, with the create-session preferences rather than the session on screen's settings.
	app.Press("text:Inspect the demo")
	app.WaitFor("id:composer-config-face >> text:/Kaji Demo Agent/", 5*time.Second)
	app.Key("mod+o")
	assertNewSessionDraft(t, app, "Codex", "Plan")

	app.Press("text:Inspect the demo")
	app.WaitFor("id:composer-config-face >> text:/Kaji Demo Agent/", 5*time.Second)
	app.ChooseMenu("Session", "New session")
	assertNewSessionDraft(t, app, "Codex", "Plan")
}

func NewWorkspaceRemembersWorktreePerProject(t *testing.T) {
	app, _ := fixture.StartTestApp(t, 1200, 800)
	repo := t.TempDir()
	fixture.RunGitT(t, repo, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("# demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fixture.RunGitT(t, repo, "add", "-A")
	fixture.RunGitT(t, repo, "commit", "-m", "initial")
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
	fixture.OpenOtherLocation(app)
	app.Type("id:new-ws-path", repo)
	app.WaitFor("id:new-ws-branch", 3*time.Second)
	app.Clear("id:new-ws-path")
	app.Type("id:new-ws-path", other)
	app.WaitForGone("id:new-ws-branch", 3*time.Second)
}
