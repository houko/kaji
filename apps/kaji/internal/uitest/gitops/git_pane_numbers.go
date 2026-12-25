//go:build !js

package gitops

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
)

// GitPaneTrueNumbers covers a branch that is behind its remote though nothing has fetched since: opening the PR pane finds the teammate's commit, the Pull button says how many there are, and pulling runs as Ship does, on the button, and leaves nothing to pull. The graph shows a local branch with a slash in its name next to the remote's.
func GitPaneTrueNumbers(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)

	cwd := fixture.DemoWorkspaceCwd(t, d)
	tmp := t.TempDir()
	origin, other := filepath.Join(tmp, "origin.git"), filepath.Join(tmp, "other")
	fixture.RunGitT(t, cwd, "init", "--bare", "-b", "main", origin)
	fixture.RunGitT(t, cwd, "remote", "add", "origin", origin)
	fixture.RunGitT(t, cwd, "push", "-q", "-u", "origin", "main")
	fixture.RunGitT(t, cwd, "branch", "feat/greeting")
	fixture.RunGitT(t, tmp, "clone", "-q", origin, other)
	fixture.RunGitT(t, other, "config", "user.name", "Teammate")
	fixture.RunGitT(t, other, "config", "user.email", "teammate@example.com")
	if err := os.WriteFile(filepath.Join(other, "greet.go"), []byte("package main\n\nfunc hello() string { return \"hello\" }\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fixture.RunGitT(t, other, "add", "-A")
	fixture.RunGitT(t, other, "commit", "-q", "-m", "feat: add a greeting")
	fixture.RunGitT(t, other, "push", "-q", "origin", "main")

	fixture.ShowDocument(app, "git")
	app.WaitFor("id:pane-git", 3*time.Second)
	app.WaitFor("id:pane-git >> text:feat/greeting", 30*time.Second)
	app.WaitFor("id:git-pull >> text:Pull 1", 30*time.Second)
	app.Settle()
	app.Screenshot("git-numbers/behind")

	app.Press("id:git-pull")
	app.WaitUntil(10*time.Second, func() bool { return !app.Exists("id:git-pull >> text:Pull 1") })
	if local, remote := fixture.ShipGitOutput(t, cwd, "rev-parse", "HEAD"), fixture.ShipGitOutput(t, other, "rev-parse", "HEAD"); local != remote {
		t.Fatalf("HEAD is %s after the pull, want the teammate's %s", local, remote)
	}
	app.WaitFor("id:pane-git >> text:feat: add a greeting", 5*time.Second)
	app.Settle()
	app.Screenshot("git-numbers/pulled")
}
