package state

import (
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// newMobileTestState is the state the compact layout's tabs and pages follow.
func newMobileTestState(t *testing.T) *AppState {
	t.Helper()
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	s := &AppState{Scope: cx}
	s.ActiveNav = core.NewSignal(cx, NavStudio)
	s.ActivePane = core.NewSignal(cx, PaneChat)
	s.ActiveHostID = core.NewSignal(cx, "local")
	s.SelectedWorkspaceID = core.NewSignal(cx, "")
	s.SettingsSection, s.SettingsHighlight = core.NewSignal(cx, SettingsGeneral), core.NewSignal(cx, "")
	s.SidebarOpen = core.NewSignal(cx, false)
	s.UsageOpen = core.NewSignal(cx, false)
	s.CompactLayout = core.NewSignal(cx, true)
	s.Home = &HomeState{app: s, FocusDispatch: core.NewSignal(cx, false)}
	s.Bots = &BotsState{app: s, Bots: core.NewSignalFunc(cx, []protocol.Bot{{ID: "b1"}}, nil), Groups: core.NewSignalFunc(cx, []protocol.BotGroup{{ID: "g1"}}, nil), SelectedBotID: core.NewSignal(cx, ""), SelectedGroupID: core.NewSignal(cx, "")}
	s.Shell = &ShellUIState{
		app: s, MoreOpen: core.NewSignal(cx, false), MoreDetailOpen: core.NewSignal(cx, false), StaffID: core.NewSignal(cx, ""), StudioOrder: core.NewSignal(cx, ""),
		ComposeOpen: core.NewSignal(cx, false), ComposeTo: core.NewSignal(cx, ComposeTarget{}),
		PhoneColumns: core.NewSignal(cx, false),
		phoneTab:     core.NewSignal(cx, MobileTabControl), phoneRoutes: core.NewSignalFunc(cx, []PhoneRoute(nil), slices.Equal[[]PhoneRoute]), phoneDetail: core.NewSignal(cx, PhoneRoute{}),
	}
	s.Shell.watchPhone(cx)
	return s
}

// wantPhone checks the tab, and the pages over it as "page" or "page/ID".
func wantPhone(t *testing.T, s *AppState, step string, tab MobileTab, pages ...string) {
	t.Helper()
	if got := core.Untracked(s.Scope, s.Shell.MobileTab); got != tab {
		t.Fatalf("%s: tab = %q, want %q", step, got, tab)
	}
	var got []string
	for _, r := range core.Untracked(s.Scope, s.Shell.PhoneRoutes) {
		name := string(r.Page)
		if r.ID != "" {
			name += "/" + r.ID
		}
		got = append(got, name)
	}
	if !slices.Equal(got, pages) {
		t.Fatalf("%s: pages = %v, want %v", step, got, pages)
	}
}

// openWorkspace is what choosing a row does.
func openWorkspace(s *AppState, id string) {
	s.Scope.Batch(func() {
		s.SelectedWorkspaceID.Set(id)
		s.ActivePane.Set(PaneChat)
		s.ActiveNav.Set(NavWorkspace)
	})
}

func back(t *testing.T, s *AppState) {
	t.Helper()
	if !s.Shell.MobileBack() {
		t.Fatal("back should have gone somewhere")
	}
}

func TestPhoneBackReturnsToWhereAPageWasOpened(t *testing.T) {
	s := newMobileTestState(t)
	sh := s.Shell
	wantPhone(t, s, "launch", MobileTabControl)
	if sh.MobileBackTakes() || sh.MobileBack() {
		t.Fatal("back in Control should be left to the system")
	}

	openWorkspace(s, "ws-1")
	wantPhone(t, s, "a conversation", MobileTabControl, "thread")
	if !core.Untracked(s.Scope, sh.MobileWorkspaceShown) {
		t.Fatal("the workspace should fill the screen")
	}
	if sh.MobileBackTakes() {
		t.Fatal("a page over the tab is the stack's to leave, not the root handler's")
	}
	back(t, s)
	wantPhone(t, s, "back from the conversation", MobileTabControl)
	if s.ActiveNav.GetUntracked() != NavStudio {
		t.Fatalf("nav = %q, want the control room's, so nothing takes the conversation for open", s.ActiveNav.GetUntracked())
	}

	// From Spaces a workspace closes the list, and back opens it again.
	sh.SelectMobileTab(MobileTabSpaces)
	wantPhone(t, s, "Spaces", MobileTabSpaces)
	if !s.SidebarOpen.GetUntracked() {
		t.Fatal("Spaces is the sidebar's list")
	}
	openWorkspace(s, "ws-2")
	wantPhone(t, s, "open from Spaces", MobileTabSpaces, "thread")
	if s.SidebarOpen.GetUntracked() {
		t.Fatal("the conversation should close the list")
	}
	back(t, s)
	wantPhone(t, s, "back to Spaces", MobileTabSpaces)
	if !s.SidebarOpen.GetUntracked() {
		t.Fatal("back should open the list again")
	}
	if !sh.MobileBackTakes() {
		t.Fatal("back on Spaces should go to Control")
	}
	back(t, s)
	wantPhone(t, s, "back from Spaces", MobileTabControl)
}

func TestPhonePanesStackOverTheirConversation(t *testing.T) {
	s := newMobileTestState(t)
	openWorkspace(s, "ws-1")
	s.ActivePane.Set(PaneDiff)
	s.ActivePane.Set(PaneGit)
	wantPhone(t, s, "two tools", MobileTabControl, "thread", "pane/diff", "pane/git")
	back(t, s)
	wantPhone(t, s, "back from the commits", MobileTabControl, "thread", "pane/diff")
	if s.ActivePane.GetUntracked() != PaneDiff {
		t.Fatalf("pane = %q, want the diff", s.ActivePane.GetUntracked())
	}
	// A side chat opens in the conversation, which is there already.
	s.ActivePane.Set(PaneSideChat)
	wantPhone(t, s, "a side chat", MobileTabControl, "thread")

	// Another workspace takes the place of the one that shows.
	s.ActivePane.Set(PaneEditor)
	openWorkspace(s, "ws-2")
	wantPhone(t, s, "the next conversation", MobileTabControl, "thread")

	// A workspace that is archived takes its pages along.
	s.ActivePane.Set(PaneEditor)
	s.SelectedWorkspaceID.Set("")
	wantPhone(t, s, "the workspace is gone", MobileTabControl)
}

// TestPhoneShowsTheConversationForADesktopTool opens the tools a phone has no page for, as a terminal's notification and a layout kept from the desktop do.
func TestPhoneShowsTheConversationForADesktopTool(t *testing.T) {
	s := newMobileTestState(t)
	for _, k := range []PaneKind{PaneTerminal, PaneScripts, PaneDesign, PaneRepository} {
		if s.HasPane(k) {
			t.Errorf("a phone offers %s", k)
		}
		openWorkspace(s, "ws-1")
		s.ActivePane.Set(k)
		wantPhone(t, s, string(k), MobileTabControl, "thread")
	}
	if s.terminalVisible("ws-1", "term") {
		t.Error("the conversation counts as looking at the terminal, whose notice would not show")
	}
	s.ActivePane.Set(PaneEditor)
	wantPhone(t, s, "the files", MobileTabControl, "thread", "pane/editor")
	s.CompactLayout.Set(false)
	if !s.HasPane(PaneTerminal) {
		t.Error("the desktop has no terminal")
	}
}

func TestPhonePaneOpenedFromAContact(t *testing.T) {
	s := newMobileTestState(t)
	sh := s.Shell
	sh.SelectMobileTab(MobileTabTeam)
	sh.OpenContact(WorkspaceContact("ws-1"))
	wantPhone(t, s, "a contact", MobileTabTeam, "contact/workspace:ws-1")
	if ws, ok := ContactWorkspace(s.Shell.StaffID.GetUntracked()); !ok || ws != "ws-1" {
		t.Fatalf("contact workspace = %q, %v", ws, ok)
	}
	s.Scope.Batch(func() {
		s.SelectedWorkspaceID.Set("ws-1")
		s.ActivePane.Set(PaneEditor)
		s.ActiveNav.Set(NavWorkspace)
	})
	wantPhone(t, s, "its files, without the conversation", MobileTabTeam, "contact/workspace:ws-1", "pane/editor")
	// The conversation takes the files' place, so back leads to the contact.
	s.ActivePane.Set(PaneChat)
	wantPhone(t, s, "the conversation from the files", MobileTabTeam, "contact/workspace:ws-1", "thread")
	back(t, s)
	wantPhone(t, s, "back to the contact", MobileTabTeam, "contact/workspace:ws-1")
	// The same workspace opens again, although nothing but the page changes.
	openWorkspace(s, "ws-1")
	wantPhone(t, s, "the conversation again", MobileTabTeam, "contact/workspace:ws-1", "thread")
	sh.OpenContact(WorkspaceContact("ws-1"))
	wantPhone(t, s, "the header leads back to the contact", MobileTabTeam, "contact/workspace:ws-1")
	back(t, s)
	wantPhone(t, s, "the team", MobileTabTeam)
}

func TestPhoneSettingsPages(t *testing.T) {
	s := newMobileTestState(t)
	sh := s.Shell
	openWorkspace(s, "ws-1")
	sh.OpenSettings()
	wantPhone(t, s, "settings over a conversation", MobileTabControl, "thread", "settings")
	sh.OpenMoreDestination(NavProjects)
	wantPhone(t, s, "projects", MobileTabControl, "thread", "settings", "section/projects")

	// A project's details open in the list's place, and are still there after a conversation opened from them.
	sh.MoreDetailOpen.Set(true)
	openWorkspace(s, "ws-2")
	wantPhone(t, s, "back to the conversation that is there", MobileTabControl, "thread")
	back(t, s)

	sh.OpenSettings()
	sh.OpenMoreDestination(NavProjects)
	sh.MoreDetailOpen.Set(true)
	openWorkspace(s, "ws-3")
	wantPhone(t, s, "a conversation from a project", MobileTabControl, "settings", "section/projects", "thread")
	back(t, s)
	wantPhone(t, s, "the project", MobileTabControl, "settings", "section/projects")
	if !core.Untracked(s.Scope, sh.PhonePartOpen) {
		t.Fatal("the project's details should still be open")
	}
	back(t, s)
	wantPhone(t, s, "the projects", MobileTabControl, "settings", "section/projects")
	if core.Untracked(s.Scope, sh.PhonePartOpen) {
		t.Fatal("back should close the details first")
	}
	back(t, s)
	wantPhone(t, s, "the settings list", MobileTabControl, "settings")

	// A link to a setting opens its page alone.
	sh.SelectMobileTab(MobileTabSpaces)
	s.OpenSetting(SettingsAppearance)
	wantPhone(t, s, "a setting", MobileTabSpaces, "settings-page/"+SettingsAppearance)
	s.SettingsSection.Set(SettingsHosts)
	wantPhone(t, s, "another section", MobileTabSpaces, "settings-page/"+SettingsAppearance, "settings-page/"+SettingsHosts)
	back(t, s)
	if got := s.SettingsSection.GetUntracked(); got != SettingsAppearance {
		t.Fatalf("section = %q, want the one under it", got)
	}
	back(t, s)
	wantPhone(t, s, "Spaces", MobileTabSpaces)
}

func TestPhoneOverlaysGiveWayToAPage(t *testing.T) {
	s := newMobileTestState(t)
	sh := s.Shell
	sh.OpenSettings()
	s.UsageOpen.Set(true)
	wantPhone(t, s, "usage", MobileTabControl, "settings", "usage")
	openWorkspace(s, "ws-1")
	wantPhone(t, s, "a session from usage", MobileTabControl, "settings", "usage", "thread")
	back(t, s)
	wantPhone(t, s, "back to usage", MobileTabControl, "settings", "usage")
	back(t, s)
	wantPhone(t, s, "back to settings", MobileTabControl, "settings")
	if s.UsageOpen.GetUntracked() || !sh.MoreOpen.GetUntracked() {
		t.Fatal("the signals should say what shows")
	}
	back(t, s)

	openWorkspace(s, "ws-1")
	sh.OpenPhoneDetail(PhoneThreadDetail, "steps/1")
	sh.OpenPhoneDetail(PhoneThreadDetail, "output/2")
	wantPhone(t, s, "details", MobileTabControl, "thread", "thread-detail/steps/1", "thread-detail/output/2")
	back(t, s)
	wantPhone(t, s, "back to the steps", MobileTabControl, "thread", "thread-detail/steps/1")
	// A notification for the conversation under them shows it.
	sh.leaveOverlays()
	wantPhone(t, s, "the conversation itself", MobileTabControl, "thread")
}

func TestPhonePagesOverSpaces(t *testing.T) {
	s := newMobileTestState(t)
	sh := s.Shell
	for name, open := range map[string]func(){
		"settings":         sh.OpenSettings,
		"usage":            func() { s.UsageOpen.Set(true) },
		"team-detail/hire": func() { sh.OpenPhoneDetail(PhoneTeamDetail, "hire") },
	} {
		sh.SelectMobileTab(MobileTabSpaces)
		open()
		wantPhone(t, s, name, MobileTabSpaces, name)
		back(t, s)
		wantPhone(t, s, "back from "+name, MobileTabSpaces)
		if !s.SidebarOpen.GetUntracked() {
			t.Fatal("the signals should say that Spaces shows")
		}
	}
}

func TestPhoneOrders(t *testing.T) {
	s := newMobileTestState(t)
	sh := s.Shell
	sh.SelectMobileTab(MobileTabTeam)
	sh.OpenStudioOrders()
	wantPhone(t, s, "the orders", MobileTabTeam, "orders")
	sh.StudioOrder.Set("m1")
	wantPhone(t, s, "an order", MobileTabTeam, "orders", "order/m1")
	sh.OpenContact("ken")
	wantPhone(t, s, "its lead", MobileTabTeam, "orders", "order/m1", "contact/ken")
	openWorkspace(s, "ws-1")
	back(t, s)
	back(t, s)
	wantPhone(t, s, "back to the order", MobileTabTeam, "orders", "order/m1")
	if sh.StudioOrder.GetUntracked() != "m1" || !sh.MoreDetailOpen.GetUntracked() {
		t.Fatal("the signals should say the order shows")
	}
	sh.OpenStudioOrder("m3")
	wantPhone(t, s, "the order that goes on from it", MobileTabTeam, "orders", "order/m3")
	back(t, s)
	wantPhone(t, s, "back to the orders", MobileTabTeam, "orders")
	back(t, s)

	// One opened from a conversation has no list under it.
	sh.SelectMobileTab(MobileTabControl)
	openWorkspace(s, "ws-1")
	sh.OpenStudioOrder("m2")
	wantPhone(t, s, "an order alone", MobileTabControl, "thread", "order/m2")
	back(t, s)
	wantPhone(t, s, "the conversation", MobileTabControl, "thread")
}

func TestPhoneBots(t *testing.T) {
	s := newMobileTestState(t)
	sh := s.Shell
	s.ActiveNav.Set(NavBotHub)
	wantPhone(t, s, "the bots are part of the team", MobileTabTeam)
	s.Bots.SelectedBotID.Set("b1")
	wantPhone(t, s, "a bot", MobileTabTeam, "bot/b1")
	back(t, s)
	wantPhone(t, s, "back from the bot", MobileTabTeam)
	if s.Bots.SelectedBotID.GetUntracked() != "" {
		t.Fatal("the bot should be closed")
	}
	s.Scope.Batch(func() { s.ActiveNav.Set(NavBotHub); s.Bots.SelectedGroupID.Set("g1") })
	wantPhone(t, s, "a group", MobileTabTeam, "group/g1")
	sh.SelectMobileTab(MobileTabControl)
	wantPhone(t, s, "a tab closes what lay over it", MobileTabControl)
	if s.Bots.SelectedGroupID.GetUntracked() != "" {
		t.Fatal("the group should be closed")
	}
}

func TestPhonePoppedByTheSystem(t *testing.T) {
	s := newMobileTestState(t)
	openWorkspace(s, "ws-1")
	s.ActivePane.Set(PaneDiff)
	s.Shell.PhonePopped(PhoneRoute{Page: PhonePane, ID: string(PaneDiff)})
	wantPhone(t, s, "an edge swipe", MobileTabControl, "thread")
	if s.ActivePane.GetUntracked() != PaneChat {
		t.Fatal("the pane should be closed")
	}
	// A page reported twice is gone the first time.
	s.Shell.PhonePopped(PhoneRoute{Page: PhonePane, ID: string(PaneDiff)})
	wantPhone(t, s, "the same swipe again", MobileTabControl, "thread")
}

func TestPhonePagesOfAnotherHost(t *testing.T) {
	s := newMobileTestState(t)
	sh := s.Shell
	sh.OpenSettings()
	s.ActiveHostID.Set("studio")
	wantPhone(t, s, "settings stay while the computer changes", MobileTabControl, "settings")
	back(t, s)
	sh.OpenContact("ken")
	s.ActiveHostID.Set("local")
	wantPhone(t, s, "an employee is one computer's", MobileTabControl)
}

func TestPhoneOriginLeavesTheWideSidebar(t *testing.T) {
	s := newMobileTestState(t)
	s.CompactLayout.Set(false)
	s.SidebarOpen.Set(true)
	openWorkspace(s, "ws-1")
	s.ActiveNav.Set(NavFleet)
	if !s.SidebarOpen.GetUntracked() {
		t.Fatal("a wide window's sidebar should stay beside a destination")
	}
	wantPhone(t, s, "a wide window has no pages", MobileTabControl)
}

// A computer's page belongs to no host, so nothing about the active one closes it.
func TestPhoneHostPages(t *testing.T) {
	s := newMobileTestState(t)
	sh := s.Shell
	sh.SelectMobileTab(MobileTabHosts)
	wantPhone(t, s, "Hosts", MobileTabHosts)
	sh.OpenPhoneDetail(PhoneHost, "h1")
	wantPhone(t, s, "a computer", MobileTabHosts, "host/h1")
	s.ActiveHostID.Set("h1")
	wantPhone(t, s, "it becomes the active one", MobileTabHosts, "host/h1")
	sh.OpenPhoneDetail(PhoneNotifications, "")
	wantPhone(t, s, "notifications over it", MobileTabHosts, "host/h1", "notifications")
	s.ActiveHostID.Set("local")
	wantPhone(t, s, "back to the first host", MobileTabHosts, "host/h1", "notifications")
	back(t, s)
	wantPhone(t, s, "back from notifications", MobileTabHosts, "host/h1")

	// A conversation opened from there comes back to it.
	openWorkspace(s, "ws-1")
	wantPhone(t, s, "a conversation", MobileTabHosts, "host/h1", "thread")
	back(t, s)
	wantPhone(t, s, "back from the conversation", MobileTabHosts, "host/h1")
	back(t, s)
	wantPhone(t, s, "back to Hosts", MobileTabHosts)
	back(t, s)
	wantPhone(t, s, "back from Hosts", MobileTabControl)

	// From another tab the pages lie over that tab, and back leads to it.
	for _, tab := range []MobileTab{MobileTabControl, MobileTabTeam, MobileTabSpaces} {
		sh.SelectMobileTab(tab)
		sh.OpenPhoneDetail(PhoneHost, "h2")
		wantPhone(t, s, "a computer from another tab", tab, "host/h2")
		back(t, s)
		sh.OpenPhoneDetail(PhoneNotifications, "")
		wantPhone(t, s, "notifications from another tab", tab, "notifications")
		back(t, s)
		wantPhone(t, s, "back to that tab", tab)
	}

	// Another tab closes what lay over Hosts, which opens on its list again.
	sh.SelectMobileTab(MobileTabHosts)
	sh.OpenPhoneDetail(PhoneHost, "h1")
	sh.SelectMobileTab(MobileTabTeam)
	wantPhone(t, s, "another tab", MobileTabTeam)
	sh.SelectMobileTab(MobileTabHosts)
	wantPhone(t, s, "Hosts again", MobileTabHosts)
}
