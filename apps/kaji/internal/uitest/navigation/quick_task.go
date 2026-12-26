//go:build !js

package navigation

import (
	"context"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// quickTaskSurface is the quick task panel's window.
func quickTaskSurface(t *testing.T, app *nsgotest.App) *nsgotest.Surface {
	t.Helper()
	for _, s := range app.Surfaces() {
		if c := s.Config(); c.Kind == nsgotest.SurfacePanel && c.Width == 720 && c.Height == 520 {
			return s
		}
	}
	t.Fatal("no quick task panel")
	return nil
}

// panelShows reports whether the last request to the panel's window that shows or hides it showed it. A panel opens hidden.
func panelShows(s *nsgotest.Surface) bool {
	shown := false
	for _, r := range s.Window() {
		switch r.Action {
		case nsgotest.WindowShow:
			shown = true
		case nsgotest.WindowHide:
			shown = false
		}
	}
	return shown
}

// QuickTask covers the panel a system-wide key opens: it has no key until the user records one in Settings, which refuses a key without a modifier; the key shows and hides the panel; the panel shares Home's draft; sending from it, by its button or by key, starts the task, hides the panel and leaves the window on the page it was; and its composer follows a change of the app's language.
func QuickTask(t *testing.T) {
	view, opts, cl, _ := homeTestApp(t, 1440, 900, nil)
	// On Linux and Windows a test sees the app's other windows only when it starts the app as main does.
	app := nsgotest.StartApp(t, func(root *core.Scope) { root.SetMainView(view) }, opts...)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	app.WaitFor("id:home-dispatch-input", 5*time.Second)
	app.Type("id:home-dispatch", "hello from")
	panel := quickTaskSurface(t, app)
	press := func() {
		t.Helper()
		if fixture.Headless() {
			app.HotKey("mod+alt+shift+k")
			return
		}
		// Only the operating system presses such a key on a target; the command palette runs the same action.
		app.Key("mod+k")
		app.WaitFor("id:command-center-palette", 3*time.Second)
		app.Type("id:command-center-palette >> role:textbox", "Quick task")
		app.Press("id:command-center-palette >> role:option >> text:Quick task")
	}
	if panelShows(panel) {
		t.Fatal("the panel shows before anyone asked for it")
	}

	app.Press("id:nav-settings")
	app.Press("id:settings-nav-shortcuts")
	app.WaitFor("id:shortcut-scope-system >> id:shortcut-key-task.quick", 3*time.Second)
	app.Press("id:shortcut-record-task.quick")
	app.Key("f5")
	app.WaitFor("id:shortcut-key-task.quick >> text:Press keys…", 3*time.Second)
	app.Key("mod+alt+shift+k")
	app.WaitForGone("id:shortcut-key-task.quick >> text:Press keys…", 3*time.Second)
	// The refusal's toast covers the row. It does not time out while the window is in the background, as on a Mac nobody uses, so it is closed.
	app.Press("role:alert >> role:button")
	fixture.ExpireToasts(app)
	app.WaitForGone("text:/^F5 needs/", 3*time.Second)
	app.Screenshot("quick-task/after-settings")

	press()
	if !panelShows(panel) {
		t.Fatal("the key did not show the panel")
	}
	press()
	if panelShows(panel) {
		t.Fatal("the key did not hide the panel again")
	}
	press()
	panel.WaitFor("id:quick-task >> id:home-dispatch-input", 3*time.Second)
	if got := panel.Find("id:home-dispatch-input").Text; got != "hello from" {
		t.Fatalf("the panel's draft = %q, want Home's", got)
	}
	panel.Screenshot("quick-task/after-panel")
	panel.Type("id:home-dispatch", " anywhere")
	panel.Press("id:home-dispatch >> role:button >> text:Dispatch")
	if panelShows(panel) {
		t.Fatal("the panel still shows after sending")
	}
	var started []protocol.Workspace
	if !fixture.Poll(20*time.Second, func() bool {
		started, _ = cl.ListWorkspaces(ctx, false)
		return len(started) == 1
	}) {
		t.Fatalf("workspaces after sending = %+v, want one", started)
	}
	app.WaitFor("id:settings-shortcuts", 3*time.Second)
	if panelShows(panel) {
		t.Fatal("the panel came back although the task started")
	}

	// With "Press Enter to send" off, only the key of the dispatch bar sends, which has to do in the panel what its button does.
	app.Press("id:settings-nav-general")
	app.WaitFor("id:settings-item-general.enter-to-send", 3*time.Second)
	app.Press("id:settings-item-general.enter-to-send >> role:switch")
	app.WaitFor("id:settings-item-general.enter-to-send >> text:/starts a new line/", 3*time.Second)
	press()
	panel.WaitFor("id:quick-task >> id:home-dispatch-input", 3*time.Second)
	panel.Type("id:home-dispatch", "hello by key")
	panel.Key("mod+enter")
	if panelShows(panel) {
		t.Fatal("the panel still shows after sending by key")
	}
	if !fixture.Poll(20*time.Second, func() bool {
		started, _ = cl.ListWorkspaces(ctx, false)
		return len(started) == 2
	}) {
		t.Fatalf("workspaces after sending by key = %+v, want two", started)
	}
	app.WaitFor("id:settings-item-general.enter-to-send", 3*time.Second)

	// The composer in the panel and the one on Home follow the app's language after they were built.
	app.Press("id:settings-language-select")
	app.Press("id:settings-language-select-3")
	press()
	panel.WaitFor("id:home-dispatch >> role:button >> text:ディスパッチ", 3*time.Second)
	press()
	app.Press("id:settings-language-select")
	app.Press("id:settings-language-select-1")
	press()
	panel.WaitFor("id:home-dispatch >> role:button >> text:Dispatch", 3*time.Second)
}
