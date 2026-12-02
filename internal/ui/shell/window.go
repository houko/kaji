package shell

import (
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/yldm/kaji/internal/changelog"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/locales"
)

// installNewWindow lets the app open more windows, each with its own navigation and workspace selection over the same host (Paseo desktop window-manager.ts: New Window and open-in-new-window).
func installNewWindow(cx *core.Scope, app *state.AppState) {
	if !desktop.IsAvailable(cx) {
		return
	}
	app.Shell.OpenWindowWithWS = func(wsID string) {
		hostURL, relayHost := activeHostURL(app)
		opts := state.BootOptions{DaemonURL: hostURL, SkipFirstRun: true}
		title := locales.AppName(cx)
		key := ""
		if wsID != "" {
			for _, w := range app.Workspaces.GetUntracked() {
				if w.ID == wsID {
					title = w.Title + " — " + title
				}
			}
			key = "workspace:" + wsID
		}
		frame := desktop.Frame(cx)
		desktop.OpenWindow(cx, desktop.WindowOptions{Title: title, Key: key, Width: frame.Width, Height: frame.Height}, func(wcx *core.Scope) core.Node {
			win := state.NewAppState(wcx, opts)
			if relayHost != nil {
				// A relay host needs its Noise keys, which a plain URL does not carry: connect the new window the way the host list does.
				h := *relayHost
				go func() {
					if win.WaitClient(10*time.Second) != nil {
						win.Scope.Post(func() { win.ConnectHost(h) })
					}
				}()
			}
			return Root{App: win, Secondary: true, InitialWorkspaceID: wsID}
		})
	}
}

// activeHostURL returns the URL a new window connects to: the active host's, or the local daemon's for a host reached over the relay, which it returns to connect afterwards.
func activeHostURL(app *state.AppState) (string, *state.HostEntry) {
	active := app.ActiveHostID.GetUntracked()
	local := ""
	var current *state.HostEntry
	for _, h := range app.Hosts.GetUntracked() {
		if h.IsLocal {
			local = h.URL
		}
		if h.ID == active {
			cp := h
			current = &cp
		}
	}
	if current == nil || current.IsLocal {
		return local, nil
	}
	if current.PubKey != "" && current.RelayURL != "" {
		return local, current
	}
	return current.URL, nil
}

// selectInitialWorkspace opens wsID in a new window once the host listed it.
func selectInitialWorkspace(cx *core.Scope, app *state.AppState, wsID string) {
	if wsID == "" {
		return
	}
	done := false
	cx.Effect(func() {
		list := app.Workspaces.Get()
		if done {
			return
		}
		for _, w := range list {
			if w.ID == wsID {
				done = true
				cx.Untrack(func() { app.SelectWorkspace(wsID) })
				return
			}
		}
	})
}

// restoreWindowState puts the main window back where it was at the last quit, clamped to the displays connected now, and keeps the frame up to date (Paseo desktop settings/window-state.ts). nsgo.Run cannot read the app's storage before it opens the window, so the window opens at its default frame and moves once the scope can read the saved one. See https://github.com/nsgo-dev/nsgo/issues/2981.
func restoreWindowState(cx *core.Scope, app *state.AppState) {
	if !desktop.IsAvailable(cx) {
		return
	}
	saved := core.Untracked(cx, app.Shell.WindowState.Get)
	if saved.Saved && saved.Width > 0 && saved.Height > 0 {
		f := desktop.WindowFrame{Width: core.Points(saved.Width), Height: core.Points(saved.Height)}
		if onSomeDisplay(desktop.Monitors(cx), saved) {
			f.X, f.Y, f.Move = core.Points(saved.X), core.Points(saved.Y), true
		}
		desktop.SetWindowFrame(cx, f)
		desktop.SetMaximized(cx, saved.Maximized)
	}

	var timer *time.Timer
	cx.Effect(func() {
		f := desktop.Frame(cx)
		maximized := desktop.Maximized(cx)
		if f.Width <= 0 || f.Height <= 0 {
			return
		}
		next := state.WindowState{X: float64(f.X), Y: float64(f.Y), Width: float64(f.Width), Height: float64(f.Height), Maximized: maximized, Saved: true}
		if timer != nil {
			timer.Stop()
		}
		// A drag reports a frame per step; store the one it ends on.
		timer = time.AfterFunc(400*time.Millisecond, func() {
			app.Scope.Post(func() { _ = app.Shell.WindowState.Set(next) })
		})
	})
	cx.Cleanup(func() {
		if timer != nil {
			timer.Stop()
		}
	})
}

// onSomeDisplay reports whether at least a 64-point corner of the saved frame lands on a connected display.
func onSomeDisplay(displays []core.DisplayInfo, s state.WindowState) bool {
	const grip = 64
	for _, d := range displays {
		b := d.VisibleFrame
		if b.Size.Width <= 0 {
			b = d.Frame
		}
		left, top := float64(b.Origin.X), float64(b.Origin.Y)
		right, bottom := left+float64(b.Size.Width), top+float64(b.Size.Height)
		if s.X+grip <= right && s.X+s.Width-grip >= left && s.Y >= top-grip && s.Y+grip <= bottom {
			return true
		}
	}
	return false
}

// showFirstRunSheets opens onboarding on a fresh client and the what's-new sheet after an update, once the host connected (Paseo onboarding and changelog hosts).
func showFirstRunSheets(cx *core.Scope, app *state.AppState) {
	shown := false
	cx.Effect(func() {
		connected := app.ConnStatus.Get() == "connected"
		if shown || !connected {
			return
		}
		shown = true
		cx.Untrack(func() {
			sh := app.Shell
			if app.SkipFirstRun() {
				return
			}
			latest := changelog.Latest()
			if !sh.OnboardingCompleted.Get() {
				sh.OnboardingOpen.Set(true)
				sh.RefreshProjectSuggestions()
				return
			}
			if changelog.NewerThan(latest, sh.LastSeenRelease.Get()) {
				sh.ChangelogOpen.Set(true)
			}
		})
	})
}
