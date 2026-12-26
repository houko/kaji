//go:build !js

package git

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// installFakeGH puts a `gh` script on PATH that answers `repo view` with acme/widgets and the PR checkout-target GraphQL query with target.
func installFakeGH(t *testing.T, target string) {
	t.Helper()
	dir := t.TempDir()
	script := "#!/bin/sh\ncase \"$1 $2\" in\n\"repo view\") echo '{\"owner\":{\"login\":\"acme\"},\"name\":\"widgets\"}' ;;\n\"api graphql\") cat <<'JSON'\n" + target + "\nJSON\n;;\n*) echo \"unsupported: $*\" >&2; exit 1 ;;\nesac\n"
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

type prFixture struct {
	repo   string // local clone (worktrees are created from it)
	origin string // bare repository the PR merges into
	fork   string // bare fork repository
}

// newPRFixture creates origin with main and refs/pull/7/head (same-repository branch feat/seven) and refs/pull/9/head (a fork's branch), a fork holding that branch, and a clone of origin.
func newPRFixture(t *testing.T) prFixture {
	t.Helper()
	ctx := context.Background()
	root := t.TempDir()
	f := prFixture{
		repo:   filepath.Join(root, "repo"),
		origin: filepath.Join(root, "origin.git"),
		fork:   filepath.Join(root, "contrib", "widgets.git"),
	}
	seed := filepath.Join(root, "seed")
	must := func(_ string, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, dir := range []string{seed, f.origin, f.fork} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	must(runGit(ctx, f.origin, "init", "--bare", "-b", "main"))
	must(runGit(ctx, f.fork, "init", "--bare", "-b", "main"))
	must(runGit(ctx, seed, "init", "-b", "main"))
	must(runGit(ctx, seed, "config", "user.email", "test@kaji.dev"))
	must(runGit(ctx, seed, "config", "user.name", "Kaji Test"))
	commit := func(file, msg string) {
		if err := os.WriteFile(filepath.Join(seed, file), []byte(msg+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		must(runGit(ctx, seed, "add", "."))
		must(runGit(ctx, seed, "commit", "-m", msg))
	}
	commit("README.md", "initial")
	must(runGit(ctx, seed, "push", f.origin, "main"))
	must(runGit(ctx, seed, "checkout", "-b", "feat/seven"))
	commit("seven.txt", "seven")
	must(runGit(ctx, seed, "push", f.origin, "feat/seven", "feat/seven:refs/pull/7/head"))
	must(runGit(ctx, seed, "checkout", "-b", "dark-tokens", "main"))
	commit("tokens.txt", "tokens")
	must(runGit(ctx, seed, "push", f.fork, "dark-tokens"))
	must(runGit(ctx, seed, "push", f.origin, "dark-tokens:refs/pull/9/head"))
	must(runGit(ctx, root, "clone", f.origin, f.repo))
	return f
}

func TestCreateWorktreeChecksOutForkPullRequestUntrusted(t *testing.T) {
	f := newPRFixture(t)
	installFakeGH(t, `{"data":{"repository":{"pullRequest":{"number":9,"baseRefName":"main","headRefName":"dark-tokens","isCrossRepository":true,"headRepositoryOwner":{"login":"Contrib"},"headRepository":{"sshUrl":"","url":"`+f.fork+`"}}}}}`)
	svc := NewService()
	ctx := context.Background()
	res, err := svc.CreateWorktreeFromRequest(ctx, protocol.WorktreeCreateRequest{
		RepoRoot:       f.repo,
		Action:         protocol.WorktreeActionCheckout,
		CheckoutSource: &protocol.ChangeRequestCheckoutSource{Kind: "change_request", Number: 9},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Branch != "contrib/dark-tokens" || res.BaseBranch != "main" {
		t.Fatalf("unexpected result: %+v", res)
	}
	if res.UntrustedSource == nil || res.UntrustedSource.Number != 9 || res.UntrustedSource.HeadRepository != "Contrib/widgets" {
		t.Fatalf("fork checkout must be untrusted: %+v", res.UntrustedSource)
	}
	if _, err := os.Stat(filepath.Join(res.Path, "tokens.txt")); err != nil {
		t.Fatalf("PR head not checked out: %v", err)
	}
	// The gate is recorded in the worktree itself, so it survives without a workspace record; the main checkout stays trusted.
	if src := svc.CheckoutUntrustedSource(ctx, res.Path); src == nil || src.Number != 9 {
		t.Fatalf("worktree marker = %+v", src)
	}
	if src := svc.CheckoutUntrustedSource(ctx, f.repo); src != nil {
		t.Fatalf("main checkout marked untrusted: %+v", src)
	}
	pushRemote, _ := runGit(ctx, res.Path, "config", "branch.contrib/dark-tokens.pushRemote")
	if strings.TrimSpace(pushRemote) != "kaji-pr-9" {
		t.Fatalf("push remote = %q", pushRemote)
	}
	pushSpec, _ := runGit(ctx, res.Path, "config", "remote.kaji-pr-9.push")
	if strings.TrimSpace(pushSpec) != "HEAD:refs/heads/dark-tokens" {
		t.Fatalf("push spec = %q", pushSpec)
	}
	upstream, _ := runGit(ctx, res.Path, "rev-parse", "--abbrev-ref", "@{upstream}")
	if strings.TrimSpace(upstream) != "kaji-pr-9/dark-tokens" {
		t.Fatalf("upstream = %q", upstream)
	}

	// A second checkout of the same PR gets a unique branch name instead of failing.
	res2, err := svc.CreateWorktreeFromRequest(ctx, protocol.WorktreeCreateRequest{
		RepoRoot:       f.repo,
		CheckoutSource: &protocol.ChangeRequestCheckoutSource{Kind: "change_request", Number: 9},
		TargetDir:      filepath.Join(t.TempDir(), "second"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if res2.Branch != "contrib/dark-tokens-1" {
		t.Fatalf("second checkout branch = %q", res2.Branch)
	}
	if err := svc.SetCheckoutUntrustedSource(ctx, res.Path, nil); err != nil {
		t.Fatal(err)
	}
	if src := svc.CheckoutUntrustedSource(ctx, res.Path); src != nil {
		t.Fatalf("cleared marker still read: %+v", src)
	}
	// A client that is gone by the time the worktree exists.
	gone, cancel := context.WithCancel(ctx)
	cancel()
	if err := svc.markUntrusted(gone, f.repo, res.Path, res.UntrustedSource); err != nil {
		t.Fatal(err)
	}
	if src := svc.CheckoutUntrustedSource(ctx, res.Path); src == nil {
		t.Fatal("the origin was not recorded without the client")
	}
	if src := svc.CheckoutUntrustedSource(ctx, res2.Path); src == nil {
		t.Fatal("clearing one worktree's marker cleared another's")
	}
}

func TestCreateWorktreeChecksOutSameRepositoryPullRequest(t *testing.T) {
	f := newPRFixture(t)
	installFakeGH(t, `{"data":{"repository":{"pullRequest":{"number":7,"baseRefName":"main","headRefName":"feat/seven","isCrossRepository":false,"headRepositoryOwner":{"login":"acme"},"headRepository":{"sshUrl":"","url":"https://github.com/acme/widgets"}}}}}`)
	svc := NewService()
	ctx := context.Background()
	res, err := svc.CreateWorktreeFromRequest(ctx, protocol.WorktreeCreateRequest{
		RepoRoot:       f.repo,
		CheckoutSource: &protocol.ChangeRequestCheckoutSource{Kind: "change_request", Number: 7},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Branch != "feat/seven" || res.UntrustedSource != nil {
		t.Fatalf("unexpected result: %+v", res)
	}
	upstream, _ := runGit(ctx, res.Path, "rev-parse", "--abbrev-ref", "@{upstream}")
	if strings.TrimSpace(upstream) != "origin/feat/seven" {
		t.Fatalf("upstream = %q", upstream)
	}

	// Branching off the PR head stacks the new branch on it, with the PR branch as the base.
	off, err := svc.CreateWorktreeFromRequest(ctx, protocol.WorktreeCreateRequest{
		RepoRoot:       f.repo,
		Action:         protocol.WorktreeActionBranchOff,
		Branch:         "feat/eight",
		CheckoutSource: &protocol.ChangeRequestCheckoutSource{Kind: "change_request", Number: 7},
	})
	if err != nil {
		t.Fatal(err)
	}
	if off.Branch != "feat/eight" || off.BaseBranch != "origin/feat/seven" {
		t.Fatalf("unexpected branch-off result: %+v", off)
	}
	if _, err := os.Stat(filepath.Join(off.Path, "seven.txt")); err != nil {
		t.Fatalf("branch-off did not start from the PR head: %v", err)
	}
	if _, err := runGit(ctx, f.repo, "show-ref", "--verify", "refs/kaji/change-requests/7"); err != nil {
		t.Fatalf("PR head ref missing: %v", err)
	}
}

func TestCreateWorktreeChecksOutRemoteOnlyBranch(t *testing.T) {
	f := newPRFixture(t)
	svc := NewService()
	ctx := context.Background()
	if localBranchExists(ctx, f.repo, "feat/seven") {
		t.Fatal("fixture: feat/seven should only exist on origin")
	}
	res, err := svc.CreateWorktreeFromRequest(ctx, protocol.WorktreeCreateRequest{
		RepoRoot: f.repo,
		Action:   protocol.WorktreeActionCheckout,
		RefName:  "feat/seven",
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Branch != "feat/seven" {
		t.Fatalf("branch = %q", res.Branch)
	}
	// main is checked out in the clone itself, so checking it out again starts a uniquely named branch at the same commit.
	again, err := svc.CreateWorktreeFromRequest(ctx, protocol.WorktreeCreateRequest{
		RepoRoot: f.repo,
		Action:   protocol.WorktreeActionCheckout,
		RefName:  "main",
	})
	if err != nil {
		t.Fatal(err)
	}
	if again.Branch != "main-1" {
		t.Fatalf("branch = %q", again.Branch)
	}
	if _, err := svc.CreateWorktreeFromRequest(ctx, protocol.WorktreeCreateRequest{RepoRoot: f.repo, Action: protocol.WorktreeActionCheckout}); err == nil {
		t.Fatal("checkout without a target must fail")
	}
}

func TestArchiveWorktreeKeepsBranchAndRefusesDirty(t *testing.T) {
	f := newPRFixture(t)
	svc := NewService()
	ctx := context.Background()
	res, err := svc.CreateWorktreeFromRequest(ctx, protocol.WorktreeCreateRequest{RepoRoot: f.repo, Branch: "feat/archive-me", BaseBranch: "main"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(res.Path, "wip.txt"), []byte("wip\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.ArchiveWorktree(ctx, f.repo, "feat/archive-me", false); err == nil || !strings.Contains(err.Error(), "uncommitted") {
		t.Fatalf("dirty archive must be refused, got %v", err)
	}
	out, err := svc.ArchiveWorktree(ctx, f.repo, filepath.Base(res.Path), true)
	if err != nil {
		t.Fatal(err)
	}
	if !out.RemovedDirectory || out.Branch != "feat/archive-me" {
		t.Fatalf("unexpected archive result: %+v", out)
	}
	if _, err := os.Stat(res.Path); !os.IsNotExist(err) {
		t.Fatalf("worktree directory still exists: %v", err)
	}
	if !localBranchExists(ctx, f.repo, "feat/archive-me") {
		t.Fatal("archive must keep the branch")
	}
	if _, err := svc.ArchiveWorktree(ctx, f.repo, f.repo, true); err == nil {
		t.Fatal("main working tree must not be archivable")
	}
}

func TestResolveUniqueLocalBranchNameHandlesRefNamespaces(t *testing.T) {
	f := newPRFixture(t)
	ctx := context.Background()
	if _, err := runGit(ctx, f.repo, "branch", "alice"); err != nil {
		t.Fatal(err)
	}
	if _, err := runGit(ctx, f.repo, "branch", "bob/feature"); err != nil {
		t.Fatal(err)
	}
	cases := map[string]string{
		"fresh":        "fresh",
		"main":         "main-1",
		"alice/topic":  "alice-1/topic",
		"bob":          "bob-1",
		"bob/feature":  "bob/feature-1",
		"carol/branch": "carol/branch",
	}
	for in, want := range cases {
		got, err := resolveUniqueLocalBranchName(ctx, f.repo, in)
		if err != nil || got != want {
			t.Errorf("resolveUniqueLocalBranchName(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
}

func TestForkLocalBranchNameAndHeadRepository(t *testing.T) {
	same := PullRequestCheckoutTarget{Number: 3, HeadOwner: "acme"}
	if got := ForkLocalBranchName(same, "feat/x"); got != "feat/x" {
		t.Fatalf("same repo: %q", got)
	}
	fork := PullRequestCheckoutTarget{Number: 3, IsCrossRepository: true, HeadOwner: "Some User", HeadRepoSSHURL: "git@github.com:some-user/widgets.git"}
	if got := ForkLocalBranchName(fork, "main"); got != "some-user/main" {
		t.Fatalf("fork: %q", got)
	}
	if got := fork.HeadRepository(); got != "Some User/widgets" {
		t.Fatalf("head repository: %q", got)
	}
	anon := PullRequestCheckoutTarget{Number: 3, IsCrossRepository: true}
	if got := ForkLocalBranchName(anon, "main"); got != "pr-3/main" {
		t.Fatalf("unknown owner: %q", got)
	}
}

func TestResolveGitHubChangeRequest(t *testing.T) {
	got, err := ResolveGitHubChangeRequest("https://GitHub.com/Acme/Widgets/pull/42/?x=1#discussion_r1")
	if err != nil || got != "https://github.com/acme/widgets/pull/42" {
		t.Fatalf("got %q, %v", got, err)
	}
	if DescribeChangeRequest(got) != "acme/widgets #42" || ChangeRequestHost(got) != "github.com" {
		t.Fatalf("describe = %q", DescribeChangeRequest(got))
	}
	if d := DescribeChangeRequest("https://ghe.example.com/a/b/pull/1"); d != "ghe.example.com/a/b #1" {
		t.Fatalf("enterprise describe = %q", d)
	}
	for _, bad := range []string{"https://github.com/acme/widgets/issues/1", "https://github.com/acme/widgets/pull/1/files", "github.com/acme/widgets/pull/1", "https://github.com/acme/../pull/1", "https://github.com/acme/widgets/pull/0"} {
		if _, err := ResolveGitHubChangeRequest(bad); err == nil {
			t.Errorf("%q should be rejected", bad)
		}
	}
}

func TestParseCLIHTTPResponseAndRetryAfter(t *testing.T) {
	raw := "HTTP/1.1 100 Continue\r\n\r\nHTTP/2.0 429 Too Many Requests\r\nRetry-After: 30\r\nX-RateLimit-Remaining: 0\r\n\r\n{\"message\":\"slow down\"}"
	status, headers, body := ParseCLIHTTPResponse(raw)
	if status != 429 || headers.Get("Retry-After") != "30" || body != `{"message":"slow down"}` {
		t.Fatalf("status=%d headers=%v body=%q", status, headers, body)
	}
	now := time.Unix(1_000_000, 0)
	if at, ok := RetryAfter(headers, now, false); !ok || !at.Equal(now.Add(30*time.Second)) {
		t.Fatalf("retry-after: %v %v", at, ok)
	}
	reset := http.Header{"X-Ratelimit-Remaining": {"1"}, "X-Ratelimit-Reset": {"1000120"}}
	if at, ok := RetryAfter(reset, now, false); !ok || !at.Equal(time.Unix(1_000_120, 0)) {
		t.Fatalf("exhausted quota: %v %v", at, ok)
	}
	if _, ok := RetryAfter(http.Header{"X-Ratelimit-Remaining": {"4000"}}, now, false); ok {
		t.Fatal("quota left must not pause")
	}
	if at, ok := RetryAfter(http.Header{}, now, true); !ok || !at.Equal(now.Add(time.Minute)) {
		t.Fatalf("forced default: %v %v", at, ok)
	}
	if at, _ := RetryAfter(http.Header{"Retry-After": {"86400"}}, now, false); !at.Equal(now.Add(15 * time.Minute)) {
		t.Fatalf("pause must be clamped to 15m: %v", at)
	}
	if s, _, b := ParseCLIHTTPResponse(`{"data":{}}`); s != 0 || b != `{"data":{}}` {
		t.Fatalf("no header block: %d %q", s, b)
	}
	// Every HTTP date format: IMF-fixdate, RFC 850 and asctime.
	for _, date := range []string{"Mon, 12 Jan 1970 13:46:50 GMT", "Monday, 12-Jan-70 13:46:50 GMT", "Mon Jan 12 13:46:50 1970"} {
		if at, ok := RetryAfter(http.Header{"Retry-After": {date}}, now, false); !ok || !at.Equal(time.Unix(1_000_010, 0)) {
			t.Fatalf("Retry-After %q: %v %v", date, at, ok)
		}
	}
	// gh prints HTTP/2 heads; repeated headers are all kept.
	status, headers, body = ParseCLIHTTPResponse("HTTP/2.0 200 OK\r\nLink: <a>\r\nLink: <b>\r\nX-Ratelimit-Remaining: 0\r\nX-Ratelimit-Reset: 1000060\r\n\r\n{\"data\":{}}\n")
	if status != 200 || len(headers.Values("Link")) != 2 || body != `{"data":{}}` {
		t.Fatalf("HTTP/2 head: status=%d headers=%v body=%q", status, headers, body)
	}
	if at, ok := RetryAfter(headers, now, false); !ok || !at.Equal(time.Unix(1_000_060, 0)) {
		t.Fatalf("exhausted quota from parsed headers: %v %v", at, ok)
	}
}

func TestParseGitHubChangeRequestSnapshot(t *testing.T) {
	body := `{"data":{"repository":{"pullRequest":{"title":"Add it","state":"OPEN","headRefOid":"abc123","reviewDecision":"REVIEW_REQUIRED",
"statusCheckRollup":{"state":"FAILURE","contexts":{"nodes":[
 {"__typename":"CheckRun","id":"CR1","name":"build","status":"COMPLETED","conclusion":"SUCCESS","detailsUrl":"https://ci.example/1"},
 {"__typename":"CheckRun","id":"CR2","name":"test","status":"COMPLETED","conclusion":"TIMED_OUT","detailsUrl":"javascript:alert(1)"},
 {"__typename":"CheckRun","id":"CR3","name":"lint","status":"IN_PROGRESS","conclusion":null,"detailsUrl":null},
 {"__typename":"StatusContext","id":"SC1","context":"deploy","state":"PENDING","targetUrl":"https://deploy.example"}]}},
"comments":{"nodes":[{"id":"C1","url":"https://github.com/a/b/pull/1#c1"}]},
"reviews":{"nodes":[{"id":"R1","url":"https://github.com/a/b/pull/1#r1","state":"APPROVED","submittedAt":"2026-01-01T00:00:00Z"},{"id":"R2","url":"https://github.com/a/b/pull/1#r2","state":"PENDING","submittedAt":null}]},
"reviewThreads":{"nodes":[{"id":"T1","comments":{"nodes":[{"id":"IC1","url":"https://github.com/a/b/pull/1#ic1","publishedAt":"2026-01-01T00:00:00Z"}]}}]}}}}}`
	snap, err := ParseGitHubChangeRequestSnapshot([]byte(body))
	if err != nil {
		t.Fatal(err)
	}
	if snap.State != "open" || snap.HeadSha != "abc123" || snap.ChecksState != "failed" || snap.Title != "Add it" || snap.MergeCommit != "" {
		t.Fatalf("status: %+v", snap.ChangeRequestStatus)
	}
	states := map[string]string{}
	for _, c := range snap.Checks {
		states[c.Name] = c.State
	}
	if states["build"] != "passed" || states["test"] != "failed" || states["lint"] != "pending" || states["deploy"] != "pending" {
		t.Fatalf("checks: %+v", snap.Checks)
	}
	if snap.Checks[1].URL != "" {
		t.Fatalf("non-http check URL must be dropped: %q", snap.Checks[1].URL)
	}
	kinds := []string{}
	for _, a := range snap.Activity {
		kinds = append(kinds, a.Kind)
	}
	if strings.Join(kinds, ",") != "comment,approval,inline comment" {
		t.Fatalf("activity kinds: %v", kinds)
	}
}

func TestParsePRTimeline(t *testing.T) {
	body := `{"data":{"repository":{"pullRequest":{"number":42,"reviewDecision":"CHANGES_REQUESTED",
"comments":{"nodes":[{"id":"IC_1","url":"u1","body":"later comment","createdAt":"2026-11-30T13:00:00Z","author":{"login":"design-lead"}}]},
"reviews":{"nodes":[{"id":"PRR_1","url":"u2","body":"nit","state":"CHANGES_REQUESTED","submittedAt":"2026-11-30T12:00:00Z","author":{"login":"reviewer-a"}},{"id":"PRR_X","url":"u3","body":"draft","state":"PENDING","submittedAt":null,"author":{"login":"me"}}]},
"reviewThreads":{"nodes":[{"id":"PRRT_1","isResolved":true,"isOutdated":false,"path":"a.go","line":48,"startLine":40,"comments":{"nodes":[{"id":"PRRC_1","url":"u4","body":"fix","createdAt":"2026-11-30T12:00:00Z","author":null,"pullRequestReview":{"id":"PRR_1"}}]}}]}}}}}`
	tl, err := parsePRActivity([]byte(body), 42)
	if err != nil {
		t.Fatal(err)
	}
	if tl.ReviewDecision != "changes_requested" || len(tl.Items) != 3 {
		t.Fatalf("timeline: %+v", tl)
	}
	if tl.Items[0].Kind != "review" || tl.Items[1].Kind != "review_comment" || tl.Items[2].Kind != "comment" {
		t.Fatalf("order: %+v", tl.Items)
	}
	if tl.Items[1].Author != "ghost" || tl.Items[1].StartLine != 40 || !tl.Items[1].IsResolved {
		t.Fatalf("thread comment: %+v", tl.Items[1])
	}
}

func TestChangeRequestPollerBacksOffAndPausesHost(t *testing.T) {
	p := NewChangeRequestPoller()
	p.Interval = 40 * time.Millisecond
	p.Tick = 5 * time.Millisecond
	p.MaxBackoff = time.Second
	p.Start()
	defer p.Stop()

	var limited, other atomic.Int32
	resetAt := time.Now().Add(300 * time.Millisecond)
	p.Observe("a", "github.com", 0, func(ctx context.Context) error {
		if limited.Add(1) == 1 {
			return &RateLimitError{Host: "github.com", ResetAt: resetAt}
		}
		return nil
	})
	p.Observe("b", "github.com", 0, func(ctx context.Context) error {
		other.Add(1)
		return nil
	})
	var failing atomic.Int32
	p.Observe("c", "gitlab.example", 0, func(ctx context.Context) error {
		failing.Add(1)
		return errors.New("boom")
	})
	time.Sleep(200 * time.Millisecond)
	// Host github.com is paused: after the first round neither key on it polls again before the reset.
	if limited.Load() != 1 || other.Load() > 1 {
		t.Fatalf("paused host kept polling: a=%d b=%d", limited.Load(), other.Load())
	}
	// Failures back off 40ms, 80ms, 160ms...: about 3 reads in 200ms instead of 5.
	if n := failing.Load(); n < 2 || n > 4 {
		t.Fatalf("failing key read %d times", n)
	}
	time.Sleep(400 * time.Millisecond)
	if limited.Load() < 2 || other.Load() < 2 {
		t.Fatalf("host did not resume after reset: a=%d b=%d", limited.Load(), other.Load())
	}
	p.Unobserve("c", nil)
	if p.Observed("c") {
		t.Fatal("c still observed")
	}
}

// GitHub can take a moment to show a pull request it just created, and the lookup has its own short timeout.
func TestCreatePRWithoutLookup(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, c := range []struct{ output, url string }{
		{"Creating draft pull request for boost into main\n\nhttps://github.com/acme/rocket/pull/7", "https://github.com/acme/rocket/pull/7"},
		{"created", ""},
	} {
		script := "#!/bin/sh\n[ \"$2\" = view ] && exit 1\ncat <<'END'\n" + c.output + "\nEND\n"
		if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		pr, err := NewService().CreatePR(context.Background(), t.TempDir(), "Boost", "", "main", true)
		if c.url == "" {
			if err == nil {
				t.Fatalf("%q: a missing pull request must be an error, got %+v", c.output, pr)
			}
			continue
		}
		if err != nil || pr == nil || pr.URL != c.url || pr.Number != 7 || !pr.Draft {
			t.Fatalf("%q: %+v %v", c.output, pr, err)
		}
	}
}

// A change request gh knows nothing about is checked out from origin's refs, untrusted, and on a branch of its own.
func TestCreateWorktreeChecksOutUnresolvedChangeRequest(t *testing.T) {
	f := newPRFixture(t)
	installFakeGH(t, "")
	r := &testRepo{t: t, dir: f.repo, ctx: context.Background(), svc: NewService(), root: filepath.Dir(f.repo)}
	r.gitIn(f.origin, "update-ref", "refs/merge-requests/4/head", "refs/pull/7/head")
	checkout := func(number int, branch string) (protocol.WorktreeCreateResult, error) {
		return r.svc.CreateWorktreeFromRequest(r.ctx, protocol.WorktreeCreateRequest{RepoRoot: f.repo, Branch: branch, BaseBranch: "main", CheckoutSource: &protocol.ChangeRequestCheckoutSource{Kind: "change_request", Number: number}})
	}
	first, err := checkout(9, "")
	if err != nil {
		t.Fatal(err)
	}
	src := r.svc.CheckoutUntrustedSource(r.ctx, first.Path)
	if first.Branch != "pr-9" || first.BaseBranch != "main" || src == nil || *src != *first.UntrustedSource || src.Forge != "github" || src.Number != 9 || src.HeadRepository != "unknown repository" {
		t.Fatalf("checkout = %+v, marked %+v", first, src)
	}

	// The branch outlives its worktree, and what was committed on it outlives the next checkout.
	r.gitIn(first.Path, "-c", "user.name=Me", "-c", "user.email=me@kaji.dev", "commit", "-q", "--allow-empty", "-m", "mine")
	mine := r.gitIn(first.Path, "rev-parse", "HEAD")
	if _, err := r.svc.ArchiveWorktree(r.ctx, f.repo, first.Path, false); err != nil {
		t.Fatal(err)
	}
	r.git("branch", "topic", "main")
	for branch, want := range map[string]string{"": "pr-9-1", "topic": "topic-1"} {
		if res, err := checkout(9, branch); err != nil || res.Branch != want {
			t.Fatalf("checkout on %q = %+v, %v, want %s", branch, res, err, want)
		}
	}
	if r.git("rev-parse", "pr-9") != mine || r.git("rev-parse", "topic") != r.git("rev-parse", "main") {
		t.Fatal("a checkout moved an existing branch")
	}
	if _, _, err := r.svc.FetchPullRequestHead(r.ctx, f.repo, 9, "a..b"); err == nil || !strings.Contains(err.Error(), "invalid branch name") {
		t.Fatalf("a bad branch name = %v", err)
	}

	if mr, err := checkout(4, ""); err != nil || mr.UntrustedSource == nil || mr.UntrustedSource.Forge != "gitlab" {
		t.Fatalf("merge request checkout = %+v, %v", mr, err)
	}
	if _, err := checkout(5, ""); err == nil || !strings.Contains(err.Error(), "fetch pull request #5") {
		t.Fatalf("a missing pull request = %v", err)
	}
	// A source that names GitHub is one gh has to know.
	if _, err := r.svc.CreateWorktreeFromRequest(r.ctx, protocol.WorktreeCreateRequest{RepoRoot: f.repo, CheckoutSource: &protocol.ChangeRequestCheckoutSource{Kind: "change_request", Forge: "github", Number: 9}}); err == nil {
		t.Fatal("a GitHub pull request was checked out without its details")
	}
}

func TestRemovingDetachedWorktreeKeepsCommits(t *testing.T) {
	r := newTestRepo(t)
	detached := func(name string, commit bool) string {
		dir, err := r.svc.CreateWorktree(r.ctx, r.dir, name, "main", "")
		if err != nil {
			t.Fatal(err)
		}
		r.gitIn(dir, "checkout", "-q", "--detach")
		if commit {
			r.gitIn(dir, "commit", "-q", "--allow-empty", "-m", name)
		}
		return dir
	}
	if _, err := r.svc.ArchiveWorktree(r.ctx, r.dir, detached("same", false), false); err != nil {
		t.Fatalf("a detached HEAD without commits of its own: %v", err)
	}
	dir := detached("ahead", true)
	head := r.gitIn(dir, "rev-parse", "HEAD")
	_, archiveErr := r.svc.ArchiveWorktree(r.ctx, r.dir, dir, false)
	for what, err := range map[string]error{"archive": archiveErr, "remove": r.svc.RemoveWorktree(r.ctx, r.dir, dir, false), "remove by name": r.svc.RemoveWorktree(r.ctx, r.dir, filepath.Base(dir), false)} {
		if err == nil || !strings.Contains(err.Error(), head[:12]) {
			t.Errorf("%s = %v, want a refusal that names %s", what, err, head[:12])
		}
	}
	if _, err := os.Stat(dir); err != nil {
		t.Fatal(err)
	}
	r.git("tag", "keep", head)
	if _, err := r.svc.ArchiveWorktree(r.ctx, r.dir, dir, false); err != nil {
		t.Fatalf("a detached HEAD a tag holds: %v", err)
	}
	if _, err := r.svc.ArchiveWorktree(r.ctx, r.dir, detached("dropped", true), true); err != nil {
		t.Fatalf("archive with force: %v", err)
	}
}
