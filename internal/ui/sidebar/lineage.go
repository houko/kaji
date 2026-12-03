package sidebar

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/locales"
	"github.com/yldm/kaji/pkg/protocol"
)

// treeIndent is how far each nesting level moves a workspace row right; it matches the disclosure button, so nested rows line up under their parent's content.
const treeIndent = 16

// treeRow indents a workspace row by its nesting depth and puts a disclosure before it when nested workspaces hang under it (Orca parent workspaces). nest reports the row's depth and its number of nested workspaces.
func treeRow(cx *core.Scope, app *state.AppState, item func() protocol.Workspace, nest func() (int, int), row core.Node) core.Node {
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
					depth, _ := nest()
					return core.Style{Width: core.Pt(core.Points(depth * treeIndent))}
				},
			},
			core.Show{
				When: func() bool { _, n := nest(); return n > 0 },
				Then: func(cx *core.Scope) core.Node {
					return base.Button{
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
								return ui.Icon(icon, 12, colors.Faint)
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
func provenanceBadge(cx *core.Scope, app *state.AppState, item func() protocol.Workspace) core.Node {
	colors := ui.ColorsOf(cx)
	provenance := func() protocol.WorkspaceProvenance { return item().Provenance(app.Agents.Get()) }
	return core.Show{
		When: func() bool { return provenance() != protocol.ProvenanceUser },
		Then: func(cx *core.Scope) core.Node {
			return ui.Tooltip{
				TestID:   "ws-provenance-" + item().ID,
				TextFunc: func() string { return state.WorkspaceProvenanceText(cx, item(), app.Agents.Get()) },
				Style:    core.Style{FlexShrink: core.NoShrink},
				Trigger: core.Dynamic(func(cx *core.Scope) core.Node {
					return ui.Icon(provenanceIcon(provenance()), 11, colors.Faint)
				}),
			}
		},
	}
}

func provenanceIcon(p protocol.WorkspaceProvenance) func() *core.SVG {
	switch p {
	case protocol.ProvenanceCLI:
		return lucide.SquareTerminal
	case protocol.ProvenanceMCPAgent:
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
