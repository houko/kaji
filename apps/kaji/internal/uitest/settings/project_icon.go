//go:build !js

package settings

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	goico "github.com/sergeymakinen/go-ico"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shell"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// SidebarShowsEachProjectsOwnIcon groups the sidebar by project and checks each project's header shows the icon found among its files, an SVG favicon, a PNG app icon or an ICO favicon, and the first letter of its name on a tile when it has none.
func SidebarShowsEachProjectsOwnIcon(t *testing.T) {
	d, err := server.Start(server.Options{HomeDir: t.TempDir(), ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	// A short neutral path keeps the machine's temp directory out of screenshots.
	parent, err := os.MkdirTemp("/tmp", "project-icons-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(parent) })
	write := func(rel string, data []byte) {
		t.Helper()
		p := filepath.Join(parent, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("acme-web/public/favicon.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><rect width="32" height="32" rx="7" fill="#7c3aed"/><path d="M9 23 16 8l7 15h-4l-3-7-3 7z" fill="#fff"/></svg>`))
	write("acme-web/README.md", []byte("# acme web\n"))
	write("acme-mobile/assets/icon.png", testIconPNG(t, 256))
	write("notes/README.md", []byte("# notes\n"))
	var ico bytes.Buffer
	icoImg, err := png.Decode(bytes.NewReader(testIconPNG(t, 48)))
	if err != nil {
		t.Fatal(err)
	}
	if err := goico.Encode(&ico, icoImg); err != nil {
		t.Fatal(err)
	}
	write("acme-admin/app/favicon.ico", ico.Bytes())

	projects := map[string]string{}
	var wsIDs []string
	for _, name := range []string{"acme-web", "acme-mobile", "acme-admin", "notes"} {
		res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: filepath.Join(parent, name), Title: "Work on " + name})
		if err != nil {
			t.Fatalf("create %s: %v", name, err)
		}
		projects[name] = res.Workspace.ProjectID
		wsIDs = append(wsIDs, res.Workspace.ID)
	}

	var st *state.AppState
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		st = state.NewAppState(cx, state.BootOptions{DaemonURL: d.WSURL(), AutoStartLocal: false, SkipFirstRun: true, InitialAppearance: "light"})
		return shell.Root{App: st}
	}, nsgotest.Size(1280, 820), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}), fixture.EnglishStorage(nil))
	for _, id := range wsIDs {
		app.WaitFor("id:ws-row-"+id, 5*time.Second)
	}

	fixture.SidebarOption(app, "sidebar-group-project")
	for _, pid := range projects {
		app.WaitFor("id:sidebar-section-project:"+pid, 3*time.Second)
	}
	app.WaitFor("id:sidebar-project-icon-"+projects["acme-web"], 5*time.Second)
	app.WaitFor("id:sidebar-project-icon-"+projects["acme-mobile"], 5*time.Second)
	app.WaitFor("id:sidebar-project-icon-"+projects["acme-admin"], 5*time.Second)
	app.WaitFor("id:sidebar-project-initial-"+projects["notes"], 5*time.Second)
	app.WaitFor("id:sidebar-project-initial-"+projects["notes"]+" >> text:N", 3*time.Second)
	if app.Exists("id:sidebar-project-icon-" + projects["notes"]) {
		t.Fatal("the project without an icon shows one")
	}
	app.Settle()
	app.Screenshot("project-icons/sidebar")
	app.Post(func() { _ = st.AppearancePref.Set("dark") })
	app.Settle()
	app.Screenshot("project-icons/sidebar-dark")
}

// testIconPNG is a square app icon of side pixels: a rounded blue tile with a white bar.
func testIconPNG(t *testing.T, side int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, side, side))
	r := side / 5
	for y := range side {
		for x := range side {
			dx, dy := max(r-x, x-(side-1-r), 0), max(r-y, y-(side-1-r), 0)
			if dx*dx+dy*dy > r*r {
				continue
			}
			c := color.RGBA{R: 0x0e, G: 0x7a, B: 0xe6, A: 0xff}
			if y > side*2/5 && y < side*3/5 && x > side/4 && x < side*3/4 {
				c = color.RGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}
			}
			img.Set(x, y, c)
		}
	}
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}
