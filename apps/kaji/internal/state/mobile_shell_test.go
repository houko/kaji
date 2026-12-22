package state

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// newMobileTestState is the state the compact layout's tab bar and back read: the destination, the selected workspace, the sidebar, Home and the shell's mobile signals.
func newMobileTestState(t *testing.T) *AppState {
	t.Helper()
	cx := core.NewRoot(core.RootOptions{Post: func(func()) {}})
	s := &AppState{Scope: cx}
	s.ActiveNav = core.NewSignal(cx, NavHome)
	s.SelectedWorkspaceID = core.NewSignal(cx, "")
	s.SidebarOpen = core.NewSignal(cx, false)
	s.CompactLayout = core.NewSignal(cx, true)
	s.Home = &HomeState{app: s, FocusDispatch: core.NewSignal(cx, false)}
	s.Bots = &BotsState{app: s, Bots: core.NewSignalFunc(cx, []protocol.Bot{{ID: "b1"}}, nil), Groups: core.NewSignalFunc(cx, []protocol.BotGroup{{ID: "g1"}}, nil), SelectedBotID: core.NewSignal(cx, ""), SelectedGroupID: core.NewSignal(cx, "")}
	s.Shell = &ShellUIState{app: s, MoreOpen: core.NewSignal(cx, false), MoreDetailOpen: core.NewSignal(cx, false), StaffID: core.NewSignal(cx, ""), mobileFrom: mobileOrigin{tab: MobileTabHome, nav: NavHome}}
	s.Shell.watchMobileOrigin(cx)
	return s
}

func wantMobile(t *testing.T, s *AppState, step string, tab MobileTab, nav NavSection, inWorkspace bool) {
	t.Helper()
	sh := s.Shell
	if got := core.Untracked(s.Scope, sh.MobileTab); got != tab {
		t.Fatalf("%s: tab = %q, want %q", step, got, tab)
	}
	if got := s.ActiveNav.GetUntracked(); got != nav {
		t.Fatalf("%s: nav = %q, want %q", step, got, nav)
	}
	if got := core.Untracked(s.Scope, sh.MobileWorkspaceShown); got != inWorkspace {
		t.Fatalf("%s: workspace shown = %v, want %v", step, got, inWorkspace)
	}
}

// openWorkspace is what choosing a row does: the workspace is selected and the list, as the sidebar's rows dismiss it, makes way.
func openWorkspace(s *AppState, id string) {
	s.SelectedWorkspaceID.Set(id)
	s.ActiveNav.Set(NavWorkspace)
	s.SidebarOpen.Set(false)
}

func TestMobileBackReturnsToThePageTheWorkspaceOpenedFrom(t *testing.T) {
	s := newMobileTestState(t)
	sh := s.Shell
	wantMobile(t, s, "launch", MobileTabHome, NavHome, false)
	if !sh.MobileBackTakes() || !sh.MobileBack() {
		t.Fatal("back on Home should go to the control room")
	}
	wantMobile(t, s, "back from Home", MobileTabControl, NavStudio, false)
	if sh.MobileBackTakes() || sh.MobileBack() {
		t.Fatal("back in the control room should be left to the system")
	}
	sh.SelectMobileTab(MobileTabHome)

	// From Home: back returns to Home.
	openWorkspace(s, "ws-1")
	wantMobile(t, s, "open from Home", MobileTabHome, NavWorkspace, true)
	if !sh.MobileBackTakes() || !sh.MobileBack() {
		t.Fatal("back in a workspace should go up")
	}
	wantMobile(t, s, "back from a workspace opened on Home", MobileTabHome, NavHome, false)

	// From Spaces: back returns to the list, then to the control room.
	sh.SelectMobileTab(MobileTabSpaces)
	wantMobile(t, s, "Spaces", MobileTabSpaces, NavHome, false)
	openWorkspace(s, "ws-2")
	wantMobile(t, s, "open from Spaces", MobileTabHome, NavWorkspace, true)
	sh.MobileBack()
	wantMobile(t, s, "back from a workspace opened on Spaces", MobileTabSpaces, NavWorkspace, false)
	sh.MobileBack()
	wantMobile(t, s, "back from Spaces", MobileTabControl, NavStudio, false)

	// From one of More's screens: back returns to that screen, then to More's list, then the control room.
	sh.SelectMobileTab(MobileTabSettings)
	wantMobile(t, s, "More", MobileTabSettings, NavStudio, false)
	sh.OpenMoreDestination(NavFleet)
	if sh.MoreOpen.GetUntracked() {
		t.Fatal("opening a destination should close More's list")
	}
	wantMobile(t, s, "Fleet", MobileTabSettings, NavFleet, false)
	openWorkspace(s, "ws-3")
	sh.MobileBack()
	wantMobile(t, s, "back from a workspace opened on Fleet", MobileTabSettings, NavFleet, false)
	sh.MobileBack()
	if !sh.MoreOpen.GetUntracked() {
		t.Fatal("back from Fleet should show More's list")
	}
	sh.MobileBack()
	wantMobile(t, s, "back from More", MobileTabControl, NavStudio, false)
	if sh.MoreOpen.GetUntracked() || s.SidebarOpen.GetUntracked() {
		t.Fatal("the control room should close More's list and the workspace list")
	}

	// A workspace that opens over More's list, as a dispatched task does, closes the list; back opens it again.
	sh.SelectMobileTab(MobileTabSettings)
	openWorkspace(s, "ws-4")
	if sh.MoreOpen.GetUntracked() {
		t.Fatal("a workspace should close More's list")
	}
	wantMobile(t, s, "open from More", MobileTabHome, NavWorkspace, true)
	sh.MobileBack()
	wantMobile(t, s, "back from a workspace opened on More", MobileTabSettings, NavWorkspace, false)

	// A workspace or destination that opens over the Spaces list without a row, as a task dispatched from ＋ or a notification does, closes the list; back from the workspace opens it again.
	sh.SelectMobileTab(MobileTabHome)
	sh.SelectMobileTab(MobileTabSpaces)
	s.SelectedWorkspaceID.Set("ws-5")
	s.ActiveNav.Set(NavWorkspace)
	if s.SidebarOpen.GetUntracked() {
		t.Fatal("a workspace should close the Spaces list")
	}
	wantMobile(t, s, "open over Spaces", MobileTabHome, NavWorkspace, true)
	sh.MobileBack()
	wantMobile(t, s, "back from a workspace opened over Spaces", MobileTabSpaces, NavWorkspace, false)
	s.ActiveNav.Set(NavFleet)
	if s.SidebarOpen.GetUntracked() {
		t.Fatal("a destination should close the Spaces list")
	}
	wantMobile(t, s, "Fleet over Spaces", MobileTabSettings, NavFleet, false)
}

func TestMobileOriginLeavesTheWideSidebar(t *testing.T) {
	s := newMobileTestState(t)
	s.CompactLayout.Set(false)
	s.SidebarOpen.Set(true)
	openWorkspace(s, "ws-1")
	s.SidebarOpen.Set(true)
	s.ActiveNav.Set(NavFleet)
	if !s.SidebarOpen.GetUntracked() {
		t.Fatal("a wide window's sidebar should stay beside a destination")
	}
}

func TestMobileBackLeavesABotForTheBotList(t *testing.T) {
	s := newMobileTestState(t)
	sh := s.Shell
	sh.SelectMobileTab(MobileTabBots)
	wantMobile(t, s, "bots tab", MobileTabBots, NavBotHub, false)
	if sh.MobileBarHidden() {
		t.Fatal("the list of bots should keep the tab bar")
	}
	for sel, id := range map[*core.Signal[string]]string{s.Bots.SelectedBotID: "b1", s.Bots.SelectedGroupID: "g1"} {
		sel.Set(id)
		if !sh.MobileBarHidden() {
			t.Fatal("an open bot or group should hide the tab bar, as a workspace does")
		}
		if !sh.MobileBack() || sel.GetUntracked() != "" {
			t.Fatal("back on a bot or group should return to the list of bots")
		}
		wantMobile(t, s, "bot list", MobileTabBots, NavBotHub, false)
	}
	if !sh.MobileBack() {
		t.Fatal("back from the list of bots should go somewhere")
	}
	wantMobile(t, s, "control room", MobileTabControl, NavStudio, false)
}

func TestMobileBackLeavesASettingsPageForTheTabList(t *testing.T) {
	s := newMobileTestState(t)
	sh := s.Shell
	sh.SelectMobileTab(MobileTabSettings)
	sh.OpenMoreDestination(NavSettings)
	sh.MoreDetailOpen.Set(true)
	wantMobile(t, s, "Settings page", MobileTabSettings, NavSettings, false)
	if !sh.MobileBack() || !sh.MoreOpen.GetUntracked() {
		t.Fatal("back on a Settings page should return to the Settings tab's list")
	}
	wantMobile(t, s, "Settings list", MobileTabSettings, NavSettings, false)
	sh.MobileBack()
	wantMobile(t, s, "the tab Settings opened from", MobileTabHome, NavHome, false)
}

func TestMobileBackLeavesTheOrdersForTheControlRoom(t *testing.T) {
	s := newMobileTestState(t)
	sh := s.Shell
	orders := func(step string, want bool) {
		t.Helper()
		wantMobile(t, s, step, MobileTabControl, NavStudio, false)
		if got := sh.MoreDetailOpen.GetUntracked(); got != want {
			t.Fatalf("%s: orders open = %v, want %v", step, got, want)
		}
	}
	sh.SelectMobileTab(MobileTabSettings)
	sh.OpenStudioOrders()
	orders("orders from Settings", true)

	// A workspace opened from the orders returns to them.
	openWorkspace(s, "ws-1")
	sh.MobileBack()
	orders("back from a workspace opened on the orders", true)
	if !sh.MobileBackTakes() || !sh.MobileBack() {
		t.Fatal("back on the orders should go to the control room")
	}
	orders("back from the orders", false)

	// One opened from the room returns to the room, and the tab leaves the orders too.
	openWorkspace(s, "ws-2")
	sh.MobileBack()
	orders("back from a workspace opened in the control room", false)
	sh.OpenStudioOrders()
	sh.SelectMobileTab(MobileTabControl)
	orders("the control tab on the orders page", false)
}

func TestMobileBackLeavesAnEmployeeForTheControlRoom(t *testing.T) {
	s := newMobileTestState(t)
	sh := s.Shell
	staff := func(step, want string) {
		t.Helper()
		wantMobile(t, s, step, MobileTabControl, NavStudio, false)
		if got := sh.StaffID.GetUntracked(); got != want {
			t.Fatalf("%s: employee = %q, want %q", step, got, want)
		}
	}
	sh.SelectMobileTab(MobileTabControl)
	sh.StaffID.Set("ken")
	if !sh.MobileBarHidden() {
		t.Fatal("an employee's page should hide the tab bar")
	}

	// Their chat and their order both lead back to them.
	openWorkspace(s, "ws-1")
	sh.MobileBack()
	staff("back from the employee's chat", "ken")
	sh.OpenStudioOrders()
	if sh.MobileBarHidden() {
		t.Fatal("the orders page should keep the tab bar")
	}
	sh.MobileBack()
	staff("back from the employee's order", "ken")
	if !sh.MobileBackTakes() || !sh.MobileBack() {
		t.Fatal("back on an employee's page should go to the list")
	}
	staff("back from the employee", "")
	if sh.MobileBackTakes() {
		t.Fatal("back in the control room should be left to the system")
	}

	// The tab always shows the list.
	sh.StaffID.Set("ken")
	sh.SelectMobileTab(MobileTabHome)
	sh.SelectMobileTab(MobileTabControl)
	staff("the control tab", "")
}
