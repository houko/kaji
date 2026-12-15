package state

import (
	"slices"

	"github.com/nsgo-dev/nsgo/core"
)

// The compact (phone) layout: a bottom tab bar over the root pages Home, Spaces, Bots and Settings; a workspace covers the bar, and back only navigates, never stopping an agent.

// MobileTab is a root page of the compact layout's tab bar.
type MobileTab string

const (
	MobileTabHome MobileTab = "home"
	// MobileTabSpaces is the workspace list: the sidebar, which the compact layout shows while SidebarOpen.
	MobileTabSpaces MobileTab = "spaces"
	// MobileTabBots is the bots and bot groups (NavBotHub), with an open bot or group in its place.
	MobileTabBots MobileTab = "bots"
	// MobileTabSettings lists Usage, Projects, Fleet, Automations and Settings' sections (MoreOpen), and holds the one that opens.
	MobileTabSettings MobileTab = "settings"
)

// MoreDestinations are the screens the Settings tab opens in place of its list.
var MoreDestinations = []NavSection{NavStudio, NavFleet, NavAutomations, NavProjects, NavSettings}

// mobileOrigin is the root page a workspace was opened from, which back returns to.
type mobileOrigin struct {
	tab MobileTab
	nav NavSection
}

// isMoreDestination reports whether nav is one of the screens More opens.
func isMoreDestination(nav NavSection) bool {
	return slices.Contains(MoreDestinations, nav.Canonical())
}

// MobileWorkspaceShown reports whether a workspace fills the compact layout, which hides the tab bar (tracked).
func (sh *ShellUIState) MobileWorkspaceShown() bool {
	app := sh.app
	return app.ActiveNav.Get() == NavWorkspace && app.SelectedWorkspaceID.Get() != "" && !app.SidebarOpen.Get() && !sh.MoreOpen.Get()
}

// MobileBarHidden reports whether a page that fills the compact layout, a workspace or an open bot or bot group, hides the tab bar (tracked). Those pages are left with back.
func (sh *ShellUIState) MobileBarHidden() bool {
	if sh.MobileWorkspaceShown() {
		return true
	}
	app := sh.app
	return app.ActiveNav.Get().Canonical() == NavBotHub && !app.SidebarOpen.Get() && !sh.MoreOpen.Get() && app.Bots.DetailOpen()
}

// MobileTab is the tab the compact layout's bar selects (tracked): Spaces while the workspace list shows, Settings while its list or a page it opened does, Bots while the bots do, else Home.
func (sh *ShellUIState) MobileTab() MobileTab {
	switch {
	case sh.app.SidebarOpen.Get():
		return MobileTabSpaces
	case sh.MoreOpen.Get() || isMoreDestination(sh.app.ActiveNav.Get()):
		return MobileTabSettings
	case sh.app.ActiveNav.Get().Canonical() == NavBotHub:
		return MobileTabBots
	}
	return MobileTabHome
}

// SelectMobileTab shows tab's root page: the workspace list, the bots as they were left, the Settings list, or Home for any other tab.
func (sh *ShellUIState) SelectMobileTab(tab MobileTab) {
	app := sh.app
	app.SidebarOpen.Set(tab == MobileTabSpaces)
	sh.MoreOpen.Set(tab == MobileTabSettings)
	switch tab {
	case MobileTabSpaces, MobileTabSettings:
	case MobileTabBots:
		app.ActiveNav.Set(NavBotHub)
	default:
		app.Home.Show(false)
	}
}

// OpenMoreDestination opens one of More's screens in place of its list.
func (sh *ShellUIState) OpenMoreDestination(nav NavSection) {
	sh.MoreOpen.Set(false)
	sh.MoreDetailOpen.Set(false)
	sh.app.ActiveNav.Set(nav)
}

// MobileBackTakes reports whether back has somewhere to go in the compact layout: out of a workspace, from Spaces, Bots or Settings to Home, or from a page the Settings tab opened to its list. On Home it leaves back to the system.
func (sh *ShellUIState) MobileBackTakes() bool {
	return core.Untracked(sh.app.Scope, func() bool {
		return sh.MobileWorkspaceShown() || sh.MobileTab() != MobileTabHome
	})
}

// MobileBack goes up one level in the compact layout and reports whether it went anywhere: a workspace returns to the page it was opened from, Spaces, Bots and Settings to Home, an open bot or group to the bots, a project's details to the projects, and a page the Settings tab opened to its list. It only navigates; no agent stops.
func (sh *ShellUIState) MobileBack() bool {
	return core.Untracked(sh.app.Scope, func() bool {
		if sh.MobileWorkspaceShown() {
			from := sh.mobileFrom
			if from.tab == MobileTabSettings && isMoreDestination(from.nav) {
				sh.OpenMoreDestination(from.nav)
			} else {
				sh.SelectMobileTab(from.tab)
			}
			return true
		}
		switch {
		case sh.app.SidebarOpen.Get() || sh.MoreOpen.Get():
			sh.SelectMobileTab(MobileTabHome)
		case sh.app.ActiveNav.Get().Canonical() == NavSettings:
			// A Settings page opens from the tab's own list, which back returns to.
			sh.SelectMobileTab(MobileTabSettings)
		case isMoreDestination(sh.app.ActiveNav.Get()) && sh.MoreDetailOpen.Get():
			sh.MoreDetailOpen.Set(false)
		case sh.app.ActiveNav.Get().Canonical() == NavBotHub && sh.app.Bots.DetailOpen():
			sh.app.Bots.SelectedBotID.Set("")
			sh.app.Bots.SelectedGroupID.Set("")
		case sh.app.ActiveNav.Get().Canonical() == NavBotHub:
			sh.SelectMobileTab(MobileTabHome)
		case isMoreDestination(sh.app.ActiveNav.Get()):
			sh.SelectMobileTab(MobileTabSettings)
		default:
			return false
		}
		return true
	})
}

// watchMobileOrigin keeps the root page the compact layout shows, so back from a workspace returns there. A workspace or destination that opens over the Spaces or Settings list, as a task dispatched from ＋, a notification or a link does, closes the list; back from a workspace opens it again.
func (sh *ShellUIState) watchMobileOrigin(cx *core.Scope) {
	app := sh.app
	cx.Effect(func() {
		nav := app.ActiveNav.Get()
		if nav == NavHome || nav == NavWorkspace && app.SelectedWorkspaceID.Get() == "" {
			return
		}
		cx.Untrack(func() {
			sh.MoreOpen.Set(false)
			// On a wide window SidebarOpen is the sidebar beside the page, which stays.
			if app.CompactLayout.Get() {
				app.SidebarOpen.Set(false)
			}
		})
	})
	cx.Effect(func() {
		if sh.MobileWorkspaceShown() {
			return
		}
		sh.mobileFrom = mobileOrigin{tab: sh.MobileTab(), nav: app.ActiveNav.Get()}
	})
}
