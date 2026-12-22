package state

import (
	"slices"

	"github.com/nsgo-dev/nsgo/core"
)

// The compact (phone) layout: a bottom tab bar over the root pages Control room, Home, Spaces and Bots, and Settings opened from their header; Settings, a workspace and an open bot cover the bar, and back only navigates, never stopping an agent.

// MobileTab is a root page of the compact layout.
type MobileTab string

const (
	// MobileTabControl is the Central Control Room (NavStudio), where a phone lands and back ends. MoreDetailOpen shows the company's orders page over it.
	MobileTabControl MobileTab = "control"
	MobileTabHome    MobileTab = "home"
	// MobileTabSpaces is the workspace list: the sidebar, which the compact layout shows while SidebarOpen.
	MobileTabSpaces MobileTab = "spaces"
	// MobileTabBots is the bots and bot groups (NavBotHub), with an open bot or group in its place.
	MobileTabBots MobileTab = "bots"
	// MobileTabSettings lists Usage, Projects, Fleet, Automations and Settings' sections (MoreOpen), and holds the one that opens.
	MobileTabSettings MobileTab = "settings"
)

// MoreDestinations are the screens the Settings tab opens in place of its list.
var MoreDestinations = []NavSection{NavFleet, NavAutomations, NavProjects, NavSettings}

// mobileOrigin is the root page a workspace was opened from, which back returns to.
type mobileOrigin struct {
	tab    MobileTab
	nav    NavSection
	orders bool   // the control room's orders page was open
	staff  string // the employee whose page was open there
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

// MobileBarHidden reports whether a page that fills the compact layout, Settings, a workspace, an employee, or an open bot or bot group, hides the tab bar (tracked). Those pages are left with back.
func (sh *ShellUIState) MobileBarHidden() bool {
	tab := sh.MobileTab()
	if sh.MobileWorkspaceShown() || tab == MobileTabSettings || tab == MobileTabControl && sh.StaffID.Get() != "" && !sh.MoreDetailOpen.Get() {
		return true
	}
	app := sh.app
	return app.ActiveNav.Get().Canonical() == NavBotHub && !app.SidebarOpen.Get() && !sh.MoreOpen.Get() && app.Bots.DetailOpen()
}

// MobileTab is the tab the compact layout's bar selects (tracked): Spaces while the workspace list shows, Settings while its list or a page it opened does, Bots while the bots do, the control room while it or its orders do, else Home.
func (sh *ShellUIState) MobileTab() MobileTab {
	switch {
	case sh.app.SidebarOpen.Get():
		return MobileTabSpaces
	case sh.MoreOpen.Get() || isMoreDestination(sh.app.ActiveNav.Get()):
		return MobileTabSettings
	case sh.app.ActiveNav.Get().Canonical() == NavBotHub:
		return MobileTabBots
	case sh.app.ActiveNav.Get() == NavStudio:
		return MobileTabControl
	}
	return MobileTabHome
}

// SelectMobileTab shows tab's root page: the workspace list, the bots as they were left, the Settings list, the control room, or Home for any other tab.
func (sh *ShellUIState) SelectMobileTab(tab MobileTab) {
	app := sh.app
	if tab == MobileTabSettings {
		if from := core.Untracked(app.Scope, sh.MobileTab); from != MobileTabSettings {
			sh.moreFrom = from
		}
	}
	app.SidebarOpen.Set(tab == MobileTabSpaces)
	sh.MoreOpen.Set(tab == MobileTabSettings)
	switch tab {
	case MobileTabSpaces, MobileTabSettings:
	case MobileTabBots:
		app.ActiveNav.Set(NavBotHub)
	case MobileTabControl:
		sh.MoreDetailOpen.Set(false)
		sh.StaffID.Set("")
		app.ActiveNav.Set(NavStudio)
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

// OpenStudioOrders opens the company: its office on a wide window, its orders page over the control room in the compact layout.
func (sh *ShellUIState) OpenStudioOrders() {
	if sh.app.CompactLayout.GetUntracked() {
		sh.app.SidebarOpen.Set(false)
		sh.MoreOpen.Set(false)
		sh.MoreDetailOpen.Set(true)
	}
	sh.app.ActiveNav.Set(NavStudio)
}

// MobileBackTakes reports whether back has somewhere to go in the compact layout: out of a workspace, from the control room's orders or an employee's page to the room, from any other tab to the control room, from Settings to the tab it was opened from, or from a page Settings opened to its list. In the control room it leaves back to the system.
func (sh *ShellUIState) MobileBackTakes() bool {
	return core.Untracked(sh.app.Scope, func() bool {
		return sh.MobileWorkspaceShown() || sh.MobileTab() != MobileTabControl || sh.MoreDetailOpen.Get() || sh.StaffID.Get() != ""
	})
}

// MobileBack goes up one level in the compact layout and reports whether it went anywhere: a workspace returns to the page it was opened from, the orders page, an employee's page and every other tab to the control room, Settings to the tab it was opened from, an open bot or group to the bots, a project's details to the projects, and a page Settings opened to its list. It only navigates; no agent stops.
func (sh *ShellUIState) MobileBack() bool {
	return core.Untracked(sh.app.Scope, func() bool {
		if sh.MobileWorkspaceShown() {
			from, moreFrom := sh.mobileFrom, sh.moreFrom
			if from.orders {
				sh.StaffID.Set(from.staff)
				sh.OpenStudioOrders()
			} else if from.tab == MobileTabSettings && isMoreDestination(from.nav) {
				sh.OpenMoreDestination(from.nav)
			} else {
				sh.SelectMobileTab(from.tab)
				sh.StaffID.Set(from.staff)
				// The list opens again as it was, not from the workspace.
				sh.moreFrom = moreFrom
			}
			return true
		}
		switch {
		case sh.MoreOpen.Get():
			sh.SelectMobileTab(sh.moreFrom)
		case sh.app.SidebarOpen.Get():
			sh.SelectMobileTab(MobileTabControl)
		case sh.app.ActiveNav.Get().Canonical() == NavSettings:
			// A Settings page opens from the tab's own list, which back returns to.
			sh.SelectMobileTab(MobileTabSettings)
		case isMoreDestination(sh.app.ActiveNav.Get()) && sh.MoreDetailOpen.Get():
			sh.MoreDetailOpen.Set(false)
		case sh.app.ActiveNav.Get().Canonical() == NavBotHub && sh.app.Bots.DetailOpen():
			sh.app.Bots.SelectedBotID.Set("")
			sh.app.Bots.SelectedGroupID.Set("")
		case sh.app.ActiveNav.Get().Canonical() == NavBotHub:
			sh.SelectMobileTab(MobileTabControl)
		case isMoreDestination(sh.app.ActiveNav.Get()):
			sh.SelectMobileTab(MobileTabSettings)
		case sh.app.ActiveNav.Get() != NavStudio:
			sh.SelectMobileTab(MobileTabControl)
		case sh.MoreDetailOpen.Get():
			sh.MoreDetailOpen.Set(false)
		case sh.StaffID.Get() != "":
			sh.StaffID.Set("")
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
		tab := sh.MobileTab()
		sh.mobileFrom = mobileOrigin{tab: tab, nav: app.ActiveNav.Get(), orders: tab == MobileTabControl && sh.MoreDetailOpen.Get(), staff: sh.StaffID.Get()}
	})
}
