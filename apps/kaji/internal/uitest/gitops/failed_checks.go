//go:build !js

package gitops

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
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// fakeChecksGitHubCLI puts a `gh` on PATH that opens pull request #12 and from then on reports it with the commit in dir/head, whose two checks run until dir/failed exists.
func fakeChecksGitHubCLI(t *testing.T, dir string) {
	t.Helper()
	bin := t.TempDir()
	script := `#!/bin/sh
case "$1 $2" in
"pr create")
  touch "DIR/created"
  echo "https://github.com/acme/widgets/pull/12"
  ;;
"pr view")
  [ -f "DIR/created" ] || { echo "no pull requests found" >&2; exit 1; }
  echo '{"number":12,"title":"Add dark mode","body":"","state":"OPEN","url":"https://github.com/acme/widgets/pull/12","isDraft":false,"headRefName":"feat/dark-mode","baseRefName":"main","author":{"login":"octo-dev"},"statusCheckRollup":[]}'
  ;;
"api graphql")
  head=$(cat "DIR/head")
  state='"status":"IN_PROGRESS","conclusion":null'
  [ -f "DIR/failed" ] && state='"status":"COMPLETED","conclusion":"FAILURE"'
  printf 'HTTP/2.0 200 OK\r\n\r\n{"data":{"repository":{"pullRequest":{"state":"OPEN","headRefOid":"%s","reviewDecision":null,"statusCheckRollup":{"state":"PENDING","contexts":{"nodes":[{"__typename":"CheckRun","id":"unit-%s","name":"unit-tests",%s,"detailsUrl":"https://github.com/acme/widgets/actions/runs/2"},{"__typename":"CheckRun","id":"lint-%s","name":"lint",%s,"detailsUrl":"https://github.com/acme/widgets/actions/runs/3"}]}},"comments":{"nodes":[]},"reviews":{"nodes":[]},"reviewThreads":{"nodes":[]}}}}}\n' "$head" "$head" "$state" "$head" "$state"
  ;;
*)
  echo "unsupported fake gh call: $*" >&2
  exit 1
  ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(strings.ReplaceAll(script, "DIR", dir)), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// FailedChecks covers a pull request opened from the PR pane whose checks keep failing: the session that was open starts on each failed run, once per run and three times in a row, after which a row says that Kaji stopped, and one switch turns it off.
func FailedChecks(t *testing.T) {
	forge := t.TempDir()
	push := func(commit string) {
		t.Helper()
		// A read in between must not find the file empty.
		tmp := filepath.Join(forge, "head.new")
		if err := os.WriteFile(tmp, []byte(commit), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(tmp, filepath.Join(forge, "head")); err != nil {
			t.Fatal(err)
		}
	}
	push("4f2c9e1")
	fakeChecksGitHubCLI(t, forge)

	// A short neutral path keeps the machine's temp directory out of screenshots.
	repo, err := os.MkdirTemp("/tmp", "widgets-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(repo) })
	origin := filepath.Join(t.TempDir(), "origin.git")
	fixture.RunGitT(t, repo, "init", "-b", "main")
	fixture.RunGitT(t, repo, "config", "user.name", "Kaji")
	fixture.RunGitT(t, repo, "config", "user.email", "kaji@example.com")
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repo, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("theme.go", "package main\n")
	fixture.RunGitT(t, repo, "add", "-A")
	fixture.RunGitT(t, repo, "commit", "-m", "initial")
	fixture.RunGitT(t, repo, "init", "--bare", "-b", "main", origin)
	fixture.RunGitT(t, repo, "remote", "add", "origin", origin)
	fixture.RunGitT(t, repo, "push", "-q", "-u", "origin", "main")
	fixture.RunGitT(t, repo, "checkout", "-q", "-b", "feat/dark-mode")
	fixture.RunGitT(t, repo, "push", "-q", "-u", "origin", "feat/dark-mode")

	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", ChangeRequestPollInterval: 200 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()
	cl := fixture.DialTestDaemon(t, d)
	// A metadata model that is not installed makes the generated commit message and PR text the daemon's fallbacks on any machine.
	cfg, err := cl.GetDaemonConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfg.MetadataGeneration.Providers = []protocol.MetadataGenerationProvider{{Provider: "metadata-not-installed"}}
	if _, err := cl.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
		Cwd:            repo,
		Title:          "Add dark mode",
		InitialSession: &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default", Title: "Add dark mode"},
		InitialPrompt:  "Add a dark theme",
	})
	if err != nil || res.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	if _, err := cl.WaitForFinish(ctx, res.Session.ID, 20000); err != nil {
		t.Fatal(err)
	}
	write("theme.go", "package main\n\nconst dark = true\n")

	start := func(size core.Size, idiom core.Idiom) *nsgotest.App {
		return nsgotest.Start(t, func(cx *core.Scope) core.Node {
			return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
		}, fixture.EnglishStorage(nil), nsgotest.Size(size.Width, size.Height), nsgotest.Environment(core.Environment{Locale: "en"}), nsgotest.Idiom(idiom))
	}
	app := start(core.Size{Width: 1280, Height: 820}, core.IdiomDesktop)
	app.WaitFor("id:ws-row-"+res.Workspace.ID, 20*time.Second)
	app.Press("id:ws-row-" + res.Workspace.ID)
	app.WaitFor("id:workspace-surface", 5*time.Second)
	app.WaitFor("id:assistant-message", 10*time.Second)

	// 1. The PR pane opens the pull request, and the session that was open follows it.
	fixture.ShowDocument(app, "git")
	app.WaitFor("id:ship-primary >> text:Commit, push & PR", 15*time.Second)
	app.Press("id:ship-primary")
	app.WaitFor("id:ship-result >> text:PR #12 ↗", 30*time.Second)
	app.WaitUntil(20*time.Second, func() bool {
		watches, err := cl.ListChangeRequestWatches(ctx, res.Session.ID)
		return err == nil && len(watches) == 1
	})
	fixture.ShowDocument(app, "chat")

	// 2. Its checks fail: the session starts on them. The same run is not told twice, the next commit's is.
	rows := func(name string) (ids []string) {
		t.Helper()
		page, err := cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{SessionID: res.Session.ID, Limit: 500})
		if err != nil {
			t.Fatal(err)
		}
		for _, r := range page.Rows {
			if r.Item.ToolName == name {
				ids = append(ids, r.Item.ID)
			}
		}
		return ids
	}
	if err := os.WriteFile(filepath.Join(forge, "failed"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	var reports []string
	for i, commit := range []string{"4f2c9e1", "8a03b5d", "c71e60f"} {
		push(commit)
		app.WaitUntil(20*time.Second, func() bool { reports = rows("checks_failed"); return len(reports) == i+1 })
		if _, err := cl.WaitForFinish(ctx, res.Session.ID, 20000); err != nil {
			t.Fatal(err)
		}
		if i > 0 {
			continue
		}
		app.WaitFor("id:event-"+reports[0]+" >> text:Checks failed on acme/widgets #12", 10*time.Second)
		app.Press("id:event-expand-" + reports[0])
		app.WaitFor("id:event-"+reports[0]+" >> text:unit-tests", 5*time.Second)
		app.Settle()
		app.Screenshot("failed-checks/report")
		app.Press("id:event-expand-" + reports[0])
	}

	// 3. After three in a row Kaji stops and says so, with the way to go on.
	push("e5d9a42")
	var stopped []string
	app.WaitUntil(20*time.Second, func() bool { stopped = rows("checks_given_up"); return len(stopped) == 1 })
	const notice = "text:The checks of acme/widgets #12 still fail after three tries. Write to the session to go on."
	app.WaitFor("id:event-"+stopped[0]+" >> "+notice, 10*time.Second)
	app.Settle()
	app.Screenshot("failed-checks/given-up")
	if got := rows("checks_failed"); len(got) != 3 {
		t.Fatalf("reported %d times, want 3", len(got))
	}

	phone := start(core.Size{Width: 390, Height: 844}, core.IdiomPhone)
	fixture.PressMobileTab(phone, "tab-spaces")
	fixture.RevealRow(phone, res.Workspace.ID)
	phone.Press("id:ws-row-" + res.Workspace.ID)
	phone.WaitFor("id:event-"+stopped[0]+" >> "+notice, 15*time.Second)
	phone.Settle()
	phone.Screenshot("failed-checks/phone")

	// 4. One switch turns the reports off.
	fixture.OpenSettingsSection(app, state.SettingsGeneral)
	app.Press("id:settings-automation")
	app.WaitFor("id:settings-failed-checks-switch", 3*time.Second)
	app.ScrollIntoView("id:settings-failed-checks-switch")
	app.Settle()
	app.Screenshot("failed-checks/settings")
	app.Press("id:settings-failed-checks-switch")
	app.WaitUntil(5*time.Second, func() bool { return !d.Config().SendFailedChecks })
}
