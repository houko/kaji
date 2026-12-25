//go:build !js && !ios && !android

package gitops

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"

	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// repositoryApp is the app on a workspace whose repository has a short history and an uncommitted change.
type repositoryApp struct {
	*nsgotest.App
	t       *testing.T
	st      *state.AppState
	cl      *client.Client
	repo    string
	created protocol.CreateWorkspaceResponse
}

const greetSource = "package main\n\nimport \"fmt\"\n\n// greet says hello to name.\nfunc greet(name string) string {\n\treturn fmt.Sprintf(\"Hello, %s\", name)\n}\n"

func startRepositoryApp(t *testing.T, session *protocol.SessionConfig, prompt string) *repositoryApp {
	t.Helper()
	d := fixture.StartTestDaemon(t)
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a := &repositoryApp{t: t, repo: filepath.Join(base, "greeter")}
	if err := os.Mkdir(a.repo, 0o755); err != nil {
		t.Fatal(err)
	}
	fixture.RunGitT(t, a.repo, "init", "-q", "-b", "main")
	fixture.RunGitT(t, a.repo, "config", "user.name", "Mira Chen")
	fixture.RunGitT(t, a.repo, "config", "user.email", "mira@example.com")
	fixture.RunGitT(t, a.repo, "config", "commit.gpgsign", "false")
	a.commit("README.md", "# Greeter\n", "docs: add a readme")
	a.commit("greet.go", greetSource, "feat: greet by name")
	a.commit("main.go", "package main\n\nfunc main() { println(greet(\"Ada\")) }\n", "feat: print a greeting")
	a.commit("debug.go", "package main\n\nconst debug = true\n", "wip: debug flag")
	a.commit("README.md", "# Greeter\n\nSays hello.\n", "docs: explain what it does")

	a.App = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		a.st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), SkipFirstRun: true})
		return shell.Root{App: a.st}
	}, nsgotest.Size(1360, 860), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}), fixture.EnglishStorage(nil))
	a.WaitFor("id:home-surface", 8*time.Second)
	a.cl = fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if a.created, err = a.cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: a.repo, Title: "Greeter", InitialSession: session, InitialPrompt: prompt}); err != nil {
		t.Fatal(err)
	}
	fixture.WaitState(t, a.App, 10*time.Second, func() bool {
		for _, ws := range a.st.Workspaces.GetUntracked() {
			if ws.ID == a.created.Workspace.ID {
				return true
			}
		}
		return false
	})
	a.Post(func() { a.st.SelectWorkspace(a.created.Workspace.ID) })
	a.WaitFor("id:workspace-surface", 5*time.Second)
	fixture.ShowTools(a.App)
	return a
}

func (a *repositoryApp) write(name, text string) {
	a.t.Helper()
	if err := os.WriteFile(filepath.Join(a.repo, name), []byte(text), 0o644); err != nil {
		a.t.Fatal(err)
	}
}

func (a *repositoryApp) commit(name, text, subject string) {
	a.t.Helper()
	a.write(name, text)
	fixture.RunGitT(a.t, a.repo, "add", "-A")
	fixture.RunGitT(a.t, a.repo, "commit", "-q", "--author", "Mira Chen <mira@example.com>", "-m", subject)
}

func (a *repositoryApp) git(args ...string) string {
	a.t.Helper()
	return fixture.ShipGitOutput(a.t, a.repo, args...)
}

// shoot takes name in the light theme and name-dark in the dark one.
func (a *repositoryApp) shoot(name string) {
	a.t.Helper()
	was := fixture.ReadState(a.App, a.st.AppearancePref.GetUntracked)
	for theme, shot := range map[string]string{"light": name, "dark": name + "-dark"} {
		a.Post(func() { _ = a.st.AppearancePref.Set(theme) })
		// A dialog fades in on the app's clock, which a run on a target moves only here.
		a.Advance(time.Second)
		a.Screenshot("repository-view/" + shot)
	}
	a.Post(func() { _ = a.st.AppearancePref.Set(was) })
	a.Settle()
}

// shootDialog takes name once dialog has faded in.
func (a *repositoryApp) shootDialog(dialog, name string) {
	a.t.Helper()
	a.Advance(time.Second)
	if got := a.Find("id:" + dialog).Style.Opacity; got != 1 {
		a.t.Fatalf("%s shows at opacity %v", dialog, got)
	}
	a.shoot(name)
}

// outside waits until the app has learnt of a change made to the repository outside it, and gives the view the moment it waits before it reads the repository again.
func (a *repositoryApp) outside(learnt func(protocol.CheckoutStatus) bool) {
	a.t.Helper()
	fixture.WaitState(a.t, a.App, 10*time.Second, func() bool {
		st := a.st.CheckoutStatus.GetUntracked()
		return st != nil && learnt(*st)
	})
	a.Advance(time.Second)
}

func commitRow(subject string) string { return "id:history >> text:/^" + subject + "$/" }

// RepositoryViewVisualAcceptance opens the repository view from the Git pane and stages, reads blame, rebases interactively, bisects and resolves a conflict in it, all through the workspace's daemon, and closes it with its tab.
func RepositoryViewVisualAcceptance(t *testing.T) {
	a := startRepositoryApp(t, nil, "")
	a.write("greet.go", strings.Replace(greetSource, "Hello, %s", "Hello, %s!", 1)+"\nfunc shout(name string) string { return greet(name) + \"!!\" }\n")

	// 1. The Git pane leads to the view.
	fixture.ShowDocument(a.App, "git")
	a.WaitFor("id:git-open-repository", 10*time.Second)
	a.shoot("01-git-pane")
	a.Press("id:git-open-repository")
	a.WaitFor("id:pane-repository", 3*time.Second)
	a.WaitFor("id:tab-repository", 3*time.Second)
	// The view's own keys leave the app's alone from the start: mod+1 goes to the first workspace, not to the changes.
	a.WaitFor("id:files-2 >> text:greet.go", 15*time.Second)
	a.Press("id:all-commits")
	a.WaitFor(commitRow("feat: greet by name"), 10*time.Second)
	a.Key("mod+1")
	a.Settle()
	if !a.Exists(commitRow("feat: greet by name")) {
		t.Fatal("mod+1 went to the view's changes instead of the app's first workspace")
	}
	a.Press("id:current-changes")

	// 2. Uncommitted changes, whose files stage and whose diff stages line by line.
	a.WaitFor("id:files-2 >> text:greet.go", 15*time.Second)
	a.WaitFor("id:diff-rows", 10*time.Second)
	a.shoot("02-changes")
	a.RightClick("id:files-2 >> text:greet.go")
	a.ChoosePopup("Blame…")
	a.WaitFor("id:blame >> text:Mira Chen >> nth=0", 10*time.Second)
	a.shootDialog("blame-dialog", "03-blame")
	a.Key("escape")
	a.WaitForGone("id:blame", 3*time.Second)

	// 3. The history.
	fixture.RunGitT(t, a.repo, "stash", "push", "-q")
	a.outside(func(st protocol.CheckoutStatus) bool { return st.ModifiedCount == 0 })
	a.Press("id:all-commits")
	a.WaitFor(commitRow("feat: greet by name"), 10*time.Second)
	a.shoot("04-history")

	// 4. An interactive rebase drops one commit and rewords another.
	a.RightClick(commitRow("feat: print a greeting"))
	a.ChoosePopup("Interactive Rebase", "Interactively Rebase 'main' to Here…")
	a.WaitFor("id:rebase-row-2", 10*time.Second)
	a.Press("id:rebase-row-1")
	a.Press("id:rebase-quick-drop")
	a.WaitFor("id:rebase-action-1 >> text:Drop", 3*time.Second)
	a.Press("id:rebase-action-0")
	a.ChoosePopup("Reword")
	a.WaitFor("id:reword-message", 3*time.Second)
	a.Clear("id:reword-message")
	a.Type("id:reword-message", "feat: greet Ada")
	a.shootDialog("interactive-rebase-dialog", "05-interactive-rebase")
	a.Press("id:interactive-rebase-dialog >> id:confirm")
	a.WaitUntil(30*time.Second, func() bool {
		return a.git("log", "--format=%s", "main") == "docs: explain what it does\nfeat: greet Ada\nfeat: greet by name\ndocs: add a readme"
	})
	a.WaitForGone(commitRow("wip: debug flag"), 15*time.Second)
	// The Git pane follows what the view did.
	fixture.WaitState(t, a.App, 10*time.Second, func() bool {
		st := a.st.CheckoutStatus.GetUntracked()
		return st != nil && st.HeadSHA == a.git("rev-parse", "HEAD")
	})

	// 5. A bisect.
	a.Press(commitRow("docs: explain what it does"))
	a.Press("id:toolbar-tools")
	a.ChoosePopup("Start Bisect…")
	a.WaitFor("id:bisect-banner", 10*time.Second)
	a.WaitFor("id:bisect-pill-bad", 10*time.Second)
	a.RightClick(commitRow("docs: add a readme"))
	a.ChoosePopup("Bisect", "Bisect: Mark as Good")
	a.WaitFor("id:bisect-pill-good", 10*time.Second)
	a.shoot("06-bisect")
	a.Press("id:bisect-reset")
	a.WaitForGone("id:bisect-banner", 10*time.Second)

	// 6. A merge that stopped at a conflict, begun outside the view, shows up in it and is resolved there.
	fixture.RunGitT(t, a.repo, "switch", "-q", "-c", "loud", "HEAD~1")
	a.commit("README.md", "# Greeter\n\nShouts hello.\n", "docs: shout")
	fixture.RunGitT(t, a.repo, "switch", "-q", "main")
	mergeConflicts(t, a.repo, "loud")
	a.outside(func(st protocol.CheckoutStatus) bool { return len(st.ConflictFiles) > 0 })
	a.WaitFor("text:Merge in progress", 20*time.Second)
	a.Press("id:current-changes")
	a.WaitFor("id:resolve-conflicts-btn", 10*time.Second)
	a.Press("id:resolve-conflicts-btn")
	a.WaitFor("id:conflict-ours-0", 10*time.Second)
	a.shootDialog("conflict-resolver-dialog", "07-conflict")
	a.Press("id:conflict-ours-0")
	a.Press("id:conflict-resolver-dialog >> id:confirm")
	a.WaitFor("text:All conflicts resolved", 15*time.Second)
	a.Press("id:operation-continue")
	a.WaitUntil(20*time.Second, func() bool { return len(strings.Fields(a.git("log", "-1", "--format=%P"))) == 2 })

	// 7. The view stays while another tab shows and goes with its own.
	fixture.ShowDocument(a.App, "git")
	a.WaitForGone("id:pane-repository", 3*time.Second)
	fixture.ShowDocument(a.App, "repository")
	a.WaitFor("id:refs-pane", 3*time.Second)
	a.Press("id:tab-close-repository")
	a.WaitForGone("id:pane-repository", 3*time.Second)
	a.WaitForGone("id:tab-repository", 3*time.Second)
}

// RepositoryViewHoldsBackBesideSession asks before an operation changes the checkout a session is working in, and leaves it alone when the user declines.
func RepositoryViewHoldsBackBesideSession(t *testing.T) {
	a := startRepositoryApp(t, &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default", Title: "Release notes"}, "Tail the build log and hang forever")
	fixture.WaitState(t, a.App, 10*time.Second, func() bool {
		return len(a.st.SessionsWorkingIn(a.created.Workspace.ID, []string{a.repo}, nil)) == 1
	})
	fixture.ShowDocument(a.App, "repository")
	a.WaitFor(commitRow("feat: greet by name"), 15*time.Second)
	// The branches arrive with the rest of the repository, which the menu waits for.
	a.WaitFor("id:ref-branches/main", 10*time.Second)
	bisecting := func() bool {
		_, err := os.Stat(filepath.Join(a.repo, ".git", "BISECT_START"))
		return err == nil
	}
	start := func() {
		a.Press("id:toolbar-tools")
		a.ChoosePopup("Start Bisect…")
		a.WaitFor("id:repository-session-confirm >> text:Release notes is running in this checkout. This changes its files or history.", 5*time.Second)
	}
	start()
	a.shootDialog("repository-session-confirm", "08-session-at-work")
	a.Press("id:repository-session-confirm >> text:Cancel")
	a.WaitForGone("id:repository-session-confirm", 3*time.Second)
	a.WaitFor("text:/Held back while a session is working/ >> nth=0", 5*time.Second)
	a.Settle()
	if bisecting() {
		t.Fatal("the bisect started although the user declined")
	}
	fixture.ExpireToasts(a.App)
	start()
	a.Press("id:repository-session-confirm-run")
	a.WaitUntil(10*time.Second, bisecting)
	// The same agreement covers the next commands of what the user is doing.
	a.WaitFor("id:bisect-reset", 10*time.Second)
	a.Press("id:bisect-reset")
	a.WaitUntil(10*time.Second, func() bool { return !bisecting() })
}

// discardHunk discards the shown change of file through its diff, up to the dialog that asks for it.
func (a *repositoryApp) discardHunk(file, line string) {
	a.t.Helper()
	a.WaitFor("id:files-2 >> text:"+file, 15*time.Second)
	a.Press("id:files-2 >> text:" + file)
	a.WaitFor("id:diff-rows >> "+line+" >> nth=0", 10*time.Second)
	a.Hover("id:diff-rows >> " + line + " >> nth=0")
	a.WaitFor("id:discard-region", 3*time.Second)
	a.Press("id:discard-region")
	a.WaitFor("id:discard-change-dialog", 3*time.Second)
}

func (a *repositoryApp) read(name string) string {
	a.t.Helper()
	data, err := os.ReadFile(filepath.Join(a.repo, name))
	if err != nil {
		a.t.Fatal(err)
	}
	return string(data)
}

func greeting(end string) string {
	return strings.Replace(greetSource, "Hello, %s", "Hello, %s"+end, 1)
}

// RepositoryViewKeepsUpWithEdits follows an edit that leaves the line counts as they were, and does not write a file whose text is no longer the one it shows.
func RepositoryViewKeepsUpWithEdits(t *testing.T) {
	a := startRepositoryApp(t, nil, "")
	a.write("greet.go", greeting("!"))
	fixture.ShowDocument(a.App, "repository")
	a.discardHunk("greet.go", "text:/Hello, %s!/")
	a.Press("id:discard-change-dialog >> id:cancel")
	a.WaitForGone("id:discard-change-dialog", 3*time.Second)
	// The counts of the first edit have to be here already, or their arrival alone would have the view read again.
	a.outside(func(st protocol.CheckoutStatus) bool { return st.Additions == 1 && st.Deletions == 1 })

	a.write("greet.go", greeting("?"))
	// The view reads again a moment after it hears of the edit, on the app's clock.
	a.WaitUntil(40*time.Second, func() bool {
		a.Advance(500 * time.Millisecond)
		return a.Exists("id:diff-rows >> text:/Hello, %s\\?/ >> nth=0")
	})

	a.discardHunk("greet.go", "text:/Hello, %s\\?/")
	a.write("greet.go", greeting("..."))
	a.Press("id:discard-change-dialog >> id:confirm")
	a.WaitFor("text:/changed since it was shown here/ >> nth=0", 10*time.Second)
	if got := a.read("greet.go"); got != greeting("...") {
		t.Fatalf("the newer edit was overwritten: %q", got)
	}
}

// RepositoryViewAsksBeforeWritingBesideSession asks before the view writes a file in the checkout a session is working in, and leaves the file alone when the session changed it meanwhile.
func RepositoryViewAsksBeforeWritingBesideSession(t *testing.T) {
	a := startRepositoryApp(t, &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default", Title: "Release notes"}, "Tail the build log and hang forever")
	fixture.WaitState(t, a.App, 10*time.Second, func() bool {
		return len(a.st.SessionsWorkingIn(a.created.Workspace.ID, []string{a.repo}, nil)) == 1
	})
	a.write("greet.go", greeting("!"))
	fixture.ShowDocument(a.App, "repository")
	a.discardHunk("greet.go", "text:/Hello, %s!/")
	a.Press("id:discard-change-dialog >> id:confirm")
	a.WaitFor("id:repository-session-confirm", 10*time.Second)
	if got := a.read("greet.go"); got != greeting("!") {
		t.Fatalf("the file was written before the user agreed: %q", got)
	}
	a.write("greet.go", greeting("..."))
	a.Press("id:repository-session-confirm-run")
	a.WaitFor("text:/changed meanwhile/ >> nth=0", 10*time.Second)
	if got := a.read("greet.go"); got != greeting("...") {
		t.Fatalf("the session's edit was overwritten: %q", got)
	}
}

// checkoutWithStash checks out another branch with an edit that is stashed and reapplied, and returns while git is making the stash. confirmed answers what the view asks before. finish lets git go on and waits for the edit to be back on the other branch.
func (a *repositoryApp) checkoutWithStash(confirmed func()) (finish func()) {
	t := a.t
	t.Helper()
	fixture.RunGitT(t, a.repo, "branch", "other")
	a.write("greet.go", greeting("!"))
	// Git runs this hook whenever it writes the index, so while the file is there the stash waits between being made and its changes leaving the worktree.
	gate := filepath.Join(a.repo, ".git", "gate")
	hook := filepath.Join(a.repo, ".git", "hooks", "post-index-change")
	if err := os.MkdirAll(filepath.Dir(hook), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hook, []byte("#!/bin/sh\nn=0\nwhile [ -e \"$(git rev-parse --git-dir)/gate\" ] && [ $n -lt 300 ] && git rev-parse --verify --quiet refs/stash >/dev/null; do sleep 0.1; n=$((n+1)); done\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	stashed := func() bool {
		cmd := exec.Command("git", "rev-parse", "--verify", "--quiet", "refs/stash")
		cmd.Dir = a.repo
		return cmd.Run() == nil
	}

	fixture.ShowDocument(a.App, "repository")
	a.WaitFor("id:ref-branches/other", 15*time.Second)
	a.RightClick("id:ref-branches/other")
	a.ChoosePopup("Checkout…")
	a.WaitFor("id:ref-action-dialog", 3*time.Second)
	a.Press("id:ref-action-dialog >> text:Stash and reapply")
	if err := os.WriteFile(gate, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(gate) })
	a.Press("id:ref-action-dialog >> id:confirm")
	confirmed()
	a.WaitUntil(20*time.Second, stashed)
	return func() {
		t.Helper()
		if err := os.Remove(gate); err != nil {
			t.Fatal(err)
		}
		a.WaitUntil(30*time.Second, func() bool { return a.git("branch", "--show-current") == "other" && !stashed() })
		if got := a.read("greet.go"); got != greeting("!") {
			t.Fatalf("the user's change is %q after the checkout", got)
		}
	}
}

// RepositoryViewFinishesWriteAfterItsTabCloses closes the tab while a checkout has the user's changes in a stash. The write goes on: stopped there, it would leave them behind.
func RepositoryViewFinishesWriteAfterItsTabCloses(t *testing.T) {
	a := startRepositoryApp(t, &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default", Title: "Release notes"}, "Tail the build log and hang forever")
	fixture.WaitState(t, a.App, 10*time.Second, func() bool {
		return len(a.st.SessionsWorkingIn(a.created.Workspace.ID, []string{a.repo}, nil)) == 1
	})
	finish := a.checkoutWithStash(func() {
		a.WaitFor("id:repository-session-confirm", 10*time.Second)
		a.Press("id:repository-session-confirm-run")
	})
	a.Press("id:tab-close-repository")
	a.WaitForGone("id:tab-repository", 3*time.Second)
	finish()
}

// RepositoryViewFinishesWriteAfterReconnect loses the connection while a checkout has the user's changes in a stash. Git goes on without it, and the rest of the checkout runs on the next connection.
func RepositoryViewFinishesWriteAfterReconnect(t *testing.T) {
	a := startRepositoryApp(t, nil, "")
	finish := a.checkoutWithStash(func() {})
	lost := a.st.Client()
	a.Post(a.st.Reconnect)
	a.WaitUntil(20*time.Second, func() bool {
		cl := a.st.Client()
		return cl != nil && cl != lost && !lost.Connected()
	})
	finish()
}

// mergeConflicts merges branch, which must stop at a conflict.
func mergeConflicts(t *testing.T, repo, branch string) {
	t.Helper()
	cmd := exec.Command("git", "merge", "--no-edit", branch)
	cmd.Dir = repo
	if out, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("the merge did not conflict:\n%s", out)
	}
}
