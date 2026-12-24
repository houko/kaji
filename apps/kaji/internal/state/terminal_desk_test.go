package state

import (
	"reflect"
	"testing"

	"github.com/nsgo-dev/nsgo-terminal/pkg/workspace"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func paneNode(id, session string) *workspace.Node {
	return &workspace.Node{Pane: &workspace.PaneLayout{ID: id, SessionID: session}}
}

func TestLiveTerminalLayoutLeavesOutEndedTerminals(t *testing.T) {
	saved := &workspace.Layout{Active: "two", Tabs: []workspace.TabLayout{
		{ID: "one", Focused: "a", Root: &workspace.Node{Ratio: 0.3, First: paneNode("a", "ta"), Second: &workspace.Node{Vertical: true, Ratio: 0.6, First: paneNode("b", "gone"), Second: paneNode("c", "tc")}}},
		{ID: "two", Root: &workspace.Node{Ratio: 0.5, First: paneNode("d", "gone"), Second: paneNode("e", "")}},
		{ID: "three", Root: paneNode("f", "ta")},
	}}
	for _, p := range terminalPanes(saved.Tabs[0].Root) {
		p.Title, p.Named = "Old name", true
	}
	got := liveTerminalLayout(saved, map[string]protocol.TerminalInfo{"ta": {ID: "ta", Title: "Dev server", Cwd: "/srv/shop"}, "tc": {ID: "tc"}, "elsewhere": {ID: "elsewhere"}})
	if len(got.Tabs) != 1 || got.Tabs[0].ID != "one" {
		t.Fatalf("kept tabs %+v, want only the one with live terminals", got.Tabs)
	}
	root := got.Tabs[0].Root
	if root.Ratio != 0.3 || root.First.Pane.SessionID != "ta" || root.Second.Pane == nil || root.Second.Pane.SessionID != "tc" {
		t.Fatalf("the split of the ended terminal did not close up: %+v", root)
	}
	if p := root.First.Pane; p.Title != "Dev server" || p.Named || p.Dir != "/srv/shop" {
		t.Fatalf("the pane came back as %+v, want its terminal's title and directory, and no name before the daemon says so", p)
	}
	if empty := liveTerminalLayout(nil, nil); empty == nil || len(empty.Tabs) != 0 {
		t.Fatal("a workspace without a saved layout must start empty rather than with a new terminal")
	}
}

func TestBareTerminalLayoutLeavesItsSourceAlone(t *testing.T) {
	layout := func(title, dir string, named bool) workspace.Layout {
		pane := func(id string) *workspace.Node {
			return &workspace.Node{Pane: &workspace.PaneLayout{ID: id, SessionID: "t" + id, Title: title, Named: named, Dir: dir}}
		}
		return workspace.Layout{Active: "one", Tabs: []workspace.TabLayout{{ID: "one", Focused: "b", Root: &workspace.Node{Ratio: 0.4, First: pane("a"), Second: &workspace.Node{Vertical: true, Ratio: 0.5, First: pane("b"), Second: pane("c")}}}}}
	}
	source := layout("Dev server", "/srv/shop", true)
	if got, want := *bareTerminalLayout(source), layout("", "", false); !reflect.DeepEqual(got, want) {
		t.Fatalf("bare layout = %+v, want %+v", got, want)
	}
	if !reflect.DeepEqual(source, layout("Dev server", "/srv/shop", true)) {
		t.Fatal("the layout passed in was changed")
	}
}

func TestTerminalSplitKeysAreFree(t *testing.T) {
	used := map[string]string{}
	for _, a := range ShortcutActions {
		used[a.Default] = a.ID
	}
	seen := map[string]workspace.Action{}
	for action, key := range terminalSplitKeys {
		if err := workspace.CheckShortcut(key); err != nil {
			t.Errorf("%s: %v", key, err)
		}
		if id := used[key]; id != "" {
			t.Errorf("%s of %v already runs %s", key, action, id)
		}
		if other, ok := seen[key]; ok {
			t.Errorf("%s runs both %v and %v", key, action, other)
		}
		seen[key] = action
	}
}
