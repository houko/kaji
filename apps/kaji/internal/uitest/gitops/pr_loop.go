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
)

// fakePRLoopGitHubCLI installs a `gh` stand-in for the PR write-back flow. Reads answer with demo pull request #42; GraphQL mutations piped through `--input -` are appended to stateDir/requests.log and flip markers that later timeline and snapshot reads reflect, as GitHub would.
func fakePRLoopGitHubCLI(t *testing.T, stateDir string) {
	t.Helper()
	dir := t.TempDir()
	script := `#!/bin/sh
STATE="STATE_DIR"
case "$1 $2" in
"pr view")
  cat <<'JSON'
{"number":42,"title":"Polish onboarding flow","body":"Tightens spacing on the welcome screen.","state":"OPEN","url":"https://github.com/acme/widgets/pull/42","isDraft":false,"headRefName":"feat/pr-demo","baseRefName":"main","mergeable":"CONFLICTING","mergeStateStatus":"DIRTY","author":{"login":"octo-dev"},"statusCheckRollup":[{"name":"build","status":"COMPLETED","conclusion":"SUCCESS","detailsUrl":"https://github.com/acme/widgets/actions/runs/1"},{"name":"unit-tests","status":"COMPLETED","conclusion":"FAILURE","detailsUrl":"https://github.com/acme/widgets/actions/runs/2"}]}
JSON
  ;;
"pr list")
  echo '[]'
  ;;
"repo view")
  echo '{"owner":{"login":"acme"},"name":"widgets"}'
  ;;
"api graphql")
  case "$*" in
  *--input*)
    body=$(cat)
    printf '%s\n' "$body" >> "$STATE/requests.log"
    case "$body" in
    *unresolveReviewThread*) rm -f "$STATE/resolved"; echo '{"data":{}}' ;;
    *resolveReviewThread*) touch "$STATE/resolved"; echo '{"data":{}}' ;;
    *addPullRequestReviewThreadReply*) touch "$STATE/replied"; echo '{"data":{}}' ;;
    *addPullRequestReview*) echo '{"data":{}}' ;;
    *) echo '{"data":{"repository":{"pullRequest":{"id":"PR_kwDO42"}}}}' ;;
    esac
    ;;
  *headRefOid*)
    printf 'HTTP/2.0 200 OK\r\nContent-Type: application/json\r\n\r\n'
    echo '{"data":{"repository":{"pullRequest":{"state":"OPEN","headRefOid":"4f2c9e1","reviewDecision":"CHANGES_REQUESTED","mergeable":"CONFLICTING","mergeStateStatus":"DIRTY","statusCheckRollup":{"state":"FAILURE","contexts":{"nodes":[{"__typename":"CheckRun","id":"CR2","name":"unit-tests","status":"COMPLETED","conclusion":"FAILURE","detailsUrl":"https://github.com/acme/widgets/actions/runs/2"}]}},"comments":{"nodes":[]},"reviews":{"nodes":[]},"reviewThreads":{"nodes":[{"id":"PRRT_1","isResolved":false,"comments":{"nodes":[]}}]}}}}}'
    ;;
  *)
    resolved=false
    [ -f "$STATE/resolved" ] && resolved=true
    reply=''
    [ -f "$STATE/replied" ] && reply=',{"id":"PRRC_3","url":"https://github.com/acme/widgets/pull/42#discussion_r3","body":"Switched to theme.Spacing.Md.","createdAt":"2026-11-30T13:00:00Z","author":{"login":"octo-dev"},"pullRequestReview":{"id":"PRR_3"}}'
    printf '{"data":{"repository":{"pullRequest":{"number":42,"reviewDecision":"CHANGES_REQUESTED","comments":{"nodes":[{"id":"IC_1","url":"https://github.com/acme/widgets/pull/42#issuecomment-1","body":"Thanks! Could you add a screenshot of the new layout?","createdAt":"2026-11-30T11:00:00Z","author":{"login":"design-lead"}}]},"reviews":{"nodes":[{"id":"PRR_1","url":"https://github.com/acme/widgets/pull/42#pullrequestreview-1","body":"Spacing looks good, one nit on the button.","state":"CHANGES_REQUESTED","submittedAt":"2026-11-30T12:00:00Z","author":{"login":"reviewer-a"}}]},"reviewThreads":{"nodes":[{"id":"PRRT_1","isResolved":%s,"isOutdated":false,"path":"internal/ui/welcome.go","line":48,"startLine":null,"comments":{"nodes":[{"id":"PRRC_1","url":"https://github.com/acme/widgets/pull/42#discussion_r1","body":"Use the theme spacing token instead of 18.","createdAt":"2026-11-30T12:00:00Z","author":{"login":"reviewer-a"},"pullRequestReview":{"id":"PRR_1"}}%s]}},{"id":"PRRT_2","isResolved":false,"isOutdated":false,"path":"internal/ui/footer.go","line":12,"startLine":null,"comments":{"nodes":[{"id":"PRRC_2","url":"https://github.com/acme/widgets/pull/42#discussion_r2","body":"This label wraps on narrow windows.","createdAt":"2026-11-30T12:10:00Z","author":{"login":"reviewer-b"},"pullRequestReview":null}]}}]}}}}}\n' "$resolved" "$reply"
    ;;
  esac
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

func prLoopRequests(t *testing.T, stateDir string) string {
	t.Helper()
	b, _ := os.ReadFile(filepath.Join(stateDir, "requests.log"))
	return string(b)
}

func waitForPRLoopRequest(t *testing.T, stateDir, want string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(prLoopRequests(t, stateDir), want) {
		if time.Now().After(deadline) {
			t.Fatalf("no forge request containing %q; got:\n%s", want, prLoopRequests(t, stateDir))
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func PRLoopVisualAcceptance(t *testing.T) {
	stateDir := t.TempDir()
	fakePRLoopGitHubCLI(t, stateDir)
	app, d := fixture.StartTestApp(t, 1280, 860)

	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)

	cl := fixture.DialTestDaemon(t, d)
	// The context spans the whole flow below, which takes well over 20 seconds on a slower -target machine.
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	wss, err := cl.ListWorkspaces(ctx, false)
	if err != nil || len(wss) == 0 {
		t.Fatalf("list workspaces: %v", err)
	}
	demoDir := wss[0].Cwd
	sessions, err := cl.ListSessions(ctx, wss[0].ID, false)
	if err != nil || len(sessions) == 0 {
		t.Fatalf("list sessions: %v", err)
	}
	sessionID := sessions[0].ID
	originDir := filepath.Join(t.TempDir(), "origin.git")
	fixture.RunGitT(t, demoDir, "init", "--bare", "-b", "main", originDir)
	fixture.RunGitT(t, demoDir, "remote", "add", "origin", originDir)
	fixture.RunGitT(t, demoDir, "push", "origin", "main")

	// A feature branch with one commit, so its pull request has activity and branch mode has a diff to review.
	fixture.ShowDocument(app, "git")
	app.WaitFor("id:pane-git", 3*time.Second)
	app.Press("id:git-new-branch-btn")
	app.Type("id:git-new-branch-input", "feat/pr-demo")
	app.Key("enter")
	app.WaitFor("text:Polish onboarding flow", 8*time.Second)
	fixture.RunGitT(t, demoDir, "add", "-A")
	fixture.RunGitT(t, demoDir, "commit", "-m", "Tune welcome spacing")

	// The PR card's thread line opens the Review pane's comment column on the review threads.
	app.WaitFor("id:git-pr-threads-review", 5*time.Second)
	app.Press("id:git-pr-threads-review")
	app.WaitFor("id:pane-diff", 3*time.Second)
	app.WaitFor("id:review-comment-PRRT_1", 5*time.Second)
	app.WaitFor("id:btn-pr-thread-resolve-PRRT_1", 3*time.Second)
	app.ScrollIntoView("id:btn-pr-thread-resolve-PRRT_1")
	app.Settle()
	app.Screenshot("pr-loop/activity-thread-actions")

	// Reply: the reply shows at once and stays after the timeline reloads with the posted comment. With the sidebar shown the Review pane is too narrow for the comment column beside the diff, so the column sits under it with a list some 45 points tall, which the reply's field, 56 points tall, covers once it opens. Under -target a step reaches the Send button below it with trackpad gestures over the list's middle, which the multiline field takes, so the list never moves and the press lands off the list. Hiding the sidebar, as a reader of a narrow window does, puts the column beside the diff at the pane's full height.
	app.Press("id:btn-toggle-sidebar")
	app.WaitForGone("id:left-sidebar", 3*time.Second)
	app.Press("id:btn-pr-thread-reply-PRRT_1")
	app.WaitFor("id:pr-thread-reply-input-PRRT_1", 3*time.Second)
	app.Type("id:pr-thread-reply-input-PRRT_1", "Switched to theme.Spacing.Md.")
	app.ScrollIntoView("id:btn-pr-thread-send-PRRT_1")
	app.Settle()
	app.Screenshot("pr-loop/thread-reply")
	app.Press("id:btn-pr-thread-send-PRRT_1")
	app.WaitFor("text:Switched to theme.Spacing.Md.", 3*time.Second)
	waitForPRLoopRequest(t, stateDir, `"threadId":"PRRT_1"`)
	if log := prLoopRequests(t, stateDir); !strings.Contains(log, "addPullRequestReviewThreadReply") || !strings.Contains(log, `"body":"Switched to theme.Spacing.Md."`) {
		t.Fatalf("reply request:\n%s", log)
	}
	app.WaitForGone("id:pr-thread-reply-input-PRRT_1", 3*time.Second)
	app.Press("id:btn-toggle-sidebar")
	app.WaitFor("id:left-sidebar", 3*time.Second)

	// Resolve flips to Unresolve and the thread is badged resolved; Unresolve reopens it. The thread's actions stay disabled until the app hears back from gh, which comes after gh has logged the request.
	app.WaitUntil(5*time.Second, func() bool { return app.Enabled("id:btn-pr-thread-resolve-PRRT_1") })
	app.Press("id:btn-pr-thread-resolve-PRRT_1")
	app.WaitFor("id:btn-pr-thread-unresolve-PRRT_1", 5*time.Second)
	waitForPRLoopRequest(t, stateDir, "resolveReviewThread(input")
	app.WaitUntil(5*time.Second, func() bool { return app.Enabled("id:btn-pr-thread-unresolve-PRRT_1") })
	app.ScrollIntoView("id:btn-pr-thread-unresolve-PRRT_1")
	app.Settle()
	app.Screenshot("pr-loop/thread-resolved")
	app.Press("id:btn-pr-thread-unresolve-PRRT_1")
	app.WaitFor("id:btn-pr-thread-resolve-PRRT_1", 5*time.Second)
	waitForPRLoopRequest(t, stateDir, "unresolveReviewThread")

	// Review form, in the PR pane's activity: a change request with a summary.
	fixture.ShowDocument(app, "git")
	app.WaitFor("id:pane-git", 3*time.Second)
	app.Press("id:btn-git-pr-activity")
	app.WaitFor("id:git-pr-activity", 3*time.Second)
	app.Press("id:btn-pr-review")
	app.WaitFor("id:pr-review-form", 3*time.Second)
	app.Type("id:pr-review-body", "Please split the footer change into its own PR.")
	app.Press("id:pr-review-event")
	app.Press("id:pr-review-event-2")
	app.ScrollIntoView("id:btn-pr-review-submit")
	app.Settle()
	app.Screenshot("pr-loop/review-form")
	app.Press("id:btn-pr-review-submit")
	app.WaitForGone("id:pr-review-form", 5*time.Second)
	waitForPRLoopRequest(t, stateDir, `"event":"REQUEST_CHANGES"`)
	if log := prLoopRequests(t, stateDir); !strings.Contains(log, `"pullRequestId":"PR_kwDO42"`) {
		t.Fatalf("review request:\n%s", log)
	}

	// Hand a thread to the session from the comment column; the session's answer links the PR to its tab.
	fixture.ShowDocument(app, "diff")
	app.WaitFor("id:review-comment-PRRT_2", 5*time.Second)
	app.ScrollIntoView("id:btn-pr-thread-session-PRRT_2")
	app.Settle()
	app.Screenshot("pr-loop/queue-for-session")
	app.Press("id:btn-pr-thread-session-PRRT_2")
	app.WaitFor("id:pane-chat", 3*time.Second)
	app.WaitFor("id:session-pr-badge-"+sessionID, 20*time.Second)
	app.WaitFor("id:session-pr-attention-"+sessionID, 10*time.Second)
	refs, err := cl.ListSessionPRRefs(ctx, sessionID)
	if err != nil || len(refs) != 1 || refs[0].URL != "https://github.com/acme/widgets/pull/42" || refs[0].Status == nil || !refs[0].Status.HasConflict() || refs[0].Status.UnresolvedThreads != 1 {
		t.Fatalf("session PR refs: %+v %v", refs, err)
	}
	app.Settle()
	app.Screenshot("pr-loop/session-pr-badge")

	// Branch mode: inline diff comments go to the pull request as one review.
	fixture.ShowDocument(app, "diff")
	app.WaitFor("id:pane-diff", 3*time.Second)
	app.Press("id:diff-mode-select")
	app.Press("id:diff-scope-branch_base")
	app.WaitFor("id:diff-file-main.go >> id:diff-viewer", 5*time.Second)
	app.Press("id:review-comments-filter-all")
	app.Press("id:btn-diff-add-comment")
	app.WaitFor("id:diff-comment-input", 3*time.Second)
	app.Type("id:diff-comment-input", "Keep this constant next to the theme tokens.")
	app.Press("id:diff-comment-save")
	app.WaitFor("id:review-comments >> text:Keep this constant next to the theme tokens.", 3*time.Second)
	app.Press("id:btn-send-review-to")
	app.WaitFor("id:review-send-pr-review", 3*time.Second)
	app.Settle()
	app.Screenshot("pr-loop/diff-post-pr-review")
	app.Press("id:review-send-pr-review")
	app.WaitForGone("text:Keep this constant next to the theme tokens.", 5*time.Second)
	waitForPRLoopRequest(t, stateDir, `"body":"Keep this constant next to the theme tokens."`)
	if log := prLoopRequests(t, stateDir); !strings.Contains(log, `"side":"RIGHT"`) || !strings.Contains(log, `"event":"COMMENT"`) {
		t.Fatalf("diff review request:\n%s", log)
	}
}
