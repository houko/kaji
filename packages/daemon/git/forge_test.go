//go:build !js

package git

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// fakeForgeCLI answers forge CLI invocations from a table keyed by "bin arg1 arg2 ..." prefixes and records every call.
type fakeForgeCLI struct {
	mu    sync.Mutex
	resp  map[string]string
	fail  map[string]error
	calls []string
}

func (f *fakeForgeCLI) run(_ context.Context, _ string, bin string, args ...string) (string, error) {
	line := bin + " " + strings.Join(args, " ")
	f.mu.Lock()
	f.calls = append(f.calls, line)
	f.mu.Unlock()
	best := ""
	for k := range f.fail {
		if strings.HasPrefix(line, k) && len(k) > len(best) {
			best = k
		}
	}
	for k := range f.resp {
		if strings.HasPrefix(line, k) && len(k) > len(best) {
			best = k
		}
	}
	if err, ok := f.fail[best]; ok {
		return "", err
	}
	if out, ok := f.resp[best]; ok {
		return out, nil
	}
	return "", errors.New("unexpected call: " + line)
}

func (f *fakeForgeCLI) called(prefix string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			return true
		}
	}
	return false
}

func installFakeForgeCLI(t *testing.T, resp map[string]string, fail map[string]error) *fakeForgeCLI {
	t.Helper()
	f := &fakeForgeCLI{resp: resp, fail: fail}
	prev := forgeCLI
	forgeCLI = f.run
	defaultForgeResolver.mu.Lock()
	defaultForgeResolver.byHost = map[string]forgeResolution{}
	defaultForgeResolver.sshAlias = map[string]string{}
	defaultForgeResolver.mu.Unlock()
	t.Cleanup(func() { forgeCLI = prev })
	return f
}

// newForgeRepo creates a repository on branch with an origin remote.
func newForgeRepo(t *testing.T, origin, branch string) (string, string) {
	t.Helper()
	ctx := context.Background()
	repo := t.TempDir()
	for _, args := range [][]string{
		{"init", "-b", "main"},
		{"config", "user.email", "test@kaji.dev"},
		{"config", "user.name", "Kaji Test"},
	} {
		if _, err := runGit(ctx, repo, args...); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(repo, "a.txt"), []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "."}, {"commit", "-m", "init"}, {"remote", "add", "origin", origin}, {"switch", "-c", branch}} {
		if _, err := runGit(ctx, repo, args...); err != nil {
			t.Fatal(err)
		}
	}
	head, _ := runGit(ctx, repo, "rev-parse", "HEAD")
	return repo, strings.TrimSpace(head)
}

func TestForgeRemote(t *testing.T) {
	cases := []struct {
		in, host, path string
		ssh, ok        bool
	}{
		{"https://github.com/acme/rocket.git", "github.com", "acme/rocket", false, true},
		{"git@gitlab.com:group/sub/proj.git", "gitlab.com", "group/sub/proj", true, true},
		{"gitea.corp:team/app", "gitea.corp", "team/app", true, true},
		{"ssh://git@codeberg.org:2222/acme/rocket", "codeberg.org", "acme/rocket", true, true},
		{"https://Git.Example.COM./team/app/", "git.example.com", "team/app", false, true},
		{"/srv/repos/app.git", "", "", false, false},
		{"https://github.com/onlyowner", "", "", false, false},
	}
	for _, c := range cases {
		r, ok := forgeRemote(c.in)
		if ok != c.ok || r.Host != c.host || r.Path != c.path || (ok && r.SSH() != c.ssh) {
			t.Errorf("forgeRemote(%q) = %+v, %v; want host=%q path=%q ssh=%v ok=%v", c.in, r, ok, c.host, c.path, c.ssh, c.ok)
		}
	}
}

func TestForgeResolverCloudHostsAndProbes(t *testing.T) {
	ctx := context.Background()
	fake := installFakeForgeCLI(t, map[string]string{
		"glab auth status --hostname git.corp.example": "",
		"tea login list": `[{"name":"home","url":"https://code.home.example","ssh_host":""}]`,
		"tea api --login home -i /api/forgejo/v1/version": "HTTP/1.1 200 OK\n\n{\"version\":\"9.0\"}",
	}, map[string]error{
		"gh auth status":   errors.New("not logged in"),
		"glab auth status": errors.New("not logged in"),
	})
	r := defaultForgeResolver
	if got := r.resolveHost(ctx, "gitlab.com"); got != "gitlab" {
		t.Fatalf("gitlab.com resolved to %q", got)
	}
	if got := r.resolveHost(ctx, "codeberg.org"); got != "codeberg" {
		t.Fatalf("codeberg.org resolved to %q", got)
	}
	if fake.called("gh auth") {
		t.Fatal("cloud hosts must not be probed")
	}
	if got := r.resolveHost(ctx, "git.corp.example"); got != "gitlab" {
		t.Fatalf("self-managed GitLab resolved to %q", got)
	}
	if got := r.resolveHost(ctx, "code.home.example"); got != "forgejo" {
		t.Fatalf("Forgejo host resolved to %q", got)
	}
	if got := r.resolveHost(ctx, "unknown.example"); got != "" {
		t.Fatalf("unknown host resolved to %q", got)
	}
	// Negative results expire so a later sign-in is picked up.
	r.mu.Lock()
	res := r.byHost["unknown.example"]
	r.mu.Unlock()
	if res.expires.IsZero() || time.Until(res.expires) > forgeNegativeProbeTTL {
		t.Fatalf("negative probe should carry a TTL, got %+v", res)
	}
}

func TestForgeResolverAmbiguousHostIsNoForge(t *testing.T) {
	installFakeForgeCLI(t, map[string]string{
		"gh auth status":   "",
		"glab auth status": "",
		"tea login list":   `[]`,
	}, nil)
	if got := defaultForgeResolver.resolveHost(context.Background(), "both.example"); got != "" {
		t.Fatalf("ambiguous host resolved to %q", got)
	}
}

const gitlabMRJSON = `{"iid":7,"title":"Add rocket boosters","web_url":"https://gitlab.com/acme/rocket/-/merge_requests/7","state":"opened","source_branch":"feature/boost","target_branch":"main","sha":"%s","target_project_id":42,"draft":false,"has_conflicts":false,"detailed_merge_status":"mergeable","merge_when_pipeline_succeeds":false,"description":"Adds boosters.","labels":["rocket"],"updated_at":"2026-11-30T10:00:00Z","author":{"username":"ada"},"references":{"full":"acme/rocket!7"},"head_pipeline":{"id":900,"project_id":42,"status":"running"}}`

func TestGitLabCurrentPRStatusAndChecks(t *testing.T) {
	repo, head := newForgeRepo(t, "https://gitlab.com/acme/rocket.git", "feature/boost")
	mr := strings.Replace(gitlabMRJSON, "%s", head, 1)
	installFakeForgeCLI(t, map[string]string{
		"glab mr list --all --source-branch feature/boost": `[{"iid":3,"title":"Old","web_url":"https://gitlab.com/acme/rocket/-/merge_requests/3","state":"closed","source_branch":"feature/boost","target_branch":"main","sha":"old"},` + mr + `]`,
		"glab mr view 7 -F json":                           mr,
		"glab api projects/42/pipelines/900/jobs": `[
			{"id":3,"name":"deploy","stage":"deploy","status":"manual","allow_failure":false},
			{"id":1,"name":"unit","stage":"test","status":"success"},
			{"id":2,"name":"lint","stage":"test","status":"failed","allow_failure":true},
			{"id":4,"name":"docs","stage":"deploy","status":"manual","allow_failure":true}
		]`,
	}, nil)
	st := NewService().Status(context.Background(), repo, "main")
	if st.Forge == nil || st.Forge.ID != "gitlab" || st.Forge.RepoPath != "acme/rocket" || st.Forge.Host != "gitlab.com" {
		t.Fatalf("forge = %+v", st.Forge)
	}
	pr := st.PullRequest
	if pr == nil {
		t.Fatal("expected the open merge request")
	}
	if pr.Number != 7 || pr.State != "open" || pr.Mergeable == nil || !*pr.Mergeable || pr.Forge != "gitlab" || pr.ProjectPath != "acme/rocket" || pr.Author != "ada" {
		t.Fatalf("unexpected MR mapping: %+v", pr)
	}
	if len(pr.Checks) != 4 {
		t.Fatalf("checks = %+v", pr.Checks)
	}
	want := []struct {
		name, status, conclusion string
		traits                   []string
	}{
		{"test / unit", "completed", "success", nil},
		{"test / lint", "completed", "success", []string{protocol.ForgeCheckTraitWarning}},
		{"deploy / deploy", "queued", "", []string{protocol.ForgeCheckTraitManual, protocol.ForgeCheckTraitActionRequired}},
		{"deploy / docs", "completed", "skipped", []string{protocol.ForgeCheckTraitManual}},
	}
	for i, w := range want {
		c := pr.Checks[i]
		if c.Name != w.name || c.Status != w.status || c.Conclusion != w.conclusion || strings.Join(c.Traits, ",") != strings.Join(w.traits, ",") {
			t.Errorf("check %d = %+v, want %+v", i, c, w)
		}
	}
}

func TestGitLabMergeRefusesUnreadyMR(t *testing.T) {
	repo, _ := newForgeRepo(t, "git@gitlab.com:acme/rocket.git", "feature/boost")
	unready := strings.Replace(strings.Replace(gitlabMRJSON, "%s", "abc", 1), `"detailed_merge_status":"mergeable"`, `"detailed_merge_status":"ci_still_running"`, 1)
	fake := installFakeForgeCLI(t, map[string]string{"glab mr view 7 -F json": unready, "glab mr merge": "", "glab api --method POST": ""}, nil)
	svc := NewService()
	if err := svc.MergeChangeRequest(context.Background(), repo, 7, "", ""); err == nil {
		t.Fatal("expected merge to be refused")
	}
	if fake.called("glab mr merge") {
		t.Fatal("glab mr merge must not run for an unready MR")
	}
	// Auto-merge is allowed while the pipeline runs and uses glab's --auto-merge.
	if err := svc.SetChangeRequestAutoMerge(context.Background(), repo, 7, "rebase", true); err != nil {
		t.Fatal(err)
	}
	if !fake.called("glab mr merge 7 --auto-merge --yes --rebase") {
		t.Fatalf("auto-merge call missing: %v", fake.calls)
	}
	if err := svc.SetChangeRequestAutoMerge(context.Background(), repo, 7, "", false); err != nil {
		t.Fatal(err)
	}
	if !fake.called("glab api --method POST projects/:fullpath/merge_requests/7/cancel_merge_when_pipeline_succeeds") {
		t.Fatalf("auto-merge cancel call missing: %v", fake.calls)
	}
}

func TestGitLabCreateMRParsesURL(t *testing.T) {
	repo, head := newForgeRepo(t, "https://gitlab.com/acme/rocket.git", "feature/boost")
	fake := installFakeForgeCLI(t, map[string]string{
		"glab mr create":         "Creating merge request...\nhttps://gitlab.com/acme/rocket/-/merge_requests/7\n",
		"glab mr view 7 -F json": strings.Replace(gitlabMRJSON, "%s", head, 1),
		"glab api":               `[]`,
	}, nil)
	pr, err := NewService().CreateChangeRequest(context.Background(), repo, "Add rocket boosters", "secret body", "main", true)
	if err != nil {
		t.Fatal(err)
	}
	if pr.Number != 7 || pr.Forge != "gitlab" {
		t.Fatalf("pr = %+v", pr)
	}
	if !fake.called("glab mr create --title Add rocket boosters --description secret body --source-branch feature/boost --yes --target-branch main --draft") {
		t.Fatalf("create args: %v", fake.calls)
	}
	if got := redactForgeArgs([]string{"mr", "create", "--title", "t", "--description", "secret body"}); strings.Contains(got, "secret") {
		t.Fatalf("redaction leaked: %s", got)
	}
}

func TestGiteaListAndCurrentPRWithChecks(t *testing.T) {
	repo, head := newForgeRepo(t, "https://codeberg.org/acme/rocket.git", "fix/fuel")
	prAPI := `{"number":12,"html_url":"https://codeberg.org/acme/rocket/pulls/12","title":"Fix fuel gauge","body":"Gauge fix","state":"open","merged":false,"mergeable":true,"updated_at":"2026-11-29T08:00:00Z","user":{"login":"lin"},"head":{"ref":"fix/fuel","sha":"` + head + `"},"base":{"ref":"main"}}`
	installFakeForgeCLI(t, map[string]string{
		"tea pr list": `[
			{"index":"11","state":"open","url":"https://codeberg.org/acme/rocket/pulls/11","title":"WIP: other","mergeable":"false","base":"main","head":"bob:fix/fuel","ci":"pending","labels":"a, b"},
			{"index":"12","state":"open","url":"https://codeberg.org/acme/rocket/pulls/12","title":"Fix fuel gauge","mergeable":"true","base":"main","head":"fix/fuel","ci":"success"}
		]`,
		"tea api repos/acme/rocket/pulls/12": prAPI,
		"tea api repos/acme/rocket/commits/" + head + "/status": `{"state":"pending","statuses":[
			{"id":1,"status":"success","context":"woodpecker","target_url":"https://ci.example/1"},
			{"id":2,"status":"pending","context":"ci / build","target_url":"https://codeberg.org/acme/rocket/actions/runs/55/jobs/0"},
			{"id":3,"status":"warning","context":"coverage"}
		]}`,
		"tea api repos/acme/rocket/actions/tasks": `{"total_count":2,"workflow_runs":[
			{"id":801,"name":"build","head_sha":"` + head + `","status":"running","url":"https://codeberg.org/acme/rocket/actions/runs/55/jobs/0"},
			{"id":700,"name":"build","head_sha":"other","status":"success","url":"https://codeberg.org/acme/rocket/actions/runs/40/jobs/0"}
		]}`,
	}, nil)
	svc := NewService()
	prs, err := svc.ListPRs(context.Background(), repo, "open", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(prs) != 2 || prs[0].HeadBranch != "fix/fuel" || !prs[0].Draft || prs[0].Forge != "codeberg" || prs[1].Mergeable == nil || !*prs[1].Mergeable {
		t.Fatalf("prs = %+v", prs)
	}
	st := svc.Status(context.Background(), repo, "main")
	pr := st.PullRequest
	if pr == nil || pr.Number != 12 {
		t.Fatalf("current PR = %+v (cross-fork #11 must not match)", pr)
	}
	names := []string{}
	for _, c := range pr.Checks {
		names = append(names, c.Name+"="+c.Status+"/"+c.Conclusion)
	}
	got := strings.Join(names, ",")
	if got != "woodpecker=completed/success,coverage=completed/failure,build=in_progress/" {
		t.Fatalf("checks = %s", got)
	}
}

func TestSearchAndGetForgeItems(t *testing.T) {
	repo, _ := newForgeRepo(t, "https://gitlab.com/acme/rocket.git", "main2")
	installFakeForgeCLI(t, map[string]string{
		"glab issue list":           `[{"iid":4,"title":"Engine overheats","web_url":"https://gitlab.com/acme/rocket/-/issues/4","state":"opened","updated_at":"2026-11-01T00:00:00Z"},{"iid":7,"title":"Paint job","web_url":"https://gitlab.com/acme/rocket/-/issues/7","state":"opened","updated_at":"2026-11-03T00:00:00Z"}]`,
		"glab mr list":              `[{"iid":9,"title":"Engine cooling","web_url":"https://gitlab.com/acme/rocket/-/merge_requests/9","state":"opened","source_branch":"cool","target_branch":"main","updated_at":"2026-11-02T00:00:00Z"}]`,
		"glab issue view 4 -F json": `{"iid":4,"title":"Engine overheats","description":"Temp > 900K","web_url":"https://gitlab.com/acme/rocket/-/issues/4","state":"opened"}`,
	}, nil)
	svc := NewService()
	items, err := svc.SearchForgeItems(context.Background(), protocol.ForgeSearchRequest{Cwd: repo, Query: "engine"})
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || items[0].Kind != protocol.ForgeItemChangeRequest || items[0].Number != 9 || items[1].Number != 4 {
		t.Fatalf("items = %+v", items)
	}
	exact, err := svc.SearchForgeItems(context.Background(), protocol.ForgeSearchRequest{Cwd: repo, Query: "#7"})
	if err != nil || len(exact) != 1 || exact[0].Number != 7 {
		t.Fatalf("exact number search = %+v, %v", exact, err)
	}
	it, err := svc.GetForgeItem(context.Background(), protocol.ForgeItemRequest{Cwd: repo, Kind: protocol.ForgeItemIssue, Number: 4})
	if err != nil {
		t.Fatal(err)
	}
	if it.Forge != "gitlab" || it.Body != "Temp > 900K" || it.ProjectPath != "acme/rocket" || it.State != "open" {
		t.Fatalf("item = %+v", it)
	}
	att := it.Attachment()
	text := protocol.RenderForgeAttachment(att)
	if !strings.HasPrefix(text, "GitLab Issue #4: Engine overheats\nhttps://gitlab.com/acme/rocket/-/issues/4\nProject: acme/rocket") || !strings.HasSuffix(text, "Temp > 900K") {
		t.Fatalf("rendered attachment:\n%s", text)
	}
}

func TestNoForgeWithoutRemote(t *testing.T) {
	repo := t.TempDir()
	if _, err := runGit(context.Background(), repo, "init", "-b", "main"); err != nil {
		t.Fatal(err)
	}
	installFakeForgeCLI(t, nil, nil)
	svc := NewService()
	if info := svc.ForgeInfo(context.Background(), repo); info != nil {
		t.Fatalf("forge = %+v", info)
	}
	if _, err := svc.ListPRs(context.Background(), repo, "", 0); !errors.Is(err, ErrNoForge) {
		t.Fatalf("err = %v", err)
	}
}

func TestGitHubCurrentChangeRequestReportsMissingCLI(t *testing.T) {
	repo, _ := newForgeRepo(t, "https://github.com/acme/rocket.git", "feature/boost")
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not on PATH")
	}
	// PATH holds only git, so gh is missing.
	bin := t.TempDir()
	if err := os.Symlink(gitPath, filepath.Join(bin, "git")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	installFakeForgeCLI(t, nil, nil)
	_, err = NewService().ChangeRequestChecks(context.Background(), repo, 0)
	if err == nil || !strings.Contains(err.Error(), "gh CLI not found") {
		t.Fatalf("err = %v, want gh CLI not found", err)
	}
}

// TestGiteaWriteTellsAnErrorPage reports a page of a proxy in front of Gitea as the failure it is, since tea exits 0 whatever the server answers.
func TestGiteaWriteTellsAnErrorPage(t *testing.T) {
	prev := forgeCLIInput
	t.Cleanup(func() { forgeCLIInput = prev })
	for answer, ok := range map[string]bool{
		`{"id":3,"body":"hi"}`: true,
		"":                     true,
		`{"message":"token does not have the required scope"}`: false,
		"<html><title>502 Bad Gateway</title></html>\n":        false,
		"404 page not found\n":                                 false,
	} {
		forgeCLIInput = func(context.Context, string, string, []byte, ...string) (string, error) { return answer, nil }
		if err := giteaAPIWrite(context.Background(), t.TempDir(), "POST", "repos/a/b/issues/1/comments", map[string]any{"body": "hi"}); (err == nil) != ok {
			t.Errorf("answer %q: err = %v", answer, err)
		}
	}
}
