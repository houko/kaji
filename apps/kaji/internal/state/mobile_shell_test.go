package state

import (
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm/kaji/packages/protocol"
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
	s.Shell = &ShellUIState{app: s, MoreOpen: core.NewSignal(cx, false), MoreDetailOpen: core.NewSignal(cx, false), mobileFrom: mobileOrigin{tab: MobileTabHome, nav: NavHome}}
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
	if sh.MobileBackTakes() || sh.MobileBack() {
		t.Fatal("back on Home should be left to the system")
	}

	// From Home: back returns to Home.
	openWorkspace(s, "ws-1")
	wantMobile(t, s, "open from Home", MobileTabHome, NavWorkspace, true)
	if !sh.MobileBackTakes() || !sh.MobileBack() {
		t.Fatal("back in a workspace should go up")
	}
	wantMobile(t, s, "back from a workspace opened on Home", MobileTabHome, NavHome, false)

	// From Spaces: back returns to the list, then to Home.
	sh.SelectMobileTab(MobileTabSpaces)
	wantMobile(t, s, "Spaces", MobileTabSpaces, NavHome, false)
	openWorkspace(s, "ws-2")
	wantMobile(t, s, "open from Spaces", MobileTabHome, NavWorkspace, true)
	sh.MobileBack()
	wantMobile(t, s, "back from a workspace opened on Spaces", MobileTabSpaces, NavWorkspace, false)
	sh.MobileBack()
	wantMobile(t, s, "back from Spaces", MobileTabHome, NavHome, false)

	// From one of More's screens: back returns to that screen, then to More's list, then Home.
	sh.SelectMobileTab(MobileTabMore)
	wantMobile(t, s, "More", MobileTabMore, NavHome, false)
	sh.OpenMoreDestination(NavFleet)
	if sh.MoreOpen.GetUntracked() {
		t.Fatal("opening a destination should close More's list")
	}
	wantMobile(t, s, "Fleet", MobileTabMore, NavFleet, false)
	openWorkspace(s, "ws-3")
	sh.MobileBack()
	wantMobile(t, s, "back from a workspace opened on Fleet", MobileTabMore, NavFleet, false)
	sh.MobileBack()
	if !sh.MoreOpen.GetUntracked() {
		t.Fatal("back from Fleet should show More's list")
	}
	sh.MobileBack()
	wantMobile(t, s, "back from More", MobileTabHome, NavHome, false)
	if sh.MoreOpen.GetUntracked() || s.SidebarOpen.GetUntracked() {
		t.Fatal("Home should close More's list and the workspace list")
	}

	// A workspace that opens over More's list, as a dispatched task does, closes the list; back opens it again.
	sh.SelectMobileTab(MobileTabMore)
	openWorkspace(s, "ws-4")
	if sh.MoreOpen.GetUntracked() {
		t.Fatal("a workspace should close More's list")
	}
	wantMobile(t, s, "open from More", MobileTabHome, NavWorkspace, true)
	sh.MobileBack()
	wantMobile(t, s, "back from a workspace opened on More", MobileTabMore, NavWorkspace, false)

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
	wantMobile(t, s, "Fleet over Spaces", MobileTabMore, NavFleet, false)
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
	wantMobile(t, s, "home", MobileTabHome, NavHome, false)
}

func TestMobileBackLeavesASettingsPageForTheSectionList(t *testing.T) {
	s := newMobileTestState(t)
	sh := s.Shell
	sh.SelectMobileTab(MobileTabMore)
	sh.OpenMoreDestination(NavSettings)
	sh.MoreDetailOpen.Set(true)
	if !sh.MobileBack() || sh.MoreDetailOpen.GetUntracked() {
		t.Fatal("back on a Settings page should return to the list of sections")
	}
	wantMobile(t, s, "Settings list", MobileTabMore, NavSettings, false)
	sh.MobileBack()
	if !sh.MoreOpen.GetUntracked() {
		t.Fatal("back from the list of sections should show More's list")
	}

	// Opening Settings again starts at the list, not the page left open before.
	sh.MoreDetailOpen.Set(true)
	sh.OpenMoreDestination(NavSettings)
	if sh.MoreDetailOpen.GetUntracked() {
		t.Fatal("opening Settings from More should show the list of sections")
	}
}
