//go:build !js

package gitops

import (
	"context"
	"image/color"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ChangesWithoutLines opens the changes of a checkout where only a picture changed, from the file list on the desktop and from the title bar of a phone's conversation.
func ChangesWithoutLines(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cl := fixture.DialTestDaemon(t, d)

	// A short neutral path keeps the machine's temp directory out of screenshots.
	repo, err := os.MkdirTemp("/tmp", "sales-report-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(repo) })
	write := func(rel string, content []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(repo, rel), content, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	blue, green := color.RGBA{0x3b, 0x82, 0xf6, 0xff}, color.RGBA{0x10, 0xb9, 0x81, 0xff}
	fixture.RunGitT(t, repo, "init", "-b", "main")
	write("sales.png", barChart(t, 640, 360, blue, 40, 55, 50, 70))
	write("report.md", []byte("# Sales\n\n![Sales by quarter](sales.png)\n"))
	fixture.RunGitT(t, repo, "add", "-A")
	fixture.RunGitT(t, repo, "commit", "-m", "initial")
	write("sales.png", barChart(t, 640, 360, green, 40, 55, 65, 95))
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
		Cwd:            repo,
		Title:          "Update the chart",
		InitialSession: &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default", Title: "Update the chart"},
		InitialPrompt:  "Summarize this workspace",
	})
	if err != nil || res.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	if _, err := cl.WaitForFinish(ctx, res.Session.ID, 20000); err != nil {
		t.Fatal(err)
	}
	start := func(size core.Size, idiom core.Idiom) *nsgotest.App {
		return nsgotest.Start(t, func(cx *core.Scope) core.Node {
			return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
		}, fixture.EnglishStorage(nil), nsgotest.Size(size.Width, size.Height), nsgotest.Environment(core.Environment{Locale: "en"}), nsgotest.Idiom(idiom))
	}
	// opens takes the picture first, so that it also shows a build that lacks the button.
	opens := func(app *nsgotest.App, picture, button, changes string) {
		t.Helper()
		app.WaitFor("id:assistant-message", 10*time.Second)
		for deadline := time.Now().Add(5 * time.Second); !app.Exists(button) && time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			app.Settle()
		}
		app.Settle()
		app.Screenshot(picture)
		if !app.Exists(button) {
			t.Errorf("%s: no way to the changes", picture)
			return
		}
		app.Press(button)
		app.WaitFor(changes, 10*time.Second)
	}

	app := start(core.Size{Width: 1280, Height: 720}, core.IdiomDesktop)
	app.WaitFor("id:ws-row-"+res.Workspace.ID, 20*time.Second)
	app.Press("id:ws-row-" + res.Workspace.ID)
	app.WaitFor("id:workspace-surface", 5*time.Second)
	if !app.Exists("id:right-explorer") {
		app.Press("id:explorer-tab-files")
	}
	app.WaitFor("id:explorer-file-sales.png", 5*time.Second)
	opens(app, "changes-without-lines/desktop", "id:explorer-changes-link", "id:diff-file-sales.png")

	phone := start(core.Size{Width: 390, Height: 844}, core.IdiomPhone)
	fixture.PressMobileTab(phone, "tab-spaces")
	fixture.RevealRow(phone, res.Workspace.ID)
	phone.Press("id:ws-row-" + res.Workspace.ID)
	phone.WaitFor("id:mobile-workspace-header", 5*time.Second)
	opens(phone, "changes-without-lines/phone", "id:thread-diff", "id:diff-files")
}
