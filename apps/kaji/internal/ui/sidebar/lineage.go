package sidebar

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// treeIndent is how far each nesting level moves a workspace row right; it is also the width of the disclosure slot every row of a section with nested workspaces keeps, so rows of one level line up whether or not they hold nested workspaces.
const treeIndent = 16

// treeSlot is a workspace row's place in its section's tree: its nesting depth, its number of nested workspaces, and whether the section nests any workspace at all.
type treeSlot struct {
	Depth, Children int
	Nested          bool
}

// treeRow indents a workspace row by its nesting depth and puts a disclosure before it when nested workspaces hang under it (Orca parent workspaces).
func treeRow(cx *core.Scope, app *state.AppState, item func() protocol.Workspace, slot func() treeSlot, row core.Node) core.Node {
	colors := ui.ColorsOf(cx)
	sh := app.Shell
	collapsed := func() bool { return sh.SectionCollapsed(state.WorkspaceTreeKey(item().ID)) }
	toggleLabel := func() string {
		if collapsed() {
			return locales.SidebarExpandNested(cx)
		}
		return locales.SidebarCollapseNested(cx)
	}
	return core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, MinWidth: core.Pt(0)},
		Children: []core.Node{
			core.View{
				Style: core.Style{FlexShrink: core.NoShrink},
				StyleFunc: func() core.Style {
					sl := slot()
					indent := sl.Depth * treeIndent
					if sl.Nested && sl.Children == 0 {
						indent += treeIndent
					}
					return core.Style{Width: core.Pt(core.Points(indent))}
				},
			},
			core.Show{
				When: func() bool { return slot().Children > 0 },
				Then: func(cx *core.Scope) core.Node {
					return motion.Button{
						TestID:    "ws-tree-toggle-" + item().ID,
						LabelFunc: toggleLabel,
						OnPress:   func(core.PressEvent) { sh.ToggleSection(state.WorkspaceTreeKey(item().ID)) },
						Style:     core.Style{Width: core.Pt(treeIndent), Height: core.Pt(22), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, FlexShrink: core.NoShrink},
						Children: []core.Node{
							core.Dynamic(func(cx *core.Scope) core.Node {
								icon := lucide.ChevronDown
								if collapsed() {
									icon = lucide.ChevronRight
								}
								return theme.Icon(icon, 12, colors.Faint)
							}),
						},
					}
				},
			},
			row,
		},
	}
}

// provenanceBadge marks a workspace that did not come from the app on this kind of device with a small icon whose tooltip says where it came from (Orca workspace provenance hover).
func provenanceBadge(cx *core.Scope, app *state.AppState, item func() protocol.Workspace, summary func() wsSessionSummary, quiet func() core.Color) core.Node {
	wsID := core.Untracked(cx, item).ID
	provenance := core.NewMemo(cx, func() protocol.WorkspaceProvenance {
		return provenanceOfSummary(item(), summary())
	}).Get
	return core.Show{
		When: func() bool { return provenance() != protocol.ProvenanceUser },
		Then: func(cx *core.Scope) core.Node {
			return ui.Tooltip{
				TestID:   "ws-provenance-" + wsID,
				TextFunc: func() string { return provenanceTextFromSummary(cx, app, item(), summary()) },
				Style:    core.Style{FlexShrink: core.NoShrink},
				Trigger: core.Dynamic(func(cx *core.Scope) core.Node {
					return theme.Icon(provenanceIcon(provenance()), 11, quiet)
				}),
			}
		},
	}
}

func provenanceIcon(p protocol.WorkspaceProvenance) func() *core.SVG {
	switch p {
	case protocol.ProvenanceCLI:
		return lucide.SquareTerminal
	case protocol.ProvenanceMCPSession:
		return lucide.Bot
	case protocol.ProvenanceOtherClient:
		return lucide.Smartphone
	case protocol.ProvenanceSchedule:
		return lucide.Clock
	case protocol.ProvenanceArena:
		return lucide.GitFork
	}
	return lucide.AppWindow
}
