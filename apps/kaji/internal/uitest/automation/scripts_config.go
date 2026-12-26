//go:build !js

package automation

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
)

// ScriptsConfig covers a kaji.yaml that cannot be used: the Scripts pane says why instead of guessing, and a workspace without scripts hands their setup to a session.
func ScriptsConfig(t *testing.T) {
	app, d := fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 8*time.Second)
	dir := fixture.DemoWorkspaceCwd(t, d)
	write := func(body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "kaji.yaml"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("scripts:\n  - id: web\n    command: npm run dev\n    servicePort: web\n")
	fixture.ShowToolPane(app, "scripts")
	app.WaitFor("id:pane-scripts", 3*time.Second)
	app.WaitFor("id:scripts-config-error", 8*time.Second)
	app.WaitFor("text:/line 4: cannot unmarshal/", 3*time.Second)
	if app.Exists("id:script-run-test") {
		t.Fatal("the scripts guessed from go.mod show although kaji.yaml is broken")
	}
	app.Settle()
	app.Screenshot("scripts-config/desktop-error")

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
	app.Screenshot("scripts-config/desktop-empty")
	app.Press("id:btn-scripts-configure")
	// The demo agent quotes the prompt it was given.
	app.WaitFor("text:/Set up this workspace.s run commands/ >> nth=0", 8*time.Second)
}
