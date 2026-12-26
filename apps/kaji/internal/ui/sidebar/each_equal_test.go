package sidebar

import (
	"fmt"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func TestEqualSidebarSectionAndWorkspace(t *testing.T) {
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	w1 := protocol.Workspace{
		ID:        "ws-1",
		Title:     "Alpha",
		UpdatedAt: now,
		LabelIDs:  []string{"l1"},
		CheckoutStatus: &protocol.CheckoutStatus{
			Additions: 5,
			Deletions: 2,
		},
	}
	w2 := w1
	w2.LabelIDs = []string{"l1"}
	w2.CheckoutStatus = &protocol.CheckoutStatus{Additions: 5, Deletions: 2}
	if !EqualWorkspace(w1, w2) {
		t.Fatal("expected equal workspaces")
	}

	w2.CheckoutStatus.Additions = 6
	if EqualWorkspace(w1, w2) {
		t.Fatal("expected CheckoutStatus.Additions change to be detected")
	}

	w2.CheckoutStatus.Additions, w2.CheckoutStatus.Unmerged = 5, 1
	if EqualWorkspace(w1, w2) {
		t.Fatal("expected CheckoutStatus.Unmerged change to be detected")
	}

	// Nil vs non-nil Depth map changes nested rendering mode in sidebarSection.
	secFlat := state.SidebarSection{Key: "project:p1", Workspaces: []protocol.Workspace{w1}}
	secNested := state.SidebarSection{Key: "project:p1", Workspaces: []protocol.Workspace{w1}, Depth: map[string]int{}}
	if EqualSidebarSection(secFlat, secNested) {
		t.Fatal("expected nil vs non-nil Depth map to be treated as unequal")
	}
}

func TestEachFuncWorkspaceRowO1Invalidation(t *testing.T) {
	now := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	rows := make([]protocol.Workspace, 30)
	for i := range rows {
		rows[i] = protocol.Workspace{
			ID:        fmt.Sprintf("ws-%02d", i),
			Title:     fmt.Sprintf("WS %d", i),
			UpdatedAt: now,
			CheckoutStatus: &protocol.CheckoutStatus{
				Additions: i,
			},
		}
	}
	reads := map[string]int{}
	var sig *core.Signal[[]protocol.Workspace]
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		sig = core.NewSignalFunc(cx, rows, nil)
		return core.View{Children: []core.Node{
			core.EachFunc(sig.Get, func(w protocol.Workspace) string { return w.ID }, EqualWorkspace,
				func(cx *core.Scope, item func() protocol.Workspace, _ func() int) core.Node {
					return core.Text{ContentFunc: func() string {
						w := item()
						reads[w.ID]++
						return w.Title
					}}
				}),
		}}
	})
	app.Settle()

	next := make([]protocol.Workspace, len(rows))
	copy(next, rows)
	next[0].Title = "WS 0 updated"
	app.Post(func() { sig.Set(next) })
	app.Settle()

	for k, n := range reads {
		want := 1
		if k == "ws-00" {
			want = 2
		}
		if n != want {
			t.Fatalf("row %s reads = %d, want %d", k, n, want)
		}
	}
}
