//go:build !js

package gitops

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/daemon/server"
)

// ForgeSignIn: with a gh that has no account, the Git pane says so before a pull request fails, and Settings names the host and the command. Both follow once gh has the account.
func ForgeSignIn(t *testing.T) {
	app, _, account := startSignedOut(t)
	fixture.ShowDocument(app, "git")
	app.WaitFor("id:pane-git >> id:forge-sign-in-hint >> text:gh is not signed in to github.com", 10*time.Second)
	app.Settle()
	app.Screenshot("forge-sign-in/git-pane")

	fixture.OpenSettingsSection(app, "integrations")
	app.WaitFor("id:settings-github-github.com >> text:Not signed in", 5*time.Second)
	app.WaitFor("id:settings-github-github.com >> text:gh auth login", 3*time.Second)
	app.Settle()
	app.Screenshot("forge-sign-in/settings")
	if err := os.WriteFile(account, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	app.Press("id:settings-github-refresh")
	app.WaitFor("id:settings-github-github.com >> text:Signed in", 5*time.Second)
	app.Press("id:btn-settings-back")
	app.WaitFor("id:workspace-surface", 5*time.Second)

	// The daemon asks gh again a few seconds after it had no account.
	app.WaitUntil(20*time.Second, func() bool {
		fixture.ShowDocument(app, "chat")
		fixture.ShowDocument(app, "git")
		return !app.Exists("id:forge-sign-in-hint")
	})
}

// ForgeSignInTerminal: the hint's button opens a terminal of the workspace that runs the sign-in.
func ForgeSignInTerminal(t *testing.T) {
	app, d, _ := startSignedOut(t)
	fixture.ShowDocument(app, "git")
	app.WaitFor("id:forge-sign-in-btn", 10*time.Second)
	app.Press("id:forge-sign-in-btn")
	cl := fixture.DialTestDaemon(t, d)
	var id string
	app.WaitUntil(15*time.Second, func() bool { id = terminalShowing(t, cl, "gh auth login"); return id != "" })
	app.WaitFor("id:terminal-tab-"+id, 10*time.Second)
}

// startSignedOut opens the demo workspace with a GitHub origin and a gh that has an account only once the file account exists.
func startSignedOut(t *testing.T) (app *nsgotest.App, d *server.Daemon, account string) {
	t.Helper()
	dir := t.TempDir()
	account = filepath.Join(dir, "account")
	script := "#!/bin/sh\nif [ \"$1 $2\" = \"auth token\" ]; then\n  if [ -f '" + account + "' ]; then echo token; exit 0; fi\n  echo 'no oauth token found for github.com' >&2\nfi\nexit 1\n"
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	// The terminal's shell may find another gh first, which must not touch the account of the machine.
	t.Setenv("GH_CONFIG_DIR", filepath.Join(dir, "config"))
	t.Setenv("HOME", t.TempDir())
	app, d = fixture.StartTestApp(t, 1280, 820)
	app.WaitFor("id:welcome-start-demo", 3*time.Second)
	app.Press("id:welcome-start-demo")
	app.WaitFor("id:workspace-surface", fixture.DemoStart)
	app.WaitFor("text:Analysis for", 5*time.Second)
	fixture.RunGitT(t, fixture.DemoWorkspaceCwd(t, d), "remote", "add", "origin", "https://github.com/acme/widgets.git")
	return app, d, account
}

// terminalShowing is the terminal whose screen has text, "" while none has.
func terminalShowing(t *testing.T, cl *client.Client, text string) string {
	t.Helper()
	terminals, err := cl.ListTerminals(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	for _, term := range terminals {
		if out, err := cl.CaptureTerminal(t.Context(), term.ID); err == nil && strings.Contains(out, text) {
			return term.ID
		}
	}
	return ""
}
