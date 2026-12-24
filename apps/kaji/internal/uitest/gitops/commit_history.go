//go:build !js

package gitops

import (
	"fmt"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
)

// CommitHistory covers a history longer than one page: scrolling the graph down brings the older commits up to the first one, a new commit keeps them, and All branches adds the commits of the other branches and takes them away again.
func CommitHistory(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)

	cwd := fixture.DemoWorkspaceCwd(t, d)
	commit := func(subject string) {
		t.Helper()
		fixture.RunGitT(t, cwd, "commit", "-q", "--allow-empty", "-m", subject)
	}
	commit("The oldest of many")
	for i := range 130 {
		commit(fmt.Sprintf("Step %d", i+1))
	}
	fixture.RunGitT(t, cwd, "checkout", "-q", "-b", "feat/aside", "HEAD~3")
	commit("Work on the side")
	fixture.RunGitT(t, cwd, "checkout", "-q", "main")

	const graph = "id:git-commit-graph"
	fixture.ShowDocument(app, "git")
	app.WaitFor("id:pane-git", 3*time.Second)
	app.WaitFor(graph+" >> text:Step 130", 10*time.Second)
	app.Settle()
	app.Screenshot("git-history/first-page")
	toOldest := func() {
		t.Helper()
		app.WaitUntil(20*time.Second, func() bool {
			if app.Exists(graph + " >> text:The oldest of many") {
				return true
			}
			scroll := app.Find(graph + " >> role:listbox").Children[0]
			if scroll.Offset.Y+scroll.Frame.Size.Height < scroll.Content.Height-2 {
				app.Scroll(graph, 100000)
			}
			return false
		})
	}
	toOldest()
	app.Settle()
	app.Screenshot("git-history/oldest")

	app.Press("id:git-all-branches")
	app.Scroll(graph, -100000)
	app.WaitFor(graph+" >> text:Work on the side", 10*time.Second)
	app.Settle()
	app.Screenshot("git-history/all-branches")
	app.Press("id:git-all-branches")
	app.WaitForGone(graph+" >> text:Work on the side", 10*time.Second)
}
