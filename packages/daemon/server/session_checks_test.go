//go:build !js

package server_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// fakeGHForChecks opens PR #12 and reports it with the commit and the state of its one check that dir/head and dir/check hold. Every read of the PR adds a line to dir/reads.
func fakeGHForChecks(t *testing.T, dir string) {
	t.Helper()
	bin := t.TempDir()
	script := `#!/bin/sh
case "$1 $2" in
"pr create") echo "https://github.com/acme/widgets/pull/12" ;;
"pr view") echo '{"number":12,"title":"Add dark mode","body":"","state":"OPEN","url":"https://github.com/acme/widgets/pull/12","isDraft":false,"headRefName":"dark","headRefOid":"a1","baseRefName":"main","author":{"login":"dev"},"statusCheckRollup":[]}' ;;
"api graphql")
  head=$(cat "DIR/head"); check=$(cat "DIR/check")
  echo read >> "DIR/reads"
  printf 'HTTP/2.0 200 OK\r\n\r\n{"data":{"repository":{"pullRequest":{"state":"OPEN","headRefOid":"%s","reviewDecision":null,"statusCheckRollup":{"state":"PENDING","contexts":{"nodes":[{"__typename":"CheckRun","id":"run-%s","name":"unit-tests",%s,"detailsUrl":"https://github.com/acme/widgets/actions/runs/2"}]}},"comments":{"nodes":[]},"reviews":{"nodes":[]},"reviewThreads":{"nodes":[]}}}}}\n' "$head" "$head" "$check"
  ;;
*) echo "unsupported: $*" >&2; exit 1 ;;
esac
`
	if err := os.WriteFile(filepath.Join(bin, "gh"), []byte(strings.ReplaceAll(script, "DIR", dir)), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestOpenedPullRequestSendsItsFailedChecksToTheSession(t *testing.T) {
	const pending, failed = `"status":"IN_PROGRESS","conclusion":null`, `"status":"COMPLETED","conclusion":"FAILURE"`
	forge := t.TempDir()
	set := func(name, value string) {
		t.Helper()
		// A read in between must not find the file empty.
		tmp := filepath.Join(forge, name+".new")
		if err := os.WriteFile(tmp, []byte(value), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(tmp, filepath.Join(forge, name)); err != nil {
			t.Fatal(err)
		}
	}
	set("head", "a1")
	set("check", pending)
	fakeGHForChecks(t, forge)

	root := t.TempDir()
	origin, repo := filepath.Join(root, "origin.git"), filepath.Join(root, "repo")
	gitIn(t, root, "init", "--bare", "-b", "main", origin)
	gitIn(t, root, "init", "-b", "main", repo)
	gitIn(t, repo, "commit", "--allow-empty", "-m", "initial")
	gitIn(t, repo, "remote", "add", "origin", origin)
	gitIn(t, repo, "push", "-u", "origin", "main")
	gitIn(t, repo, "checkout", "-b", "dark")
	gitIn(t, repo, "commit", "--allow-empty", "-m", "dark mode")
	gitIn(t, repo, "push", "-u", "origin", "dark")

	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0", ChangeRequestPollInterval: 100 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	ws, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo})
	if err != nil {
		t.Fatal(err)
	}
	s, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: ws.Workspace.ID, Cwd: repo, Config: protocol.SessionConfig{Provider: "demo"}})
	if err != nil {
		t.Fatal(err)
	}

	waitUntil := func(what string, ok func() bool) {
		t.Helper()
		for !ok() {
			select {
			case <-ctx.Done():
				t.Fatalf("timed out waiting for %s", what)
			case <-time.After(50 * time.Millisecond):
			}
		}
	}
	reads := func() int {
		b, _ := os.ReadFile(filepath.Join(forge, "reads"))
		return strings.Count(string(b), "\n")
	}
	reports := func() []protocol.TimelineItem {
		t.Helper()
		res, err := cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{SessionID: s.ID, Limit: 500})
		if err != nil {
			t.Fatal(err)
		}
		var out []protocol.TimelineItem
		for _, r := range res.Rows {
			if r.Item.ToolName == protocol.SessionNotificationChecksFailed {
				out = append(out, r.Item)
			}
		}
		return out
	}
	// atRest waits until the session has ended its turn and the pull request was read a few times after that.
	atRest := func() {
		t.Helper()
		waitUntil("the end of the turn", func() bool {
			snap, err := cl.GetSession(ctx, s.ID)
			return err == nil && snap.Status == protocol.SessionStatusIdle
		})
		seen := reads()
		waitUntil("more reads", func() bool { return reads() >= seen+4 })
	}

	if _, err := cl.CreatePR(ctx, repo, "Add dark mode", "Adds a dark theme.", "main", false, s.ID); err != nil {
		t.Fatal(err)
	}
	waitUntil("the session to follow its pull request", func() bool {
		refs, err := cl.ListSessionPRRefs(ctx, s.ID)
		watches, watchErr := cl.ListChangeRequestWatches(ctx, s.ID)
		return err == nil && watchErr == nil && len(refs) == 1 && refs[0].Origin == protocol.SessionPRRefCreated && len(watches) == 1
	})
	atRest()
	if got := reports(); len(got) != 0 {
		t.Fatalf("reported a check that still runs: %+v", got)
	}

	set("check", failed)
	waitUntil("the first report", func() bool { return len(reports()) == 1 })
	atRest()
	got := reports()
	if len(got) != 1 {
		t.Fatalf("one run was reported %d times", len(got))
	}
	for _, want := range []string{"unit-tests", "a1", "https://github.com/acme/widgets/pull/12"} {
		if !strings.Contains(got[0].Detail.Output, want) {
			t.Fatalf("the report does not name %s: %q", want, got[0].Detail.Output)
		}
	}

	set("head", "b2")
	waitUntil("the report of the next commit", func() bool { return len(reports()) == 2 })
	atRest()

	cfg, err := cl.GetDaemonConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.SendFailedChecks {
		t.Fatal("failed checks should be sent unless the user switched it off")
	}
	cfg.SendFailedChecks = false
	if _, err := cl.SetDaemonConfig(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	set("head", "c3")
	atRest()
	if got := reports(); len(got) != 2 {
		t.Fatalf("reported after the switch was turned off: %d reports", len(got))
	}
}
