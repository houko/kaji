package shell

import (
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/yldm-ai/kaji/apps/kaji/internal/changelog"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// installNewWindow lets the app open more windows, each with its own navigation and workspace selection over the same host (Paseo desktop window-manager.ts: New Window and open-in-new-window).
func installNewWindow(cx *core.Scope, app *state.AppState) {
	if !desktop.IsAvailable(cx) {
		return
	}
	app.Shell.OpenWindowWithWS = func(wsID string) {
		hostURL, laterHost := activeHostURL(app)
		opts := state.BootOptions{DaemonURL: hostURL, SkipFirstRun: true, Tailnet: app.Tailnet, Cloudflare: app.Cloudflare.Shared()}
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
		desktop.OpenWindow(cx, desktop.WindowOptions{Title: title, Key: key, Width: frame.Width, Height: frame.Height, TitleBar: desktop.TitleBarHidden}, func(wcx *core.Scope) core.Node {
			win := state.NewAppState(wcx, opts)
			if laterHost != nil {
				// A Tailscale host needs the embedded node and its Noise key, and an AnyTLS host its password, which a plain URL does not carry: connect the new window the way the host list does.
				h := *laterHost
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

// activeHostURL returns the URL a new window connects to: the active host's, or the local daemon's for a host reached over Tailscale or AnyTLS, which it returns to connect afterwards.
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
	if current.Transport == protocol.SessionTransportTailscale || current.Transport == state.HostTransportAnyTLS {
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
		if done {
			return
		}
		list := app.Workspaces.Get()
		for _, w := range list {
			if w.ID == wsID {
				done = true
				cx.Untrack(func() { app.SelectWorkspace(wsID) })
				return
			}
		}
	})
}

// Keep the last regular frame for Restore. The launch options own the initial zoom even when the previous session ended in a smaller window.
func rememberWindowFrame(cx *core.Scope, app *state.AppState) {
	if !desktop.IsAvailable(cx) {
		return
	}

	var (
		mu      sync.Mutex
		timer   *time.Timer
		pending state.WindowState
		seq     uint64
	)
	cx.Effect(func() {
		f := desktop.Frame(cx)
		if desktop.Maximized(cx) || desktop.FullScreen(cx) || f.Width <= 0 || f.Height <= 0 {
			return
		}
		next := state.WindowState{X: float64(f.X), Y: float64(f.Y), Width: float64(f.Width), Height: float64(f.Height), Saved: true}
		mu.Lock()
		pending = next
		seq++
		// A drag reports a frame per step; store the one it ends on, reusing one timer across resize steps.
		if timer == nil {
			timer = time.AfterFunc(400*time.Millisecond, func() {
				mu.Lock()
				ws := pending
				mine := seq
				mu.Unlock()
				app.Scope.Post(func() {
					mu.Lock()
					current := seq
					mu.Unlock()
					if mine == current {
						_ = app.Shell.WindowState.Set(ws)
					}
				})
			})
		} else {
			timer.Reset(400 * time.Millisecond)
		}
		mu.Unlock()
	})
	cx.Cleanup(func() {
		mu.Lock()
		seq++
		if timer != nil {
			timer.Stop()
		}
		mu.Unlock()
	})
}

// showFirstRunSheets opens onboarding on a fresh client as soon as the host connects, the company setup alone for a client that finished onboarding before or switches to another host when that host has no company yet, and the what's-new sheet after an update or a change of the default keys once the tools are open and no wizard covers them (Paseo onboarding and changelog hosts). A client that may set up the company waits for the host's profile, so the wizard knows whether to include that step. A phone never shows the wizard.
func showFirstRunSheets(cx *core.Scope, app *state.AppState, tools func() bool) {
	if app.SkipFirstRun() {
		return
	}
	sh, company := app.Shell, app.StudioCompany
	// asked is the host the setup prompt was last decided for, first that none was yet. Only the first host of a session may open the full first-run wizard; a host switched to later offers its company setup alone.
	asked, first, news := "", true, false
	cx.Effect(func() {
		if app.ConnStatus.Get() != "connected" {
			return
		}
		if host := app.ActiveHostID.Get(); first || host != asked {
			if company.CanEdit() && !company.Settled.Get() {
				return
			}
			asked = host
			cx.Untrack(func() {
				switch {
				case cx.Env().Idiom() == core.IdiomPhone:
					// A phone joins a computer that is set up already. It starts in the system's language on the control room, and the wizard stays on the computer. The company can still be set up from Settings.
					if first && !sh.OnboardingCompleted.Get() {
						sh.CompleteOnboarding(changelog.Latest())
					}
				case first && !sh.OnboardingCompleted.Get():
					sh.StartOnboarding(state.OnboardingFirstRunSteps(company.SetupDue()))
					access := app.ServerInfo.Get().Access
					if access.Allows(protocol.PermWorkspaceManage) && access.Allows(protocol.PermWorkspaceRead) {
						sh.RefreshProjectSuggestions()
					}
				case company.SetupDue() && !sh.OnboardingOpen.Get():
					sh.StartOnboarding([]int{state.OnboardingCompany})
				}
				first = false
			})
		}
		if news || sh.OnboardingOpen.Get() || !tools() {
			return
		}
		news = true
		cx.Untrack(func() {
			sh.OpenWhatsNew(changelog.NewerThan(changelog.Latest(), sh.LastSeenRelease.Get()), keyboardDevice(cx))
		})
	})
}

// keyboardDevice reports whether cx shows on a desktop or a Mac, where the keyboard shortcuts are at hand. NSGo does not report whether a phone or a tablet has a hardware keyboard attached, so both count as having none: https://github.com/nsgo-dev/nsgo/issues/3241
func keyboardDevice(cx *core.Scope) bool {
	switch cx.Env().Idiom() {
	case core.IdiomDesktop, core.IdiomMac:
		return true
	}
	return false
}
