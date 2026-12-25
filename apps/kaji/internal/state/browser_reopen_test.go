package state

import (
	"fmt"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestAClosedBrowserTabOpensAgainInItsPlace(t *testing.T) {
	s := newPaneTestState(t)
	b := newBrowserState(s)
	s.Browser = b
	s.SelectedWorkspaceID.Set("ws-1")
	urls := func() []string {
		var out []string
		for _, tab := range core.Untracked(s.Scope, func() []BrowserTab { return b.WorkspaceTabs("ws-1") }) {
			out = append(out, tab.URL)
		}
		return out
	}
	can := func() bool { return core.Untracked(s.Scope, b.CanReopenTab) }
	want := func(when string, tabs ...string) {
		t.Helper()
		if got := urls(); !slices.Equal(got, tabs) {
			t.Fatalf("%s the tabs are %v, want %v", when, got, tabs)
		}
	}
	one := b.OpenTab("ws-1", "http://one.test", true, false)
	two := b.OpenTab("ws-1", "http://two.test", true, false)
	blank := b.OpenTab("ws-1", "", true, false)
	b.OpenTab("ws-2", "http://other.test", true, false)
	if can() || b.ReopenTab() {
		t.Fatal("a tab opens again before one was closed")
	}

	// Pages the tab went to since it was opened count, not where it began.
	b.updateTab(one.ID, func(tab *BrowserTab) { tab.URL = "http://one.test/later" })
	b.CloseTab(one.ID)
	b.CloseTab(blank.ID)
	b.CloseTab(two.ID)
	want("after closing them")
	if !b.ReopenTab() || !can() {
		t.Fatal("the last tab does not open again")
	}
	want("after the first one", "http://two.test")
	if !b.ReopenTab() || can() {
		t.Fatal("the tab closed before it does not open again")
	}
	want("after the second one", "http://one.test/later", "http://two.test")
	if got, _ := b.Tab(b.Active.GetUntracked()["ws-1"]); got.URL != "http://one.test/later" || !got.Loading {
		t.Fatalf("the tab opened again is not the one on screen: %+v", got)
	}

	// Another workspace's closed tabs stay its own, and a session's closed tab is not the user's to bring back.
	s.SelectedWorkspaceID.Set("ws-2")
	if can() || b.ReopenTab() {
		t.Fatal("a tab of another workspace opens")
	}
	s.SelectedWorkspaceID.Set("ws-1")
	b.handleAutomation(protocol.BrowserAutomationRequest{RequestID: "r", Command: protocol.BrowserAutomationCommand{Command: protocol.BrowserCmdCloseTab, BrowserID: b.Active.GetUntracked()["ws-1"]}})
	if can() {
		t.Fatal("a tab a session closed opens again")
	}
}

func TestOnlyTheLastClosedBrowserTabsAreKept(t *testing.T) {
	s := newPaneTestState(t)
	b := newBrowserState(s)
	s.Browser = b
	s.SelectedWorkspaceID.Set("ws-1")
	for i := range closedTabsMax + 3 {
		b.CloseTab(b.OpenTab("ws-1", fmt.Sprintf("http://%d.test", i), true, false).ID)
	}
	n := 0
	for b.ReopenTab() {
		n++
	}
	if n != closedTabsMax {
		t.Fatalf("%d tabs open again, want %d", n, closedTabsMax)
	}
}
