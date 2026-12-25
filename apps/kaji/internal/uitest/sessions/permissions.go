//go:build !js

package sessions

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func SessionPermissionPromptFlow(t *testing.T) {
	app, _ := fixture.StartTestApp(t, 1200, 800)

	// Create a workspace via New Workspace dialog.
	workDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(workDir, "app.go"), []byte("package app\n"), 0o644)

	app.WaitFor("id:welcome-open-project", 3*time.Second)
	app.Press("id:welcome-open-project")
	app.WaitFor("id:new-workspace-dialog", 3*time.Second)
	app.Type("id:new-ws-path", workDir)
	app.Type("id:new-ws-title", "PermTest")
	fixture.ChooseNewWorkspaceProvider(app, "Kaji Demo Agent")
	app.Type("id:new-ws-prompt", "Run shell verification with permission")
	app.Press("id:new-ws-submit")

	// Wait for permission prompt card and click Allow once. The demo agent's turn reaches it, and finishes, slower on a loaded machine.
	app.WaitFor("id:perm-allow-once", 15*time.Second)
	app.Settle()
	app.Screenshot("12-desktop-permission-prompt")
	app.Press("id:perm-allow-once")
	app.WaitForGone("id:permission-card", 15*time.Second)
	app.WaitFor("text:Analysis for", 20*time.Second)
}

func SessionToolsSettingsVisual(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:home-surface", 3*time.Second)
	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)
	fixture.SelectSettingsSection(app, "session-tools")
	app.WaitFor("id:settings-kaji-tools-switch", 3*time.Second)
	app.WaitFor("id:settings-tool-group-orchestration", 3*time.Second)

	// The group switches stay disabled until the daemon's config, which turns Kaji tools on, has loaded.
	app.WaitUntil(5*time.Second, func() bool { return app.Enabled("id:settings-tool-group-browser") })

	// Turning a group off shows at once and persists it in the daemon config.
	app.Press("id:settings-tool-group-browser")
	app.WaitUntil(5*time.Second, func() bool { return !app.Find("id:settings-tool-group-browser").Props.Checked })
	app.WaitUntil(5*time.Second, func() bool { return !d.Config().KajiToolGroupEnabled(protocol.KajiToolGroupBrowser) })
	app.Settle()
	app.Screenshot("session-mcp-orchestration/settings-host")

	// Turning Kaji tools off persists too; the group switches stay visible but disabled.
	app.Press("id:settings-kaji-tools-switch")
	app.WaitUntil(5*time.Second, func() bool { return !d.Config().InjectKajiTools })
	app.WaitUntil(5*time.Second, func() bool { return !app.Enabled("id:settings-tool-group-orchestration") })
	if d.Config().KajiToolGroupEnabled(protocol.KajiToolGroupBrowser) {
		t.Fatal("turning Kaji tools off turned the browser tool group back on")
	}
}

func BackgroundWorkAndSubagentTracks(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}, nsgotest.Size(1280, 820), nsgotest.Idiom(core.IdiomDesktop), fixture.EnglishStorage(nil))

	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)

	// The demo agent delegates a survey to a subagent and leaves a watcher running in the background. The prompt goes through the daemon so the flow also runs on targets without keyboard focus.
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL()}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	sessions, lerr := cl.ListSessions(ctx, "", false)
	if lerr != nil || len(sessions) != 1 {
		t.Fatalf("demo agent: %v %+v", lerr, sessions)
	}
	if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: sessions[0].ID, Text: "Keep the test watcher running in the background"}); err != nil {
		t.Fatal(err)
	}
	if _, err := cl.WaitForFinish(ctx, sessions[0].ID, 10000); err != nil {
		t.Fatal(err)
	}
	parentID := sessions[0].ID

	// 1. Pills above the composer: task progress, background work and subagents.
	app.WaitFor("id:composer-tray", 5*time.Second)
	app.WaitFor("id:track-pill-tasks", 3*time.Second)
	app.WaitFor("id:track-pill-background", 3*time.Second)
	app.WaitFor("id:track-pill-subagents", 3*time.Second)
	app.Settle()
	app.Screenshot("after-chat-tracks")

	// 2. The task list pill expands to the latest todo list.
	app.Press("id:track-pill-tasks")
	app.WaitFor("id:track-panel-tasks", 3*time.Second)
	app.WaitFor("id:track-panel-tasks >> text:Draft solution and verify checks", 3*time.Second)
	app.Screenshot("after-tasks-panel")

	// 3. Background work lists the watcher with its command and stops it.
	app.Press("id:track-pill-background")
	app.WaitFor("id:background-work-item-demo-watch", 3*time.Second)
	app.WaitFor("text:go test ./... -run Watch -count=1", 3*time.Second)
	app.Screenshot("after-background-panel")
	app.Press("id:background-work-stop-demo-watch")
	app.WaitForGone("id:track-pill-background", 5*time.Second)

	// 4. Subagents: a Kaji child session next to the provider subagent the demo delegated to.
	child, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: sessions[0].WorkspaceID, Cwd: sessions[0].Cwd, Config: protocol.SessionConfig{Provider: "demo", ParentSessionID: parentID, Title: "Write release notes"}})
	if err != nil {
		t.Fatal(err)
	}
	subs, err := cl.ListProviderSubagents(ctx, parentID, false)
	if err != nil || len(subs.Subagents) != 1 {
		t.Fatalf("provider subagents: %v %+v", err, subs)
	}
	subID := subs.Subagents[0].ID
	transcript := "id:task-row-transcript-" + parentID + "-" + subID
	app.WaitFor(transcript, 3*time.Second)
	app.Press(transcript)
	app.WaitFor("id:subagent-transcript-dialog", 3*time.Second)
	app.WaitFor("text:Listing top-level files before reading any of them.", 5*time.Second)
	app.Press("id:subagent-transcript-close")
	app.WaitForGone("id:subagent-transcript-dialog", 3*time.Second)
	app.Press("id:track-pill-subagents")
	app.WaitFor("id:track-panel-subagents", 3*time.Second)
	app.WaitFor("id:subagent-row-"+child.ID, 3*time.Second)
	app.WaitFor("id:provider-subagent-row-"+subID, 3*time.Second)
	app.WaitFor("id:subagents-archive-finished", 3*time.Second)
	app.Settle()
	app.Screenshot("after-subagents-panel")

	// 5. The provider subagent opens its own transcript.
	app.Press("id:provider-subagent-open-" + subID)
	app.WaitFor("id:subagent-transcript-dialog", 3*time.Second)
	app.WaitFor("id:subagent-transcript", 5*time.Second)
	app.WaitFor("text:Listing top-level files before reading any of them.", 3*time.Second)
	app.Settle()
	app.Screenshot("after-subagent-transcript")
	app.Press("id:subagent-transcript-close")
	app.WaitForGone("id:subagent-transcript-dialog", 3*time.Second)

	// 6. Archive finished clears the idle child and the completed provider subagent.
	app.Press("id:subagents-archive-finished")
	app.WaitForGone("id:track-pill-subagents", 5*time.Second)
	if snap, err := cl.GetSession(ctx, child.ID); err != nil || !snap.Archived {
		t.Fatalf("child not archived: %v %+v", err, snap)
	}

	// 7. A child session shows its parent and detaches into a standalone session.
	other, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: sessions[0].WorkspaceID, Cwd: sessions[0].Cwd, Config: protocol.SessionConfig{Provider: "demo", ParentSessionID: parentID, Title: "Audit dependencies"}})
	if err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:track-pill-subagents", 5*time.Second)
	app.Press("id:track-pill-subagents")
	app.WaitFor("id:subagent-row-"+other.ID, 3*time.Second)
	app.Press("id:subagent-detach-" + other.ID)
	app.WaitFor("id:subagent-detach-dialog", 3*time.Second)
	app.Screenshot("after-detach-confirm")
	app.Press("id:subagent-detach-confirm")
	app.WaitForGone("id:subagent-detach-dialog", 3*time.Second)
	for deadline := time.Now().Add(5 * time.Second); ; {
		snap, err := cl.GetSession(ctx, other.ID)
		if err == nil && snap.ParentSessionID == "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("child not detached: %v %+v", err, snap)
		}
		time.Sleep(100 * time.Millisecond)
	}

	// 8. Opened on its own, a child links back to its parent and can detach from there.
	third, err := cl.CreateSession(ctx, protocol.CreateSessionRequest{WorkspaceID: sessions[0].WorkspaceID, Cwd: sessions[0].Cwd, Config: protocol.SessionConfig{Provider: "demo", ParentSessionID: parentID, Title: "Triage flaky tests"}})
	if err != nil {
		t.Fatal(err)
	}
	// Detaching opened the detached session; return to the parent first.
	app.Press("id:session-tab-" + parentID)
	app.WaitFor("id:track-pill-subagents", 5*time.Second)
	app.Press("id:track-pill-subagents")
	app.Press("id:subagent-open-" + third.ID)
	app.WaitFor("id:subagent-parent-callout", 3*time.Second)
	app.Settle()
	app.Screenshot("after-parent-callout")
	app.Press("id:subagent-parent-detach")
	app.WaitFor("id:subagent-parent-detach-confirm", 3*time.Second)
	app.Press("id:subagent-parent-detach-confirm")
	app.WaitForGone("id:subagent-parent-callout", 5*time.Second)
	if snap, err := cl.GetSession(ctx, third.ID); err != nil || snap.ParentSessionID != "" {
		t.Fatalf("child not detached from the callout: %v %+v", err, snap)
	}
}
