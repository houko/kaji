//go:build !js

package acceptance

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// TerminalLook changes how terminals look in the settings, takes over a Ghostty config, and finds the look in a terminal.
func TerminalLook(t *testing.T) {
	t.Setenv("PS1", "$ ")
	config := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", config)
	if err := os.MkdirAll(filepath.Join(config, "ghostty"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(config, "ghostty", "config"), []byte("font-family = Courier New\nfont-size = 17\ntheme = dark:Dracula,light:GitHub Light Default\ncursor-style = underline\ncursor-style-blink = false\nminimum-contrast = 3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	app, d, get := startShellNavApp(t, 1280, 820)
	cl := fixture.DialTestDaemon(t, d)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	dir, err := os.MkdirTemp("/tmp", "kaji-demo-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	res, err := cl.CreateWorkspace(ctx, protocol.CreateWorkspaceRequest{Cwd: dir, Title: "Storefront"})
	if err != nil {
		t.Fatal(err)
	}
	st := get()
	fixture.WaitState(t, app, 10*time.Second, func() bool { return len(st.Workspaces.GetUntracked()) == 1 })
	look := func(want state.TerminalLook) {
		t.Helper()
		fixture.WaitState(t, app, 5*time.Second, func() bool { return st.TerminalLook.GetUntracked() == want })
	}
	showTerminal := func(shot string) {
		t.Helper()
		app.Post(func() { st.OpenWorkspacePane(res.Workspace.ID, state.PaneTerminal) })
		app.WaitFor("id:terminal-active", 10*time.Second)
		app.Settle()
		app.Screenshot(shot)
	}
	showTerminal("terminal-look/before")

	app.Press("id:nav-settings")
	app.WaitFor("id:screen-settings", 3*time.Second)
	fixture.SelectSettingsSection(app, state.SettingsAppearance)
	app.ScrollIntoView("id:settings-terminal-import-ghostty")
	app.Press("id:settings-terminal-cursor")
	app.Press("id:settings-terminal-cursor-1")
	look(state.TerminalLook{Cursor: state.TerminalCursorBar})
	app.Press("id:settings-terminal-contrast")
	app.Press("id:settings-terminal-contrast-2")
	look(state.TerminalLook{Cursor: state.TerminalCursorBar, Contrast: 4.5})
	app.Screenshot("terminal-look/settings")
	app.Press("id:settings-terminal-import-ghostty")
	look(state.TerminalLook{Font: "Courier New", Size: 17, DarkTheme: "Dracula", LightTheme: "GitHub Light Default", Cursor: state.TerminalCursorUnderline, SteadyCursor: true, Contrast: 3})
	app.Settle()
	app.Screenshot("terminal-look/settings-imported")
	showTerminal("terminal-look/after")
}
