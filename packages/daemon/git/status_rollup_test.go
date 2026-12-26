//go:build !js && !windows

package git

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// TestCommitStatusesAreChecks reads a pull request with both kinds of checks gh reports: check runs, and the commit statuses of services such as Vercel or CircleCI.
func TestCommitStatusesAreChecks(t *testing.T) {
	r := newTestRepo(t)
	pr := `{"number":7,"title":"T","state":"OPEN","url":"https://github.com/acme/w/pull/7","headRefName":"feat","baseRefName":"main","author":{"login":"a"},"statusCheckRollup":[
		{"__typename":"CheckRun","name":"test","status":"COMPLETED","conclusion":"SUCCESS","detailsUrl":"https://github.com/acme/w/actions/runs/1/job/2"},
		{"__typename":"StatusContext","context":"vercel","state":"SUCCESS","targetUrl":"https://vercel.com/x"},
		{"__typename":"StatusContext","context":"ci/circleci","state":"FAILURE","targetUrl":"https://circleci.com/x"},
		{"__typename":"StatusContext","context":"codecov","state":"ERROR","targetUrl":""},
		{"__typename":"StatusContext","context":"deploy","state":"PENDING","targetUrl":""},
		{"__typename":"StatusContext","context":"required","state":"EXPECTED","targetUrl":""}]}`
	bin := t.TempDir()
	script := "#!/bin/sh\ncase \"$1 $2\" in\n\"pr list\") echo '[" + pr + "]' ;;\n*) echo '" + pr + "' ;;\nesac\n"
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	want := []protocol.CICheck{
		{Name: "test", Status: "completed", Conclusion: "success", URL: "https://github.com/acme/w/actions/runs/1/job/2"},
		{Name: "vercel", Status: "completed", Conclusion: "success", URL: "https://vercel.com/x"},
		{Name: "ci/circleci", Status: "completed", Conclusion: "failure", URL: "https://circleci.com/x"},
		{Name: "codecov", Status: "completed", Conclusion: "failure"},
		{Name: "deploy", Status: "in_progress"},
		{Name: "required", Status: "queued"},
	}
	for what, read := range map[string]func() (*protocol.PullRequestInfo, error){
		"PRChecks":               func() (*protocol.PullRequestInfo, error) { return r.svc.PRChecks(r.ctx, r.dir, 7) },
		"lookupGitHubPR":         func() (*protocol.PullRequestInfo, error) { return r.svc.lookupGitHubPR(r.ctx, r.dir) },
		"PullRequestForCheckout": func() (*protocol.PullRequestInfo, error) { return r.svc.PullRequestForCheckout(r.ctx, r.dir) },
		"ListGitHubPRs": func() (*protocol.PullRequestInfo, error) {
			prs, err := r.svc.ListGitHubPRs(r.ctx, r.dir, "")
			if err != nil || len(prs) != 1 {
				return nil, err
			}
			return &prs[0], nil
		},
	} {
		if got, err := read(); err != nil || got == nil || !reflect.DeepEqual(got.Checks, want) {
			t.Errorf("%s = %+v, %v", what, got, err)
		}
	}
}

// TestNumericRepositoryNamesStayText asks GitHub about a repository whose owner and name are all digits, which gh turns into numbers unless told not to.
func TestNumericRepositoryNamesStayText(t *testing.T) {
	r := newTestRepo(t)
	bin := t.TempDir()
	log := filepath.Join(bin, "log")
	script := "#!/bin/sh\ncase \"$1 $2\" in\n\"repo view\") echo '{\"owner\":{\"login\":\"1234\"},\"name\":\"2048\"}' ;;\n*) echo \"$@\" | tr '\\n' ' ' >> '" + log + "'; echo >> '" + log + "'; echo '{}' ;;\nesac\n"
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	r.git("remote", "add", "origin", "https://github.com/1234/2048.git")
	_, _ = r.svc.PRCheckoutTarget(r.ctx, r.dir, 7)
	_, _ = r.svc.PRActivity(r.ctx, r.dir, 7)
	_, _ = r.svc.ReadGitHubChangeRequest(r.ctx, "https://github.com/1234/2048/pull/7")
	out, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	calls := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(calls) != 3 {
		t.Fatalf("calls = %q", calls)
	}
	for _, call := range calls {
		if !strings.Contains(call, "-f owner=1234 -f name=2048 -F number=7") {
			t.Errorf("gh gets the names as numbers: ...%s", call[max(0, len(call)-80):])
		}
	}
}
