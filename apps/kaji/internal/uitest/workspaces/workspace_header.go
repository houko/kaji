//go:build !js

package workspaces

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm/kaji/apps/kaji/internal/state"
	"github.com/yldm/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm/kaji/packages/protocol"
)

// WorkspaceHeader covers the one-row workspace header: Chat, Review and PR are its only segments, a tool pane opens as a closable tab, the pane keys sit on mod+alt+1..7 beside the Review and Terminal toggles, mod+g runs Ship's primary action, mod+\ and mod+w open and close the Review split, the attention slot stays above the composer on Review, the Explorer keeps Files and Ports with a Changes line, and the workspace tab row shows only once the setting is on.
func WorkspaceHeader(t *testing.T) {
	app, cl, agent := fixture.StartApprovalsTestApp(t, fixture.FocusingViews())
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	app.WaitUntil(10*time.Second, func() bool {
		a, err := cl.GetAgent(ctx, agent.ID)
		return err == nil && a.Status == protocol.AgentStatusIdle
	})

	// The branch menu shows once the surface refresh reads the checkout status, which lands after the agent goes idle.
	app.WaitFor("id:ws-header >> id:btn-branch-switcher", 5*time.Second)

	// 1. The header is a single row: every control sits inside its one line.
	header := app.Find("id:ws-header").WindowFrame()
	if header.Size.Height > 52 {
		t.Fatalf("header is %v pt tall, want one row", header.Size.Height)
	}
	for _, id := range []string{"btn-toggle-sidebar", "ws-breadcrumbs", "btn-branch-switcher", "ws-header-status", "ship-action", "ws-pane-segments", "ws-header-more"} {
		f := app.Find("id:ws-header >> id:" + id).WindowFrame()
		if mid := f.Origin.Y + f.Size.Height/2; mid < header.Origin.Y || mid > header.Origin.Y+header.Size.Height {
			t.Fatalf("%s is outside the header's row: %+v in %+v", id, f, header)
		}
	}

	// 2. Design is always available beside Chat, Review and PR.
	for _, seg := range []string{"tab-chat", "tab-design", "tab-diff", "tab-git"} {
		app.WaitFor("id:ws-pane-segments >> id:"+seg, 3*time.Second)
	}
	app.WaitFor("id:tab-diff >> text:Review", 3*time.Second)
	app.WaitFor("id:tab-git >> text:PR", 3*time.Second)
	for _, tool := range []string{"terminal", "editor", "browser", "scripts"} {
		if app.Exists("id:tab-" + tool) {
			t.Fatalf("the %s pane is a segment before it was opened", tool)
		}
	}
	app.Settle()
	app.Screenshot("ws-header/after")

	// 9. The Explorer keeps Files and Ports, and its Changes line opens Review.
	app.WaitFor("id:explorer-tab-files", 3*time.Second)
	app.WaitFor("id:explorer-tab-ports", 3*time.Second)
	for _, gone := range []string{"explorer-tab-changes", "explorer-tab-scripts"} {
		if app.Exists("id:" + gone) {
			t.Fatalf("the Explorer still has %s", gone)
		}
	}
	app.WaitFor("id:explorer-changes-link >> text:/Changes/", 5*time.Second)
	app.Settle()
	app.Screenshot("explorer/after")
	app.Press("id:explorer-changes-link")
	app.WaitFor("id:pane-diff", 3*time.Second)
	app.Press("id:tab-chat")
	app.WaitFor("id:pane-chat", 3*time.Second)

	// 3. mod+j opens the terminal as a temporary tab; closing the tab removes it and goes back to the chat.
	app.Key("mod+j")
	app.WaitFor("id:pane-terminal", 5*time.Second)
	// Its tab sits after the segments, not among them.
	app.WaitFor("id:tab-terminal", 3*time.Second)
	if app.Exists("id:ws-pane-segments >> id:tab-terminal") {
		t.Fatal("the terminal became a segment")
	}
	app.Press("id:tab-close-terminal")
	app.WaitForGone("id:tab-terminal", 3*time.Second)
	app.WaitForGone("id:pane-terminal", 3*time.Second)
	app.WaitFor("id:pane-chat", 3*time.Second)

	// 4. mod+alt+4 opens Review.
	app.Key("mod+alt+4")
	app.WaitFor("id:pane-diff", 3*time.Second)
	app.Key("mod+alt+1")
	app.WaitFor("id:pane-chat", 3*time.Second)

	// The ⋯ menu's board status names the column chosen in it.
	app.Press("id:ws-header-more")
	app.Press("id:btn-ws-board-status")
	app.Press("id:ws-board-done")
	app.WaitForGone("id:ws-more-rename", 3*time.Second)
	app.Press("id:ws-header-more")
	app.WaitFor("id:btn-ws-board-status >> text:Board: Done", 5*time.Second)
	app.Key("escape")
	app.WaitForGone("id:ws-more-rename", 3*time.Second)

	// 6. mod+\ puts Review beside the chat; mod+w closes the split and leaves the window open.
	app.Key("mod+\\")
	app.WaitFor("id:split-pane-host >> id:pane-diff", 3*time.Second)
	app.Key("mod+w")
	app.WaitForGone("id:split-pane-host", 3*time.Second)
	app.WaitFor("id:ws-header", 3*time.Second)
	// The same from a pane tab's context menu.
	fixture.ToggleReviewSplit(app)
	app.WaitFor("id:split-pane-host >> id:pane-diff", 3*time.Second)
	app.RightClick("id:tab-diff")
	app.Press("id:split-close")
	app.WaitForGone("id:split-pane-host", 3*time.Second)

	// 7. A permission request while Review shows lands in the attention slot above the composer, which stays under every pane.
	app.Press("id:tab-diff")
	app.WaitFor("id:pane-diff", 3*time.Second)
	if _, err := cl.SendMessage(ctx, protocol.SendAgentMessageRequest{AgentID: agent.ID, Text: "Run shell verification with permission"}); err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:attention-slot >> id:permission-card", 10*time.Second)
	app.WaitFor("id:pane-diff", 3*time.Second)
	app.WaitFor("id:agent-composer", 3*time.Second)
	app.Settle()
	app.Screenshot("ws-header/after-review-with-slot")
	app.Press("id:attention-slot >> id:perm-allow-once")
	app.WaitForGone("id:attention-slot >> id:permission-card", 10*time.Second)
	app.WaitUntil(15*time.Second, func() bool {
		a, err := cl.GetAgent(ctx, agent.ID)
		return err == nil && a.Status == protocol.AgentStatusIdle
	})

	// 5. mod+g runs Ship's primary action from any pane: on the default branch with changes it asks before pushing.
	cwd := agent.Cwd
	fixture.RunGitT(t, cwd, "config", "user.name", "Kaji")
	fixture.RunGitT(t, cwd, "config", "user.email", "kaji@example.com")
	origin := filepath.Join(t.TempDir(), "origin.git")
	fixture.RunGitT(t, cwd, "init", "--bare", "-b", "main", origin)
	fixture.RunGitT(t, cwd, "remote", "add", "origin", origin)
	fixture.RunGitT(t, cwd, "push", "-q", "-u", "origin", "main")
	if err := os.WriteFile(filepath.Join(cwd, "README.md"), []byte("# Kaji Demo\n\nShipped with a key.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	app.Press("id:tab-git")
	app.Press("id:tab-diff")
	app.WaitFor("id:ship-primary >> text:Commit & push", 15*time.Second)
	app.Key("mod+g")
	app.WaitFor("id:ship-confirm", 3*time.Second)
	app.Key("escape")
	app.WaitForGone("id:ship-confirm", 3*time.Second)
	if fixture.ShipGitOutput(t, cwd, "status", "--porcelain") == "" {
		t.Fatal("the push ran without its confirmation")
	}

	// 10. The workspace tab row is hidden until the setting turns it on.
	second, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: t.TempDir(), Title: "notes-app"})
	if err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:ws-row-"+second.Workspace.ID, 5*time.Second)
	app.Press("id:ws-row-" + second.Workspace.ID)
	app.WaitFor("id:workspace-surface", 5*time.Second)
	app.Press("id:ws-row-" + agent.WorkspaceID)
	app.WaitFor("id:workspace-surface", 5*time.Second)
	if app.Exists("id:ws-tab-" + second.Workspace.ID) {
		t.Fatal("the workspace tab row shows with the setting off")
	}
	app.Press("id:nav-settings")
	app.Press("id:settings-nav-appearance")
	app.WaitFor("id:settings-show-workspace-tabs", 3*time.Second)
	app.Press("id:settings-show-workspace-tabs")
	fixture.LeaveSettings(app)
	app.Press("id:ws-row-" + agent.WorkspaceID)
	app.WaitFor("id:ws-tab-"+second.Workspace.ID, 3*time.Second)
	app.WaitFor("id:ws-tab-"+agent.WorkspaceID, 3*time.Second)
}

// WorkspaceStatusBar covers the one status bar under the workspace header: with a mirror into a worktree whose setup waits for approval, the bar shows the setup with its own buttons and a "+1" that lists the mirror with its buttons.
func WorkspaceStatusBar(t *testing.T) {
	local, remote := fixture.StartMoveDaemons(t)
	seed := fixture.SeedWorkspaceMirror(t, local, remote)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// The laptop's checkout has lifecycle commands, so a worktree of it waits for their approval.
	paseo := `{"worktree": {"setup": ["echo Installing dependencies"]}}` + "\n"
	if err := os.WriteFile(filepath.Join(seed.Checkout, "paseo.json"), []byte(paseo), 0o644); err != nil {
		t.Fatal(err)
	}
	fixture.MoveGit(t, seed.Checkout, "add", "paseo.json")
	fixture.MoveGit(t, seed.Checkout, "-c", "user.name=Kaji", "-c", "user.email=kaji@example.com", "commit", "--quiet", "-m", "chore: setup commands")
	cl := dialTestClient(t, local)
	wt, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{ProjectID: seed.LocalWS.ProjectID, Title: "retry-invoices", CreateWorktree: true, BranchName: "feat/retry-invoices-local"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cl.StartMirror(ctx, protocol.MirrorStartRequest{SourceHostID: "Build Server", WorkspaceID: seed.RemoteWS.ID, TargetDir: wt.Workspace.Cwd, Mode: protocol.MirrorModeLive}); err != nil {
		t.Fatal(err)
	}

	saved, err := json.Marshal([]state.HostEntry{{ID: "build", Name: "Build Server", URL: remote.WSURL(), Color: "amber"}})
	if err != nil {
		t.Fatal(err)
	}
	pref, err := json.Marshal(map[string]any{"version": 0, "value": string(saved)})
	if err != nil {
		t.Fatal(err)
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: local.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(map[string]string{"kaji.remoteHosts": string(pref)}))

	// 8. The setup, more pressing than the mirror, is the bar's notice; the mirror waits behind "+1".
	app.WaitFor("id:ws-row-"+wt.Workspace.ID, 10*time.Second)
	app.Press("id:ws-row-" + wt.Workspace.ID)
	app.WaitFor("id:workspace-status-bar >> id:workspace-setup-banner", 10*time.Second)
	app.WaitFor("id:workspace-status-bar >> id:workspace-status-more >> text:+1", 10*time.Second)
	if app.Exists("id:workspace-mirror-bar") {
		t.Fatal("the mirror shows beside the setup instead of behind +1")
	}
	app.Press("id:tab-diff")
	app.WaitFor("id:pane-diff", 3*time.Second)
	app.Settle()
	app.Screenshot("ws-header/after-status-bar")
	// "+1" lists the mirror with its own buttons.
	app.Press("id:workspace-status-more")
	app.WaitFor("id:workspace-mirror-bar", 3*time.Second)
	app.WaitFor("id:workspace-mirror-pause", 3*time.Second)
	if app.Exists("id:workspace-status-bar >> id:workspace-mirror-bar") {
		t.Fatal("the mirror took the bar's place")
	}
}

// SyncedToolbar exercises the quiet Git state on a clean default branch with a real local upstream.
func SyncedToolbar(t *testing.T) {
	root := t.TempDir()
	repo := filepath.Join(root, "Atlas")
	origin := filepath.Join(root, "origin.git")
	fixture.RunGitT(t, root, "init", "-b", "main", repo)
	fixture.RunGitT(t, repo, "commit", "--allow-empty", "-m", "Initial commit")
	fixture.RunGitT(t, root, "init", "--bare", "-b", "main", origin)
	fixture.RunGitT(t, repo, "remote", "add", "origin", origin)
	fixture.RunGitT(t, repo, "push", "-q", "-u", "origin", "main")
	app, _ := fixture.StartTestApp(t, 1280, 800, fixture.EnglishStorage(map[string]string{
		"kaji.language": `{"version":0,"value":"zh-Hans"}`,
	}))
	app.WaitFor("id:welcome-open-project", 5*time.Second)
	app.Press("id:welcome-open-project")
	app.WaitFor("id:new-workspace-dialog", 3*time.Second)
	app.Type("id:new-ws-path", repo)
	app.Type("id:new-ws-title", "Atlas")
	app.Press("id:new-ws-submit")
	app.WaitFor("id:btn-branch-switcher >> text:main", 10*time.Second)
	app.WaitFor("id:ship-menu", 5*time.Second)
	app.Settle()
	if !fixture.Headless() {
		app.Screenshot("toolbar-synced")
	}
	tabs := app.Find("id:ws-pane-segments").WindowFrame()
	rail := app.Find("id:right-tool-stripe").WindowFrame()
	if tabs.Origin.X+tabs.Size.Width > rail.Origin.X-100 {
		t.Fatalf("workspace tabs crowd the tool window controls: %+v rail %+v", tabs, rail)
	}
	if app.Exists("id:ship-primary") || app.Exists("id:ship-reason") {
		t.Error("a synced branch still shows a disabled push or redundant status")
	}
	for range 2 {
		app.Press("id:ship-menu")
		app.WaitFor("id:ship-menu-push >> text:已是最新", 3*time.Second)
		app.Key("escape")
		app.WaitForGone("id:ship-menu-push", 3*time.Second)
	}
	app.Resize(1024, 760)
	app.Settle()
	if !fixture.Headless() {
		app.Screenshot("toolbar-compact")
	}
	if h := app.Find("id:ws-header").WindowFrame().Size.Height; h > 48 {
		t.Errorf("toolbar wraps at laptop width: %.1f", h)
	}
	checkPaneBounds(t, app)
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("# Atlas"), 0644); err != nil {
		t.Fatal(err)
	}
	app.Press("id:tab-git")
	app.Press("id:tab-diff")
	app.WaitFor("id:ws-header >> id:ship-primary >> text:提交并推送", 10*time.Second)
	checkPaneBounds(t, app)
	fixture.RunGitT(t, repo, "switch", "-c", "feature/a-long-name-to-check-the-toolbar-on-a-narrow-screen")
	app.Press("id:tab-git")
	app.Press("id:tab-chat")
	app.WaitFor("id:btn-branch-switcher >> text:/feature/", 10*time.Second)
	app.Resize(640, 760)
	app.Settle()
	checkPaneBounds(t, app)
}
