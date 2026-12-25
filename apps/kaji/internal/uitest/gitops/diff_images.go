//go:build !js

package gitops

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/draw"
	"image/png"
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

// barChart draws bars of the given heights in percent, w by h pixels.
func barChart(t *testing.T, w, h int, bar color.RGBA, heights ...int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	fill := func(r image.Rectangle, c color.RGBA) { draw.Draw(img, r, image.NewUniform(c), image.Point{}, draw.Src) }
	fill(img.Bounds(), color.RGBA{0xf5, 0xf7, 0xfa, 0xff})
	step := w / (len(heights) + 1)
	for i, v := range heights {
		x := step/2 + i*step + step/4
		fill(image.Rect(x, h-h/10-h*8*v/1000, x+step/2, h-h/10), bar)
	}
	fill(image.Rect(step/4, h-h/10, w-step/4, h-h/10+2), color.RGBA{0x64, 0x74, 0x8b, 0xff})
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// DiffImages reviews a changed, an added and a deleted image on the desktop and a changed one on a phone, and reads them in the preview of the Markdown file that shows them.
func DiffImages(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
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
		path := filepath.Join(repo, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, content, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	blue, green := color.RGBA{0x3b, 0x82, 0xf6, 0xff}, color.RGBA{0x10, 0xb9, 0x81, 0xff}
	fixture.RunGitT(t, repo, "init", "-b", "main")
	write("docs/img/sales.png", barChart(t, 640, 360, blue, 40, 55, 50, 70))
	write("docs/img/draft.png", barChart(t, 320, 180, blue, 90, 10))
	write("docs/report.md", []byte("# Sales\n\n![Sales by quarter](img/sales.png)\n\nSee [the notes](../notes.md).\n"))
	write("notes.md", []byte("# Notes\n\nNumbers are rounded.\n"))
	fixture.RunGitT(t, repo, "add", "-A")
	fixture.RunGitT(t, repo, "commit", "-m", "initial")
	write("docs/img/sales.png", barChart(t, 800, 450, green, 40, 55, 65, 95))
	write("docs/img/regions.png", barChart(t, 480, 270, green, 30, 60, 90))
	if err := os.Remove(filepath.Join(repo, "docs/img/draft.png")); err != nil {
		t.Fatal(err)
	}
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{
		Cwd:            repo,
		Title:          "Update the charts",
		InitialSession: &protocol.SessionConfig{Provider: "demo", Model: "kaji-fast", Mode: "default", Title: "Update the charts"},
		InitialPrompt:  "Summarize this workspace",
	})
	if err != nil || res.Session == nil {
		t.Fatalf("create workspace: %v", err)
	}
	if _, err := cl.WaitForFinish(ctx, res.Session.ID, 20000); err != nil {
		t.Fatal(err)
	}
	wsID := res.Workspace.ID
	start := func(size core.Size, idiom core.Idiom) *nsgotest.App {
		return nsgotest.Start(t, func(cx *core.Scope) core.Node {
			return shell.RootWithOptions(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true})
		}, fixture.EnglishStorage(nil), nsgotest.Size(size.Width, size.Height), nsgotest.Environment(core.Environment{Locale: "en"}), nsgotest.Idiom(idiom))
	}

	app := start(core.Size{Width: 1280, Height: 860}, core.IdiomDesktop)
	app.WaitFor("id:ws-row-"+wsID, 20*time.Second)
	app.Press("id:ws-row-" + wsID)
	app.WaitFor("id:workspace-surface", 5*time.Second)
	fixture.ShowDocument(app, "diff")
	const sales = "id:diff-file-docs/img/sales.png"
	app.WaitFor(sales, 10*time.Second)
	app.ScrollIntoView(sales)
	app.WaitFor(sales+" >> id:diff-image-compare", 10*time.Second)
	app.WaitFor(sales+" >> text:/640 × 360.*800 × 450/", 3*time.Second)
	if app.Exists(sales + " >> id:diff-file-notice") {
		t.Fatal("an image that is shown is not a binary file without lines")
	}
	for _, name := range []string{"regions", "draft"} {
		one := "id:diff-file-docs/img/" + name + ".png"
		app.ScrollIntoView(one)
		app.WaitFor(one+" >> id:diff-image-single", 10*time.Second)
	}
	app.ScrollIntoView(sales)
	app.Settle()
	app.Screenshot("diff-images/desktop")

	// The preview reads the picture beside the document, and follows its links.
	fixture.ShowDocument(app, "chat")
	// Pressed while the files are shown, the button would hide them.
	if !app.Exists("id:right-explorer") {
		app.Press("id:explorer-tab-files")
	}
	app.WaitFor("id:explorer-file-docs", 5*time.Second)
	app.Press("id:explorer-file-docs")
	app.WaitFor("id:explorer-file-report.md", 5*time.Second)
	app.Press("id:explorer-file-report.md")
	app.WaitFor("id:editor-markdown-preview >> label:Sales by quarter", 10*time.Second)
	app.Settle()
	app.Screenshot("diff-images/markdown")
	app.Press("id:editor-markdown-preview >> text:the notes")
	app.WaitFor("id:editor-tab-notes.md", 5*time.Second)

	phone := start(core.Size{Width: 390, Height: 844}, core.IdiomPhone)
	phone.WaitFor("id:tab-bar", 8*time.Second)
	fixture.PressMobileTab(phone, "tab-spaces")
	fixture.RevealRow(phone, wsID)
	phone.Press("id:ws-row-" + wsID)
	// Pictures have no lines to count, so the changes open from the delivery card.
	phone.WaitFor("id:thread-view-changes", 10*time.Second)
	phone.Press("id:thread-view-changes")
	phone.WaitFor("id:diff-files", 5*time.Second)
	phone.Press("id:diff-files")
	phone.WaitFor("id:diff-list-docs/img/sales.png", 5*time.Second)
	phone.Press("id:diff-list-docs/img/sales.png")
	phone.WaitForGone("id:diff-list-docs/img/sales.png", 3*time.Second)
	phone.WaitFor("id:diff-image-compare", 10*time.Second)
	phone.Settle()
	phone.Screenshot("diff-images/phone")
}
