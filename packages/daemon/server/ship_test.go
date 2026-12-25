//go:build !js

package server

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

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/providers"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// shipScriptProvider is a scripted coding agent: it records every prompt and runs the current script in the session's checkout, as a real session rewriting history would.
type shipScriptProvider struct {
	mu      sync.Mutex
	prompts []string
	script  func(cwd string) error
}

func (*shipScriptProvider) ID() string { return "shipscript" }
func (*shipScriptProvider) Snapshot(context.Context) protocol.ProviderSnapshotEntry {
	return protocol.ProviderSnapshotEntry{
		Provider: "shipscript", Label: "Ship Script", Status: protocol.ProviderStatusReady, Enabled: true,
		Models: []protocol.AgentModelDefinition{{Provider: "shipscript", ID: "script", Label: "Script", IsDefault: true}},
	}
}
func (*shipScriptProvider) Capabilities() protocol.AgentCapabilityFlags {
	return protocol.AgentCapabilityFlags{}
}
func (*shipScriptProvider) ListProviderSessions(context.Context, string) ([]protocol.ProviderSessionSummary, error) {
	return nil, nil
}
func (p *shipScriptProvider) RunTurn(_ context.Context, req providers.TurnRequest, sink providers.EventSink) (providers.TurnResult, error) {
	// The daemon also asks the session's provider for titles and other metadata in the background; those turns must not run the script, which can outlive the test and touch its repository.
	if strings.HasPrefix(req.SessionID, "metadata-") {
		return providers.TurnResult{}, errors.New("shipscript: metadata turns are not scripted")
	}
	p.mu.Lock()
	p.prompts = append(p.prompts, req.Prompt)
	script := p.script
	p.mu.Unlock()
	if script != nil {
		if err := script(req.Cwd); err != nil {
			return providers.TurnResult{}, err
		}
	}
	sink.OnAssistantDelta("Done.")
	return providers.TurnResult{LastText: "Done."}, nil
}

func (p *shipScriptProvider) setScript(fn func(cwd string) error) {
	p.mu.Lock()
	p.script = fn
	p.mu.Unlock()
}

func (p *shipScriptProvider) lastPrompt() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if len(p.prompts) == 0 {
		return ""
	}
	return p.prompts[len(p.prompts)-1]
}

func shipGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func waitShip(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func TestShipAndRestackDaemonFlows(t *testing.T) {
	t.Setenv("GIT_AUTHOR_NAME", "Kaji Test")
	t.Setenv("GIT_AUTHOR_EMAIL", "test@kaji.dev")
	t.Setenv("GIT_COMMITTER_NAME", "Kaji Test")
	t.Setenv("GIT_COMMITTER_EMAIL", "test@kaji.dev")
	d := startTestDaemon(t, t.TempDir())
	prov := &shipScriptProvider{}
	d.providers.Register(prov)
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	repo := t.TempDir()
	shipGit(t, repo, "init", "-q", "-b", "main")
	write := func(rel, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repo, rel), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("README.md", "# Demo\n")
	shipGit(t, repo, "add", "-A")
	shipGit(t, repo, "commit", "-q", "-m", "initial")
	shipGit(t, repo, "checkout", "-q", "-b", "feat/greeting")
	for _, c := range []struct{ body, msg string }{
		{"package main\n", "feat: add greet"},
		{"package main\n\nfunc greet() {}\n", "wip"},
		{"package main\n\nfunc greet() string { return \"hi\" }\n", "fix: return greeting"},
	} {
		write("greet.go", c.body)
		shipGit(t, repo, "add", "-A")
		shipGit(t, repo, "commit", "-q", "-m", c.msg)
	}
	created, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: repo})
	if err != nil {
		t.Fatal(err)
	}
	wsID := created.Workspace.ID

	// 1. A dry run names the default branch_pr target and says a new session would ship.
	preview, err := cl.ShipWorkspace(ctx, protocol.WorkspaceShipRequest{WorkspaceID: wsID, DryRun: true})
	if err != nil {
		t.Fatal(err)
	}
	if preview.Target.Mode != protocol.ShipBranchPR || preview.Target.Branch != "feat/greeting" || preview.Target.Base != "main" || !preview.Confirm || preview.Session != nil {
		t.Fatalf("preview = %+v", preview)
	}

	// 2. Shipping renders the policy's prompt with the branch and base and queues it on the workspace's session, which carries the ship label until that turn ends.
	ag, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: wsID, Cwd: repo, Config: protocol.SessionConfig{Provider: "shipscript"}})
	if err != nil {
		t.Fatal(err)
	}
	shipped, err := cl.ShipWorkspace(ctx, protocol.WorkspaceShipRequest{WorkspaceID: wsID})
	if err != nil {
		t.Fatal(err)
	}
	if shipped.Session == nil || shipped.Session.ID != ag.ID || !strings.Contains(shipped.Text, "Ship the work on `feat/greeting` as a pull request against `main`") {
		t.Fatalf("ship = %+v", shipped)
	}
	waitShip(t, "the ship prompt", func() bool { return strings.Contains(prov.lastPrompt(), "pull_request_create") })
	waitShip(t, "the ship label to clear", func() bool {
		a, ok := d.sessions.Get(ag.ID)
		return ok && a.Status == protocol.SessionStatusIdle && a.Labels[protocol.LabelShip] == ""
	})

	// 3. kaji.yaml's ship section wins over the project default: trunk with its test command, without confirmation.
	write("kaji.yaml", "ship:\n  mode: trunk\n  test_command: make check\n  confirm: false\n")
	trunk, err := cl.ShipWorkspace(ctx, protocol.WorkspaceShipRequest{WorkspaceID: wsID})
	if err != nil {
		t.Fatal(err)
	}
	if trunk.Target.Mode != protocol.ShipTrunk || trunk.Target.Remote != "origin" || trunk.Confirm || !strings.Contains(trunk.Text, "straight to `main`") || !strings.Contains(trunk.Text, "Run `make check`") {
		t.Fatalf("trunk ship = %+v", trunk)
	}
	waitShip(t, "the trunk turn", func() bool {
		a, ok := d.sessions.Get(ag.ID)
		return ok && a.Status == protocol.SessionStatusIdle && a.Labels[protocol.LabelShip] == ""
	})
	if err := os.Remove(filepath.Join(repo, "kaji.yaml")); err != nil {
		t.Fatal(err)
	}

	// 4. Restack refuses a worktree with uncommitted changes to tracked files.
	write("greet.go", "package main // edited\n")
	if _, err := cl.RestackWorkspace(ctx, protocol.WorkspaceRestackRequest{WorkspaceID: wsID}); err == nil || !strings.Contains(err.Error(), "uncommitted") {
		t.Fatalf("dirty restack: err = %v", err)
	}
	shipGit(t, repo, "checkout", "--", "greet.go")

	// A session still working in the checkout could commit after the old head is recorded, so Restack waits for its turn to end.
	release := make(chan struct{})
	prov.setScript(func(string) error { <-release; return nil })
	if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: ag.ID, Text: "keep working"}); err != nil {
		t.Fatal(err)
	}
	waitShip(t, "the session to run", func() bool {
		a, ok := d.sessions.Get(ag.ID)
		return ok && a.Status == protocol.SessionStatusRunning
	})
	if _, err := cl.RestackWorkspace(ctx, protocol.WorkspaceRestackRequest{WorkspaceID: wsID}); err == nil || !strings.Contains(err.Error(), "still working") {
		t.Fatalf("restack during a turn: err = %v", err)
	}
	close(release)
	waitShip(t, "the session to idle", func() bool {
		a, ok := d.sessions.Get(ag.ID)
		return ok && a.Status == protocol.SessionStatusIdle
	})
	if refs := shipGit(t, repo, "for-each-ref", "refs/kaji/restack"); refs != "" {
		t.Fatalf("a refused restack left backup refs: %s", refs)
	}

	restackTo := func(status protocol.RestackStatus) protocol.Restack {
		t.Helper()
		resp, err := cl.RestackWorkspace(ctx, protocol.WorkspaceRestackRequest{WorkspaceID: wsID})
		if err != nil {
			t.Fatal(err)
		}
		if resp.Session.ID != ag.ID || resp.Restack.OldCommits != 3 || shipGit(t, repo, "rev-parse", resp.Restack.BackupRef) != resp.Restack.OldHead {
			t.Fatalf("restack = %+v", resp.Restack)
		}
		var r protocol.Restack
		waitShip(t, "the restack verification", func() bool {
			got, ok, err := d.store.GetRestack(resp.Restack.ID)
			r = got
			return err == nil && ok && got.Status != protocol.RestackPending
		})
		if r.Status != status {
			t.Fatalf("restack status = %s, want %s (%+v)", r.Status, status, r)
		}
		rows, err := cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{SessionID: ag.ID})
		if err != nil {
			t.Fatal(err)
		}
		var card *protocol.Restack
		for _, row := range rows.Rows {
			if row.Item.Type == protocol.TimelineRestack && row.Item.Restack != nil && row.Item.Restack.ID == r.ID {
				card = row.Item.Restack
			}
		}
		if card == nil || card.Status != status || card.TurnID == "" {
			t.Fatalf("restack card = %+v", card)
		}
		return r
	}

	// A turn that fails or leaves the branch alone is no restack: nothing to report, and no backup ref stays behind.
	for _, turnErr := range []error{errors.New("no usable model"), nil} {
		prov.setScript(func(string) error { return turnErr })
		resp, err := cl.RestackWorkspace(ctx, protocol.WorkspaceRestackRequest{WorkspaceID: wsID})
		if err != nil {
			t.Fatal(err)
		}
		waitShip(t, "the restack to be dropped", func() bool {
			_, ok, err := d.store.GetRestack(resp.Restack.ID)
			return err == nil && !ok
		})
		waitShip(t, "the backup ref to go", func() bool { return shipGit(t, repo, "for-each-ref", "refs/kaji/restack") == "" })
	}

	// 5. A rewrite into one commit keeps the tree: the card records 3 → 1 commits.
	squash := func(cwd string) error {
		base := shipGit(t, cwd, "merge-base", "main", "HEAD")
		shipGit(t, cwd, "reset", "-q", "--soft", base)
		shipGit(t, cwd, "commit", "-q", "-m", "feat: add greet")
		return nil
	}
	prov.setScript(squash)
	equal := restackTo(protocol.RestackEqual)
	if equal.NewCommits != 1 || !strings.Contains(prov.lastPrompt(), "since `"+equal.MergeBase+"`") {
		t.Fatalf("equal restack = %+v, prompt %q", equal, prov.lastPrompt())
	}

	// 6. A rewrite that changed the code is a mismatch listing the file, and the reset restores the saved head.
	shipGit(t, repo, "reset", "-q", "--hard", equal.BackupRef)
	prov.setScript(func(cwd string) error {
		if err := squash(cwd); err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(cwd, "greet.go"), []byte("package main\n\nfunc greet() string { return \"hello\" }\n"), 0o644); err != nil {
			return err
		}
		shipGit(t, cwd, "commit", "-q", "-am", "fix: say hello")
		return nil
	})
	mismatch := restackTo(protocol.RestackMismatch)
	if len(mismatch.Files) != 1 || mismatch.Files[0].Path != "greet.go" {
		t.Fatalf("mismatch files = %+v", mismatch.Files)
	}
	reset, err := cl.ResolveRestack(ctx, protocol.WorkspaceRestackResolveRequest{RestackID: mismatch.ID, Action: protocol.RestackActionReset})
	if err != nil {
		t.Fatal(err)
	}
	if reset.Status != protocol.RestackReset || shipGit(t, repo, "rev-parse", "HEAD") != mismatch.OldHead {
		t.Fatalf("reset = %+v, HEAD %s", reset, shipGit(t, repo, "rev-parse", "HEAD"))
	}
	if _, err := cl.ResolveRestack(ctx, protocol.WorkspaceRestackResolveRequest{RestackID: mismatch.ID, Action: protocol.RestackActionKeep}); err == nil {
		t.Fatal("a settled restack should not be resolved twice")
	}
}
