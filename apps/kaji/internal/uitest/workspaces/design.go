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
	"github.com/yldm/kaji/apps/kaji/internal/design"
	"github.com/yldm/kaji/apps/kaji/internal/uitest/fixture"
)

func Design(t *testing.T) {
	var options []nsgotest.Option
	if fixture.Headless() {
		options = append(options, nsgotest.Environment(core.Environment{HasWebView: true}))
	}
	app, daemon := fixture.StartTestApp(t, 1280, 820, options...)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("text:Analysis for", 5*time.Second)
	app.Press("id:explorer-file-README.md")
	app.WaitFor("id:editor-markdown-preview", 5*time.Second)
	app.Press("id:ws-header-more")
	app.WaitFor("id:ws-more-pane-design", 3*time.Second)
	app.Settle()
	app.Press("id:ws-more-pane-design")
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
	app.Type("id:design-brief", "Make the title smaller")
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
	app.Press("id:design-confirm-implement")
	app.WaitFor("id:agent-composer", 5*time.Second)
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
	app.WaitFor("text:Analysis for", 5*time.Second)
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

	app.Press("id:design-format")
	app.Press("id:design-slides")
	app.Type("id:design-brief", "周末海岸徒步指南")
	app.Press("id:design-submit")
	if name := app.WaitFor("id:design-target", 5*time.Second).Text; !strings.HasPrefix(name, "designs/slides-") {
		t.Fatalf("wrong format: %q", name)
	}
}
