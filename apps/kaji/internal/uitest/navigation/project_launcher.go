//go:build !js

package navigation

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func ProjectLauncher(t *testing.T) {
	app, cl, repo := startHomeTestApp(t, 1440, 900, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	app.WaitFor("id:home-project", 5*time.Second)
	projects, err := cl.ListProjects(ctx)
	if err != nil || len(projects) != 1 {
		t.Fatalf("initial projects: %v %v", projects, err)
	}
	first := projects[0].ID
	fixture.RunGitT(t, repo, "checkout", "-b", "release/next")
	if err := os.WriteFile(filepath.Join(repo, "release.txt"), []byte("next"), 0644); err != nil {
		t.Fatal(err)
	}
	fixture.RunGitT(t, repo, "add", "release.txt")
	fixture.RunGitT(t, repo, "commit", "-m", "release marker")
	fixture.RunGitT(t, repo, "checkout", "main")
	app.Type("id:home-dispatch", "Review the release")
	var second, third string
	for _, name := range []string{"atlas", "build-tools", "docs", "mobile-client", "website"} {
		path := filepath.Join(filepath.Dir(repo), name)
		if err := os.Mkdir(path, 0755); err != nil {
			t.Fatal(err)
		}
		if name == "atlas" || name == "build-tools" {
			fixture.RunGitT(t, path, "init", "-b", "main")
			fixture.RunGitT(t, path, "remote", "add", "origin", "https://example.invalid/"+name+"/repo.git")
		}
		p, err := cl.CreateProject(ctx, protocol.CreateProjectRequest{Path: path})
		if err != nil {
			t.Fatal(err)
		}
		if name == "atlas" {
			second = p.ID
		} else if name == "build-tools" {
			third = p.ID
		}
	}
	app.Press("id:home-project")
	app.Press("id:home-project-refresh")
	app.WaitFor("id:home-project-"+second, 5*time.Second)
	app.Press("id:home-pin-" + first)
	app.WaitFor("id:home-group-pinned >> id:home-project-"+first, 3*time.Second)
	app.Settle()
	app.Advance(350 * time.Millisecond)
	app.Screenshot("project-launcher/projects")
	a, b := app.Find("id:home-project-"+second).WindowFrame(), app.Find("id:home-project-"+third).WindowFrame()
	if a.Size.Width < 120 || a.Origin.Y != b.Origin.Y || a.Origin.X+a.Size.Width > b.Origin.X {
		t.Fatalf("wide project cards are not side by side: %v %v", a, b)
	}
	app.Key("escape")
	app.WaitForGone("id:home-project-search", 3*time.Second)
	app.Resize(390, 844)
	// On a phone the composer is a sheet, and its projects are a list.
	fixture.PressMobileTab(app, "tab-spaces")
	fixture.PressCompose(app)
	app.Press("id:home-project")
	app.WaitFor("id:home-project-"+second, 3*time.Second)
	app.Settle()
	app.Advance(350 * time.Millisecond)
	app.Screenshot("project-launcher/compact")
	a, b = app.Find("id:home-project-"+second).WindowFrame(), app.Find("id:home-project-"+third).WindowFrame()
	if a.Size.Width < 200 || a.Origin.Y+a.Size.Height > b.Origin.Y || a.Origin.X+a.Size.Width > 390 {
		t.Fatalf("compact cards: %v %v", a, b)
	}
	app.Key("escape")
	app.WaitForGone("id:home-project-search", 3*time.Second)
	app.Key("escape")
	app.WaitForGone("id:home-dispatch", 3*time.Second)
	app.Resize(1440, 900)
	app.Press("id:home-project")
	app.WaitFor("id:home-project-search", 3*time.Second)
	app.Settle()
	app.Press("id:home-project-group")
	app.WaitFor("id:home-group-owner-atlas >> id:home-project-"+second, 3*time.Second)
	app.Press("id:home-up-owner-build-tools")
	app.Settle()
	if app.Find("id:home-group-owner-build-tools").WindowFrame().Origin.Y >= app.Find("id:home-group-owner-atlas").WindowFrame().Origin.Y {
		t.Fatal("owner order did not change")
	}
	app.Advance(350 * time.Millisecond)
	app.Screenshot("project-launcher/owners")
	app.Type("id:home-project-search", "nonexistent project")
	app.WaitForGone("id:home-group-pinned", 3*time.Second)
	app.Clear("id:home-project-search")
	app.Type("id:home-project-search", "ATLAS")
	app.WaitForGone("id:home-project-"+first, 3*time.Second)
	app.Press("id:home-project-" + second)
	app.WaitForGone("id:home-project-search", 3*time.Second)
	if app.Find("id:home-dispatch-input").Text != "" {
		t.Fatal("draft leaked across projects")
	}
	app.Press("id:home-project")
	app.Press("id:home-group-pinned >> id:home-project-" + first)
	app.WaitUntil(3*time.Second, func() bool { return app.Find("id:home-dispatch-input").Text == "Review the release" })
	app.Press("id:home-config")
	app.Press("id:home-provider-demo")
	app.Press("id:home-worktree")
	app.Press("id:home-branch")
	app.WaitFor("id:home-branch-item-release/next", 5*time.Second)
	app.Settle()
	app.Advance(350 * time.Millisecond)
	app.Screenshot("project-launcher/branches")
	app.Type("id:home-branch-search", "NEXT")
	app.WaitForGone("id:home-branch-item-main", 3*time.Second)
	app.Press("id:home-branch-item-release/next")
	app.WaitFor("id:home-branch-face >> text:release/next", 3*time.Second)
	app.Settle()
	app.Screenshot("project-launcher/dispatch")
	app.Focus("id:home-dispatch-input")
	app.Key("mod+shift+enter")
	app.WaitUntil(10*time.Second, func() bool {
		list, err := cl.ListWorkspaces(ctx, true)
		if err != nil {
			t.Fatal(err)
		}
		if len(list) == 0 {
			return false
		}
		w := list[0]
		data, err := os.ReadFile(filepath.Join(w.Cwd, "release.txt"))
		if w.Kind != protocol.WorkspaceKindWorktree || w.BaseBranch != "release/next" || err != nil || string(data) != "next" {
			t.Fatalf("wrong worktree %s base %q marker %q %v", w.Cwd, w.BaseBranch, data, err)
		}
		return true
	})
	// Opening tools should create one session-free workspace on the original checkout, then reuse it.
	for _, pane := range []string{"terminal", "diff", "scripts"} {
		app.Press("id:home-tool-" + pane)
		app.WaitFor("id:pane-"+pane, 6*time.Second)
		app.Key("mod+8")
		app.WaitFor("id:home-surface", 5*time.Second)
	}
	list, err := cl.ListWorkspaces(ctx, true)
	if err != nil || len(list) != 2 {
		t.Fatalf("project tools created extra workspaces: %v %v", len(list), err)
	}
	for _, w := range list {
		if w.Kind != protocol.WorkspaceKindWorktree && w.Cwd == repo && len(w.ActiveSessionIDs) == 0 {
			return
		}
	}
	t.Fatal("missing original checkout workspace")
}

// StartWithoutWorktree gives out a task from the new task page while the repository's post-checkout hook fails: the task offers to start in the project's folder, and does so once.
func StartWithoutWorktree(t *testing.T) {
	app, cl, repo := startHomeTestApp(t, 1200, 800, nil)
	ctx := t.Context()
	hooks := filepath.Join(repo, ".git", "demo-hooks")
	fixture.RunGitT(t, repo, "config", "core.hooksPath", hooks)
	if err := os.Mkdir(hooks, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(hooks, "post-checkout"), []byte("#!/bin/sh\necho 'large files could not be downloaded' >&2\nexit 2\n"), 0o755); err != nil {
		t.Fatal(err)
	}

	app.WaitFor("id:home-config", 5*time.Second)
	app.Press("id:home-config")
	app.Press("id:home-provider-demo")
	if !app.Find("id:home-worktree").Props.Checked {
		app.Press("id:home-worktree")
	}
	app.Type("id:home-dispatch", "Tidy the readme")
	app.Focus("id:home-dispatch-input")
	app.Key("mod+shift+enter")
	app.WaitFor("text:/large files could not be downloaded/", 20*time.Second)
	app.WaitFor("text:Start without a worktree", 5*time.Second)
	app.Settle()
	app.Screenshot("start-without-worktree-01-failed")
	app.Press("text:Start without a worktree")
	var list []protocol.Workspace
	app.WaitUntil(20*time.Second, func() bool {
		var err error
		if list, err = cl.ListWorkspaces(ctx, true); err != nil {
			t.Fatal(err)
		}
		return len(list) > 0
	})
	app.WaitForGone("id:home-dispatch-records", 20*time.Second)
	if w := list[0]; w.Kind == protocol.WorkspaceKindWorktree {
		t.Fatalf("the task started in %+v, not in the project's folder", w)
	}
	sessions, err := cl.ListSessions(ctx, "", false)
	if err != nil || len(sessions) != 1 || sessions[0].WorkspaceID != list[0].ID {
		t.Fatalf("the task started as %+v (%v)", sessions, err)
	}
}
