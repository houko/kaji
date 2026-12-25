//go:build !js

package gitops

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// fakeShipGitHubCLI puts a `gh` on PATH that opens pull request #91 for `gh pr create` and reports it from then on, so Ship's Commit, push & PR runs end to end without network access.
func fakeShipGitHubCLI(t *testing.T) (created string) {
	t.Helper()
	dir := t.TempDir()
	created = filepath.Join(dir, "created")
	script := `#!/bin/sh
case "$1 $2" in
"pr create")
  touch "CREATED"
  echo "https://github.com/acme/widgets/pull/91"
  ;;
"pr view")
  [ -f "CREATED" ] || { echo "no pull requests found" >&2; exit 1; }
  echo '{"number":91,"title":"Ship the greeting","body":"","state":"OPEN","url":"https://github.com/acme/widgets/pull/91","isDraft":false,"headRefName":"feat/ship","baseRefName":"main","author":{"login":"octo-dev"},"statusCheckRollup":[]}'
  ;;
*)
  echo "unsupported fake gh call: $*" >&2
  exit 1
  ;;
esac
`
	script = strings.ReplaceAll(script, "CREATED", created)
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return created
}

// ShipPrimaryAction covers the Ship primary action of the PR pane: on a feature branch with changes it commits, pushes and opens a PR in one press, showing its progress and then the PR in place; on the default branch it asks in a layer anchored on the button and runs only on Enter; ▾ → Commit… commits the chosen files and leaves the rest.
func ShipPrimaryAction(t *testing.T) {
	created := fakeShipGitHubCLI(t)
	app, d := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)

	cwd := fixture.DemoWorkspaceCwd(t, d)
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	list, err := cl.ListWorkspaces(ctx, false)
	if err != nil || len(list) == 0 {
		t.Fatalf("list workspaces: %v", err)
	}
	sessions, err := cl.ListSessions(ctx, list[0].ID, false)
	if err != nil || len(sessions) != 1 {
		t.Fatalf("list sessions: %v (%d)", err, len(sessions))
	}
	app.WaitUntil(10*time.Second, func() bool {
		a, err := cl.GetSession(ctx, sessions[0].ID)
		return err == nil && a.Status == protocol.SessionStatusIdle
	})
	// A metadata model that is not installed makes the generated commit message and PR text the daemon's fallbacks on any machine, instead of a turn of whatever provider the machine has.
	cfg, err := cl.GetDaemonConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.MetadataGeneration.Providers = []protocol.MetadataGenerationProvider{{Provider: "metadata-not-installed"}}
	if _, err := cl.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}

	// The demo repository gets an origin, and a feature branch already pushed to it. A pre-push hook that takes a moment keeps the progress on the button long enough to see.
	fixture.RunGitT(t, cwd, "config", "user.name", "Kaji")
	fixture.RunGitT(t, cwd, "config", "user.email", "kaji@example.com")
	origin := filepath.Join(t.TempDir(), "origin.git")
	fixture.RunGitT(t, cwd, "init", "--bare", "-b", "main", origin)
	fixture.RunGitT(t, cwd, "remote", "add", "origin", origin)
	fixture.RunGitT(t, cwd, "push", "-q", "-u", "origin", "main")
	fixture.RunGitT(t, cwd, "checkout", "-q", "-b", "feat/ship")
	fixture.RunGitT(t, cwd, "push", "-q", "-u", "origin", "feat/ship")
	if err := os.WriteFile(filepath.Join(cwd, ".git", "hooks", "pre-push"), []byte("#!/bin/sh\nsleep 2\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cwd, "greet.go"), []byte("package main\n\nfunc hello() string { return \"hello\" }\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. The Diff pane has no commit row of its own; with changes on a feature branch without a PR, the button is Commit, push & PR.
	fixture.ShowDocument(app, "diff")
	app.WaitFor("id:diff-file-greet.go", 10*time.Second)
	if app.Exists("id:diff-commit-msg") {
		t.Fatal("the Diff pane should not keep a commit row")
	}
	app.Settle()
	app.Screenshot("ship/after-diff-pane")
	fixture.ShowDocument(app, "git")
	app.WaitFor("id:pane-git", 3*time.Second)
	app.WaitFor("id:ship-primary >> text:Commit, push & PR", 10*time.Second)
	app.Settle()
	app.Screenshot("ship/after-primary")
	app.Press("id:ship-primary")

	// 2. The button shows the run's progress in place, then the PR it opened.
	app.WaitUntil(10*time.Second, func() bool { return app.Find("id:ship-primary").Props.Busy })
	app.WaitFor("id:ship-primary >> text:Pushing…", 10*time.Second)
	app.WaitFor("id:ship-result >> text:PR #91 ↗", 20*time.Second)
	app.WaitUntil(10*time.Second, func() bool { return !app.Find("id:ship-primary").Props.Busy })
	if _, err := os.Stat(created); err != nil {
		t.Fatal("Commit, push & PR did not open the PR")
	}
	if got := fixture.ShipGitOutput(t, cwd, "status", "--porcelain"); got != "" {
		t.Fatalf("the commit should take every change, left: %q", got)
	}
	if local, remote := fixture.ShipGitOutput(t, cwd, "rev-parse", "HEAD"), fixture.ShipGitOutput(t, cwd, "rev-parse", "origin/feat/ship"); local != remote {
		t.Fatalf("feat/ship was not pushed: %s vs %s", local, remote)
	}
	// With the PR open and its checks passed, the next step is the merge.
	app.WaitFor("id:ship-primary >> text:Squash and merge", 15*time.Second)
	app.Settle()
	app.Screenshot("ship/after-result")

	// The merge asks first: Tab steps the method in the layer, and Escape leaves without merging or changing the remembered method.
	app.Press("id:ship-primary")
	app.WaitFor("id:ship-confirm", 3*time.Second)
	if got := app.Find("id:ship-confirm-target").Text; got != "PR #91 → main" {
		t.Fatalf("merge confirmation target = %q", got)
	}
	app.WaitFor(`id:ship-confirm-run >> text:"Squash and merge"`, 3*time.Second)
	app.Key("tab")
	app.WaitFor(`id:ship-confirm-run >> text:"Merge"`, 3*time.Second)
	app.Key("tab")
	app.WaitFor(`id:ship-confirm-run >> text:"Rebase and merge"`, 3*time.Second)
	app.Key("escape")
	app.WaitForGone("id:ship-confirm", 3*time.Second)
	app.WaitFor(`id:ship-primary >> text:"Squash and merge"`, 3*time.Second)

	// 3. On the default branch the push asks first, naming the target, and runs only on Enter.
	fixture.RunGitT(t, cwd, "checkout", "-q", "main")
	if err := os.WriteFile(filepath.Join(cwd, "README.md"), []byte("# Kaji Demo\n\nShipped from the default branch.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	before := fixture.ShipGitOutput(t, cwd, "rev-parse", "origin/main")
	fixture.ShowDocument(app, "diff")
	fixture.ShowDocument(app, "git")
	app.WaitFor("id:ship-primary >> text:Commit & push", 15*time.Second)
	app.Press("id:ship-primary")
	app.WaitFor("id:ship-confirm", 3*time.Second)
	if got := app.Find("id:ship-confirm-target").Text; got != "main → origin/main" {
		t.Fatalf("confirmation target = %q", got)
	}
	if fixture.ShipGitOutput(t, cwd, "status", "--porcelain") == "" {
		t.Fatal("nothing should run before the confirmation")
	}
	// The feat/ship run's PR result does not stay once main is checked out.
	if app.Exists("id:ship-result") {
		t.Fatal("the result of the feat/ship run should not stay on main")
	}
	app.Settle()
	app.Screenshot("ship/after-confirm")
	app.Key("enter")
	app.WaitForGone("id:ship-confirm", 3*time.Second)
	app.WaitFor("id:ship-result >> text:Pushed ↑1", 20*time.Second)
	if after := fixture.ShipGitOutput(t, cwd, "rev-parse", "origin/main"); after == before || after != fixture.ShipGitOutput(t, cwd, "rev-parse", "HEAD") {
		t.Fatalf("origin/main = %s, was %s", after, before)
	}

	// 4. ▾ → Commit… lists the changes; a file left out stays uncommitted.
	for name, body := range map[string]string{"keep.txt": "commit me\n", "later.txt": "not yet\n"} {
		if err := os.WriteFile(filepath.Join(cwd, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	fixture.ShowDocument(app, "diff")
	fixture.ShowDocument(app, "git")
	app.WaitFor("id:ship-primary >> text:Commit & push", 15*time.Second)
	app.Press("id:ship-menu")
	app.WaitFor("id:ship-menu-commit", 3*time.Second)
	app.Press("id:ship-menu-commit")
	app.WaitFor("id:ship-commit-dialog", 3*time.Second)
	app.WaitFor("id:ship-commit-file-later.txt", 5*time.Second)
	app.Press("id:ship-commit-file-later.txt")
	app.Type("id:ship-commit-msg", "docs: keep a note")
	app.WaitFor("id:ship-commit-submit >> text:Commit · 1 file", 3*time.Second)
	app.Settle()
	app.Screenshot("ship/after-commit-dialog")
	app.Press("id:ship-commit-submit")
	app.WaitForGone("id:ship-commit-dialog", 3*time.Second)
	app.WaitFor("id:ship-result >> text:Committed", 15*time.Second)
	if got := fixture.ShipGitOutput(t, cwd, "log", "-1", "--format=%s"); got != "docs: keep a note" {
		t.Fatalf("last commit = %q", got)
	}
	if got := fixture.ShipGitOutput(t, cwd, "show", "--name-only", "--format=", "HEAD"); got != "keep.txt" {
		t.Fatalf("committed files = %q, want keep.txt", got)
	}
	if got := fixture.ShipGitOutput(t, cwd, "status", "--porcelain"); got != "?? later.txt" {
		t.Fatalf("status after the commit = %q", got)
	}
}
