package state

import (
	"slices"
	"testing"

	"github.com/yldm-ai/kaji/packages/protocol"
)

func lineageIDs(list []protocol.Workspace) []string {
	ids := make([]string, len(list))
	for i, w := range list {
		ids[i] = w.ID
	}
	return ids
}

func TestNestWorkspaces(t *testing.T) {
	list := []protocol.Workspace{
		{ID: "b-worker", ParentWorkspaceID: "lead"},
		{ID: "solo"},
		{ID: "lead"},
		{ID: "a-worker", ParentWorkspaceID: "lead"},
		{ID: "sub", ParentWorkspaceID: "a-worker"},
		{ID: "orphan", ParentWorkspaceID: "archived-parent"},
	}
	rows, depth, children := NestWorkspaces(list, nil)
	if got, want := lineageIDs(rows), []string{"solo", "lead", "b-worker", "a-worker", "sub", "orphan"}; !slices.Equal(got, want) {
		t.Fatalf("order %v, want %v", got, want)
	}
	if depth["lead"] != 0 || depth["b-worker"] != 1 || depth["sub"] != 2 || depth["orphan"] != 0 {
		t.Fatalf("depth %v", depth)
	}
	if children["lead"] != 2 || children["a-worker"] != 1 || children["solo"] != 0 {
		t.Fatalf("children %v", children)
	}

	rows, _, children = NestWorkspaces(list, func(id string) bool { return id == "a-worker" })
	if got, want := lineageIDs(rows), []string{"solo", "lead", "b-worker", "a-worker", "orphan"}; !slices.Equal(got, want) {
		t.Fatalf("collapsed order %v, want %v", got, want)
	}
	if children["a-worker"] != 1 {
		t.Fatalf("a collapsed parent still counts its nested workspaces: %v", children)
	}

	// A parent chain that loops (only possible in corrupt data) still shows every member.
	loop := []protocol.Workspace{{ID: "x", ParentWorkspaceID: "y"}, {ID: "y", ParentWorkspaceID: "x"}}
	if rows, _, _ := NestWorkspaces(loop, nil); len(rows) != 2 {
		t.Fatalf("loop rows %v", lineageIDs(rows))
	}
}

func TestWorkspaceDescendantIDs(t *testing.T) {
	all := []protocol.Workspace{
		{ID: "lead"},
		{ID: "w1", ParentWorkspaceID: "lead"},
		{ID: "w2", ParentWorkspaceID: "lead", Archived: true},
		{ID: "w3", ParentWorkspaceID: "w1"},
		{ID: "other"},
	}
	if got := WorkspaceDescendantIDs(all, []string{"lead"}); !slices.Equal(got, []string{"w1", "w3"}) {
		t.Fatalf("descendants %v", got)
	}
	if got := WorkspaceDescendantIDs(all, []string{"lead", "w1"}); !slices.Equal(got, []string{"w3"}) {
		t.Fatalf("selected descendants are not repeated: %v", got)
	}
	if got := WorkspaceDescendantIDs(all, []string{"other"}); len(got) != 0 {
		t.Fatalf("leaf descendants %v", got)
	}
}

func TestWorkspaceHiddenByProvenance(t *testing.T) {
	cli := protocol.Workspace{ID: "c", CreatedBy: protocol.ProvenanceCLI}
	phone := protocol.Workspace{ID: "p", CreatedBy: protocol.ProvenanceOtherClient}
	run := protocol.Workspace{ID: "r"}
	sessions := []protocol.SessionSnapshot{{WorkspaceID: "r", Labels: map[string]string{protocol.LabelScheduleRun: "run-1"}}}
	hidden := []string{SidebarHideCLI, SidebarHideAutomation}
	if !workspaceHiddenByProvenance(cli, sessions, hidden) || !workspaceHiddenByProvenance(run, sessions, hidden) {
		t.Fatal("CLI and schedule workspaces should be hidden")
	}
	if workspaceHiddenByProvenance(phone, sessions, hidden) || workspaceHiddenByProvenance(protocol.Workspace{ID: "u"}, sessions, hidden) {
		t.Fatal("other-device and user workspaces should stay")
	}
	if workspaceHiddenByProvenance(cli, sessions, nil) {
		t.Fatal("no filter hides nothing")
	}
}
