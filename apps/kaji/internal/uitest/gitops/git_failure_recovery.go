//go:build !js

package gitops

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// GitFailureRecovery covers Orca's "Fix with session": a failing pre-commit hook shows the recovery card with the hook output in the chat's attention slot, and the prompt goes to the session picked in the card; a rebase stopped on conflicts shows the card in the chat's attention slot too.
func GitFailureRecovery(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)

	cwd := fixture.DemoWorkspaceCwd(t, d)
	cl := fixture.DialTestDaemon(t, d)
	// The context spans the commit, the recovery card and the prompt reaching the session, which can take longer than 10 seconds on a -target run.
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	list, err := cl.ListWorkspaces(ctx, false)
	if err != nil || len(list) == 0 {
		t.Fatalf("list workspaces: %v", err)
	}
	sessions, err := cl.ListSessions(ctx, list[0].ID, false)
	if err != nil || len(sessions) != 1 {
		t.Fatalf("list sessions: %v (%d)", err, len(sessions))
	}
	session := sessions[0]

	// A pre-commit hook that fails like a linter would.
	hook := filepath.Join(cwd, ".git", "hooks", "pre-commit")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\necho 'lint: main.go:6:2: fmt.Println call has possible formatting directive %d'\necho 'lint: 1 issue found'\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cwd, "main.go"), []byte("package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println(\"%d greetings from Kaji!\")\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fixture.RunGitT(t, cwd, "add", "main.go")

	fixture.ShowDocument(app, "diff")
	fixture.ShowDocument(app, "git")
	app.WaitFor("id:pane-git", 3*time.Second)
	app.Press("id:ship-menu")
	app.WaitFor("id:ship-menu-commit", 3*time.Second)
	app.WaitUntil(5*time.Second, func() bool { return !app.Find("id:ship-menu-commit").Props.Disabled })
	app.Press("id:ship-menu-commit")
	app.WaitFor("id:ship-commit-msg", 5*time.Second)
	app.WaitFor("id:ship-commit-file-main.go", 5*time.Second)
	// Only the staged file goes into this commit.
	app.Press("id:ship-commit-file-notes.md")
	app.Type("id:ship-commit-msg", "feat: count greetings")
	app.Press("id:ship-commit-submit")
	app.WaitFor("id:ship-primary >> text:Commit failed", 10*time.Second)
	// The recovery card waits in the chat's attention slot.
	fixture.ShowDocument(app, "chat")
	app.WaitFor("id:attention-slot >> id:git-recovery-card", 10*time.Second)
	app.WaitFor("id:attention-header >> text:Git", 3*time.Second)
	app.WaitFor("id:git-recovery-card >> "+"text:"+locales.In("en").GitRecoveryCommitHook(), 3*time.Second)
	app.WaitFor("id:git-recovery-card >> text:1 issue found", 3*time.Second)
	app.Type("id:git-recovery-instruction", "Keep the greeting text unchanged")
	app.Settle()
	app.Screenshot("git-failure-recovery/commit-hook-card")

	// Pick the workspace's session in the target picker and send.
	app.Press("id:git-recovery-target")
	app.Press("role:option " + session.Title)
	app.Press("id:git-recovery-send")
	app.WaitForGone("id:git-recovery-card", 5*time.Second)
	app.WaitFor("text:Fix the failed git commit in this worktree >> nth=0", 5*time.Second)

	deadline := time.Now().Add(10 * time.Second)
	for {
		resp, err := cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{SessionID: session.ID})
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(resp.Rows)
		if strings.Contains(string(raw), "Fix the failed git commit") && strings.Contains(string(raw), "Keep the greeting text unchanged") && strings.Contains(string(raw), "lint: 1 issue found") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("session %s did not receive the recovery prompt", session.ID)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if after, err := cl.ListSessions(ctx, list[0].ID, false); err != nil || len(after) != 1 {
		t.Fatalf("the prompt should reach the chosen session, not a new one: %v (%d sessions)", err, len(after))
	}

	// A rebase that stops on conflicts shows in the attention slot until it is resolved.
	if err := os.Remove(hook); err != nil {
		t.Fatal(err)
	}
	fixture.RunGitT(t, cwd, "reset", "-q", "--hard")
	fixture.RunGitT(t, cwd, "checkout", "-q", "-b", "docs/readme")
	if err := os.WriteFile(filepath.Join(cwd, "README.md"), []byte("# Kaji Demo\n\nA feature branch rewording.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fixture.RunGitT(t, cwd, "commit", "-qam", "docs: reword readme")
	fixture.RunGitT(t, cwd, "checkout", "-q", "main")
	if err := os.WriteFile(filepath.Join(cwd, "README.md"), []byte("# Kaji Demo\n\nA main branch rewording.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	fixture.RunGitT(t, cwd, "commit", "-qam", "docs: polish readme")
	fixture.RunGitT(t, cwd, "checkout", "-q", "docs/readme")
	rebase := exec.Command("git", "rebase", "main")
	rebase.Dir = cwd
	rebase.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Kaji", "GIT_AUTHOR_EMAIL=kaji@example.com", "GIT_COMMITTER_NAME=Kaji", "GIT_COMMITTER_EMAIL=kaji@example.com")
	if out, err := rebase.CombinedOutput(); err == nil {
		t.Fatalf("rebase should stop on the conflict: %s", out)
	}

	fixture.ShowDocument(app, "git")
	app.WaitFor("id:pane-git", 3*time.Second)
	fixture.ShowDocument(app, "chat")
	app.WaitFor("id:git-recovery-card >> "+"text:"+locales.In("en").GitRecoveryRebaseStopped(), 15*time.Second)
	app.WaitFor("id:git-recovery-card >> text:README.md", 3*time.Second)
	if app.Exists("id:git-recovery-dismiss") {
		t.Fatal("a paused rebase cannot be dismissed")
	}
	app.Settle()
	app.Screenshot("git-failure-recovery/rebase-conflict-card")

	fixture.RunGitT(t, cwd, "rebase", "--abort")
	fixture.ShowDocument(app, "diff")
	fixture.ShowDocument(app, "git")
	fixture.ShowDocument(app, "chat")
	app.WaitForGone("id:git-recovery-card", 15*time.Second)
}
