//go:build !js

package git

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func writeRepoFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestFindPRTemplateRejectsEscapes(t *testing.T) {
	repo := t.TempDir()
	outside := t.TempDir()
	writeRepoFile(t, filepath.Join(outside, "pull_request_template.md"), "stolen\n")
	writeRepoFile(t, filepath.Join(repo, ".env"), "TOKEN=secret\n")

	// A linked .github directory and a linked template file both point away from the checkout's own text, so neither is read.
	if err := os.Symlink(outside, filepath.Join(repo, ".github")); err != nil {
		t.Fatal(err)
	}
	writeRepoFile(t, filepath.Join(repo, ".gitea", "keep"), "")
	if err := os.Symlink(filepath.Join(repo, ".env"), filepath.Join(repo, ".gitea", "pull_request_template.md")); err != nil {
		t.Fatal(err)
	}
	if got := findPRTemplate(repo, "github"); got != "" {
		t.Fatalf("symlinked templates must be skipped, got %q", got)
	}

	// An oversized or blank template is skipped and the next candidate wins.
	writeRepoFile(t, filepath.Join(repo, "pull_request_template.md"), strings.Repeat("x", prTemplateMaxBytes+1))
	writeRepoFile(t, filepath.Join(repo, "PULL_REQUEST_TEMPLATE.md"), "  \n")
	writeRepoFile(t, filepath.Join(repo, "docs", "pull_request_template.md"), "## Summary\n\n## Testing\n")
	if got := findPRTemplate(repo, "github"); got != "## Summary\n\n## Testing\n" {
		t.Fatalf("template = %q", got)
	}

	// GitLab prefers its merge request templates; other forges ignore them.
	writeRepoFile(t, filepath.Join(repo, ".gitlab", "merge_request_templates", "Default.md"), "## What does this MR do?\n")
	if got := findPRTemplate(repo, "gitlab"); got != "## What does this MR do?\n" {
		t.Fatalf("GitLab template = %q", got)
	}
	if got := findPRTemplate(repo, "gitea"); got != "## Summary\n\n## Testing\n" {
		t.Fatalf("Gitea template = %q", got)
	}
	if findPRTemplate("", "github") != "" || findPRTemplate(filepath.Join(repo, "missing"), "github") != "" {
		t.Fatal("a missing root has no template")
	}
}

func TestCreateChangeRequestDefaultsBodyToTemplate(t *testing.T) {
	repo, head := newForgeRepo(t, "https://gitlab.com/acme/rocket.git", "feature/boost")
	writeRepoFile(t, filepath.Join(repo, ".gitlab", "merge_request_template.md"), "## Why\n")
	fake := installFakeForgeCLI(t, map[string]string{
		"glab mr create":         "https://gitlab.com/acme/rocket/-/merge_requests/7\n",
		"glab mr view 7 -F json": strings.Replace(gitlabMRJSON, "%s", head, 1),
		"glab api":               `[]`,
	}, nil)
	if _, err := NewService().CreateChangeRequest(context.Background(), repo, "Add boosters", "", "main", false); err != nil {
		t.Fatal(err)
	}
	if !fake.called("glab mr create --title Add boosters --description ## Why\n --source-branch feature/boost") {
		t.Fatalf("a blank body must start from the template: %v", fake.calls)
	}
}

func TestMergeRefusesMovedHead(t *testing.T) {
	repo, _ := newForgeRepo(t, "https://gitlab.com/acme/rocket.git", "feature/boost")
	head := "4f2c9d1e8b7a6c5d4e3f2a1b0c9d8e7f6a5b4c3d"
	fake := installFakeForgeCLI(t, map[string]string{
		"glab mr view 7 -F json": strings.Replace(gitlabMRJSON, "%s", head, 1),
		"glab api":               `[]`,
		"glab mr merge":          "",
	}, nil)
	svc := NewService()
	ctx := context.Background()

	err := svc.MergeChangeRequest(ctx, repo, 7, "squash", "0123456789abcdef")
	if !errors.Is(err, ErrHeadMoved) || !strings.Contains(err.Error(), head) {
		t.Fatalf("merge at a moved head: %v", err)
	}
	if fake.called("glab mr merge") {
		t.Fatal("a moved head must not be merged")
	}
	if err := svc.MergeChangeRequest(ctx, repo, 7, "squash", "4f2c9d"); err == nil || errors.Is(err, ErrHeadMoved) {
		t.Fatalf("a too-short expected head must be rejected before reading: %v", err)
	}

	// The reviewed head, even abbreviated, merges and pins the full SHA so GitLab re-checks it atomically.
	if err := svc.MergeChangeRequest(ctx, repo, 7, "squash", "4F2C9D1E"); err != nil {
		t.Fatal(err)
	}
	if !fake.called("glab mr merge 7 --auto-merge=false --yes --squash --sha " + head) {
		t.Fatalf("merge args: %v", fake.calls)
	}
	// A rebase rewrites the head before merging, so only the check before it applies.
	if err := svc.MergeChangeRequest(ctx, repo, 7, "rebase", head); err != nil {
		t.Fatal(err)
	}
	if !fake.called("glab mr merge 7 --auto-merge=false --yes --rebase") || fake.called("glab mr merge 7 --auto-merge=false --yes --rebase --sha") {
		t.Fatalf("rebase merge args: %v", fake.calls)
	}
}

func TestApproveRefusesMovedHead(t *testing.T) {
	repo, _ := newForgeRepo(t, "https://gitlab.com/acme/rocket.git", "feature/boost")
	head := "4f2c9d1e8b7a6c5d4e3f2a1b0c9d8e7f6a5b4c3d"
	installFakeForgeCLI(t, map[string]string{
		"glab mr view 7 -F json": strings.Replace(gitlabMRJSON, "%s", head, 1),
		"glab api":               `[]`,
	}, nil)
	f := installFakeForgeInput(t, func(recordedRequest) (string, error) { return `{}`, nil })
	svc := NewService()
	ctx := context.Background()
	err := svc.SubmitChangeRequestReview(ctx, protocol.ForgePRReviewRequest{Cwd: repo, Number: 7, Event: protocol.PRReviewApprove, ExpectedHeadSHA: "aaaaaaaaaaaa"})
	if !errors.Is(err, ErrHeadMoved) {
		t.Fatalf("approval at a moved head: %v", err)
	}
	if len(f.requests()) != 0 {
		t.Fatalf("nothing may be posted for a moved head: %+v", f.requests())
	}
	if err := svc.SubmitChangeRequestReview(ctx, protocol.ForgePRReviewRequest{Cwd: repo, Number: 7, Event: protocol.PRReviewApprove, ExpectedHeadSHA: head[:12]}); err != nil {
		t.Fatal(err)
	}
	reqs := f.requests()
	if len(reqs) != 1 || reqs[0].Args[len(reqs[0].Args)-1] != "projects/:fullpath/merge_requests/7/approve" || !reflect.DeepEqual(reqs[0].Body, map[string]any{"sha": head}) {
		t.Fatalf("approval request: %+v", reqs)
	}
}

func TestTailLogLines(t *testing.T) {
	var b strings.Builder
	for i := range 3000 {
		fmt.Fprintf(&b, "line %d\n", i)
	}
	tail, truncated := tailLogLines(b.String(), 50)
	if !truncated || strings.Count(tail, "\n") != 49 || !strings.HasSuffix(tail, "line 2999") || !strings.HasPrefix(tail, "line 2950") {
		t.Fatalf("50-line tail: truncated=%v %q", truncated, tail)
	}
	tail, truncated = tailLogLines(b.String(), 2000)
	if !truncated || strings.Count(tail, "\n") != 1999 {
		t.Fatalf("2000 lines must fit the scaled byte budget, got %d lines", strings.Count(tail, "\n")+1)
	}
	// A client asking the check details RPC for more than the maximum gets the maximum.
	if tail, _ = tailLogLines(b.String(), 1<<40); strings.Count(tail, "\n") != 1999 {
		t.Fatalf("an oversized tail must be capped at 2000 lines, got %d", strings.Count(tail, "\n")+1)
	}
	if tail, truncated = tailLogLines("only\n", 0); truncated || tail != "only" {
		t.Fatalf("short log: %q %v", tail, truncated)
	}
}

func TestChangeRequestCILogsTailsFailingJobs(t *testing.T) {
	repo, head := newForgeRepo(t, "https://gitlab.com/acme/rocket.git", "feature/boost")
	var trace strings.Builder
	for i := range 500 {
		fmt.Fprintf(&trace, "line %d\n", i)
	}
	fake := installFakeForgeCLI(t, map[string]string{
		"glab mr view 7 -F json": strings.Replace(gitlabMRJSON, "%s", head, 1),
		"glab api projects/42/pipelines/900/jobs": `[
			{"id":91,"name":"unit","stage":"test","status":"failed","web_url":"https://gitlab.com/acme/rocket/-/jobs/91"},
			{"id":92,"name":"lint","stage":"test","status":"success","web_url":"https://gitlab.com/acme/rocket/-/jobs/92"},
			{"id":93,"name":"e2e","stage":"test","status":"failed"}
		]`,
		"glab api projects/acme%2Frocket/jobs/91/trace": trace.String(),
	}, nil)
	logs, err := NewService().ChangeRequestCILogs(context.Background(), protocol.CILogsRequest{Cwd: repo, Number: 7, TailLines: 40})
	if err != nil {
		t.Fatal(err)
	}
	if logs.Number != 7 || logs.HeadSHA != head || len(logs.Checks) != 2 {
		t.Fatalf("logs = %+v", logs)
	}
	unit := logs.Checks[0]
	if unit.Name != "test / unit" || !unit.Truncated || strings.Count(unit.Log, "\n") != 39 || !strings.HasSuffix(unit.Log, "line 499") {
		t.Fatalf("unit log: %+v", unit)
	}
	if e2e := logs.Checks[1]; e2e.Log != "" || !strings.Contains(e2e.Detail, "job URL") {
		t.Fatalf("a check without a job URL explains the missing log: %+v", e2e)
	}
	if fake.called("glab api projects/acme%2Frocket/jobs/92") {
		t.Fatal("passing checks are not read")
	}

	// A named check is read even when it passed; an unknown name lists the checks.
	if _, err := NewService().ChangeRequestCILogs(context.Background(), protocol.CILogsRequest{Cwd: repo, Number: 7, Check: "docs"}); err == nil || !strings.Contains(err.Error(), "test / lint") {
		t.Fatalf("unknown check: %v", err)
	}
}

func TestGitLabReviewThreadsAndDetail(t *testing.T) {
	repo, head := newForgeRepo(t, "https://gitlab.com/acme/rocket.git", "feature/boost")
	installFakeForgeCLI(t, map[string]string{
		"glab mr view 7 -F json":                  strings.Replace(gitlabMRJSON, "%s", head, 1),
		"glab api projects/42/pipelines/900/jobs": `[]`,
		"glab api projects/:fullpath/merge_requests/7/discussions": `[
			{"id":"d1","notes":[{"id":1,"body":"Rename this","resolvable":true,"resolved":false,"created_at":"2026-11-30T10:00:00Z","author":{"username":"ada"},"position":{"new_path":"fuel.go","new_line":12}},{"id":2,"body":"Done","resolvable":true,"resolved":false,"author":{"username":"lin"}}]},
			{"id":"d2","notes":[{"id":3,"body":"Typo","resolvable":true,"resolved":true,"author":{"username":"ada"},"position":{"old_path":"old.go","old_line":4}}]},
			{"id":"d3","notes":[{"id":4,"body":"Looks good overall","resolvable":false,"author":{"username":"ada"}}]},
			{"id":"d4","notes":[{"id":5,"body":"changed the description","system":true}]}
		]`,
	}, nil)
	svc := NewService()
	detail, err := svc.ReadChangeRequestDetail(context.Background(), repo, 7, false)
	if err != nil {
		t.Fatal(err)
	}
	if detail.HeadSHA != head || detail.Forge != "gitlab" || len(detail.Threads) != 1 {
		t.Fatalf("detail = %+v", detail)
	}
	th := detail.Threads[0]
	if th.ID != "d1" || th.Path != "fuel.go" || th.Line != 12 || th.IsResolved || len(th.Comments) != 2 || th.Comments[1].Author != "lin" {
		t.Fatalf("thread = %+v", th)
	}
	all, err := svc.ReadChangeRequestDetail(context.Background(), repo, 7, true)
	if err != nil || len(all.Threads) != 2 || !all.Threads[1].IsResolved || all.Threads[1].Path != "old.go" || all.Threads[1].Line != 4 {
		t.Fatalf("with resolved threads: %+v %v", all.Threads, err)
	}
}

func TestForgeCommentStateAndUpdateWrites(t *testing.T) {
	ctx := context.Background()

	// GitHub: conversation comments and issue state go through the REST API with JSON bodies.
	installFakeForgeCLI(t, map[string]string{
		"gh issue view 5": `{"number":5,"title":"Crash","state":"CLOSED","url":"https://github.com/acme/widgets/issues/5"}`,
	}, nil)
	gh, _ := newForgeRepo(t, "https://github.com/acme/widgets.git", "feat/x")
	f := installFakeForgeInput(t, func(recordedRequest) (string, error) { return `{}`, nil })
	svc := NewService()
	if err := svc.CommentOnForgeItem(ctx, protocol.ForgeCommentRequest{Cwd: gh, Kind: protocol.ForgeItemIssue, Number: 5, Body: " Reproduced on main. "}); err != nil {
		t.Fatal(err)
	}
	issue, err := svc.SetForgeIssueState(ctx, protocol.ForgeIssueStateRequest{Cwd: gh, Number: 5, State: "Closed"})
	if err != nil || issue.State != "closed" || issue.Provider != "github" {
		t.Fatalf("issue = %+v %v", issue, err)
	}
	reqs := f.requests()
	if len(reqs) != 2 ||
		strings.Join(reqs[0].Args, " ") != "api --method POST repos/acme/widgets/issues/5/comments --input -" || reqs[0].Body["body"] != "Reproduced on main." ||
		strings.Join(reqs[1].Args, " ") != "api --method PATCH repos/acme/widgets/issues/5 --input -" || reqs[1].Body["state"] != "closed" {
		t.Fatalf("GitHub requests: %+v", reqs)
	}
	if err := svc.CommentOnForgeItem(ctx, protocol.ForgeCommentRequest{Cwd: gh, Kind: protocol.ForgeItemIssue, Number: 5}); err == nil {
		t.Fatal("an empty comment must be rejected")
	}
	if _, err := svc.SetForgeIssueState(ctx, protocol.ForgeIssueStateRequest{Cwd: gh, Number: 5, State: "merged"}); err == nil {
		t.Fatal("issues are only opened or closed")
	}

	// GitLab: merge request edits map onto its field names and state events.
	repo, head := newForgeRepo(t, "https://gitlab.com/acme/rocket.git", "feature/boost")
	installFakeForgeCLI(t, map[string]string{
		"glab mr view 7 -F json": strings.Replace(gitlabMRJSON, "%s", head, 1),
		"glab api":               `[]`,
	}, nil)
	f = installFakeForgeInput(t, func(recordedRequest) (string, error) { return `{}`, nil })
	body := "New description"
	pr, err := svc.UpdateChangeRequest(ctx, protocol.ChangeRequestUpdateRequest{Cwd: repo, Number: 7, Title: " Add boosters ", Body: &body, State: "closed"})
	if err != nil || pr.Number != 7 {
		t.Fatalf("update: %+v %v", pr, err)
	}
	if err := svc.CommentOnForgeItem(ctx, protocol.ForgeCommentRequest{Cwd: repo, Kind: protocol.ForgeItemChangeRequest, Number: 7, Body: "Rebased."}); err != nil {
		t.Fatal(err)
	}
	reqs = f.requests()
	if len(reqs) != 2 || reqs[0].Args[len(reqs[0].Args)-1] != "projects/:fullpath/merge_requests/7" ||
		!reflect.DeepEqual(reqs[0].Body, map[string]any{"title": "Add boosters", "description": "New description", "state_event": "close"}) ||
		reqs[1].Args[len(reqs[1].Args)-1] != "projects/:fullpath/merge_requests/7/notes" {
		t.Fatalf("GitLab requests: %+v", reqs)
	}
	if _, err := svc.UpdateChangeRequest(ctx, protocol.ChangeRequestUpdateRequest{Cwd: repo, Number: 7}); err == nil {
		t.Fatal("an empty update must be rejected")
	}

	// Gitea: tea api exits 0 on HTTP errors, so an error object in the response fails the write.
	gitea, _ := newForgeRepo(t, "https://codeberg.org/acme/rocket.git", "fix/fuel")
	installFakeForgeCLI(t, nil, nil)
	installFakeForgeInput(t, func(r recordedRequest) (string, error) {
		return `{"message":"issue does not exist","url":"https://codeberg.org/api/swagger"}`, nil
	})
	if err := svc.CommentOnForgeItem(ctx, protocol.ForgeCommentRequest{Cwd: gitea, Kind: protocol.ForgeItemIssue, Number: 99, Body: "ping"}); err == nil || err.Error() != "issue does not exist" {
		t.Fatalf("Gitea error body: %v", err)
	}
}

func TestIsPrivateFile(t *testing.T) {
	repo, _ := newForgeRepo(t, "https://github.com/acme/widgets.git", "feat/x")
	ctx := context.Background()
	svc := NewService()
	writeRepoFile(t, filepath.Join(repo, ".kaji", "issue-prompt"), "mine\n")
	if svc.IsPrivateFile(ctx, repo, ".kaji/issue-prompt") {
		t.Fatal("a file git does not ignore is not private")
	}
	writeRepoFile(t, filepath.Join(repo, ".gitignore"), ".kaji/\n")
	if !svc.IsPrivateFile(ctx, repo, ".kaji/issue-prompt") {
		t.Fatal("an ignored untracked file is private")
	}
	if _, err := runGit(ctx, repo, "add", "-f", ".kaji/issue-prompt"); err != nil {
		t.Fatal(err)
	}
	if svc.IsPrivateFile(ctx, repo, ".kaji/issue-prompt") {
		t.Fatal("a tracked file is never private, even when ignored")
	}
}

// TestGitLabReadsEveryDiscussion follows a merge request with more discussions than one page of GitLab's answer holds, the notes GitLab writes itself included.
func TestGitLabReadsEveryDiscussion(t *testing.T) {
	system := `{"id":"s","notes":[{"id":1,"system":true}]}`
	page := "[" + strings.TrimSuffix(strings.Repeat(system+",", 100), ",") + "]"
	last := `[{"id":"d1","notes":[{"id":7,"body":"Please rename","resolvable":true,"author":{"username":"ana"}}]}]`
	installFakeForgeCLI(t, map[string]string{
		"glab api projects/:fullpath/merge_requests/7/discussions?per_page=100":         page,
		"glab api projects/:fullpath/merge_requests/7/discussions?per_page=100&page=2":  last,
		"glab api projects/team%2Fapp/merge_requests/7":                                 `{"iid":7,"state":"opened"}`,
		"glab api projects/team%2Fapp/merge_requests/7/discussions?per_page=100":        page,
		"glab api projects/team%2Fapp/merge_requests/7/discussions?per_page=100&page=2": last,
	}, nil)
	threads, err := gitlabForge{}.ReviewThreads(context.Background(), t.TempDir(), 7)
	if err != nil || len(threads) != 1 || threads[0].ID != "d1" {
		t.Errorf("threads = %+v, %v", threads, err)
	}
	snap, err := gitlabForge{}.WatchSnapshot(context.Background(), protocol.ChangeRequestRef{Host: "gitlab.com", ProjectPath: "team/app", Number: 7})
	if err != nil || len(snap.Activity) != 1 {
		t.Errorf("activity = %+v, %v", snap.Activity, err)
	}
}
