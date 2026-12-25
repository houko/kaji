//go:build !js

package automation

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/daemon/server"
)

// ScriptsConfigDesktop covers a kaji.yaml that cannot be used: the Scripts pane says why instead of guessing, and a workspace without scripts hands their setup to a session.
func ScriptsConfigDesktop(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 8*time.Second)
	scriptsConfig(t, app, d, "desktop", func() {
		fixture.ShowToolPane(app, "scripts")
		app.WaitFor("id:pane-scripts", 3*time.Second)
	})
}

// ScriptsConfigPhone is ScriptsConfigDesktop on a phone.
func ScriptsConfigPhone(t *testing.T) {
	app, d := fixture.StartTestApp(t, 390, 844, nsgotest.Idiom(core.IdiomPhone))
	fixture.StartPhoneDemo(app)
	app.WaitFor("id:mobile-workspace-header", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 8*time.Second)
	scriptsConfig(t, app, d, "phone", func() {
		app.Press("id:thread-contact")
		app.WaitFor("id:phone-contact", 3*time.Second)
		app.ScrollIntoView("id:contact-pane-scripts")
		app.Press("id:contact-pane-scripts")
		app.WaitFor("id:phone-pane-scripts", 3*time.Second)
	})
}

func scriptsConfig(t *testing.T, app *nsgotest.App, d *server.Daemon, shot string, open func()) {
	dir := fixture.DemoWorkspaceCwd(t, d)
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "kaji.yaml"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("scripts:\n  - id: web\n    command: npm run dev\n    servicePort: web\n")
	open()
	app.WaitFor("id:scripts-config-error", 8*time.Second)
	app.WaitFor("text:/line 4: cannot unmarshal/", 3*time.Second)
	if app.Exists("id:script-run-test") {
		t.Fatal("the scripts guessed from go.mod show although kaji.yaml is broken")
	}
	app.Settle()
	app.Screenshot("scripts-config/" + shot + "-error")

	// The corrected file has as many lines, so only Reload tells the pane about it.
	write("scripts:\n  - id: web\n    command: npm run dev\n    servicePort: 5173\n")
	app.Press("id:scripts-reload")
	app.WaitForGone("id:scripts-config-error", 8*time.Second)
	app.WaitFor("id:script-run-web", 3*time.Second)

	// Nothing to guess from either.
	for _, name := range []string{"kaji.yaml", "go.mod"} {
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	app.WaitFor("id:btn-scripts-configure", 10*time.Second)
	app.Settle()
	app.Screenshot("scripts-config/" + shot + "-empty")
	app.Press("id:btn-scripts-configure")
	// The demo agent quotes the prompt it was given.
	app.WaitFor("text:/Set up this workspace.s run commands/ >> nth=0", 8*time.Second)
}
