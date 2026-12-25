//go:build !js

package fixture

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
)

// InstallFakeCodex puts a codex stand-in first on PATH, so the host lists Codex as ready without running the real CLI: it answers --version and fails every turn.
func InstallFakeCodex(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	script := "#!/bin/sh\nif [ \"$1\" = \"--version\" ]; then echo 'codex-cli 0.0.0'; exit 0; fi\nexit 1\n"
	if err := os.WriteFile(filepath.Join(dir, "codex"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// ChooseNewWorkspaceProvider picks the provider of the open New Workspace dialog's session by its label. Tests that script the demo agent pick it, as the dialog otherwise starts with the first ready provider of the machine running the test.
func ChooseNewWorkspaceProvider(app *nsgotest.App, label string) {
	// Until the host's providers arrive the select offers a lone demo option, which they replace; an option pressed as the list is rebuilt is lost, and the dialog then settles on the first ready provider.
	app.WaitFor("id:new-ws-provider >> text:/\\(Ready\\)/", 10*time.Second)
	app.Settle()
	app.Press("id:new-ws-provider")
	option := "role:option /" + label + "/"
	app.WaitFor(option, 5*time.Second)
	app.Press(option)
	app.WaitFor("id:new-ws-provider >> text:/"+label+"/", 10*time.Second)
}
