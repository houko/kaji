package sidebar

import (
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/internal/ui/shellkit"
	"github.com/yldm/kaji/internal/ui/theme"
	"github.com/yldm/kaji/pkg/protocol"
)

// rowTextInset is how far a row's text starts from its edge: the row's padding, the identity square and the gap after it.
const rowTextInset = 8 + 22 + 8

// withLabelChips puts the workspace's labels under its row, lined up with the row's text, as chips that filter the sidebar when pressed. They sit beside the row button rather than in it, so a chip press never also opens the workspace.
func withLabelChips(cx *core.Scope, app *state.AppState, item func() protocol.Workspace, nest func() treeSlot, trigger core.Node) core.Node {
	labels := func() []protocol.WorkspaceLabel { return app.WorkspaceLabels(item()) }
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

// rowIdentityColor is the fill of a row's identity square: the workspace's tint (its own or its project's), else the colour derived from its project or title.
func rowIdentityColor(app *state.AppState, w protocol.Workspace) core.Color {
	if tint := app.WorkspaceTint(w); tint != "" {
		return theme.IdentityFill(tint)
	}
	key := w.ProjectID
	if key == "" {
		key = w.Title
	}
	return theme.IdentityFill(theme.DeriveIdentityName(key))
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
