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
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ShipRestackVisualAcceptance covers Amp's Ship and Restack: Ship's confirmation names the target and the session before the ship prompt reaches the session; Restack folds the branch's commits and the card shows the commit count change; a restack whose final tree changed shows the files and offers the reset to the previous HEAD.
func ShipRestackVisualAcceptance(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)

	cwd := fixture.DemoWorkspaceCwd(t, d)
	cl := fixture.DialTestDaemon(t, d)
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
	idle := func() bool {
		a, err := cl.GetSession(ctx, session.ID)
		return err == nil && a.Status == protocol.SessionStatusIdle
	}
	app.WaitUntil(10*time.Second, idle)

	// A feature branch with three commits, committed by the demo agent under a local identity.
	fixture.RunGitT(t, cwd, "config", "user.name", "Kaji")
	fixture.RunGitT(t, cwd, "config", "user.email", "kaji@example.com")
	fixture.RunGitT(t, cwd, "checkout", "-q", "-b", "feat/greeting")
	for _, c := range []struct{ body, msg string }{
		{"package main\n\nfunc greet() string { return \"hi\" }\n", "feat: add greet"},
		{"package main\n\nfunc greet() string { return \"hello\" }\n", "wip"},
		{"package main\n\n// greet says hello.\nfunc greet() string { return \"hello\" }\n", "docs: comment greet"},
	} {
		if err := os.WriteFile(filepath.Join(cwd, "greet.go"), []byte(c.body), 0o644); err != nil {
			t.Fatal(err)
		}
		fixture.RunGitT(t, cwd, "add", "-A")
		fixture.RunGitT(t, cwd, "commit", "-q", "-m", c.msg)
	}
	oldHead := fixture.ShipGitOutput(t, cwd, "rev-parse", "HEAD")

	fixture.ShowDocument(app, "diff")
	fixture.ShowDocument(app, "git")
	app.WaitFor("id:pane-git", 3*time.Second)
	app.WaitFor("id:git-branch-select >> text:feat/greeting", 10*time.Second)

	// 1. Ship asks first, naming the target and the session.
	app.Press("id:git-ship-btn")
	app.WaitFor("id:git-ship-dialog", 20*time.Second)
	if got := app.Find("id:git-ship-target").Text; got != "Push branch feat/greeting and open a PR into main" {
		t.Fatalf("ship target = %q", got)
	}
	if got := app.Find("id:git-ship-session").Text; got != "Session: "+session.Title {
		t.Fatalf("ship session = %q", got)
	}
	app.Settle()
	app.Screenshot("ship-restack/01-ship-confirmation")
	app.Press("id:git-ship-confirm")
	app.WaitForGone("id:git-ship-dialog", 3*time.Second)
	app.WaitUntil(10*time.Second, func() bool {
		resp, err := cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{SessionID: session.ID})
		if err != nil {
			return false
		}
		for _, row := range resp.Rows {
			if row.Item.Type == protocol.TimelineUserMessage && strings.HasPrefix(row.Item.ID, protocol.ShipMessagePrefix) && strings.Contains(row.Item.Text, "Ship the work on `feat/greeting` as a pull request against `main`") {
				return true
			}
		}
		return false
	})
	app.WaitUntil(15*time.Second, func() bool {
		a, err := cl.GetSession(ctx, session.ID)
		return err == nil && a.Status == protocol.SessionStatusIdle && a.Labels[protocol.LabelShip] == ""
	})

	// 2. Restack folds the three commits into one; the card shows the change and links to the commits.
	app.Press("id:git-merge-menu")
	app.WaitFor("id:git-restack", 3*time.Second)
	app.WaitUntil(10*time.Second, func() bool { return !app.Find("id:git-restack").Props.Disabled })
	app.Settle()
	app.Screenshot("ship-restack/02-git-menu")
	app.Press("id:git-restack")
	fixture.ShowDocument(app, "chat")
	app.WaitFor("id:restack-card >> text:Restacked: 3 → 1 commit", 15*time.Second)
	if got := fixture.ShipGitOutput(t, cwd, "rev-list", "--count", "main..HEAD"); got != "1" {
		t.Fatalf("commits after restack = %s, want 1", got)
	}
	app.Settle()
	app.Screenshot("ship-restack/03-restack-card")
	app.WaitUntil(10*time.Second, idle)

	// 3. A commit hook that rewrites a file during the restack changes the final tree: the card lists the file and resets to the previous HEAD.
	fixture.RunGitT(t, cwd, "reset", "-q", "--hard", oldHead)
	hook := filepath.Join(cwd, ".git", "hooks", "pre-commit")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\nprintf '\\n// formatted\\n' >> greet.go\ngit add greet.go\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	fixture.ShowDocument(app, "git")
	app.WaitFor("id:pane-git", 3*time.Second)
	app.Press("id:git-merge-menu")
	app.WaitFor("id:git-restack", 3*time.Second)
	app.WaitUntil(10*time.Second, func() bool { return !app.Find("id:git-restack").Props.Disabled })
	app.Press("id:git-restack")
	fixture.ShowDocument(app, "chat")
	app.WaitFor("text:Restack changed the code", 15*time.Second)
	app.WaitFor("id:restack-reset", 3*time.Second)
	resp, err := cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{SessionID: session.ID})
	if err != nil {
		t.Fatal(err)
	}
	var mismatch *protocol.Restack
	for _, row := range resp.Rows {
		if r := row.Item.Restack; r != nil && r.Status == protocol.RestackMismatch {
			mismatch = r
		}
	}
	if mismatch == nil || len(mismatch.Files) != 1 || mismatch.Files[0].Path != "greet.go" {
		t.Fatalf("mismatch card = %+v", mismatch)
	}
	if err := os.Remove(hook); err != nil {
		t.Fatal(err)
	}
	app.Settle()
	app.Screenshot("ship-restack/04-restack-mismatch")
	app.Press("id:restack-reset")
	app.WaitFor("id:restack-reset-dialog", 3*time.Second)
	app.Press("id:restack-reset-confirm")
	app.WaitFor("id:restack-card-outcome", 10*time.Second)
	if got := app.Find("id:restack-card-outcome").Text; got != "Reset feat/greeting to "+oldHead[:7] {
		t.Fatalf("restack outcome = %q", got)
	}
	if got := fixture.ShipGitOutput(t, cwd, "rev-parse", "HEAD"); got != oldHead {
		t.Fatalf("HEAD after reset = %s, want %s", got, oldHead)
	}
	app.WaitForGone("id:restack-reset", 3*time.Second)
	app.Settle()
	app.Screenshot("ship-restack/05-restack-reset")
}
