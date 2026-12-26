package state

import (
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
)

// The compact (phone) layout: four root tabs, Control, Spaces, Hosts and Team, and a stack of pages pushed over them. The pages follow the signals the rest of the app navigates with (ActiveNav, SelectedWorkspaceID, ActivePane and the ones below), so a notification, a link or a shortcut opens its page without knowing about the stack. Back only navigates; no session stops.

// MobileTab is a root page of the compact layout.
type MobileTab string

const (
	// MobileTabControl is the list of everything that works for the user, where a phone lands and back ends.
	MobileTabControl MobileTab = "control"
	// MobileTabSpaces is the workspace list: the sidebar, which the compact layout shows while SidebarOpen.
	MobileTabSpaces MobileTab = "spaces"
	// MobileTabHosts is every computer with its live load.
	MobileTabHosts MobileTab = "hosts"
	// MobileTabTeam is the staff, the bots and the bot groups.
	MobileTabTeam MobileTab = "team"
)

// PhonePage is a page pushed over the root tabs.
type PhonePage string

const (
	// PhoneThread is the conversation of the selected workspace. It has no ID: the page stays while another workspace is selected.
	PhoneThread PhonePage = "thread"
	// PhonePane is one of the workspace's tools; ID is its PaneKind.
	PhonePane PhonePage = "pane"
	// PhoneContact is who does the work: ID is an employee's, or a workspace's under WorkspaceContact.
	PhoneContact PhonePage = "contact"
	// PhoneOrders lists the company's missions, and PhoneOrder is the one with ID.
	PhoneOrders PhonePage = "orders"
	PhoneOrder  PhonePage = "order"
	// PhoneBot and PhoneGroup are a bot and a bot group.
	PhoneBot   PhonePage = "bot"
	PhoneGroup PhonePage = "group"
	// PhoneSettings is the settings list, PhoneSettingsPage the section of SettingsSections with ID, and PhoneSection the screen of the NavSection ID: projects, automations or the fleet.
	PhoneSettings     PhonePage = "settings"
	PhoneSettingsPage PhonePage = "settings-page"
	PhoneSection      PhonePage = "section"
	PhoneUsage        PhonePage = "usage"
	// PhoneHost is the load of the state.Node with ID, and PhoneNotifications what tells the user that a session waits. OpenPhoneDetail pushes both.
	PhoneHost          PhonePage = "host"
	PhoneNotifications PhonePage = "notifications"
	// These are pages with an ID of their own making, pushed by OpenPhoneDetail over the page that opens them.
	PhoneThreadDetail   PhonePage = "thread-detail"
	PhoneTeamDetail     PhonePage = "team-detail"
	PhoneSettingsDetail PhonePage = "settings-detail"
)

// phonePanes are the tools a phone has a page for: what it takes to see the work and approve it. Whatever opens another one, such as the notification of a terminal, shows the conversation of its workspace.
var phonePanes = []PaneKind{PaneDiff, PaneGit, PaneEditor, PaneBrowser, PaneDeploy, PaneCanvas}

// HasPane reports whether this app has pane k: the desktop has every one, a phone those of phonePanes and the conversation (tracked).
func (s *AppState) HasPane(k PaneKind) bool {
	return !s.CompactLayout.Get() || k == PaneChat || slices.Contains(phonePanes, k)
}

// PhoneRoute is a page of the stack.
type PhoneRoute struct {
	Page PhonePage
	ID   string
	// part is whether the page showed one of its details in its list's place (MoreDetailOpen) when another page covered it.
	part bool
}

// Same reports whether r and o are the same page.
func (r PhoneRoute) Same(o PhoneRoute) bool { return r.Page == o.Page && r.ID == o.ID }

// overlay reports whether r says nothing about where ActiveNav is: it lies over any page.
func (r PhoneRoute) overlay() bool {
	switch r.Page {
	case PhoneSettings, PhoneUsage, PhoneThreadDetail, PhoneTeamDetail, PhoneSettingsDetail, PhoneHost, PhoneNotifications:
		return true
	}
	return false
}

// ofWorkspace reports whether r shows the selected workspace.
func (r PhoneRoute) ofWorkspace() bool {
	return r.Page == PhoneThread || r.Page == PhonePane || r.Page == PhoneThreadDetail
}

// ofHost reports whether r shows something of the active host, which another host does not have.
func (r PhoneRoute) ofHost() bool {
	switch r.Page {
	case PhoneContact, PhoneOrders, PhoneOrder, PhoneBot, PhoneGroup, PhoneTeamDetail:
		return true
	}
	return false
}

// workspaceContactPrefix marks the StaffID of a workspace without an employee of its own.
const workspaceContactPrefix = "workspace:"

// WorkspaceContact is the contact ID of workspace wsID, for OpenContact.
func WorkspaceContact(wsID string) string { return workspaceContactPrefix + wsID }

// ContactWorkspace is the workspace contact ID id stands for, false when it is an employee's.
func ContactWorkspace(id string) (string, bool) { return strings.CutPrefix(id, workspaceContactPrefix) }

// MoreDestinations are the screens the settings list opens.
var MoreDestinations = []NavSection{NavFleet, NavAutomations, NavProjects, NavSettings}

func isMoreDestination(nav NavSection) bool {
	return slices.Contains(MoreDestinations, nav.Canonical())
}

// ComposeTarget is who and what a new conversation starts with; an empty field leaves the choice to the page.
type ComposeTarget struct {
	Staff, Provider, Project string
}

// phonePlace is where the navigation signals say the compact layout is.
type phonePlace struct {
	under               PhoneRoute // the page ActiveNav shows, the zero route for a root tab
	spaces, more, usage bool       // SidebarOpen, MoreOpen and UsageOpen, which lie over it
	detail              PhoneRoute // the detail page over it
	part                bool       // MoreDetailOpen
	// Why a root tab shows: Home or the bots are open, or the workspace that was open is gone.
	home, bots, noWorkspace bool
	compact                 bool
}

func (sh *ShellUIState) place() phonePlace {
	app := sh.app
	p := phonePlace{compact: app.CompactLayout.Get(), spaces: app.SidebarOpen.Get(), more: sh.MoreOpen.Get(), usage: app.UsageOpen.Get(), detail: sh.phoneDetail.Get(), part: sh.MoreDetailOpen.Get()}
	nav, part := app.ActiveNav.Get().Canonical(), p.part
	switch {
	case nav == NavWorkspace && app.SelectedWorkspaceID.Get() == "":
		p.noWorkspace = true
	case nav == NavWorkspace:
		p.under = PhoneRoute{Page: PhoneThread}
		if pane := app.ActivePane.Get(); slices.Contains(phonePanes, pane) {
			p.under = PhoneRoute{Page: PhonePane, ID: string(pane)}
		}
	case nav == NavStudio && part:
		if id := sh.StudioOrder.Get(); id != "" {
			p.under = PhoneRoute{Page: PhoneOrder, ID: id}
		} else {
			p.under = PhoneRoute{Page: PhoneOrders}
		}
	case nav == NavStudio:
		if id := sh.StaffID.Get(); id != "" {
			p.under = PhoneRoute{Page: PhoneContact, ID: id}
		}
	case nav == NavBotHub:
		p.bots = true
		if id := app.Bots.SelectedBotID.Get(); id != "" {
			p.under = PhoneRoute{Page: PhoneBot, ID: id}
		} else if id := app.Bots.SelectedGroupID.Get(); id != "" {
			p.under = PhoneRoute{Page: PhoneGroup, ID: id}
		}
	case nav == NavSettings && part:
		p.under = PhoneRoute{Page: PhoneSettingsPage, ID: app.SettingsSection.Get()}
	case nav == NavSettings:
		p.under = PhoneRoute{Page: PhoneSettings}
	case isMoreDestination(nav):
		p.under = PhoneRoute{Page: PhoneSection, ID: string(nav)}
	default:
		p.home = true
	}
	return p
}

// top is the page p shows, the zero route for a root tab.
func (p phonePlace) top() PhoneRoute {
	switch {
	case p.spaces:
		return PhoneRoute{}
	case p.detail.Page != "":
		return p.detail
	case p.usage:
		return PhoneRoute{Page: PhoneUsage}
	case p.more:
		return PhoneRoute{Page: PhoneSettings}
	}
	return p.under
}

// watchPhone keeps the stack in step with the signals: a page that is in it already shows again without what lies over it, and any other goes on top.
func (sh *ShellUIState) watchPhone(cx *core.Scope) {
	app := sh.app
	var last phonePlace
	cx.Effect(func() {
		p := sh.place()
		cx.Untrack(func() {
			was := last
			last = p
			if !p.compact {
				sh.setRoutes(nil)
				return
			}
			// What opens over the Spaces tab lies over the list as over any page.
			if p.spaces && was.spaces && (p.more && !was.more || p.usage && !was.usage || p.detail.Page != "" && !p.detail.Same(was.detail)) {
				app.SidebarOpen.Set(false)
				return
			}
			moved := !p.under.Same(was.under)
			if moved && p.under.Page != "" {
				// What lay over the page the app has just left goes with it.
				stale := false
				cx.Batch(func() {
					for _, over := range []struct {
						on  bool
						off func()
					}{
						{p.spaces && was.spaces, func() { app.SidebarOpen.Set(false) }},
						{p.more && was.more, func() { sh.MoreOpen.Set(false) }},
						{p.usage && was.usage, func() { app.UsageOpen.Set(false) }},
						{p.detail.Page != "" && p.detail.Same(was.detail), func() { sh.phoneDetail.Set(PhoneRoute{}) }},
					} {
						if over.on {
							stale = true
							over.off()
						}
					}
				})
				if stale {
					// The writes run this again with the place they leave, which still has to count as new.
					last.under = was.under
					return
				}
			}
			routes, top := sh.phoneRoutes.Get(), p.top()
			switch {
			case top.Page == "" && p.noWorkspace && !p.spaces && len(routes) > 0:
				// The workspace is gone, and with it the pages that showed it.
				for len(routes) > 0 && routes[len(routes)-1].ofWorkspace() {
					routes = routes[:len(routes)-1]
				}
				sh.showRoutes(routes)
			case top.Page == "":
				tab := sh.phoneTab.Get()
				switch {
				case p.spaces:
					tab = MobileTabSpaces
				case p.bots:
					tab = MobileTabTeam
				case p.home, p.noWorkspace, tab == MobileTabSpaces:
					tab = MobileTabControl
				}
				sh.phoneTab.Set(tab)
				sh.setRoutes(nil)
			case len(routes) > 0 && routes[len(routes)-1].Same(top):
			default:
				if top.overlay() && moved && p.under.Page != "" {
					routes = visit(routes, p.under)
				}
				if n := len(routes); n > 0 {
					routes = slices.Clone(routes)
					routes[n-1].part = was.under.Page == PhoneSection && routes[n-1].Same(was.under) && was.part
				}
				sh.setRoutes(visit(routes, top))
			}
		})
	})
	first := true
	cx.Effect(func() {
		app.ActiveHostID.Get()
		cx.Untrack(func() {
			if first {
				first = false
				return
			}
			if !app.CompactLayout.Get() {
				return
			}
			routes := sh.phoneRoutes.Get()
			if i := slices.IndexFunc(routes, PhoneRoute.ofHost); i >= 0 {
				sh.showRoutes(routes[:i])
			}
		})
	})
}

// visit is routes with r on top: what lay over it goes when it is there already. A conversation takes the place of the tools it is opened from, and an order that of the order it goes on from.
func visit(routes []PhoneRoute, r PhoneRoute) []PhoneRoute {
	if i := slices.IndexFunc(routes, r.Same); i >= 0 {
		return routes[:i+1]
	}
	for n := len(routes); n > 0 && (r.Page == PhoneThread && routes[n-1].ofWorkspace() || r.Page == PhoneOrder && routes[n-1].Page == PhoneOrder); n = len(routes) {
		routes = routes[:n-1]
	}
	return append(slices.Clone(routes), r)
}

func (sh *ShellUIState) setRoutes(routes []PhoneRoute) { sh.phoneRoutes.Set(routes) }

// showRoutes makes routes the stack and has the signals say so.
func (sh *ShellUIState) showRoutes(routes []PhoneRoute) {
	app := sh.app
	var top, under PhoneRoute
	if n := len(routes); n > 0 {
		top = routes[n-1]
	}
	for i := len(routes) - 1; i >= 0; i-- {
		if !routes[i].overlay() {
			under = routes[i]
			break
		}
	}
	app.Scope.Batch(func() {
		sh.setRoutes(routes)
		app.SidebarOpen.Set(top.Page == "" && sh.phoneTab.GetUntracked() == MobileTabSpaces)
		sh.MoreOpen.Set(top.Page == PhoneSettings)
		app.UsageOpen.Set(top.Page == PhoneUsage)
		sh.phoneDetail.Set(PhoneRoute{})
		if top.overlay() && top.Page != PhoneSettings && top.Page != PhoneUsage {
			sh.phoneDetail.Set(top)
		}
		sh.MoreDetailOpen.Set(under.part)
		app.ActivePane.Set(PaneChat)
		switch under.Page {
		case PhoneThread:
			app.ActiveNav.Set(NavWorkspace)
		case PhonePane:
			app.ActivePane.Set(PaneKind(under.ID))
			app.ActiveNav.Set(NavWorkspace)
		case PhoneContact:
			sh.StaffID.Set(under.ID)
			app.ActiveNav.Set(NavStudio)
		case PhoneOrders, PhoneOrder:
			sh.StudioOrder.Set(under.ID)
			sh.MoreDetailOpen.Set(true)
			app.ActiveNav.Set(NavStudio)
		case PhoneBot, PhoneGroup:
			b := app.Bots
			switch bot, group := b.SelectedBotID.GetUntracked(), b.SelectedGroupID.GetUntracked(); {
			case under.Page == PhoneBot && bot != under.ID:
				b.SelectBot(under.ID)
			case under.Page == PhoneGroup && (bot != "" || group != under.ID):
				tab := b.ActiveGroupTab.GetUntracked()
				b.SelectGroup(under.ID)
				b.ActiveGroupTab.Set(tab)
			}
			app.ActiveNav.Set(NavBotHub)
		case PhoneSettingsPage:
			app.SettingsSection.Set(under.ID)
			sh.MoreDetailOpen.Set(true)
			app.ActiveNav.Set(NavSettings)
		case PhoneSection:
			app.ActiveNav.Set(NavSection(under.ID))
		default:
			sh.StaffID.Set("")
			sh.StudioOrder.Set("")
			app.Bots.SelectedBotID.Set("")
			app.Bots.SelectedGroupID.Set("")
			app.ActiveNav.Set(NavStudio)
		}
	})
}

// leaveHostPages closes what shows something of the active host, and what lies over it, before the app goes to another one.
func (sh *ShellUIState) leaveHostPages() {
	if !sh.app.CompactLayout.GetUntracked() {
		return
	}
	routes := sh.phoneRoutes.GetUntracked()
	if i := slices.IndexFunc(routes, func(r PhoneRoute) bool { return r.ofHost() || r.ofWorkspace() }); i >= 0 {
		sh.showRoutes(routes[:i])
	}
}

// PhoneRoutes are the pages over the root tab, the lowest first (tracked).
func (sh *ShellUIState) PhoneRoutes() []PhoneRoute { return sh.phoneRoutes.Get() }

// PhoneTop is the page on top, the zero route while a root tab shows (tracked).
func (sh *ShellUIState) PhoneTop() PhoneRoute {
	if routes := sh.phoneRoutes.Get(); len(routes) > 0 {
		return routes[len(routes)-1]
	}
	return PhoneRoute{}
}

// MobileWorkspaceShown reports whether the selected workspace fills the compact layout: its conversation, or one of its tools (tracked).
func (sh *ShellUIState) MobileWorkspaceShown() bool { return sh.PhoneTop().ofWorkspace() }

// MobileTab is the root tab the compact layout shows, or has under the pages pushed over it (tracked).
func (sh *ShellUIState) MobileTab() MobileTab { return sh.phoneTab.Get() }

// PhoneShows reports whether page id stands beside the tabs, whose list then marks its row (tracked). For PhoneThread id is the workspace.
func (sh *ShellUIState) PhoneShows(page PhonePage, id string) bool {
	switch {
	case !sh.PhoneColumns.Get():
		return false
	case page == PhoneThread:
		return sh.app.SelectedWorkspaceID.Get() == id && slices.ContainsFunc(sh.phoneRoutes.Get(), PhoneRoute.ofWorkspace)
	}
	return slices.ContainsFunc(sh.phoneRoutes.Get(), func(r PhoneRoute) bool { return r.Page == page && r.ID == id })
}

// SelectMobileTab shows tab's root page, without anything that lay over it. In two columns the pages stand beside the tabs and stay.
func (sh *ShellUIState) SelectMobileTab(tab MobileTab) {
	sh.phoneTab.Set(tab)
	if sh.PhoneColumns.GetUntracked() && len(sh.phoneRoutes.GetUntracked()) > 0 {
		return
	}
	sh.showRoutes(nil)
}

// OpenSettings opens the settings list over the page that shows.
func (sh *ShellUIState) OpenSettings() { sh.MoreOpen.Set(true) }

// OpenMoreDestination opens one of MoreDestinations.
func (sh *ShellUIState) OpenMoreDestination(nav NavSection) {
	sh.app.Scope.Batch(func() {
		sh.leaveOverlays()
		sh.MoreDetailOpen.Set(false)
		sh.app.ActiveNav.Set(nav)
	})
}

// OpenStudioOrders opens the company: its office on a wide window, its orders in the compact layout, or the mission StudioOrder names.
func (sh *ShellUIState) OpenStudioOrders() {
	sh.app.Scope.Batch(func() {
		if sh.app.CompactLayout.GetUntracked() {
			sh.leaveOverlays()
			sh.MoreDetailOpen.Set(true)
		}
		sh.app.ActiveNav.Set(NavStudio)
	})
}

// OpenStudioOrder opens the page of mission id in the compact layout.
func (sh *ShellUIState) OpenStudioOrder(id string) {
	sh.app.Scope.Batch(func() {
		sh.StudioOrder.Set(id)
		sh.OpenStudioOrders()
	})
}

// OpenContact opens the page of employee id, or of the workspace id stands for (WorkspaceContact).
func (sh *ShellUIState) OpenContact(id string) {
	sh.app.Scope.Batch(func() {
		sh.leaveOverlays()
		sh.MoreDetailOpen.Set(false)
		sh.StaffID.Set(id)
		sh.app.ActiveNav.Set(NavStudio)
	})
}

// OpenPhoneDetail pushes page, one of the detail pages, with id over the page that shows.
func (sh *ShellUIState) OpenPhoneDetail(page PhonePage, id string) {
	sh.phoneDetail.Set(PhoneRoute{Page: page, ID: id})
}

// OpenCompose opens the page that starts a conversation, with to filled in.
func (sh *ShellUIState) OpenCompose(to ComposeTarget) {
	sh.app.Scope.Batch(func() {
		sh.ComposeTo.Set(to)
		sh.ComposeOpen.Set(true)
	})
}

// leaveOverlays closes what lies over the page ActiveNav shows, for one that is about to open.
func (sh *ShellUIState) leaveOverlays() {
	if !sh.app.CompactLayout.GetUntracked() {
		sh.MoreOpen.Set(false)
		return
	}
	sh.app.SidebarOpen.Set(false)
	sh.MoreOpen.Set(false)
	sh.app.UsageOpen.Set(false)
	sh.phoneDetail.Set(PhoneRoute{})
}

// MobileBackTakes reports whether back has a tab to go to in the compact layout: the pages over a tab are the stack's to leave (PhonePopped), and in Control back is the system's.
func (sh *ShellUIState) MobileBackTakes() bool {
	return core.Untracked(sh.app.Scope, func() bool { return len(sh.phoneRoutes.Get()) == 0 && sh.phoneTab.Get() != MobileTabControl })
}

// PhonePartOpen reports whether the page on top shows a detail in its list's place, which back closes first (tracked).
func (sh *ShellUIState) PhonePartOpen() bool {
	return sh.PhoneTop().Page == PhoneSection && sh.MoreDetailOpen.Get()
}

// MobileBack leaves the page on top, or a tab for Control, and reports whether there was anything to leave.
func (sh *ShellUIState) MobileBack() bool {
	return core.Untracked(sh.app.Scope, func() bool {
		routes := sh.phoneRoutes.Get()
		switch {
		case sh.PhonePartOpen():
			sh.MoreDetailOpen.Set(false)
		case len(routes) > 0:
			sh.showRoutes(routes[:len(routes)-1])
		case sh.phoneTab.Get() != MobileTabControl:
			sh.SelectMobileTab(MobileTabControl)
		default:
			return false
		}
		return true
	})
}

// PhonePopped tells the stack that r has left the screen by the system's own back or edge swipe.
func (sh *ShellUIState) PhonePopped(r PhoneRoute) {
	routes := sh.phoneRoutes.GetUntracked()
	if i := slices.IndexFunc(routes, r.Same); i >= 0 {
		sh.showRoutes(routes[:i])
	}
}
