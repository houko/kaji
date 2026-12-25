//go:build !js

package chat

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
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

// startVisualTestApp is startTestApp with a web view host, which headless runs leave out by default, so visual cards render their pages.
func startVisualTestApp(t *testing.T, w, h core.Points) (*nsgotest.App, *server.Daemon) {
	t.Helper()
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
	}, nsgotest.Size(w, h), nsgotest.Environment(core.Environment{HasWebView: true}), nsgotest.Idiom(core.IdiomDesktop))
	fixture.OpenJournal(app)
	return app, d
}

// seedVisualReplies runs demo turns that publish charts through render_visual and returns the workspace and the visual IDs in order.
func seedVisualReplies(t *testing.T, d *server.Daemon, prompts ...string) (protocol.CreateWorkspaceResponse, []string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cl := client.New(client.Options{URL: d.WSURL(), ClientType: protocol.ClientCLI}, client.EventHandlers{})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()
	// A short neutral path keeps the machine's temp directory out of screenshots.
	dir, err := os.MkdirTemp("/tmp", "visuals-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
		Cwd:            dir,
		Title:          "Test timing",
		InitialSession: &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default", Title: "Test timing review"},
		InitialPrompt:  prompts[0],
	})
	if err != nil || res.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	if _, err := cl.WaitForFinish(ctx, res.Session.ID, 20000); err != nil {
		t.Fatal(err)
	}
	for _, p := range prompts[1:] {
		if _, err := cl.SendMessage(ctx, protocol.SendSessionMessageRequest{SessionID: res.Session.ID, Text: p}); err != nil {
			t.Fatal(err)
		}
		if _, err := cl.WaitForFinish(ctx, res.Session.ID, 20000); err != nil {
			t.Fatal(err)
		}
	}
	page, err := cl.FetchTimeline(ctx, protocol.FetchTimelineRequest{SessionID: res.Session.ID, Direction: protocol.TimelineDirectionTail, Limit: 200})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, r := range page.Rows {
		if r.Item.Type == protocol.TimelineVisual {
			ids = append(ids, r.Item.VisualID)
		}
	}
	if len(ids) != len(prompts) {
		t.Fatalf("expected %d visuals in the timeline, got %d", len(prompts), len(ids))
	}
	return res, ids
}

func VisualRepliesVisualAcceptance(t *testing.T) {
	app, d := startVisualTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	res, ids := seedVisualReplies(t, d, "Show a chart of test time by package", "Chart it again")
	shown, gone := ids[0], ids[1]

	// The second visual's page is gone, as when its worktree was archived and removed.
	if err := os.Remove(filepath.Join(res.Workspace.Cwd, filepath.FromSlash(protocol.VisualPath(gone)))); err != nil {
		t.Fatal(err)
	}

	app.WaitFor("id:ws-row-"+res.Workspace.ID, 5*time.Second)
	app.Press("id:ws-row-" + res.Workspace.ID)
	app.WaitFor("id:session-conversation", 5*time.Second)
	app.WaitFor("id:timeline-visual-"+shown, 5*time.Second)
	app.WaitFor("id:visual-webview-"+shown, 5*time.Second)
	app.WaitFor("id:visual-unavailable-"+gone, 5*time.Second)
	app.ScrollIntoView("id:timeline-visual-" + shown)
	time.Sleep(800 * time.Millisecond)
	app.Settle()
	app.Screenshot("visual-replies/chat-card")

	// Expand opens the visual in a large dialog.
	app.Press("id:visual-expand-" + shown)
	app.WaitFor("id:visual-expanded-"+shown, 3*time.Second)
	app.WaitFor("id:visual-expanded-webview-"+shown, 3*time.Second)
	time.Sleep(800 * time.Millisecond)
	app.Settle()
	app.Screenshot("visual-replies/expanded")
	app.Key("escape")
	app.WaitForGone("id:visual-expanded-webview-"+shown, 3*time.Second)

	// Copy HTML hands over the stored page, CSP included.
	app.Press("id:visual-copy-" + shown)
	app.WaitUntil(3*time.Second, func() bool {
		return strings.Contains(app.Clipboard, "Content-Security-Policy") && strings.Contains(app.Clipboard, "Test time by package")
	})
	// The copy's toast sits in the bottom-right corner over the visuals switch, so let it time out before pressing the switch.
	fixture.ExpireToasts(app)

	// The visuals tool group can be switched off for every session.
	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)
	fixture.SelectSettingsSection(app, "session-tools")
	app.WaitFor("id:settings-tool-group-visuals", 3*time.Second)
	app.Press("id:settings-tool-group-visuals")
	deadline := time.Now().Add(5 * time.Second)
	for d.Config().KajiToolGroupEnabled(protocol.KajiToolGroupVisuals) {
		if time.Now().After(deadline) {
			t.Fatal("visuals tool group was not disabled in the daemon config")
		}
		time.Sleep(20 * time.Millisecond)
	}
	app.ScrollIntoView("id:settings-tool-group-visuals")
	app.Settle()
	app.Screenshot("visual-replies/settings-tool-groups")

	fixture.LeaveSettings(app)
	app.Press("id:ws-row-" + res.Workspace.ID)
	app.WaitFor("id:visual-webview-"+shown, 5*time.Second)

	// The page runs incognito under the daemon's CSP, with the theme variables set before its own markup, and may not navigate anywhere.
	web := app.FindMounted("id:visual-webview-" + shown).Web
	if !web.Incognito || !strings.Contains(web.Source.HTML, "Content-Security-Policy") || !strings.Contains(web.InjectedJavaScriptBeforeContent, "--kaji-accent") {
		t.Fatalf("visual web view not sandboxed or themed: %+v", web)
	}
	if !web.Restricted || web.Navigable("https://example.com/") || web.Navigable("data:text/html,x") {
		t.Fatalf("visual page may navigate: restricted=%v hosts=%q schemes=%q", web.Restricted, web.Hosts, web.Schemes)
	}

	// A pressed link opens in the browser only after the user confirms it.
	app.PostMessage("id:visual-webview-"+shown, `{"kajiVisualLink":"https://example.com/benchmarks"}`)
	app.WaitFor("id:visual-link-open-"+shown, 3*time.Second)
	if len(app.OpenedURLs) != 0 {
		t.Fatalf("link opened before confirmation: %v", app.OpenedURLs)
	}
	app.Settle()
	app.Screenshot("visual-replies/link-confirm")
	app.Press("id:visual-link-open-" + shown)
	app.WaitUntil(3*time.Second, func() bool { return slices.Contains(app.OpenedURLs, "https://example.com/benchmarks") })
	app.WaitForGone("id:visual-link-open-"+shown, 3*time.Second)
	app.PostMessage("id:visual-webview-"+shown, `{"kajiVisualLink":"javascript:alert(1)"}`)
	app.Settle()
	if app.Exists("id:visual-link-open-" + shown) {
		t.Fatal("a javascript: link asked to open")
	}
}
