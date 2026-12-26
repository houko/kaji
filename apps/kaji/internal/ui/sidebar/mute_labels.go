package sidebar

import (
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// rowTextInset is how far a row's text starts from its edge: the row's padding, the status glyph's place and the gap after it.
const rowTextInset = 8 + 14 + 8

// withLabelChips puts the workspace's labels under its row, lined up with the row's text, as chips that filter the sidebar when pressed. They sit beside the row button rather than in it, so a chip press never also opens the workspace.
func withLabelChips(cx *core.Scope, app *state.AppState, idx *sidebarIndex, item func() protocol.Workspace, nest func() treeSlot, trigger core.Node) core.Node {
	labels := func() []protocol.WorkspaceLabel { return idx.labelsFor(item()) }
	return core.View{
		Style: core.Style{MinWidth: core.Pt(0)},
		Children: []core.Node{
			trigger,
			core.Show{
				When: func() bool { return len(labels()) > 0 },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Padding: core.Edges{Right: 8, Bottom: 4}, MinWidth: core.Pt(0)},
						StyleFunc: func() core.Style {
							inset := rowTextInset
							if nest != nil {
								sl := nest()
								inset += sl.Depth * treeIndent
								if sl.Children > 0 || sl.Nested {
									inset += treeIndent
								}
							}
							return core.Style{Margin: core.Edges{Left: core.Points(inset)}}
						},
						Children: []core.Node{shellkit.LabelChips(cx, app, "ws-label-"+item().ID+"-", labels)},
					}
				},
			},
		},
	}
}

// rowTint marks a workspace given a color (its own or its project's) with a thin bar of it along the row's leading edge, outside the row's three places.
func rowTint(cx *core.Scope, idx *sidebarIndex, item func() protocol.Workspace) core.Node {
	tint := func() string { return idx.tintFor(item()) }
	return core.Show{
		When: func() bool { return tint() != "" },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID:    "ws-tint-" + item().ID,
				Style:     core.Style{Position: core.Absolute, Left: core.Pt(1), Top: core.Pt(7), Bottom: core.Pt(7), Width: core.Pt(3), CornerRadius: 2},
				StyleFunc: func() core.Style { return core.Style{Background: theme.IdentityFill(tint())} },
			}
		},
	}
}

// rowMutedGlyph marks a muted row with a bell-off icon, so a muted workspace reads as listed but silent.
func rowMutedGlyph(cx *core.Scope, item func() protocol.Workspace) core.Node {
	return core.Show{
		When: func() bool { return item().IsMuted(time.Now()) },
		Then: func(cx *core.Scope) core.Node {
			return shellkit.MutedGlyph(cx, "ws-muted-"+item().ID, func() *time.Time { return item().MutedUntil })
		},
	}
}

// rowMuteMenu is the row menu's mute entry for the workspace.
func rowMuteMenu(cx *core.Scope, app *state.AppState, item func() protocol.Workspace) core.Node {
	id := core.Untracked(cx, item).ID
	return shellkit.MuteMenu(cx, "ws-menu-mute-"+id,
		func() bool { return item().IsMuted(time.Now()) },
		func(muted bool, until *time.Time) { app.SetWorkspaceMute(id, muted, until) })
}
