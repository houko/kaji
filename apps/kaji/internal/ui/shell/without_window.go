package shell

import (
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
)

// trayGrace is how long a hidden window waits for a tray icon before it comes back: a desktop that is starting, or whose panel restarts, takes the icon a little later.
const trayGrace = 10 * time.Second

// keepWithoutWindow keeps Kaji running when the user closes its main window, as long as there is a way back to it: the Dock on macOS, elsewhere the tray icon while the desktop shows one. The window only hides, since the notifications, the quick task panel, the pet and the agents' browser live in it, and quitting still asks as before. Without a way back closing it ends the app. A start at login opens no window when the user chose so.
func keepWithoutWindow(cx *core.Scope, app *state.AppState, window *desktop.Window, tray *desktop.Tray) {
	if window == nil {
		return
	}
	// Tracked: a desktop may tell late that it shows no tray icons, or stop showing them.
	reachable := func() bool { return cx.Env().OS() == core.OSMacOS || tray.Visible() }
	window.OnClosing(cx, func(c *desktop.WindowClosing) {
		if reachable() {
			c.Cancel()
			window.Hide()
		}
	})
	if desktop.LaunchedAtLogin(cx) && app.StartHidden.GetUntracked() && reachable() {
		window.Hide()
	}
	cx.Effect(func() {
		if !window.Visible() && !reachable() {
			cx.AfterFunc(trayGrace, window.Focus)
		}
	})
}

// bringBack shows the main window again after closing it hid it.
func bringBack(window *desktop.Window) {
	if window != nil && !window.Visible() {
		window.Focus()
	}
}
