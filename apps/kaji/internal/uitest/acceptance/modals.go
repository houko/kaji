//go:build !js

package acceptance

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// AcceptModals walks the app's global dialogs end to end against a real daemon: new workspace, workspace details, archive confirmation, content search, daemon logs, outside-agent sign-in, add host, pair device, saved prompts, add project, onboarding and what's new.
func AcceptModals(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1280, 860)
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()
	app.WaitFor("id:home-surface", 3*time.Second)

	findWS := func(title string) (protocol.Workspace, bool) {
		list, err := cl.ListWorkspaces(ctx, true)
		if err != nil {
			t.Fatal(err)
		}
		for _, w := range list {
			if w.Title == title {
				return w, true
			}
		}
		return protocol.Workspace{}, false
	}

	// 1. New workspace: an empty folder is refused and keeps the dialog; the worktree switch shows the branch field; Create makes the workspace on the daemon.
	dir, err := os.MkdirTemp("/tmp", "accept-modals-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	_ = os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\n\nfunc acceptNeedle() {}\n"), 0o644)
	fixture.OpenNewWorkspaceDialog(app)
	app.Settle()
	app.Screenshot("accept-modals/01-new-workspace-empty")
	app.Press("id:new-ws-submit")
	app.Settle()
	if !app.Exists("id:new-workspace-dialog") {
		t.Fatal("Create with no folder closed the new workspace dialog")
	}
	app.WaitFor("text:Choose a folder", 3*time.Second)
	fixture.ExpireToasts(app)
	if app.Exists("id:new-ws-branch") {
		t.Fatal("the branch field shows before the worktree switch is on")
	}
	app.Press("id:new-ws-worktree-switch")
	app.WaitFor("id:new-ws-branch", 3*time.Second)
	app.Settle()
	app.Screenshot("accept-modals/02-new-workspace-worktree")
	app.Press("id:new-ws-worktree-switch")
	app.WaitForGone("id:new-ws-branch", 3*time.Second)
	// The branch field disappears before the centered dialog has settled at its new origin.
	app.Settle()
	app.Type("id:new-ws-path", dir)
	app.WaitUntil(3*time.Second, func() bool { return app.Find("id:new-ws-path").Text == dir })
	app.Focus("id:new-ws-title")
	app.WaitUntil(3*time.Second, func() bool { return app.Find("id:new-ws-title").Focused })
	app.Type("id:new-ws-title", "Accept modals")
	if app.Find("id:new-ws-title").Text != "Accept modals" || app.Find("id:new-ws-path").Text != dir {
		t.Fatal("the title and folder must keep separate focus after folding the branch field")
	}
	fixture.ChooseNewWorkspaceProvider(app, "Kaji Demo Agent")
	// The provider select spans the dialog like the fields above it, so its label is not cut.
	if sel, title := app.Find("id:new-ws-provider").WindowFrame(), app.Find("id:new-ws-title").WindowFrame(); sel.Size.Width+1 < title.Size.Width {
		t.Fatalf("provider select width %v, want the full field width %v", sel.Size.Width, title.Size.Width)
	}
	app.Type("id:new-ws-prompt", "Look around")
	app.Settle()
	app.Screenshot("accept-modals/03-new-workspace-filled")
	app.Press("id:new-ws-submit")
	app.WaitForGone("id:new-workspace-dialog", 15*time.Second)
	app.WaitFor("id:workspace-surface", 5*time.Second)
	var ws protocol.Workspace
	app.WaitUntil(5*time.Second, func() bool { var ok bool; ws, ok = findWS("Accept modals"); return ok })
	if ws.Cwd != dir {
		t.Fatalf("created workspace cwd = %q, want %q", ws.Cwd, dir)
	}
	app.WaitFor("text:Analysis for", 10*time.Second)

	// Reopening starts from empty fields.
	fixture.OpenNewWorkspaceDialog(app)
	if got := app.Find("id:new-ws-title").Text; got != "" {
		t.Fatalf("reopened new workspace title = %q, want empty", got)
	}
	app.Key("escape")
	app.WaitForGone("id:new-workspace-dialog", 3*time.Second)

	// 2. Workspace details: rename and comment save to the daemon; Cancel discards.
	row := "id:ws-row-" + ws.ID
	app.WaitFor(row, 5*time.Second)
	app.RightClick(row)
	app.Press("id:ws-menu-rename-" + ws.ID)
	app.WaitFor("id:workspace-rename-dialog", 3*time.Second)
	// Both fields carry a visible label.
	app.WaitFor("id:workspace-rename-dialog >> text:Name", 3*time.Second)
	app.WaitFor("id:workspace-rename-dialog >> text:Status", 3*time.Second)
	if got := app.Find("id:workspace-rename-input").Text; got != "Accept modals" {
		t.Fatalf("details dialog title field = %q", got)
	}
	app.Clear("id:workspace-rename-input")
	app.Type("id:workspace-rename-input", "Accepted modals")
	app.Type("id:workspace-comment-input", "Waiting on review")
	app.Settle()
	app.Screenshot("accept-modals/04-workspace-details")
	app.Press("id:workspace-rename-save")
	app.WaitForGone("id:workspace-rename-dialog", 5*time.Second)
	app.WaitUntil(5*time.Second, func() bool {
		w, ok := findWS("Accepted modals")
		return ok && w.Comment == "Waiting on review"
	})
	app.RightClick(row)
	app.Press("id:ws-menu-rename-" + ws.ID)
	app.WaitFor("id:workspace-rename-dialog", 3*time.Second)
	app.Clear("id:workspace-rename-input")
	app.Type("id:workspace-rename-input", "Discarded")
	app.Press("text:Cancel")
	app.WaitForGone("id:workspace-rename-dialog", 3*time.Second)
	if _, ok := findWS("Discarded"); ok {
		t.Fatal("Cancel in the details dialog renamed the workspace")
	}

	// 3. Search in files: hint, no results, results, and Escape closes.
	app.Key("mod+alt+f")
	app.WaitFor("id:content-search-palette", 3*time.Second)
	app.WaitFor("text:Type to search across the workspace.", 3*time.Second)
	app.Settle()
	app.Screenshot("accept-modals/05-content-search-hint")
	app.Type("id:content-search-input", "zzqqxxnothing")
	app.WaitFor("text:No results found.", 5*time.Second)
	app.Settle()
	app.Screenshot("accept-modals/06-content-search-empty")
	app.Clear("id:content-search-input")
	app.Type("id:content-search-input", "acceptNeedle")
	app.WaitFor("id:content-search-match-main.go-3", 5*time.Second)
	app.Settle()
	app.Screenshot("accept-modals/07-content-search-results")
	// Escape clears the query first, then closes (nsgo base.Command).
	app.Key("escape")
	app.WaitFor("text:Type to search across the workspace.", 3*time.Second)
	app.Key("escape")
	app.WaitForGone("id:content-search-palette", 3*time.Second)

	// 4. Archive confirmation for a plain folder workspace with uncommitted work: Cancel keeps it; the dialog offers no worktree actions for a workspace without a worktree.
	demoWS := dirtyFolderWorkspace(t, cl, ctx)
	if demoWS.Kind == protocol.WorkspaceKindWorktree {
		t.Fatalf("dirty folder workspace kind = %q", demoWS.Kind)
	}
	app.WaitFor("id:ws-row-"+demoWS.ID, 5*time.Second)
	app.WaitUntil(10*time.Second, func() bool { w, _ := findWS(demoWS.Title); return w.CheckoutStatus != nil && w.CheckoutStatus.Dirty })
	demoRow := "id:ws-row-" + demoWS.ID
	app.RightClick(demoRow)
	app.Press("id:ws-menu-archive-" + demoWS.ID)
	app.WaitFor("id:archive-confirm-dialog", 10*time.Second)
	app.Settle()
	app.Screenshot("accept-modals/08-archive-confirm-local")
	if app.Exists("text:Archive & delete worktree") || app.Exists("text:/removes its worktree/") {
		t.Fatal("archiving a workspace that has no worktree offers to delete its worktree")
	}
	app.Press("text:Cancel")
	app.WaitForGone("id:archive-confirm-dialog", 3*time.Second)
	if w, _ := findWS(demoWS.Title); w.Archived {
		t.Fatal("Cancel archived the workspace")
	}
	app.RightClick(demoRow)
	app.Press("id:ws-menu-archive-" + demoWS.ID)
	app.WaitFor("id:archive-confirm-dialog", 10*time.Second)
	app.Press("id:archive-confirm-delete")
	app.WaitForGone("id:archive-confirm-dialog", 3*time.Second)
	app.WaitUntil(5*time.Second, func() bool { w, ok := findWS(demoWS.Title); return ok && w.Archived })
	if _, err := os.Stat(demoWS.Cwd); err != nil {
		t.Fatalf("archiving a plain folder workspace removed its folder: %v", err)
	}

	// 5. Daemon logs: refresh, copy and close.
	fixture.OpenSettingsSection(app, "daemon")
	app.Press("id:settings-daemon-logs")
	app.WaitFor("id:daemon-logs-dialog", 3*time.Second)
	app.WaitFor("id:daemon-logs-text", 5*time.Second)
	app.Press("id:daemon-logs-refresh")
	app.WaitFor("id:daemon-logs-text", 5*time.Second)
	app.Press("id:daemon-logs-copy")
	app.WaitFor("text:Logs copied", 3*time.Second)
	app.Settle()
	app.Screenshot("accept-modals/09-daemon-logs")
	fixture.ExpireToasts(app)
	app.Press("id:daemon-logs-close")
	app.WaitForGone("id:daemon-logs-dialog", 3*time.Second)

	// 6. Outside agent sign-in: create shows the commands once; reopening starts a fresh form.
	fixture.RunPaletteCommand(app, "Connect an external agent (MCP)…")
	app.WaitFor("id:mcp-client-dialog", 3*time.Second)
	app.Type("id:mcp-client-name", "Acceptance client")
	app.Press("id:mcp-client-preset-read")
	app.Press("id:mcp-client-days-7")
	app.Settle()
	app.Screenshot("accept-modals/10-mcp-client-form")
	app.Press("id:mcp-client-create")
	app.WaitFor("id:mcp-client-result", 5*time.Second)
	app.WaitFor("id:mcp-client-command-codex", 3*time.Second)
	app.Settle()
	app.Screenshot("accept-modals/11-mcp-client-result")
	principals, err := cl.ListPrincipals(ctx)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, p := range principals {
		if p.Kind == protocol.PrincipalKindMCPClient && p.Name == "Acceptance client" && p.ExpiresAt != nil && time.Until(*p.ExpiresAt) < 8*24*time.Hour {
			found = true
		}
	}
	if !found {
		t.Fatalf("daemon sign-ins = %+v, want the 7-day Acceptance client", principals)
	}
	app.Press("id:mcp-client-done")
	app.WaitForGone("id:mcp-client-dialog", 3*time.Second)
	fixture.RunPaletteCommand(app, "Connect an external agent (MCP)…")
	app.WaitFor("id:mcp-client-name", 3*time.Second)
	if got := app.Find("id:mcp-client-name").Text; got != "" {
		t.Fatalf("reopened sign-in name = %q, want empty", got)
	}
	app.Key("escape")
	app.WaitForGone("id:mcp-client-dialog", 3*time.Second)

	// 7. Add host: a bad pairing code shows an error in place; the SSH tab has its fields; Cancel closes.
	fixture.OpenFromMore(app, "nav-more-add-host")
	app.WaitFor("id:add-host-dialog", 3*time.Second)
	app.Type("id:add-host-url", "not a pairing link")
	app.Press("id:add-host-submit")
	app.Settle()
	if !app.Exists("id:add-host-dialog") {
		t.Fatal("an invalid pairing code closed the add host dialog")
	}
	app.Screenshot("accept-modals/12-add-host-error")
	app.Press("id:add-host-method-ssh")
	app.WaitFor("id:add-host-ssh-target", 3*time.Second)
	app.WaitFor("id:add-host-ssh-port", 3*time.Second)
	app.WaitFor("id:add-host-daemon-port", 3*time.Second)
	app.Settle()
	app.Screenshot("accept-modals/13-add-host-ssh")
	app.Press("text:Cancel")
	app.WaitForGone("id:add-host-dialog", 3*time.Second)

	// 8. Pair device asks for a tailnet sign-in, as the test daemon listens only on this machine; Close.
	fixture.OpenFromMore(app, "nav-more-pair")
	app.WaitFor("id:pair-device-dialog", 3*time.Second)
	app.WaitFor("id:pair-device-dialog >> id:tailnet-host-login", 5*time.Second)
	app.WaitFor("id:pair-device-dialog >> text:Sign in to connect your phone over Tailscale.", 5*time.Second)
	app.Settle()
	app.Screenshot("accept-modals/14-pair-device")
	app.Press("id:pair-device-dialog >> text:Close")
	app.WaitForGone("id:pair-device-dialog", 3*time.Second)

	// 9. Saved prompts: a new prompt with a field saves to the daemon; Delete asks first.
	fixture.OpenSettingsSection(app, "prompts")
	app.Press("id:settings-prompt-new")
	app.WaitFor("id:prompt-editor-dialog", 3*time.Second)
	app.Type("id:prompt-editor-name", "accept-check")
	app.Type("id:prompt-editor-title", "Acceptance check")
	app.Type("id:prompt-editor-body", "Check {{area}} works")
	app.Press("id:prompt-editor-add-field")
	app.WaitFor("id:prompt-editor-field-name-0", 3*time.Second)
	app.Clear("id:prompt-editor-field-name-0")
	app.Type("id:prompt-editor-field-name-0", "area")
	app.Settle()
	app.Screenshot("accept-modals/15-prompt-editor")
	app.Press("id:prompt-editor-save")
	app.WaitForGone("id:prompt-editor-dialog", 5*time.Second)
	app.WaitFor("id:settings-prompt-accept-check", 5*time.Second)
	list, err := cl.ListPrompts(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	var saved protocol.SavedPrompt
	for _, p := range list.Prompts {
		if p.Name == "accept-check" {
			saved = p
		}
	}
	if saved.Body != "Check {{area}} works" || len(saved.Fields) != 1 || saved.Fields[0].Name != "area" {
		t.Fatalf("saved prompt = %+v", saved)
	}
	app.Press("id:settings-prompt-delete-accept-check")
	app.WaitFor("id:prompt-delete-dialog", 3*time.Second)
	app.Settle()
	app.Screenshot("accept-modals/16-prompt-delete")
	app.Press("id:prompt-delete-confirm")
	app.WaitForGone("id:settings-prompt-accept-check", 5*time.Second)

	// 10. Add project: an empty folder and an empty repository are refused in place.
	fixture.OpenFromMore(app, "nav-projects")
	app.WaitFor("id:screen-projects", 3*time.Second)
	app.Press("id:projects-add-btn")
	app.WaitFor("id:add-project-dialog", 3*time.Second)
	app.Press("id:add-project-submit")
	app.WaitFor("id:add-project-dialog >> text:Choose a folder", 3*time.Second)
	app.Settle()
	app.Screenshot("accept-modals/17-add-project-folder-error")
	app.Press("id:add-project-tab-clone")
	app.WaitFor("id:add-project-repo", 3*time.Second)
	app.Settle()
	app.Press("id:add-project-submit")
	app.Settle()
	app.WaitFor("id:add-project-dialog >> text:Enter a repository", 3*time.Second)
	app.Screenshot("accept-modals/18-add-project-clone-error")
	if !app.Exists("id:add-project-dialog") {
		t.Fatal("Clone with no repository closed the add project dialog")
	}
	app.Key("escape")
	app.WaitForGone("id:add-project-dialog", 3*time.Second)

	// 11. Onboarding: Next and Back move between steps; Skip closes.
	fixture.RunPaletteCommand(app, "Welcome to Kaji")
	app.WaitFor("id:onboarding-dialog", 3*time.Second)
	app.WaitFor("text:Step 1 of 4", 3*time.Second)
	app.Settle()
	app.Screenshot("accept-modals/19-onboarding-appearance")
	app.Press("id:onboarding-next")
	app.WaitFor("id:onboarding-providers", 3*time.Second)
	app.WaitFor("text:Step 2 of 4", 3*time.Second)
	app.Settle()
	app.Screenshot("accept-modals/20-onboarding-providers")
	app.Press("id:onboarding-back")
	app.WaitFor("text:Step 1 of 4", 3*time.Second)
	app.Press("id:onboarding-next")
	app.Press("id:onboarding-next")
	app.WaitFor("id:onboarding-add-project", 3*time.Second)
	app.Settle()
	app.Screenshot("accept-modals/21-onboarding-projects")
	app.Press("id:onboarding-next")
	app.WaitFor("id:onboarding-pair", 3*time.Second)
	app.Settle()
	app.Screenshot("accept-modals/22-onboarding-phone")
	app.Press("id:onboarding-skip")
	app.WaitForGone("id:onboarding-dialog", 3*time.Second)

	// 12. What's new lists the releases and closes.
	fixture.RunPaletteCommand(app, "What's new")
	app.WaitFor("id:changelog-dialog", 3*time.Second)
	app.Settle()
	app.Screenshot("accept-modals/23-changelog")
	app.Press("id:changelog-close")
	app.WaitForGone("id:changelog-dialog", 3*time.Second)
}

// dirtyFolderWorkspace creates a plain folder workspace (no worktree) in a git checkout with an uncommitted edit.
func dirtyFolderWorkspace(t *testing.T, cl *client.Client, ctx context.Context) protocol.Workspace {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "accept-dirty-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	git := func(args ...string) {
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=Test", "-c", "user.email=test@example.com"}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "-q", "-b", "main")
	_ = os.WriteFile(filepath.Join(dir, "README.md"), []byte("# Dirty\n"), 0o644)
	git("add", ".")
	git("commit", "-q", "-m", "init")
	_ = os.WriteFile(filepath.Join(dir, "README.md"), []byte("# Dirty\nedited\n"), 0o644)
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir, Title: "Dirty folder"})
	if err != nil {
		t.Fatal(err)
	}
	return res.Workspace
}
