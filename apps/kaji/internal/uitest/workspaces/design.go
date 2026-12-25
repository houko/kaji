//go:build !js

package workspaces

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/design"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
)

func Design(t *testing.T) {
	var options []nsgotest.Option
	if fixture.Headless() {
		options = append(options, nsgotest.Environment(core.Environment{HasWebView: true}))
	}
	app, daemon := fixture.StartTestApp(t, 1280, 820, options...)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("text:Analysis for", fixture.DemoStart)
	app.WaitFor("id:explorer-file-README.md", 5*time.Second)
	app.Press("id:explorer-file-README.md")
	app.WaitFor("id:editor-markdown-preview", 5*time.Second)
	fixture.ShowDocument(app, "design")
	app.WaitFor("id:design-brief", 5*time.Second)
	app.Press("id:design-slides")
	app.Press("id:design-web")
	app.Press("id:design-style-Bento")
	app.Type("id:design-brief", "A weekend field guide for the coastal trail")
	app.Settle()
	if !fixture.Headless() {
		app.Screenshot("design-create")
	}
	app.Press("id:design-submit")
	app.WaitFor("id:design-dismiss", 5*time.Second)
	app.Press("id:design-dismiss")

	dir := filepath.Join(fixture.DemoWorkspaceCwd(t, daemon), "designs")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	const page = `<!doctype html><style>body{background:#fff5e6;color:#182f36;padding:5%;font:18px system-ui}h1{font:52px Georgia}button{background:#fad4c0;border:0;border-radius:16px;padding:16px 24px;font-weight:600}</style><strong>COAST / 01</strong><h1>The coastal trail</h1><p>Three walks along the Pacific.</p><button onclick="this.textContent='Saturday · 9 AM'">View itinerary</button>`
	if err := os.WriteFile(filepath.Join(dir, "guide.html"), []byte(page), 0644); err != nil {
		t.Fatal(err)
	}
	app.Press("id:design-refresh")
	app.WaitUntil(10*time.Second, func() bool { return !app.Find("id:design-refresh").Props.Disabled })
	app.Settle()
	app.Press("id:design-gallery")
	app.WaitFor("id:design-file-designs/guide.html", 5*time.Second)
	app.Press("id:design-file-designs/guide.html")
	app.WaitFor("id:design-width", 5*time.Second)
	app.WaitUntil(5*time.Second, func() bool { return !app.Find("id:design-implement").Props.Disabled })
	app.Press("id:design-width")
	app.Settle()
	if fixture.Headless() {
		app.PostMessage("id:design-preview", "h1 • The coastal trail")
		app.WaitFor("id:design-selection", 3*time.Second)
	} else {
		app.WaitFor("id:design-picker-ready", 5*time.Second)
		app.WaitFor("id:design-preview", 3*time.Second)
	}
	app.Press("id:design-interactive")
	app.Settle()
	if !fixture.Headless() {
		app.Screenshot("design-preview")
	}
	checkPaneBounds(t, app)
	app.Type("id:design-brief", "Make the title smaller")
	app.Press("id:design-new")
	app.WaitFor("id:design-style-Bento", 3*time.Second)
	app.Press("id:design-gallery")
	app.WaitFor("id:design-file-designs/guide.html", 5*time.Second)
	app.Press("id:design-file-designs/guide.html")
	app.WaitFor("id:design-width", 5*time.Second)
	app.WaitUntil(5*time.Second, func() bool { return !app.Find("id:design-submit").Props.Disabled })
	if fixture.Headless() {
		app.WaitFor("id:design-selection", 3*time.Second)
	}
	app.Press("id:design-submit")
	target := app.WaitFor("id:design-target", 5*time.Second).Text
	if !design.ValidPath(target) || target == "designs/guide.html" {
		t.Fatalf("unexpected version path: %q", target)
	}
	if err := os.WriteFile(filepath.Join(filepath.Dir(dir), target), []byte("<h1>Updated</h1>"), 0644); err != nil {
		t.Fatal(err)
	}
	app.Press("id:design-refresh")
	app.WaitForGone("id:design-target", 5*time.Second)
	app.WaitUntil(5*time.Second, func() bool { return !app.Find("id:design-implement").Props.Disabled })
	original, err := os.ReadFile(filepath.Join(dir, "guide.html"))
	if err != nil || string(original) != page {
		t.Fatal("original design changed", err)
	}
	app.Press("id:design-implement")
	app.WaitFor("id:design-confirm-implement", 3*time.Second)
	if !app.Find("id:design-confirm-implement").Props.Disabled {
		t.Fatal("incomplete delivery accepted")
	}
	app.Type("id:delivery-task", "Plan a coastal walk")
	app.Type("id:delivery-stop", "No departures")
	app.Type("id:delivery-change", "Show departures")
	app.Type("id:delivery-target", "Itinerary")
	app.Type("id:delivery-step", "Select a walk")
	app.Press("id:delivery-state-failure")
	app.Type("id:delivery-change", "Keep the selected walk")
	app.Type("id:delivery-target", "Retry")
	app.Type("id:delivery-step", "Disconnect and retry")
	app.Settle()
	if !fixture.Headless() {
		app.Screenshot("design-review")
	}
	app.Press("id:design-confirm-implement")
	app.WaitFor("id:session-composer", 5*time.Second)
	fixture.ShowDocument(app, "design")
	app.WaitUntil(5*time.Second, func() bool {
		return app.Exists("id:design-implement") && !app.Find("id:design-implement").Props.Disabled
	})
	app.Press("id:design-implement")
	app.WaitFor("id:delivery-evidence", 5*time.Second)
	if !app.Find("id:delivery-result-pass").Props.Disabled {
		t.Fatal("missing evidence")
	}
	app.Type("id:delivery-evidence", "Departure list opened")
	app.Press("id:delivery-result-pass")
	app.Press("id:delivery-state-failure")
	app.Type("id:delivery-evidence", "Selection lost")
	app.Press("id:delivery-result-fail")
	app.Press("id:design-confirm-implement")
	app.WaitForGone("id:delivery-evidence", 5*time.Second)
	app.Press("id:design-implement")
	app.WaitFor("text:Departure list opened", 5*time.Second)
}

// DesignLive covers what the pane shows without a refresh: a turn that ends without its file, a file as soon as it is written, later edits, a page too large to come as text and a deleted one.
func DesignLive(t *testing.T) {
	if !fixture.Headless() {
		t.Skip("reads the preview's source")
	}
	app, daemon := fixture.StartTestApp(t, 1280, 820, nsgotest.Environment(core.Environment{HasWebView: true}))
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("text:Analysis for", fixture.DemoStart)
	fixture.ShowDocument(app, "design")
	app.WaitFor("id:design-brief", 5*time.Second)
	app.Press("id:design-app")
	app.Type("id:design-brief", "A weekend field guide")
	app.Press("id:design-submit")
	first := app.WaitFor("id:design-target", 5*time.Second).Text
	if !strings.HasPrefix(first, "designs/app-weekend-field-guide-") {
		t.Fatalf("the name does not say what it is: %q", first)
	}

	// The demo agent answers without writing anything.
	app.WaitFor("id:design-retry", 20*time.Second)
	app.Press("id:design-retry")
	app.WaitUntil(5*time.Second, func() bool { return app.Exists("id:design-target") && app.Find("id:design-target").Text != first })
	target := app.Find("id:design-target").Text

	cwd := fixture.DemoWorkspaceCwd(t, daemon)
	write := func(content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(cwd, "designs"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(cwd, target), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	shows := func(text string) {
		t.Helper()
		app.WaitUntil(15*time.Second, func() bool {
			return app.Exists("id:design-preview") && strings.Contains(app.FindMounted("id:design-preview").Web.Source.HTML, text)
		})
	}
	write("<h1>First draft</h1>")
	shows("First draft")
	if app.Exists("id:design-target") {
		t.Fatal("still waits for the file it shows")
	}
	write("<h1>Second draft</h1>")
	shows("Second draft")
	write("<h1>With pictures</h1><!--" + strings.Repeat("x", 3<<20) + "-->")
	shows("With pictures")
	if app.Find("id:design-implement").Props.Disabled {
		t.Fatal("a large design cannot be implemented")
	}
	// Made elsewhere, such as on another device.
	if err := os.WriteFile(filepath.Join(cwd, "designs", "other.html"), []byte("<h1>Other</h1>"), 0o644); err != nil {
		t.Fatal(err)
	}
	app.Press("id:design-gallery")
	app.WaitFor("id:design-file-designs/other.html", 5*time.Second)
	app.WaitFor("id:design-save", 3*time.Second)
	app.Key("escape")
	if err := os.Remove(filepath.Join(cwd, target)); err != nil {
		t.Fatal(err)
	}
	app.WaitFor("id:design-problem", 15*time.Second)
	app.WaitFor("text:no longer in the workspace", 3*time.Second)
}

// DesignPicker uses WebKit's input path because a native child web view handles its own pointer events.
func DesignPicker(t *testing.T) {
	var options []nsgotest.Option
	if fixture.Headless() {
		options = append(options, nsgotest.Environment(core.Environment{HasWebView: true}))
	}
	var ref core.Ref
	var scope *core.Scope
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		scope = cx
		selection := core.NewSignal(cx, "")
		return core.View{Style: core.Style{FlexGrow: 1}, Children: []core.Node{
			core.WebView{TestID: "picker-page", Ref: &ref, Incognito: true, Source: core.WebHTML(design.Preview(`<button id="guide" style="width:200px;height:100px">Coastal trail</button>`, false), ""),
				Style:     core.Style{Width: core.Pt(320), Height: core.Pt(180)},
				OnMessage: func(data string) { selection.Set(design.ElementHint(data)) }},
			core.Text{TestID: "selection", ContentFunc: selection.Get},
		}}
	}, append(options, nsgotest.Size(420, 300))...)
	if fixture.Headless() {
		src := app.FindMounted("id:picker-page").Web.Source.HTML
		if !strings.Contains(src, "picker-ready") || strings.Contains(src, "<button") {
			t.Fatal("picker or frame isolation missing")
		}
		app.PostMessage("id:picker-page", "button#guide  •  Coastal trail")
	} else {
		app.WaitFor("text:picker-ready", 5*time.Second)
		scope.Post(func() { ref.SendInput(core.WebClick(45, 45)) })
	}
	app.WaitUntil(5*time.Second, func() bool { return strings.Contains(app.Find("id:selection").Text, "button#guide • Coastal trail") })
}

func DesignCompact(t *testing.T) {
	app, _ := fixture.StartTestApp(t, 1280, 820, fixture.EnglishStorage(map[string]string{
		"kaji.language":   `{"version":0,"value":"zh-Hans"}`,
		"kaji.appearance": `{"version":0,"value":"dark"}`,
	}))
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("text:Analysis for", fixture.DemoStart)
	app.Settle()
	app.Key("mod+alt+8")
	app.WaitFor("id:design-brief", 5*time.Second)
	app.WaitFor("text:想设计什么？", 3*time.Second)
	app.Press("id:design-app")
	app.Press("id:design-style-Minimal")
	app.Settle()
	if !fixture.Headless() {
		app.Screenshot("design-dark")
	}
	app.Resize(420, 820)
	app.WaitFor("id:design-style-Neon", 3*time.Second)
	app.Settle()
	first := app.Find("id:design-style-Minimal").WindowFrame()
	last := app.Find("id:design-style-Neon").WindowFrame()
	if last.Origin.Y <= first.Origin.Y || last.Origin.X+last.Size.Width > 420 {
		t.Fatalf("style grid did not wrap at phone width: %+v, %+v", first, last)
	}
	if !fixture.Headless() {
		app.Screenshot("design-compact")
	}

	app.WaitFor("id:design-slides", 3*time.Second)
	app.Press("id:design-slides")
	app.Type("id:design-brief", "周末海岸徒步指南")
	app.Press("id:design-submit")
	if name := app.WaitFor("id:design-target", 5*time.Second).Text; !strings.HasPrefix(name, "designs/slides-") {
		t.Fatalf("wrong format: %q", name)
	}
}

func DesignNavigation(t *testing.T) {
	app, _, _ := fixture.StartApprovalsTestApp(t, fixture.EnglishStorage(map[string]string{
		"kaji.language": `{"version":0,"value":"zh-Hans"}`,
	}))
	app.WaitFor("id:btn-branch-switcher", 5*time.Second)
	fixture.NewSessionDraft(app)
	app.WaitForGone("text:Analysis for", 5*time.Second)
	app.Settle()
	if !fixture.Headless() {
		app.Screenshot("nav-desktop")
	}
	if app.Exists("id:tab-design") {
		t.Fatal("design appeared before opening")
	}
	app.Press("id:ws-new-tab")
	app.WaitFor("id:ws-more-pane-design >> text:设计", 3*time.Second)
	if !fixture.Headless() {
		app.Settle()
		app.Screenshot("new-document-menu")
	}
	app.Press("id:ws-more-pane-design")
	app.WaitFor("id:design-brief", 3*time.Second)
	app.WaitFor("id:workspace-documents >> id:tab-close-design", 3*time.Second)
	app.Type("id:design-brief", "周末徒步路线")
	fixture.ToggleReviewSplit(app)
	app.WaitFor("id:split-pane-host", 3*time.Second)
	app.WaitFor("id:design-brief", 3*time.Second)
	fixture.ToggleReviewSplit(app)
	app.WaitForGone("id:split-pane-host", 3*time.Second)
	fixture.ShowDocument(app, "chat")
	app.WaitFor("id:pane-chat", 3*time.Second)
	app.Press("id:tab-close-design")
	app.WaitForGone("id:tab-design", 3*time.Second)
	fixture.ShowToolPane(app, "design")
	app.WaitFor("id:design-brief", 3*time.Second)
	fixture.ShowDocument(app, "chat")
	fixture.ShowToolPane(app, "editor")
	app.WaitFor("id:tab-close-editor", 3*time.Second)
	app.Press("id:tab-close-editor")
	app.WaitForGone("id:tab-close-editor", 3*time.Second)
	app.Resize(920, 780)
	app.Settle()
	if !fixture.Headless() {
		app.Screenshot("nav-narrow")
	}
	checkPaneBounds(t, app)
	app.Resize(640, 780)
	app.Settle()
	checkPaneBounds(t, app)
	if !fixture.Headless() {
		app.Screenshot("nav-small")
	}
	app.WaitForGone("id:desktop-explorer-panel", 3*time.Second)
	app.Press("id:right-tool-stripe >> id:explorer-tab-files")
	app.WaitFor("id:compact-explorer-sheet >> id:explorer-filter-input", 3*time.Second)
	app.Key("escape")
	app.WaitForGone("id:compact-explorer-sheet", 3*time.Second)
	app.Resize(1280, 900)
	app.WaitFor("id:desktop-explorer-panel >> id:explorer-filter-input", 3*time.Second)
	app.Press("id:right-tool-stripe >> id:explorer-tab-files")
	app.WaitForGone("id:desktop-explorer-panel", 3*time.Second)
	app.Resize(640, 780)
	app.Settle()
	app.Resize(1280, 900)
	app.Settle()
	if app.Exists("id:desktop-explorer-panel") {
		t.Fatal("resizing reopened a manually closed explorer")
	}
	app.Resize(390, 844)
	app.WaitFor("id:mobile-workspace-header", 5*time.Second)
	app.Settle()
	if !fixture.Headless() {
		app.Screenshot("nav-mobile")
	}
	if app.Exists("id:right-tool-stripe") {
		t.Fatal("phone shows a desktop tool stripe")
	}

	app.Key("mod+alt+8")
	app.WaitFor("id:phone-pane-design >> id:design-brief", 3*time.Second)
	if app.Find("id:design-submit").Props.Disabled {
		t.Fatal("design draft lost after changing tabs and resizing")
	}
	app.Press("id:btn-mobile-back")
	app.WaitForGone("id:phone-pane-design", 3*time.Second)
	app.WaitFor("id:pane-chat", 3*time.Second)
}

func checkPaneBounds(t *testing.T, app *nsgotest.App) {
	t.Helper()
	header := app.Find("id:ws-header").WindowFrame()
	for _, id := range []string{"ws-tools-icon", "btn-split-pane", "btn-toggle-explorer", "explorer-tab-files", "explorer-tab-ports"} {
		if app.Exists("id:ws-header >> id:" + id) {
			t.Fatalf("%s leaked back into the workspace header", id)
		}
	}
	files := app.Find("id:right-tool-stripe >> id:explorer-tab-files").WindowFrame()
	ports := app.Find("id:right-tool-stripe >> id:explorer-tab-ports").WindowFrame()
	if files.Origin.X != ports.Origin.X || files.Origin.Y+files.Size.Height > ports.Origin.Y || files.Origin.X+files.Size.Width > header.Origin.X+header.Size.Width || files.Origin.X < header.Origin.X+header.Size.Width-48 {
		t.Fatalf("tool buttons outside the right edge: files=%+v ports=%+v header=%+v", files, ports, header)
	}
	strip := app.Find("id:workspace-documents").WindowFrame()
	add := app.Find("id:ws-new-tab").WindowFrame()
	if strip.Origin.Y < header.Origin.Y+header.Size.Height-1 || strip.Origin.X+strip.Size.Width > files.Origin.X+1 || add.Size.Width < 20 || add.Origin.X+add.Size.Width > strip.Origin.X+strip.Size.Width+1 {
		t.Fatalf("document controls leave the central panel: strip=%+v add=%+v header=%+v", strip, add, header)
	}
	for _, id := range []string{"ws-header-more", "ship-action"} {
		f := app.Find("id:" + id).WindowFrame()
		if f.Size.Width < 20 || f.Origin.X < header.Origin.X || f.Origin.X+f.Size.Width > header.Origin.X+header.Size.Width-8 {
			t.Fatalf("%s outside header content: %+v in %+v", id, f, header)
		}
	}
}

func RuleReview(t *testing.T) {
	app, _ := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("text:Analysis for", fixture.DemoStart)
	app.WaitFor("id:reply-rule", 5*time.Second)
	app.Press("id:reply-rule")
	app.WaitFor("id:rule-body", 5*time.Second)
	app.Type("id:rule-body", "Run the focused tests first.")
	app.Press("id:rule-later")
	app.WaitForGone("id:rule-body", 5*time.Second)
	app.Press("id:reply-rule")
	app.WaitFor("id:rule-body", 5*time.Second)
	if app.Find("id:rule-body").Text != "Run the focused tests first." {
		t.Fatal("suggestion lost")
	}
	app.Press("id:rule-scope")
	app.WaitFor("id:rule-scope-host", 5*time.Second)
	app.Press("id:rule-scope-host")
	app.Press("id:rule-adopt")
	app.WaitForGone("id:rule-body", 5*time.Second)
	if app.Exists("id:task-basis") {
		t.Fatal("applied a rule retroactively")
	}
}
