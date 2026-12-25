//go:build !js

package workspaces

import (
	"archive/zip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
)

// sampleLogos has two sound concepts, one that Android would cut and one no icon can be made from.
const sampleLogos = `<!doctype html><title>Logos</title><style>svg{width:240px}</style>
<svg data-logo="Harbour" viewBox="0 0 1024 1024"><defs><linearGradient id="a" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-color="#2b7a78"/><stop offset="1" stop-color="#17434a"/></linearGradient></defs><g data-layer="background"><rect width="1024" height="1024" fill="url(#a)"/></g><g data-layer="foreground"><path d="M488 216V640H232Z" fill="#fdf6e3"/><path d="M552 320V640H760Z" fill="#f2b35d"/><path d="M216 704H808L712 824H312Z" fill="#fdf6e3"/></g></svg>
<svg data-logo="Horizon" viewBox="0 0 1024 1024"><g data-layer="background"><rect width="1024" height="1024" fill="#f4e7d3"/></g><g data-layer="foreground"><path d="M232 560A280 280 0 0 1 792 560Z" fill="#d1495b"/><rect x="232" y="616" width="560" height="64" rx="32" fill="#1f3a5f"/><rect x="328" y="736" width="368" height="64" rx="32" fill="#1f3a5f"/></g></svg>
<svg data-logo="Compass" viewBox="0 0 1024 1024"><g data-layer="background"><rect width="1024" height="1024" fill="#22223b"/></g><g data-layer="foreground"><path d="M512 12L632 512H392Z" fill="#ffd166"/><path d="M512 1000L392 512H632Z" fill="#e8e4f0"/></g></svg>
<svg data-logo="Beacon" viewBox="0 0 1024 1024"><g data-layer="background"><rect width="1024" height="1024" fill="#3d5a40"/></g><g data-layer="foreground"><text x="300" y="700">B</text></g></svg>`

// DesignLogo covers a logo from its brief to its icon files: the format of the composer, the concepts of the page, the chosen one where it is used, what is wrong with one, a refinement and the archive.
func DesignLogo(t *testing.T) {
	for _, appearance := range []string{"light", "dark"} {
		t.Run(appearance, func(t *testing.T) { designLogo(t, appearance) })
	}
}

func designLogo(t *testing.T, appearance string) {
	shot := "design-logo/" + appearance + "-"
	options := []nsgotest.Option{fixture.EnglishStorage(map[string]string{"kaji.appearance": `{"version":0,"value":"` + appearance + `"}`})}
	if fixture.Headless() {
		options = append(options, nsgotest.Environment(core.Environment{HasWebView: true}))
	}
	app, daemon := fixture.StartTestApp(t, 1280, 900, options...)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("text:Analysis for", fixture.DemoStart)
	fixture.ShowDocument(app, "design")
	app.WaitFor("id:design-logo", 5*time.Second)
	app.Press("id:design-logo")
	app.Settle()
	app.Screenshot(shot + "composer")
	app.Type("id:design-brief", "Harbour, a sailing log. Calm and nautical")
	app.Press("id:design-submit")
	target := app.WaitFor("id:design-target", 5*time.Second).Text
	if !strings.HasPrefix(target, "designs/logo-harbour-sailing-log-") {
		t.Fatalf("the name does not say what it is: %q", target)
	}
	cwd := fixture.DemoWorkspaceCwd(t, daemon)
	write := func(path, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(cwd, "designs"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(cwd, path), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(target, sampleLogos)

	app.WaitFor("id:logo-concept-Harbour", 15*time.Second)
	for _, id := range []string{"logo-concept-Horizon", "logo-concept-Compass", "logo-concept-Beacon", "logo-place-sizes", "logo-place-dock", "logo-place-taskbar", "logo-place-iphone", "logo-place-android"} {
		if !app.Exists("id:" + id) {
			t.Errorf("%s does not show", id)
		}
	}
	if app.Exists("id:logo-issues") || app.Exists("id:design-width") || app.Exists("id:design-preview") {
		t.Fatal("a sound logo shows problems, or the page's controls")
	}
	app.Settle()
	app.Screenshot(shot + "preview")
	checkPaneBounds(t, app)

	// One that cannot be drawn says why and cannot be exported.
	app.Press("id:logo-concept-Beacon")
	app.WaitFor("text:<text> cannot be used in icon files.", 3*time.Second)
	if app.Exists("id:logo-place-dock") || !app.Find("id:design-export").Props.Disabled {
		t.Fatal("a logo that cannot be drawn is previewed or can be exported")
	}
	// One that only Android cuts is exported without its files.
	app.Press("id:logo-concept-Compass")
	app.WaitFor("text:Not exported: Android", 3*time.Second)
	app.WaitFor("id:design-selection >> text:Logo concept: Compass", 3*time.Second)
	app.Settle()
	app.Screenshot(shot + "problem")
	if fixture.Headless() {
		names := exported(t, app, "compass-icons.zip")
		if !slices.Contains(names, "ios/AppIcon-1024.png") || slices.ContainsFunc(names, func(n string) bool { return strings.HasPrefix(n, "android/") }) {
			t.Fatalf("the archive has %q", names)
		}
	}

	// The page itself stays a press away.
	app.Press("id:design-page")
	app.WaitFor("id:design-width", 3*time.Second)
	if fixture.Headless() && !strings.Contains(app.FindMounted("id:design-preview").Web.Source.HTML, "Compass") {
		t.Fatal("the page does not show")
	}
	app.Press("id:design-page")
	app.WaitFor("id:logo-concept-Horizon", 3*time.Second)

	// The phone layout builds the pane anew and finds the chosen concept again.
	app.Resize(420, 900)
	app.WaitFor("text:Not exported: Android", 10*time.Second)
	app.Settle()
	for _, id := range []string{"logo-concept-Horizon", "logo-issues", "logo-place-sizes", "logo-place-dock", "logo-place-taskbar", "logo-place-android", "design-export", "design-implement"} {
		if f := app.Find("id:" + id).WindowFrame(); f.Origin.X < 0 || f.Origin.X+f.Size.Width > 420 || f.Size.Width <= 0 {
			t.Errorf("%s leaves a phone's width: %+v", id, f)
		}
	}
	app.Screenshot(shot + "compact")
	app.ScrollIntoView("id:logo-place-android")
	app.Settle()
	app.Screenshot(shot + "compact-places")
	app.Resize(1280, 900)
	app.WaitFor("id:logo-concept-Horizon", 10*time.Second)
	app.ScrollIntoView("id:logo-concept-Horizon")

	// The chosen concept goes along with the next request, and the new version shows by itself.
	app.Press("id:logo-concept-Horizon")
	app.WaitFor("id:design-selection >> text:Logo concept: Horizon", 3*time.Second)
	app.Type("id:design-brief", "Make the sun smaller")
	app.Press("id:design-submit")
	next := app.WaitFor("id:design-target", 5*time.Second).Text
	if next == target || !strings.HasPrefix(next, "designs/logo-harbour-sailing-log-") {
		t.Fatalf("unexpected version path: %q", next)
	}
	write(next, strings.ReplaceAll(sampleLogos, `data-logo="Harbour"`, `data-logo="Sunrise"`))
	app.WaitFor("id:logo-concept-Sunrise", 15*time.Second)
	if fixture.Headless() {
		if names := exported(t, app, "sunrise-icons.zip"); !slices.Contains(names, "android/res/mipmap-anydpi-v26/ic_launcher.xml") {
			t.Fatalf("the archive has %q", names)
		}
	}

	// A page without a logo in the asked form shows as it is and says so.
	write(next, "<h1>Sketches</h1>")
	app.WaitFor("id:logo-none", 15*time.Second)
	if !app.Find("id:design-export").Props.Disabled || app.Exists("id:logo-concept-Sunrise") {
		t.Fatal("logos of the earlier page remain")
	}
}

// exported presses the export button and returns the names in the archive that is saved.
func exported(t *testing.T, app *nsgotest.App, name string) []string {
	t.Helper()
	saved, before := filepath.Join(t.TempDir(), "saved.zip"), len(app.Saves)
	app.SaveFile = func(nsgotest.FileSave) string { return saved }
	app.WaitUntil(5*time.Second, func() bool { return !app.Find("id:design-export").Props.Disabled })
	app.Press("id:design-export")
	app.WaitFor("text:Saved "+name, 20*time.Second)
	if len(app.Saves) != before+1 || app.Saves[before].Name != name {
		t.Fatalf("asked %d times where to save, or for another name", len(app.Saves)-before)
	}
	r, err := zip.OpenReader(saved)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	var names []string
	for _, f := range r.File {
		names = append(names, f.Name)
	}
	return names
}
