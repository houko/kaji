package workspace

import (
	"strconv"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// mobileHeader is the phone's workspace header, one row: back, the title, its status glyph, the diff stat, Design and the tools menu. The main view is always the chat (workspace.go); openSheet shows a pane as a sheet over it.
func mobileHeader(cx *core.Scope, app *state.AppState, paneMeta func(state.PaneKind) (func() *core.SVG, func() string), openSheet func(state.PaneKind)) core.Node {
	colors := ui.ColorsOf(cx)
	diffStat := func() string {
		st := app.CheckoutStatus.Get()
		if st == nil {
			return ""
		}
		out := ""
		if st.Additions > 0 {
			out = "+" + strconv.Itoa(st.Additions)
		}
		if st.Deletions > 0 {
			if out != "" {
				out += " "
			}
			out += "−" + strconv.Itoa(st.Deletions)
		}
		return out
	}
	return core.View{
		TestID: "mobile-workspace-header",
		Style:  core.Style{Padding: core.Edges{Top: 4, Right: 8, Bottom: 6, Left: 4}, Borders: core.Edges{Bottom: 1}, Gap: 2, FlexShrink: core.NoShrink},
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Surface(), BorderColors: core.EdgeColors{Bottom: colors.Line()}}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, MinWidth: core.Pt(0)},
				Children: []core.Node{
					motion.IconButton{
						TestID:    "btn-mobile-back",
						Icon:      lucide.ChevronLeft,
						Size:      32,
						LabelFunc: func() string { return locales.ShellBack(cx) },
						OnPress:   func() { app.Shell.MobileBack() },
					},
					shellkit.TintBar(cx, "ws-header-tint", headerTint(app)),
					core.Text{
						TestID: "mobile-workspace-title",
						ContentFunc: func() string {
							if ws := app.SelectedWorkspace(); ws != nil {
								return ws.Title
							}
							return ""
						},
						MaxLines:  1,
						Style:     core.Style{FontSize: 15, FontWeight: core.FontWeightSemibold, FlexShrink: core.Shrink(1)},
						StyleFunc: ui.Colored(colors.Text),
					},
					headerStatusGlyph(cx, app),
					core.View{Style: core.Style{FlexGrow: 1}},
					core.Show{
						When: func() bool { return diffStat() != "" },
						Then: func(cx *core.Scope) core.Node {
							return motion.Action{
								TestID:    "ws-mobile-review",
								TextFunc:  diffStat,
								LabelFunc: func() string { return locales.PaneDiff(cx) + " " + diffStat() },
								Variant:   ui.ButtonOutline,
								Size:      ui.SizeSmall,
								TextStyle: core.Style{FontFamily: ui.Mono},
								OnPress:   func() { openSheet(state.PaneDiff) },
							}
						},
					},
					motion.Action{
						TestID:   "ws-mobile-design",
						Icon:     lucide.PencilRuler,
						TextFunc: func() string { return locales.PaneDesign(cx) },
						Variant:  ui.ButtonGhost, Size: ui.SizeSmall,
						OnPress: func() { openSheet(state.PaneDesign) },
					},
					mobileMoreMenu(cx, app, paneMeta, openSheet, diffStat),
				},
			},
		},
	}
}

// mobileMoreMenu opens the remaining panes and workspace actions.
func mobileMoreMenu(cx *core.Scope, app *state.AppState, paneMeta func(state.PaneKind) (func() *core.SVG, func() string), openSheet func(state.PaneKind), diffStat func() string) core.Node {
	open := core.NewSignal(cx, false)
	closeThen := func(run func()) func() {
		return func() {
			open.Set(false)
			run()
		}
	}
	pane := func(kind state.PaneKind) core.Node {
		icon, label := paneMeta(kind)
		return motion.MenuItem{TestID: "ws-mobile-pane-" + string(kind), TextFunc: label, Icon: icon, OnSelect: closeThen(func() { openSheet(kind) })}
	}
	items := []core.Node{
		mobileBranchSubmenu(cx, app, closeThen, openSheet),
		core.Show{
			When: func() bool { return diffStat() == "" },
			Then: func(cx *core.Scope) core.Node { return pane(state.PaneDiff) },
		},
		pane(state.PaneGit),
		pane(state.PaneTerminal),
		pane(state.PaneEditor),
		motion.MenuItem{TestID: "ws-mobile-files", TextFunc: func() string { return locales.PaneFiles(cx) }, Icon: lucide.FolderTree, OnSelect: closeThen(func() { app.ExplorerOpen.Set(true) })},
		pane(state.PaneBrowser),
		pane(state.PaneScripts),
		ui.MenuSeparator{},
	}
	return motion.Menu{
		TestID:       "ws-mobile-more",
		Open:         open.Get,
		OnOpenChange: func(o bool, _ base.Reason) { open.Set(o) },
		LabelFunc:    func() string { return locales.WorkspaceHeaderMore(cx) },
		Trigger:      ui.Button{Icon: lucide.LayoutGrid, Variant: ui.ButtonGhost, Size: ui.SizeSmall, LabelFunc: func() string { return locales.WorkspaceHeaderMore(cx) }},
		Children:     append(items, workspaceMenuItems(cx, app, closeThen)...),
	}
}

// mobileBranchSubmenu is the tools menu's Branch, shown in a git checkout: the branches to switch to, then New branch, which opens the PR pane's form as a sheet. Its title is fixed, so the open submenu does not rebuild when the branch changes (https://github.com/nsgo-dev/nsgo/issues/3362).
func mobileBranchSubmenu(cx *core.Scope, app *state.AppState, closeThen func(func()) func(), openSheet func(state.PaneKind)) core.Node {
	return core.Show{
		When: func() bool {
			st := app.CheckoutStatus.Get()
			return st != nil && st.Branch != ""
		},
		Then: func(cx *core.Scope) core.Node {
			return motion.Submenu{
				TestID: "ws-mobile-branch",
				Text:   locales.GitBranch(cx),
				Icon:   lucide.GitBranch,
				Back:   locales.ShellBack(cx),
				Children: []core.Node{
					core.Each(app.GitBranches.Get, func(b string) string { return b },
						func(cx *core.Scope, item func() string, _ func() int) core.Node {
							br := item()
							return motion.MenuItem{
								TestID:   "ws-mobile-branch-" + br,
								Text:     br,
								Icon:     lucide.GitBranch,
								Checked:  func() bool { st := app.CheckoutStatus.Get(); return st != nil && st.Branch == br },
								OnSelect: closeThen(func() { app.SwitchWorkspaceBranch(br, false) }),
							}
						}),
					ui.MenuSeparator{},
					motion.MenuItem{
						TextFunc: func() string { return locales.GitNewBranch(cx) },
						Icon:     lucide.Plus,
						OnSelect: closeThen(func() { openSheet(state.PaneGit) }),
					},
				},
			}
		},
	}
}

// paneSheet shows the active pane as a full-screen sheet over the main view while shown, with the attention slot at its foot so what waits on the user stays in reach. Closing it returns the main view's pane to the active one.
func paneSheet(cx *core.Scope, app *state.AppState, shown func() bool, radioOpen *core.Signal[bool], render func(state.PaneKind) core.Node, paneMeta func(state.PaneKind) (func() *core.SVG, func() string), closeSheet func()) core.Node {
	colors := ui.ColorsOf(cx)
	// Keep the outgoing pane and its title stable while the chat regains focus underneath.
	current := core.NewSignal(cx, app.ActivePane.GetUntracked())
	cx.Effect(func() {
		if shown() {
			current.Set(app.ActivePane.Get())
		}
	})
	label := func() string { _, l := paneMeta(current.Get()); return l() }
	return motion.Sheet{
		TestID:    "pane-sheet",
		Open:      shown,
		LabelFunc: label,
		OnClose:   closeSheet,
		Style:     core.Style{Height: core.Pct(100), Padding: core.Edges{Top: 8}, Gap: 0},
		Children: []core.Node{
			motion.Sky(colors.Accent),
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(6, 12), Borders: core.Edges{Bottom: 1}, FlexShrink: core.NoShrink},
				StyleFunc: func() core.Style {
					return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}}
				},
				Children: []core.Node{
					core.Dynamic(func(cx *core.Scope) core.Node {
						kind := current.Get()
						model := "pane-" + string(kind)
						if kind == state.PaneAgentChat || kind == state.PaneSideChat {
							model = "pane-chat"
						}
						children := []core.Node{motion.Miniature(model, 44, 38), ui.Textf(label, 15, ui.Semibold, colors.Accent)}
						style := core.Style{Direction: core.Row, Gap: 8, AlignItems: core.AlignCenter, MinHeight: core.Pt(44)}
						switch kind {
						case state.PaneDiff, state.PaneGit, state.PaneTerminal, state.PaneEditor:
							children = append(children, ui.IconOf(func() *core.SVG {
								if radioOpen.Get() {
									return lucide.ChevronUp()
								}
								return lucide.ChevronDown()
							}, 16, colors.Accent))
							return motion.Button{TestID: "radio-instrument", LabelFunc: label, Expanded: radioOpen.Get, OnPress: func(core.PressEvent) { radioOpen.Update(func(was bool) bool { return !was }) }, Style: style, Children: children}
						}
						return core.View{Style: style, Children: children}
					}),
					core.View{Style: core.Style{FlexGrow: 1}},
					motion.IconButton{
						TestID:    "pane-sheet-close",
						Icon:      lucide.X,
						Size:      30,
						LabelFunc: func() string { return locales.ActionClose(cx) },
						OnPress:   closeSheet,
					},
				},
			},
			core.View{
				Style:    core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
				Children: []core.Node{paneSwitch(current.Get, render)},
			},
			core.View{
				Style:    core.Style{AlignItems: core.AlignCenter, Padding: core.Edges{Top: 6, Right: 12, Left: 12}, FlexShrink: core.NoShrink},
				Children: []core.Node{AttentionSlot(cx, app)},
			},
		},
	}
}
