package mobile

import (
	"github.com/nsgo-dev/nsgo/base/dragdrop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/changelog"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/approot"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/modals"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shortcuts"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
)

// RootWithOptions builds the root of the phone's app, for its executable and for UI tests.
func RootWithOptions(cx *core.Scope, opts state.BootOptions) core.Node {
	ui.SetAdapt(cx, ui.Adapt{Touch: ui.TouchAuto, Compact: ui.CompactAuto})
	return Root{App: state.NewAppState(cx, opts)}
}

// Root is the phone's app, also on a tablet: its shell over the active host, the pairing page without one, and what opens over any page.
type Root struct {
	App *state.AppState
}

func (r Root) Render(cx *core.Scope) core.Node {
	app, colors := r.App, ui.ColorsOf(cx)
	app.CompactLayout.Set(true)
	// These two are panels on the desktop. Here SidebarOpen is the Spaces tab, and the explorer is a page.
	app.SidebarOpen.Set(false)
	app.ExplorerOpen.Set(false)
	app.DiffUnified.Set(true)
	// The page the last launch ended on is not where the next one starts: what waits for the user is.
	app.Shell.SelectMobileTab(state.MobileTabControl)
	motion.Flat.Provide(cx, func() bool { return true })
	approot.FollowPreferences(cx, app, theme.PhoneTheme)

	welcome(cx, app)
	// Every page the app opens is pushed over the one that shows, so there is nothing to bring to the front.
	approot.OpenNotifications(cx, app, true, func() {})
	approot.WatchLinks(cx, app)
	approot.OpenLinks(cx, app)

	run := func(id string) bool { return approot.RunAction(cx, app, id) }
	// A tablet keeps the dialogs, for which it has the room.
	var sheets *modals.Sheets
	if core.Untracked(cx, cx.Env().Idiom) != core.IdiomTablet {
		sheets = modals.PhoneSheets()
		workspace.UseSheets(cx)
	}
	return core.View{
		TestID: "kaji-root",
		Style:  core.Style{FlexGrow: 1, Direction: core.Row, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		// Input anywhere is user activity for notification routing at once (see state.RecordUserActivity).
		OnMouseMove:    func(core.MouseEvent) { app.RecordUserActivity() },
		OnTouchCapture: func(core.TouchEvent) { app.RecordUserActivity() },
		// The app draws under the status bar and the home indicator: its pages keep clear of them and of the keyboard.
		StyleFunc: theme.Filled(colors.Background),
		Children: []core.Node{dragdrop.Area{Children: []core.Node{
			core.View{TestID: "destination-host", Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), MinHeight: core.Pt(0)}, Children: []core.Node{
				core.Show{When: func() bool { return app.ActiveHostID.Get() == "" }, Then: func(cx *core.Scope) core.Node { return screens.PhoneNoHost(cx, app) }, Else: func(cx *core.Scope) core.Node {
					return Shell(cx, app)
				}},
			}},
			modals.Root{App: app, RunAction: run, OpenDesk: func(nav state.NavSection) { openDesk(app, nav) }, Sheets: sheets},
			// Remote desktop covers the app while it shows the active host's screen, and so does the Cloudflare console, with or without a host.
			screens.RemoteDesktopView(cx, app),
			screens.CloudflareView(cx, app),
			shortcuts.Bindings(app, run),
			// Toasts stay above the tab bar. The system's back closes one before it leaves the page: https://github.com/nsgo-dev/nsgo/issues/5393
			ui.Toasts{Toaster: app.Toasts, Placement: ui.ToastBottomEnd, Inset: 64, Polite: true},
		}}},
	}
}

// welcome has a phone join a computer that is set up already: it starts in the system's language in the control room, and the wizard stays on the computer, whose company can still be set up from Settings. A phone that was updated shows what is new once it is connected.
func welcome(cx *core.Scope, app *state.AppState) {
	if app.SkipFirstRun() {
		return
	}
	done := false
	cx.Effect(func() {
		if done || app.ConnStatus.Get() != "connected" {
			return
		}
		done = true
		cx.Untrack(func() {
			sh := app.Shell
			if !sh.OnboardingCompleted.Get() {
				sh.CompleteOnboarding(changelog.Latest())
			}
			// NSGo does not say whether a phone or a tablet has a keyboard attached, so the change of the default keys is not shown: https://github.com/nsgo-dev/nsgo/issues/3241
			sh.OpenWhatsNew(changelog.NewerThan(changelog.Latest(), sh.LastSeenRelease.Get()), false)
		})
	})
}

// openDesk shows the page that stands for the desktop's nav.
func openDesk(app *state.AppState, nav state.NavSection) {
	switch nav {
	case state.NavWorkspace:
		app.ActiveNav.Set(state.NavWorkspace)
	default:
		app.Shell.SelectMobileTab(state.MobileTabControl)
	}
}
