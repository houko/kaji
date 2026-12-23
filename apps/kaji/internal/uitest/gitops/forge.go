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
	"github.com/yldm-ai/kaji/packages/client"
)

func GitCheckoutOpsVisualAcceptance(t *testing.T) {
	app, _ := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)

	// Git pane: base branch picker and merge menu beside the branch switcher.
	fixture.ShowDocument(app, "git")
	app.WaitFor("id:pane-git", 3*time.Second)
	app.WaitFor("id:git-commit-graph", 5*time.Second)
	app.WaitFor("id:git-base-branch-select", 3*time.Second)
	app.Settle()
	app.Screenshot("git-checkout-ops/git-pane")

	// Rename the demo branch through the merge menu once the checkout status has loaded.
	app.WaitFor(`id:git-branch-select >> text:"main"`, 5*time.Second)
	app.Press("id:git-merge-menu")
	app.WaitFor("id:git-rename-branch", 3*time.Second)
	app.Press("id:git-rename-branch")
	app.WaitFor("id:git-rename-branch-input", 3*time.Second)
	app.Clear("id:git-rename-branch-input")
	app.Type("id:git-rename-branch-input", "feat/demo-rename")
	app.Press("id:git-rename-branch-submit")
	app.WaitForGone("id:git-rename-branch-input", 3*time.Second)
	app.WaitFor(`id:git-branch-select >> text:"feat/demo-rename"`, 5*time.Second)

	// With a feature branch checked out, merging with the base branch becomes available.
	app.Press("id:git-merge-menu")
	app.WaitFor("id:git-merge-from-base", 3*time.Second)
	app.Settle()
	app.Screenshot("git-checkout-ops/git-merge-menu")
	app.Key("escape")
	app.WaitForGone("id:git-merge-from-base", 3*time.Second)

	// Choosing a commit opens its diff under the graph.
	app.Press("text:feat: extract greeting helper for demo")
	app.WaitFor("id:git-commit-diff", 5*time.Second)
	app.WaitFor("id:git-commit-diff-viewer", 5*time.Second)
	app.Settle()
	app.Screenshot("git-checkout-ops/git-commit-diff")
	app.Press("id:git-commit-diff-close")
	app.WaitForGone("id:git-commit-diff", 3*time.Second)

	// Diff pane: the all-changes mode and the ignore-whitespace toggle.
	fixture.ShowDocument(app, "diff")
	app.WaitFor("id:diff-file-main.go >> id:diff-viewer", 5*time.Second)
	app.Press("id:diff-ignore-whitespace")
	app.WaitFor("id:diff-file-main.go >> id:diff-viewer-ignore-whitespace", 5*time.Second)
	app.Settle()
	app.Screenshot("git-checkout-ops/diff-pane")
}

// fakeGitHubCLI installs a `gh` stand-in on PATH that answers the forge reads the daemon makes with demo pull request data, so PR surfaces render without network access. PR #57 is a fork's: its head repository is forkURL, a local bare repository.
func fakeGitHubCLI(t *testing.T, forkURL string) {
	t.Helper()
	dir := t.TempDir()
	script := `#!/bin/sh
case "$1 $2" in
"pr view")
  cat <<'JSON'
{"number":42,"title":"Polish onboarding flow","body":"Tightens spacing on the welcome screen.","state":"OPEN","url":"https://github.com/acme/widgets/pull/42","isDraft":false,"headRefName":"feat/pr-demo","baseRefName":"main","mergeable":"MERGEABLE","author":{"login":"octo-dev"},"statusCheckRollup":[{"name":"build","status":"COMPLETED","conclusion":"SUCCESS","detailsUrl":"https://github.com/acme/widgets/actions/runs/1"},{"name":"unit-tests","status":"COMPLETED","conclusion":"FAILURE","detailsUrl":"https://github.com/acme/widgets/actions/runs/2"},{"name":"lint","status":"IN_PROGRESS","conclusion":"","detailsUrl":"https://github.com/acme/widgets/actions/runs/3"}]}
JSON
  ;;
"pr list")
  cat <<'JSON'
[{"number":42,"title":"Polish onboarding flow","body":"","state":"OPEN","url":"https://github.com/acme/widgets/pull/42","isDraft":false,"headRefName":"feat/pr-demo","baseRefName":"main","author":{"login":"octo-dev"},"updatedAt":"2026-11-30T10:00:00Z","statusCheckRollup":[]},{"number":57,"title":"Add dark mode tokens","body":"","state":"OPEN","url":"https://github.com/acme/widgets/pull/57","isDraft":false,"headRefName":"dark-tokens","baseRefName":"main","author":{"login":"fork-contributor"},"updatedAt":"2026-11-29T08:00:00Z","statusCheckRollup":[]}]
JSON
  ;;
"repo view")
  echo '{"owner":{"login":"acme"},"name":"widgets"}'
  ;;
"api graphql")
  case "$*" in
  *isCrossRepository*)
    echo '{"data":{"repository":{"pullRequest":{"number":57,"baseRefName":"main","headRefName":"dark-tokens","isCrossRepository":true,"headRepositoryOwner":{"login":"fork-contributor"},"headRepository":{"sshUrl":"","url":"FORK_URL"}}}}}'
    ;;
  *)
    cat <<'JSON'
{"data":{"repository":{"pullRequest":{"number":42,"reviewDecision":"CHANGES_REQUESTED","comments":{"nodes":[{"id":"IC_1","url":"https://github.com/acme/widgets/pull/42#issuecomment-1","body":"Thanks! Could you add a screenshot of the new layout?","createdAt":"2026-11-30T11:00:00Z","author":{"login":"design-lead"}}]},"reviews":{"nodes":[{"id":"PRR_1","url":"https://github.com/acme/widgets/pull/42#pullrequestreview-1","body":"Spacing looks good, one nit on the button.","state":"CHANGES_REQUESTED","submittedAt":"2026-11-30T12:00:00Z","author":{"login":"reviewer-a"}}]},"reviewThreads":{"nodes":[{"id":"PRRT_1","isResolved":false,"isOutdated":false,"path":"internal/ui/welcome.go","line":48,"startLine":null,"comments":{"nodes":[{"id":"PRRC_1","url":"https://github.com/acme/widgets/pull/42#discussion_r1","body":"Use the theme spacing token instead of 18.","createdAt":"2026-11-30T12:00:00Z","author":{"login":"reviewer-a"},"pullRequestReview":{"id":"PRR_1"}},{"id":"PRRC_2","url":"https://github.com/acme/widgets/pull/42#discussion_r2","body":"Done in the next commit.","createdAt":"2026-11-30T12:30:00Z","author":{"login":"octo-dev"},"pullRequestReview":{"id":"PRR_2"}}]}}]}}}}}
JSON
    ;;
  esac
  ;;
*)
  echo "unsupported fake gh call: $*" >&2
  exit 1
  ;;
esac
`
	script = strings.ReplaceAll(script, "FORK_URL", forkURL)
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func ChangeRequestsVisualAcceptance(t *testing.T) {
	forkDir := filepath.Join(t.TempDir(), "fork-contributor", "widgets.git")
	fakeGitHubCLI(t, forkDir)
	app, d := fixture.StartTestApp(t, 1280, 820)

	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)

	// Give the demo repository an origin that serves PR #57's head, as GitHub serves refs/pull/<n>/head.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	list, err := cl.ListWorkspaces(ctx, false)
	if err != nil || len(list) == 0 {
		t.Fatalf("list workspaces: %v %v", list, err)
	}
	demoDir := list[0].Cwd
	originDir := filepath.Join(t.TempDir(), "origin.git")
	fixture.RunGitT(t, demoDir, "init", "--bare", "-b", "main", originDir)
	fixture.RunGitT(t, demoDir, "init", "--bare", "-b", "main", forkDir)
	fixture.RunGitT(t, demoDir, "remote", "add", "origin", originDir)
	fixture.RunGitT(t, demoDir, "push", "origin", "main")
	fixture.RunGitT(t, demoDir, "push", originDir, "main:refs/pull/57/head")
	fixture.RunGitT(t, demoDir, "push", forkDir, "main:refs/heads/dark-tokens")

	// Move the demo checkout onto a feature branch so the daemon looks up its pull request.
	fixture.ShowDocument(app, "git")
	app.WaitFor("id:pane-git", 3*time.Second)
	app.Press("id:git-new-branch-btn")
	app.Type("id:git-new-branch-input", "feat/pr-demo")
	app.Key("enter")
	app.WaitFor("text:Polish onboarding flow", 8*time.Second)
	app.Settle()
	app.Screenshot("44-desktop-git-pr-card")

	// Pull request activity: per-check rows, a review and a comment. The review's thread is in the Review pane's comment column, which the card's thread line opens.
	app.Press("id:btn-git-pr-activity")
	app.WaitFor("id:git-pr-checks", 3*time.Second)
	app.WaitFor("id:pr-entry-PRR_1", 5*time.Second)
	app.WaitFor("id:git-pr-threads-review", 5*time.Second)
	app.Settle()
	app.Screenshot("46-desktop-git-pr-activity")
	app.Press("id:btn-pr-check-attach-unit-tests")
	app.Press("id:btn-git-pr-activity")
	app.WaitForGone("id:git-pr-activity", 3*time.Second)
	app.Press("id:git-pr-threads-review")
	app.WaitFor("id:pane-diff", 3*time.Second)
	app.WaitFor("id:review-comment-PRRT_1", 5*time.Second)
	app.WaitFor("text:Use the theme spacing token instead of 18.", 3*time.Second)
	fixture.ShowDocument(app, "git")
	app.WaitFor("id:pane-git", 3*time.Second)

	app.Press("id:git-open-prs-btn")
	app.WaitFor("id:git-open-prs-drawer", 3*time.Second)
	app.WaitFor("text:#57 Add dark mode tokens", 5*time.Second)
	app.Settle()
	app.Screenshot("45-desktop-git-open-prs")

	// Checking out a fork's PR creates an untrusted worktree workspace with scripts blocked until allowed.
	app.Press("id:btn-pr-checkout-57")
	app.WaitFor("id:untrusted-workspace-banner", 20*time.Second)
	app.WaitFor("text:fork-contributor/widgets", 3*time.Second)
	app.Settle()
	app.Screenshot("47-desktop-untrusted-pr-workspace")
	app.Press("id:btn-trust-workspace")
	app.WaitForGone("id:untrusted-workspace-banner", 5*time.Second)

	// The attached check reaches the chat composer as a context chip.
	fixture.ShowDocument(app, "chat")
	app.WaitFor("id:pane-chat", 3*time.Second)
	app.WaitFor("text:unit-tests", 3*time.Second)
}

func MultiForgeVisualAcceptance(t *testing.T) {
	fixture.UseDemoGitLabForge(t)
	app, _ := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)
	app.Settle()
	app.Screenshot("multi-forge-composer")

	// Pick an open merge request from the composer's "/" list. The composer loads the forge's items as it takes the focus, and a list asks for its rows once per query, so the query is typed again until they are in.
	const mr = "id:agent-composer-suggestions >> text:!9 Cool the engine with regenerative channels"
	app.Focus("id:agent-composer-input")
	app.WaitUntil(10*time.Second, func() bool {
		app.Clear("id:agent-composer")
		app.Type("id:agent-composer", "/9")
		return app.Exists(mr)
	})
	app.Screenshot("multi-forge-composer-picker")
	app.Press(mr)
	app.WaitFor("id:composer-forge-attachment-forge-change_request-9", 3*time.Second)

	// Pasting an issue URL of the same repository attaches the issue automatically.
	app.Type("id:agent-composer", "Fix https://gitlab.com/acme/rocket/-/issues/4 before release")
	app.WaitFor("id:composer-forge-attachment-forge-issue-4", 5*time.Second)
	app.Settle()
	app.Screenshot("multi-forge-composer-attached")

	app.Press("id:ws-header-more")
	app.Press("id:ws-more-tasks")
	app.Press("id:ws-more-tasks-github")
	app.WaitFor("id:pane-git", 3*time.Second)
	app.WaitFor("id:git-issues-section", 3*time.Second)
	app.WaitFor("id:git-issues-section >> text:Engine overheats on ascent", 5*time.Second)
	app.Settle()
	app.Screenshot("multi-forge-git-issues")

	app.Press("id:git-open-prs-btn")
	app.WaitFor("id:git-open-prs-drawer", 3*time.Second)
	app.WaitFor("id:git-open-prs-drawer >> text:!9 Cool the engine with regenerative channels", 5*time.Second)
	app.Settle()
	app.Screenshot("multi-forge-git-prs")
}
