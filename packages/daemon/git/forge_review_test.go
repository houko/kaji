//go:build !js

package git

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// recordedRequest is one forge CLI call that piped a JSON body.
type recordedRequest struct {
	Bin  string
	Args []string
	Body map[string]any
}

// fakeForgeInput answers piped forge API requests from respond and records each request with its decoded body.
type fakeForgeInput struct {
	mu      sync.Mutex
	reqs    []recordedRequest
	respond func(r recordedRequest) (string, error)
}

func installFakeForgeInput(t *testing.T, respond func(r recordedRequest) (string, error)) *fakeForgeInput {
	t.Helper()
	f := &fakeForgeInput{respond: respond}
	prev := forgeCLIInput
	forgeCLIInput = func(_ context.Context, _ string, bin string, stdin []byte, args ...string) (string, error) {
		r := recordedRequest{Bin: bin, Args: args}
		if err := json.Unmarshal(stdin, &r.Body); err != nil {
			t.Fatalf("request body is not JSON: %s", stdin)
		}
		f.mu.Lock()
		f.reqs = append(f.reqs, r)
		f.mu.Unlock()
		return f.respond(r)
	}
	t.Cleanup(func() { forgeCLIInput = prev })
	return f
}

func (f *fakeForgeInput) requests() []recordedRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]recordedRequest(nil), f.reqs...)
}

func graphQLQuery(r recordedRequest) string { s, _ := r.Body["query"].(string); return s }

func graphQLVars(r recordedRequest) map[string]any {
	v, _ := r.Body["variables"].(map[string]any)
	return v
}

func TestGitHubThreadMutations(t *testing.T) {
	installFakeForgeCLI(t, nil, nil)
	repo, _ := newForgeRepo(t, "https://github.com/acme/widgets.git", "feat/x")
	f := installFakeForgeInput(t, func(r recordedRequest) (string, error) {
		return `{"data":{"ok":true}}`, nil
	})
	svc := NewService()
	ctx := context.Background()
	if err := svc.ReplyToChangeRequestThread(ctx, protocol.ForgePRThreadReplyRequest{Cwd: repo, Number: 42, ThreadID: "PRRT_1", Body: "  Fixed in abc123.  "}); err != nil {
		t.Fatal(err)
	}
	if err := svc.SetChangeRequestThreadResolved(ctx, protocol.ForgePRThreadResolveRequest{Cwd: repo, Number: 42, ThreadID: "PRRT_1", Resolved: true}); err != nil {
		t.Fatal(err)
	}
	if err := svc.SetChangeRequestThreadResolved(ctx, protocol.ForgePRThreadResolveRequest{Cwd: repo, Number: 42, ThreadID: "PRRT_1"}); err != nil {
		t.Fatal(err)
	}
	reqs := f.requests()
	if len(reqs) != 3 {
		t.Fatalf("requests = %+v", reqs)
	}
	for _, r := range reqs {
		if r.Bin != "gh" || strings.Join(r.Args, " ") != "api graphql --input -" {
			t.Fatalf("unexpected invocation %s %v", r.Bin, r.Args)
		}
	}
	if q := graphQLQuery(reqs[0]); !strings.Contains(q, "addPullRequestReviewThreadReply(input: {pullRequestReviewThreadId: $threadId, body: $body})") {
		t.Fatalf("reply mutation: %s", q)
	}
	if v := graphQLVars(reqs[0]); !reflect.DeepEqual(v, map[string]any{"threadId": "PRRT_1", "body": "Fixed in abc123."}) {
		t.Fatalf("reply variables: %v", v)
	}
	if !strings.Contains(graphQLQuery(reqs[1]), "resolveReviewThread(input: {threadId: $threadId})") || strings.Contains(graphQLQuery(reqs[1]), "unresolve") {
		t.Fatalf("resolve mutation: %s", graphQLQuery(reqs[1]))
	}
	if !strings.Contains(graphQLQuery(reqs[2]), "unresolveReviewThread(input: {threadId: $threadId})") {
		t.Fatalf("unresolve mutation: %s", graphQLQuery(reqs[2]))
	}
}

func TestGitHubSubmitReviewBuildsDraftThreads(t *testing.T) {
	installFakeForgeCLI(t, nil, nil)
	repo, _ := newForgeRepo(t, "git@ghe.example.com:acme/widgets.git", "feat/x")
	defaultForgeResolver.mu.Lock()
	defaultForgeResolver.byHost["ghe.example.com"] = forgeResolution{forge: "github"}
	defaultForgeResolver.sshAlias["ghe.example.com"] = "ghe.example.com"
	defaultForgeResolver.mu.Unlock()
	f := installFakeForgeInput(t, func(r recordedRequest) (string, error) {
		if strings.Contains(graphQLQuery(r), "pullRequest(number: $number) { id }") {
			return `{"data":{"repository":{"pullRequest":{"id":"PR_kwDOAbc"}}}}`, nil
		}
		return `{"data":{"addPullRequestReview":{"pullRequestReview":{"id":"PRR_9","url":"https://ghe.example.com/acme/widgets/pull/42#pullrequestreview-9"}}}}`, nil
	})
	err := NewService().SubmitChangeRequestReview(context.Background(), protocol.ForgePRReviewRequest{
		Cwd: repo, Number: 42, Event: "request_changes", Body: "Two blockers.",
		Comments: []protocol.ForgePRReviewComment{
			{Path: "internal/ui/welcome.go", Line: 48, Body: "Use the spacing token."},
			{Path: "internal/ui/welcome.go", Line: 60, StartLine: 55, Body: "Extract this block."},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	reqs := f.requests()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d", len(reqs))
	}
	if got := strings.Join(reqs[0].Args, " "); got != "api graphql --input - --hostname ghe.example.com" {
		t.Fatalf("GHE request args: %s", got)
	}
	if v := graphQLVars(reqs[0]); v["owner"] != "acme" || v["name"] != "widgets" || v["number"] != float64(42) {
		t.Fatalf("id query variables: %v", v)
	}
	want := map[string]any{
		"pullRequestId": "PR_kwDOAbc",
		"event":         "REQUEST_CHANGES",
		"body":          "Two blockers.",
		"threads": []any{
			map[string]any{"path": "internal/ui/welcome.go", "line": float64(48), "side": "RIGHT", "body": "Use the spacing token."},
			map[string]any{"path": "internal/ui/welcome.go", "line": float64(60), "side": "RIGHT", "startLine": float64(55), "startSide": "RIGHT", "body": "Extract this block."},
		},
	}
	if v := graphQLVars(reqs[1]); !reflect.DeepEqual(v, want) {
		t.Fatalf("review variables:\n got %v\nwant %v", v, want)
	}
	if !strings.Contains(graphQLQuery(reqs[1]), "addPullRequestReview(input: {pullRequestId: $pullRequestId, event: $event, body: $body, threads: $threads, commitOID: $commitOID})") {
		t.Fatalf("review mutation: %s", graphQLQuery(reqs[1]))
	}
}

func TestGitHubGraphQLErrorsSurface(t *testing.T) {
	installFakeForgeCLI(t, nil, nil)
	repo, _ := newForgeRepo(t, "https://github.com/acme/widgets.git", "feat/x")
	installFakeForgeInput(t, func(recordedRequest) (string, error) {
		return `{"data":null,"errors":[{"message":"Resource not accessible by integration"}]}`, nil
	})
	err := NewService().SetChangeRequestThreadResolved(context.Background(), protocol.ForgePRThreadResolveRequest{Cwd: repo, Number: 42, ThreadID: "PRRT_1", Resolved: true})
	if err == nil || err.Error() != "Resource not accessible by integration" {
		t.Fatalf("err = %v", err)
	}
}

func TestReviewInputValidation(t *testing.T) {
	for _, req := range []protocol.ForgePRReviewRequest{
		{Event: "COMMENT"},
		{Event: "REQUEST_CHANGES", Comments: []protocol.ForgePRReviewComment{{Path: "a.go", Line: 1, Body: "x"}}},
		{Event: "DISMISS", Body: "x"},
		{Event: "COMMENT", Comments: []protocol.ForgePRReviewComment{{Path: "a.go", Line: 0, Body: "x"}}},
	} {
		if _, err := normalizeReviewInput(req); err == nil {
			t.Fatalf("accepted invalid review %+v", req)
		}
	}
	in, err := normalizeReviewInput(protocol.ForgePRReviewRequest{Event: "approve"})
	if err != nil || in.Event != protocol.PRReviewApprove {
		t.Fatalf("approve without summary: %+v %v", in, err)
	}
	in, err = normalizeReviewInput(protocol.ForgePRReviewRequest{Comments: []protocol.ForgePRReviewComment{{Path: " a.go ", Line: 3, StartLine: 3, Body: " x "}}})
	if err != nil || in.Event != protocol.PRReviewComment || in.Comments[0] != (protocol.ForgePRReviewComment{Path: "a.go", Line: 3, Body: "x"}) {
		t.Fatalf("default comment review: %+v %v", in, err)
	}
}

func TestGitLabThreadAndReviewWrites(t *testing.T) {
	fake := installFakeForgeCLI(t, map[string]string{
		"glab api projects/:fullpath/merge_requests/7":                       `{"diff_refs":{"base_sha":"b1","head_sha":"h1","start_sha":"s1"}}`,
		"glab api --method POST projects/:fullpath/merge_requests/7/approve": `{}`,
	}, nil)
	repo, _ := newForgeRepo(t, "https://gitlab.com/acme/rocket.git", "feat/fuel")
	f := installFakeForgeInput(t, func(recordedRequest) (string, error) { return `{}`, nil })
	svc := NewService()
	ctx := context.Background()
	if err := svc.ReplyToChangeRequestThread(ctx, protocol.ForgePRThreadReplyRequest{Cwd: repo, Number: 7, ThreadID: "6a9c1750b37d513a43987b574953fceb50b03ce7", Body: "Done"}); err != nil {
		t.Fatal(err)
	}
	if err := svc.SetChangeRequestThreadResolved(ctx, protocol.ForgePRThreadResolveRequest{Cwd: repo, Number: 7, ThreadID: "6a9c1750b37d513a43987b574953fceb50b03ce7", Resolved: true}); err != nil {
		t.Fatal(err)
	}
	if err := svc.SubmitChangeRequestReview(ctx, protocol.ForgePRReviewRequest{Cwd: repo, Number: 7, Event: "APPROVE", Body: "LGTM", Comments: []protocol.ForgePRReviewComment{{Path: "fuel.go", Line: 12, Body: "nit"}}}); err != nil {
		t.Fatal(err)
	}
	reqs := f.requests()
	type call struct {
		endpoint string
		body     map[string]any
	}
	var got []call
	for _, r := range reqs {
		got = append(got, call{r.Args[len(r.Args)-1], r.Body})
	}
	want := []call{
		{"projects/:fullpath/merge_requests/7/discussions/6a9c1750b37d513a43987b574953fceb50b03ce7/notes", map[string]any{"body": "Done"}},
		{"projects/:fullpath/merge_requests/7/discussions/6a9c1750b37d513a43987b574953fceb50b03ce7", map[string]any{"resolved": true}},
		{"projects/:fullpath/merge_requests/7/discussions", map[string]any{"body": "nit", "position": map[string]any{"position_type": "text", "base_sha": "b1", "head_sha": "h1", "start_sha": "s1", "old_path": "fuel.go", "new_path": "fuel.go", "new_line": float64(12)}}},
		{"projects/:fullpath/merge_requests/7/notes", map[string]any{"body": "LGTM"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("GitLab writes:\n got %+v\nwant %+v", got, want)
	}
	if reqs[1].Args[2] != "PUT" {
		t.Fatalf("resolve must PUT: %v", reqs[1].Args)
	}
	if !fake.called("glab api --method POST projects/:fullpath/merge_requests/7/approve") {
		t.Fatal("APPROVE must approve the merge request")
	}
	err := svc.SubmitChangeRequestReview(ctx, protocol.ForgePRReviewRequest{Cwd: repo, Number: 7, Event: "REQUEST_CHANGES", Body: "no"})
	if !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("GitLab request changes: %v", err)
	}
	if err := svc.ReplyToChangeRequestThread(ctx, protocol.ForgePRThreadReplyRequest{Cwd: repo, Number: 7, ThreadID: "../x", Body: "a"}); err == nil {
		t.Fatal("a discussion id with path characters must be refused")
	}
}

func TestGiteaReviewAndUnsupportedThreadWrites(t *testing.T) {
	installFakeForgeCLI(t, nil, nil)
	repo, _ := newForgeRepo(t, "https://codeberg.org/acme/rocket.git", "feat/fuel")
	f := installFakeForgeInput(t, func(recordedRequest) (string, error) { return `{"id":1}`, nil })
	svc := NewService()
	ctx := context.Background()
	if err := svc.ReplyToChangeRequestThread(ctx, protocol.ForgePRThreadReplyRequest{Cwd: repo, Number: 3, ThreadID: "1", Body: "x"}); !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("Codeberg reply: %v", err)
	}
	if err := svc.SetChangeRequestThreadResolved(ctx, protocol.ForgePRThreadResolveRequest{Cwd: repo, Number: 3, ThreadID: "1", Resolved: true}); !errors.Is(err, errors.ErrUnsupported) {
		t.Fatalf("Codeberg resolve: %v", err)
	}
	if err := svc.SubmitChangeRequestReview(ctx, protocol.ForgePRReviewRequest{Cwd: repo, Number: 3, Event: "APPROVE", Comments: []protocol.ForgePRReviewComment{{Path: "a.go", Line: 4, Body: "ok"}}}); err != nil {
		t.Fatal(err)
	}
	reqs := f.requests()
	if len(reqs) != 1 || reqs[0].Bin != "tea" || strings.Join(reqs[0].Args, " ") != "api --method POST -d @- repos/acme/rocket/pulls/3/reviews" {
		t.Fatalf("tea review request: %+v", reqs)
	}
	want := map[string]any{"event": "APPROVED", "body": "", "comments": []any{map[string]any{"path": "a.go", "body": "ok", "new_position": float64(4)}}}
	if !reflect.DeepEqual(reqs[0].Body, want) {
		t.Fatalf("tea review body: %v", reqs[0].Body)
	}
}

func TestGitHubSnapshotMergeStateAndThreads(t *testing.T) {
	body := `{"data":{"repository":{"pullRequest":{"state":"OPEN","headRefOid":"abc","reviewDecision":"","mergeable":"CONFLICTING","mergeStateStatus":"DIRTY","statusCheckRollup":null,
"comments":{"nodes":[]},"reviews":{"nodes":[]},
"reviewThreads":{"nodes":[{"id":"T1","isResolved":false,"comments":{"nodes":[]}},{"id":"T2","isResolved":true,"comments":{"nodes":[]}},{"id":"T3","isResolved":false,"comments":{"nodes":[]}}]}}}}}`
	snap, err := ParseGitHubChangeRequestSnapshot([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	if snap.Mergeable == nil || *snap.Mergeable || snap.MergeStateStatus != "DIRTY" || snap.UnresolvedThreads != 2 || !snap.HasConflict() {
		t.Fatalf("merge state: %+v", snap.ChangeRequestStatus)
	}
	if !strings.Contains(changeRequestSnapshotQuery, "mergeable mergeStateStatus") || !strings.Contains(changeRequestSnapshotQuery, "isResolved") {
		t.Fatal("snapshot query must read mergeability and thread resolution")
	}
	for raw, want := range map[string]*bool{"MERGEABLE": new(true), "CONFLICTING": new(false), "UNKNOWN": nil, "": nil} {
		if got := githubMergeable(raw); !reflect.DeepEqual(got, want) {
			t.Fatalf("githubMergeable(%q) = %v", raw, got)
		}
	}
}

func TestGitLabWatchSnapshot(t *testing.T) {
	fake := installFakeForgeCLI(t, map[string]string{
		"glab api --hostname git.example.org projects/team%2Fapp/merge_requests/3":             `{"iid":3,"state":"opened","sha":"h1","web_url":"https://git.example.org/team/app/-/merge_requests/3","has_conflicts":true,"detailed_merge_status":"conflict","head_pipeline":{"id":55,"status":"failed","web_url":"https://git.example.org/team/app/-/pipelines/55"}}`,
		"glab api --hostname git.example.org projects/team%2Fapp/merge_requests/3/discussions": `[{"id":"d1","notes":[{"id":10,"type":"DiffNote","resolvable":true,"resolved":false},{"id":11,"type":"DiffNote","resolvable":true,"resolved":false}]},{"id":"d2","notes":[{"id":12,"system":true}]},{"id":"d3","notes":[{"id":13,"resolvable":false}]}]`,
	}, nil)
	snap, err := NewService().ReadChangeRequest(context.Background(), "", "https://git.example.org/team/app/-/merge_requests/3")
	if err != nil {
		t.Fatal(err)
	}
	if !fake.called("glab api --hostname git.example.org projects/team%2Fapp/merge_requests/3") {
		t.Fatal("GitLab read must address the project by its escaped path on the URL's host")
	}
	if snap.State != "open" || snap.HeadSha != "h1" || snap.ChecksState != "failed" || !snap.HasConflict() || snap.MergeStateStatus != "conflict" || snap.UnresolvedThreads != 1 {
		t.Fatalf("status: %+v", snap.ChangeRequestStatus)
	}
	var ids []string
	for _, a := range snap.Activity {
		ids = append(ids, a.ID+"/"+a.Kind)
	}
	if strings.Join(ids, ",") != "note-10/inline comment,note-11/inline comment,note-13/comment" {
		t.Fatalf("activity: %v", ids)
	}
	checking := "checking"
	if m := gitlabMergeable(gitlabMR{DetailedMergeStatus: &checking}); m != nil {
		t.Fatal("a merge request GitLab is still checking has unknown mergeability")
	}
}

func TestGiteaWatchSnapshot(t *testing.T) {
	yes := true
	p := giteaPRAPI{State: "open", Mergeable: &yes}
	p.Head.SHA = "c0ffee"
	snap := giteaWatchSnapshot(p,
		giteaCombinedStatus{Statuses: []giteaCommitStatus{{ID: 1, Status: "success", Context: "build"}, {ID: 2, Status: "pending", Context: "deploy"}}},
		[]giteaComment{{ID: 4, HTMLURL: "https://codeberg.org/o/r/pulls/2#issuecomment-4"}},
		[]giteaReview{{ID: 5, State: "APPROVED", HTMLURL: "u5"}, {ID: 6, State: "PENDING"}})
	if snap.State != "open" || snap.ChecksState != "pending" || snap.HasConflict() || len(snap.Checks) != 2 || len(snap.Activity) != 2 || snap.Activity[1].Kind != "approval" {
		t.Fatalf("snapshot: %+v", snap)
	}
}

func TestClassifyForgeError(t *testing.T) {
	cases := map[string]error{
		protocol.ForgeFailureCLIMissing:       errors.New("gh CLI not found on PATH"),
		protocol.ForgeFailureNotAuthenticated: errors.New("gh api: To get started with GitHub CLI, please run:  gh auth login"),
		protocol.ForgeFailureNotFound:         errors.New("Could not resolve to a PullRequest with the number of 999."),
		protocol.ForgeFailureRateLimited:      &RateLimitError{Host: "github.com"},
		protocol.ForgeFailureError:            errors.New("connection reset by peer"),
	}
	for want, err := range cases {
		if got := ClassifyForgeError(err); got != want {
			t.Fatalf("ClassifyForgeError(%v) = %q, want %q", err, got, want)
		}
	}
	// A change request number or URL that happens to contain 401 or 404 is not an HTTP status.
	if got := ClassifyForgeError(errors.New("GraphQL: Could not resolve to a PullRequest with the number of 4011.")); got != protocol.ForgeFailureNotFound {
		t.Fatalf("number containing 401 = %q, want not found", got)
	}
	if got := ClassifyForgeError(errors.New("read https://gitea.example.com/acme/widgets/pulls/404: connection refused")); got != protocol.ForgeFailureError {
		t.Fatalf("URL containing 404 = %q, want error", got)
	}
	if got := ClassifyForgeError(errors.New("HTTP 401: Bad credentials (https://api.github.com/graphql)")); got != protocol.ForgeFailureNotAuthenticated {
		t.Fatalf("HTTP 401 = %q, want not authenticated", got)
	}
	if ClassifyForgeError(nil) != "" {
		t.Fatal("no error, no reason")
	}
}

func TestMergeCommitOfAChangeRequest(t *testing.T) {
	merged := "2026-12-26T10:00:00Z"
	for want, mr := range map[string]gitlabMR{
		"m1": {State: "merged", Title: "Add it", SHA: "h1", MergeCommitSHA: "m1", SquashCommitSHA: "s1"},
		"s1": {State: "merged", Title: "Add it", SHA: "h1", SquashCommitSHA: "s1"},
		"h1": {State: "merged", Title: "Add it", SHA: "h1", MergedAt: &merged},
		"":   {State: "opened", Title: "Add it", SHA: "h1"},
	} {
		if snap := gitlabWatchSnapshot(mr, nil); snap.MergeCommit != want || snap.Title != "Add it" {
			t.Errorf("GitLab: %+v, want %q", snap.ChangeRequestStatus, want)
		}
	}
	if snap := giteaWatchSnapshot(giteaPRAPI{Title: "Add it", Merged: true, MergeCommitSHA: "m1"}, giteaCombinedStatus{}, nil, nil); snap.State != "merged" || snap.MergeCommit != "m1" || snap.Title != "Add it" {
		t.Errorf("Gitea: %+v", snap.ChangeRequestStatus)
	}
}
