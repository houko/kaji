//go:build !js

package acceptance

import (
	"context"
	"os"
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
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// fakeAcceptGitHubCLI installs a `gh` stand-in that reports pull request #7 for the current branch, its one CI check's conclusion read from stateDir/check (empty while it runs), and no review activity.
func fakeAcceptGitHubCLI(t *testing.T, stateDir string) {
	t.Helper()
	dir := t.TempDir()
	script := `#!/bin/sh
STATE="STATE_DIR"
conclusion=$(cat "$STATE/check" 2>/dev/null)
status=IN_PROGRESS
[ -n "$conclusion" ] && status=COMPLETED
case "$1 $2" in
"pr view")
  printf '{"number":7,"title":"Accept the diff pane","body":"","state":"OPEN","url":"https://github.com/acme/widgets/pull/7","isDraft":false,"headRefName":"feat/accept","baseRefName":"main","author":{"login":"octo-dev"},"statusCheckRollup":[{"name":"unit-tests","status":"%s","conclusion":"%s","detailsUrl":"https://github.com/acme/widgets/actions/runs/9"}]}\n' "$status" "$conclusion"
  ;;
"pr list")
  echo '[]'
  ;;
"repo view")
  echo '{"owner":{"login":"acme"},"name":"widgets"}'
  ;;
"api graphql")
  echo '{"data":{"repository":{"pullRequest":{"id":"PR_7","number":7,"state":"OPEN","headRefOid":"0000000","reviewDecision":"","comments":{"nodes":[]},"reviews":{"nodes":[]},"reviewThreads":{"nodes":[]}}}}}'
  ;;
*)
  echo "unsupported fake gh call: $*" >&2
  exit 1
  ;;
esac
`
	script = strings.ReplaceAll(script, "STATE_DIR", stateDir)
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// AcceptDiffGit walks the Review (diff) pane, Ship's Commit… dialog and the git pane end to end against a real daemon: scopes, Unified/Split, Hide tests, staging and discarding, viewed marks, inline notes and the comment column, the Review menu, the commit dialog with a partly staged file, branches, the commit graph, the open PR list, the PR card following its checks, and Ship's confirmation.
func AcceptDiffGit(t *testing.T) {
	ghState := t.TempDir()
	fakeAcceptGitHubCLI(t, ghState)
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cl.Close() })

	// A short neutral path keeps the machine's temp directory out of screenshots.
	repo, err := os.MkdirTemp("/tmp", "accept-diff-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(repo) })
	write := func(rel, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repo, rel), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git := func(args ...string) string { t.Helper(); return fixture.ShipGitOutput(t, repo, args...) }
	fixture.RunGitT(t, repo, "init", "-b", "main")
	fixture.RunGitT(t, repo, "config", "user.name", "Kaji")
	fixture.RunGitT(t, repo, "config", "user.email", "kaji@example.com")
	write("app.go", "package app\n\nfunc Name() string { return \"kaji\" }\n")
	write("util.go", "package app\n\nfunc One() int { return 1 }\n")
	write("old.txt", "obsolete\n")
	fixture.RunGitT(t, repo, "add", "-A")
	fixture.RunGitT(t, repo, "commit", "-qm", "initial")
	// app.go edited, util.go partly staged, a new test file, and old.txt deleted.
	write("app.go", "package app\n\n// Name is the product name.\nfunc Name() string { return \"Kaji\" }\n")
	write("util.go", "package app\n\nfunc One() int { return 1 }\n\nfunc Two() int { return 2 }\n")
	fixture.RunGitT(t, repo, "add", "util.go")
	write("util.go", "package app\n\nfunc One() int { return 1 }\n\nfunc Two() int { return 2 }\n\nfunc Three() int { return 3 }\n")
	write("app_test.go", "package app\n\nimport \"testing\"\n\nfunc TestName(t *testing.T) {}\n")
	if err := os.Remove(filepath.Join(repo, "old.txt")); err != nil {
		t.Fatal(err)
	}

	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
		Cwd:            repo,
		Title:          "Accept",
		InitialSession: &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default", Title: "Builder"},
		InitialPrompt:  "Summarize this workspace",
	})
	if err != nil || res.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	wsID, sessionID := res.Workspace.ID, res.Session.ID
	if _, err := cl.WaitForFinish(ctx, sessionID, 20000); err != nil {
		t.Fatal(err)
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))
	shot := func(name string) { app.Settle(); app.Screenshot("accept-diff-git/" + name) }
	scope := func(id string) {
		app.Press("id:diff-mode-select")
		app.Press("id:diff-scope-" + id)
	}
	refreshStatus := func() {
		fixture.ShowDocument(app, "diff")
		app.Press(`id:pane-diff >> role:button "Refresh"`)
		fixture.ShowDocument(app, "git")
	}

	app.WaitFor("id:ws-row-"+wsID, 5*time.Second)
	app.Press("id:ws-row-" + wsID)
	app.WaitFor("id:workspace-surface", 5*time.Second)
	fixture.ShowDocument(app, "diff")
	app.WaitFor("id:pane-diff", 3*time.Second)

	// 1. The default scope, the branch against its base with the uncommitted edits, lists every changed file in the tree and the stack.
	for _, p := range []string{"app.go", "util.go", "app_test.go", "old.txt"} {
		app.WaitFor("id:diff-file-"+p, 8*time.Second)
	}
	app.WaitFor(`id:diff-file-tree >> label:"app.go"`, 3*time.Second)
	app.WaitFor("id:diff-file-app.go >> id:diff-viewer", 5*time.Second)
	shot("01-diff-all-changes")

	// 2. Unified and Split swap the toggle's label.
	unified := app.Exists("id:diff-toggle-unified >> text:Unified")
	if !unified && !app.Exists("id:diff-toggle-unified >> text:Split") {
		t.Fatal("the view toggle names neither Unified nor Split")
	}
	other := map[bool]string{true: "text:Split", false: "text:Unified"}[unified]
	app.Press("id:diff-toggle-unified")
	app.WaitFor("id:diff-toggle-unified >> "+other, 3*time.Second)
	shot("02-diff-view-toggled")
	app.Press("id:diff-toggle-unified")
	app.WaitForGone("id:diff-toggle-unified >> "+other, 3*time.Second)

	// 3. Hide tests drops the test file from the tree and the stack, and brings it back.
	app.Press("id:diff-hide-tests")
	app.WaitForGone("id:diff-file-app_test.go", 3*time.Second)
	app.WaitFor("id:diff-file-app.go", 3*time.Second)
	app.Press("id:diff-hide-tests")
	app.WaitFor("id:diff-file-app_test.go", 3*time.Second)

	// 4. Scopes: the index holds util.go alone; the working tree holds everything; the branch has no commits of its own.
	scope(string(protocol.DiffModeStaged))
	app.WaitForGone("id:diff-file-app.go", 5*time.Second)
	app.WaitFor("id:diff-file-unstage-util.go", 5*time.Second)
	shot("03-diff-staged")
	scope(string(protocol.DiffModeBranchBase))
	app.WaitFor("id:diff-empty", 5*time.Second)
	app.WaitFor("id:diff-empty >> text:Working tree clean", 3*time.Second)
	shot("04-diff-branch-empty")
	scope(string(protocol.DiffModeWorkingTree))
	app.WaitFor("id:diff-file-app.go", 5*time.Second)
	app.WaitFor("id:diff-file-discard-old.txt", 5*time.Second)
	shot("05-diff-working-tree")

	// 5. Stage and unstage one file, from its header.
	app.Press("id:diff-file-stage-app.go")
	app.WaitUntil(5*time.Second, func() bool { return strings.Contains(git("diff", "--cached", "--name-only"), "app.go") })
	app.WaitFor("id:diff-file-unstage-app.go", 5*time.Second)
	app.Press("id:diff-file-unstage-app.go")
	app.WaitUntil(5*time.Second, func() bool { return !strings.Contains(git("diff", "--cached", "--name-only"), "app.go") })
	app.WaitFor("id:diff-file-stage-app.go", 5*time.Second)

	// 6. Discard brings the deleted file back.
	app.Press("id:diff-file-discard-old.txt")
	app.WaitUntil(5*time.Second, func() bool { _, err := os.Stat(filepath.Join(repo, "old.txt")); return err == nil })
	app.WaitForGone("id:diff-file-old.txt", 5*time.Second)

	// 7. Stage all and Unstage all.
	app.Press("id:diff-stage-all")
	app.WaitUntil(5*time.Second, func() bool { return git("diff", "--name-only") == "" })
	app.Press("id:diff-unstage-all")
	app.WaitUntil(5*time.Second, func() bool { return git("diff", "--cached", "--name-only") == "" })
	scope(string(protocol.DiffModeAll))
	app.WaitFor("id:diff-file-app.go >> id:diff-viewer", 5*time.Second)

	// 8. Marking a file viewed collapses it; an edit after that flags it Changed.
	app.Press("id:diff-file-viewed-app.go")
	app.WaitForGone("id:diff-file-app.go >> id:diff-viewer", 3*time.Second)
	write("app.go", "package app\n\n// Name is the product name.\nfunc Name() string { return \"Kaji!\" }\n")
	app.WaitFor("id:diff-file-app.go >> text:Changed", 10*time.Second)
	app.WaitFor("id:diff-file-app.go >> id:diff-viewer", 5*time.Second)
	shot("06-diff-viewed-changed")
	// Marking it viewed again takes the new content and collapses it; clearing the mark expands it.
	app.Press("id:diff-file-viewed-app.go")
	app.WaitForGone("id:diff-file-app.go >> text:Changed", 3*time.Second)
	app.WaitForGone("id:diff-file-app.go >> id:diff-viewer", 3*time.Second)
	app.Press("id:diff-file-viewed-app.go")
	app.WaitFor("id:diff-file-app.go >> id:diff-viewer", 5*time.Second)

	// 9. A note: the composer opens empty again after a cancelled draft, saves to the daemon, and resolves, reopens and deletes from the comment column.
	notes := func() []protocol.ReviewNote {
		t.Helper()
		u, err := cl.ListReviewNotes(ctx, wsID)
		if err != nil {
			t.Fatal(err)
		}
		return u.Notes
	}
	app.WaitFor("id:review-comments >> text:0 comments", 3*time.Second)
	// A note goes on the selected file, which an earlier scope's first file may still be (util.go, the staged scope's only one); pick app.go as a reader would.
	app.Press(`id:diff-file-tree >> label:"app.go"`)
	app.Press("id:btn-diff-add-comment")
	app.WaitFor("id:diff-comment-input", 3*time.Second)
	app.Type("id:diff-comment-input", "abandoned draft")
	app.Key("escape")
	if app.Exists("id:diff-comment-input") {
		app.Press(`id:pane-diff >> role:button "Cancel"`)
	}
	app.WaitForGone("id:diff-comment-input", 3*time.Second)
	app.Press("id:btn-diff-add-comment")
	app.WaitFor("id:diff-comment-input", 3*time.Second)
	if got := app.Find("id:diff-comment-input").Text; got != "" {
		t.Fatalf("a new note starts from the cancelled draft %q", got)
	}
	app.Type("id:diff-comment-input", "Name should stay lowercase in the API.")
	shot("07-diff-note-composer")
	app.Press("id:diff-comment-save")
	app.WaitUntil(5*time.Second, func() bool { return len(notes()) == 1 })
	note := notes()[0]
	if note.File != "app.go" || note.Body != "Name should stay lowercase in the API." {
		t.Fatalf("saved note = %+v", note)
	}
	app.WaitFor("id:review-note-"+note.ID, 5*time.Second)
	// The window is short, so the comments wait folded under the diff.
	app.Press("id:review-comments-fold")
	app.WaitFor("id:review-comment-"+note.ID, 3*time.Second)
	shot("08-diff-note-saved")
	app.Press("id:review-comment-resolve-" + note.ID)
	app.WaitFor("id:review-comment-reopen-"+note.ID, 3*time.Second)
	app.WaitFor("id:review-note-resolved-"+note.ID, 3*time.Second)
	app.WaitUntil(5*time.Second, func() bool { ns := notes(); return len(ns) == 1 && ns[0].Resolved })
	app.Press("id:review-comment-reopen-" + note.ID)
	app.WaitFor("id:review-note-"+note.ID, 3*time.Second)
	app.Press("id:review-comment-delete-" + note.ID)
	app.WaitForGone("id:review-comment-"+note.ID, 3*time.Second)
	app.WaitUntil(5*time.Second, func() bool { return len(notes()) == 0 })

	// 10. The file order picker and the Review menu.
	app.Press("id:diff-order-select")
	app.WaitFor("id:diff-order-"+state.DiffOrderImportance, 3*time.Second)
	shot("09-diff-order-picker")
	app.Key("escape")
	app.Press("id:btn-review-session")
	app.WaitFor("id:review-run", 3*time.Second)
	shot("10-diff-review-menu")
	app.Key("escape")
	app.WaitForGone("id:review-run", 3*time.Second)

	// 11. Commit…: a partly staged file is one row, counted once; the files left out stay out of the commit.
	fixture.RunGitT(t, repo, "add", "util.go")
	write("util.go", "package app\n\nfunc One() int { return 1 }\n\nfunc Two() int { return 2 }\n\nfunc Four() int { return 4 }\n")
	fixture.ShowDocument(app, "git")
	app.WaitFor("id:pane-git", 3*time.Second)
	app.Press("id:ship-menu")
	app.WaitFor("id:ship-menu-commit", 3*time.Second)
	app.WaitUntil(5*time.Second, func() bool { return !app.Find("id:ship-menu-commit").Props.Disabled })
	app.Press("id:ship-menu-commit")
	app.WaitFor("id:ship-commit-file-util.go", 5*time.Second)
	if n := len(app.Query("id:ship-commit-file-util.go")); n != 1 {
		t.Fatalf("util.go is listed %d times in the commit dialog", n)
	}
	if !app.Exists("id:ship-commit-submit >> text:Commit · 3 files") {
		t.Fatalf("commit button does not count 3 files: %q", app.Find("id:ship-commit-submit").Props.Label)
	}
	app.Press("id:ship-commit-file-app_test.go")
	app.WaitFor("id:ship-commit-submit >> text:Commit · 2 files", 3*time.Second)
	app.Type("id:ship-commit-msg", "feat: name and numbers")
	shot("11-commit-dialog")
	app.Press("id:ship-commit-submit")
	app.WaitForGone("id:ship-commit-dialog", 3*time.Second)
	app.WaitUntil(15*time.Second, func() bool { return git("log", "-1", "--format=%s") == "feat: name and numbers" })
	if files := git("show", "--name-only", "--format=", "HEAD"); files != "app.go\nutil.go" {
		t.Fatalf("committed files = %q", files)
	}
	if st := git("status", "--porcelain"); st != "?? app_test.go" {
		t.Fatalf("status after commit = %q", st)
	}

	// 12. The commit graph shows the commit, which opens its diff.
	app.WaitFor("id:git-commit-graph >> text:feat: name and numbers", 10*time.Second)
	app.Press("id:git-commit-graph >> text:feat: name and numbers")
	app.WaitFor("id:git-commit-diff", 5*time.Second)
	shot("12-git-commit-diff")
	app.Press("id:git-commit-diff-close")
	app.WaitForGone("id:git-commit-diff", 3*time.Second)

	// 13. A new branch, renamed from the merge menu.
	app.Press("id:git-new-branch-btn")
	app.Type("id:git-new-branch-input", "feat/acc")
	shot("13-git-new-branch")
	app.Key("enter")
	// symbolic-ref reads the branch HEAD names without resolving it: while git renames a branch, HEAD briefly names a ref that is gone, and rev-parse fails.
	app.WaitUntil(10*time.Second, func() bool { return git("symbolic-ref", "--short", "HEAD") == "feat/acc" })
	app.WaitFor("id:git-branch-select >> text:feat/acc", 10*time.Second)
	app.Press("id:git-merge-menu")
	app.WaitFor("id:git-rename-branch", 3*time.Second)
	shot("14-git-merge-menu")
	app.Press("id:git-rename-branch")
	app.WaitFor("id:git-rename-branch-input", 3*time.Second)
	if got := app.Find("id:git-rename-branch-input").Text; got != "feat/acc" {
		t.Fatalf("rename starts from %q", got)
	}
	app.Clear("id:git-rename-branch-input")
	app.Type("id:git-rename-branch-input", "feat/accept")
	app.Press("id:git-rename-branch-submit")
	app.WaitUntil(10*time.Second, func() bool { return git("symbolic-ref", "--short", "HEAD") == "feat/accept" })
	app.WaitFor("id:git-branch-select >> text:feat/accept", 10*time.Second)

	// 14. The PR card follows its checks: running, then failed with the session hand-off.
	app.WaitFor("text:Accept the diff pane", 15*time.Second)
	app.WaitFor("text:Checks: 1 running", 5*time.Second)
	shot("15-git-pr-card-running")
	if err := os.WriteFile(filepath.Join(ghState, "check"), []byte("FAILURE"), 0o644); err != nil {
		t.Fatal(err)
	}
	// The diff toolbar's Refresh reloads the checkout status, its change request included.
	refreshStatus()
	app.WaitFor("text:Checks: 1 failed", 15*time.Second)
	app.WaitFor("id:btn-git-send-failed-checks", 3*time.Second)
	app.Press("id:btn-git-pr-activity")
	app.WaitFor("id:git-pr-checks >> text:failure", 5*time.Second)
	shot("16-git-pr-card-failed")
	// A rerun that passes clears the failure from the card and the open activity panel, once the daemon's watcher pushes the status an edit in the checkout set off.
	if err := os.WriteFile(filepath.Join(ghState, "check"), []byte("SUCCESS"), 0o644); err != nil {
		t.Fatal(err)
	}
	write("app_test.go", "package app\n\nimport \"testing\"\n\nfunc TestName(t *testing.T) { t.Parallel() }\n")
	app.WaitFor("text:Checks: 1 passed", 15*time.Second)
	app.WaitFor("id:git-pr-checks >> text:success", 5*time.Second)
	app.WaitForGone("id:btn-git-send-failed-checks", 3*time.Second)
	app.Press("id:btn-git-pr-activity")
	app.WaitForGone("id:git-pr-activity", 3*time.Second)

	// 15. The open PR list, empty here.
	app.Press("id:git-open-prs-btn")
	app.WaitFor("id:git-open-prs-drawer >> text:No open pull requests found.", 5*time.Second)
	shot("17-git-open-prs")
	app.Press("id:git-open-prs-btn")
	app.WaitForGone("id:git-open-prs-drawer", 3*time.Second)

	// 16. Ship asks first; Cancel sends nothing.
	app.Press("id:git-ship-btn")
	app.WaitFor("id:git-ship-dialog", 20*time.Second)
	if got := app.Find("id:git-ship-session").Text; got != "Session: Builder" {
		t.Fatalf("ship session = %q", got)
	}
	shot("18-git-ship-confirm")
	app.Press(`id:git-ship-dialog >> role:button "Cancel"`)
	app.WaitForGone("id:git-ship-dialog", 3*time.Second)
	a, err := cl.GetSession(ctx, sessionID)
	if err != nil || a.Labels[protocol.LabelShip] != "" {
		t.Fatalf("cancelled ship labelled the session: %+v %v", a.Labels, err)
	}
}
