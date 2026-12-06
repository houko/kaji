package workspace

import (
	"strconv"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/apps/kaji/internal/state"
	"github.com/yldm/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm/kaji/apps/kaji/locales"
)

// mobilePanes are the panes the phone header's picker shows in the main view.
var mobilePanes = []state.PaneKind{state.PaneChat, state.PaneDiff, state.PaneGit, state.PaneTerminal, state.PaneEditor, state.PaneBrowser, state.PaneScripts}

// mobileHeader is the phone's workspace header: back, the title, its status glyph, the diff stat that opens Review as a full-screen sheet and ⋯ on one row; the pane picker and the branch on the next. openSheet shows a pane as a sheet over the main view.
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
					ui.IconButton{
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
							return ui.Button{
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
					mobileMoreMenu(cx, app, paneMeta, openSheet),
				},
			},
			core.View{
				Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Edges{Left: 4}, MinWidth: core.Pt(0)},
				Children: []core.Node{mobilePanePicker(cx, app, paneMeta), branchMenu(cx, app)},
			},
		},
	}
}

// mobilePanePicker is [Chat ▾]: the pane the main view shows.
func mobilePanePicker(cx *core.Scope, app *state.AppState, paneMeta func(state.PaneKind) (func() *core.SVG, func() string)) core.Node {
	open := core.NewSignal(cx, false)
	items := make([]core.Node, 0, len(mobilePanes))
	for _, k := range mobilePanes {
		kind := k
		icon, label := paneMeta(kind)
		items = append(items, ui.MenuItem{
			TestID:   "mobile-tab-" + string(kind),
			TextFunc: label,
			Icon:     icon,
			Checked:  func() bool { return app.ActivePane.Get() == kind },
			OnSelect: func() {
				open.Set(false)
				app.ActivePane.Set(kind)
			},
		})
	}
	return ui.Menu{
		TestID:       "mobile-pane-switcher",
		Open:         open.Get,
		OnOpenChange: func(o bool, _ base.Reason) { open.Set(o) },
		Presentation: base.PresentSheet,
		LabelFunc:    func() string { _, l := paneMeta(app.ActivePane.Get()); return l() },
		Face: headerMenuFace(cx, "btn-mobile-pane-switcher", func() *core.SVG {
			ic, _ := paneMeta(app.ActivePane.Get())
			return ic()
		}, func() string {
			_, l := paneMeta(app.ActivePane.Get())
			return l()
		}, nil),
		Children: items,
	}
}

// mobileMoreMenu is the phone header's ⋯: PR, Terminal, Files, Browser and Scripts, each as a sheet over the main view, then the workspace's other actions.
func mobileMoreMenu(cx *core.Scope, app *state.AppState, paneMeta func(state.PaneKind) (func() *core.SVG, func() string), openSheet func(state.PaneKind)) core.Node {
	open := core.NewSignal(cx, false)
	closeThen := func(run func()) func() {
		return func() {
			open.Set(false)
			run()
		}
	}
	pane := func(kind state.PaneKind) core.Node {
		icon, label := paneMeta(kind)
		return ui.MenuItem{TestID: "ws-mobile-pane-" + string(kind), TextFunc: label, Icon: icon, OnSelect: closeThen(func() { openSheet(kind) })}
	}
	items := []core.Node{
		pane(state.PaneGit),
		pane(state.PaneTerminal),
		ui.MenuItem{TestID: "ws-mobile-files", TextFunc: func() string { return locales.PaneFiles(cx) }, Icon: lucide.FolderTree, OnSelect: closeThen(func() { app.ExplorerOpen.Set(true) })},
		pane(state.PaneBrowser),
		pane(state.PaneScripts),
		ui.MenuSeparator{},
	}
	return ui.Menu{
		TestID:       "ws-mobile-more",
		Open:         open.Get,
		OnOpenChange: func(o bool, _ base.Reason) { open.Set(o) },
		Presentation: base.PresentSheet,
		LabelFunc:    func() string { return locales.WorkspaceHeaderMore(cx) },
		Trigger:      ui.Button{Icon: lucide.Ellipsis, Variant: ui.ButtonGhost, Size: ui.SizeSmall, LabelFunc: func() string { return locales.WorkspaceHeaderMore(cx) }},
		Children:     append(items, workspaceMenuItems(cx, app, closeThen)...),
	}
}

// paneSheet shows the active pane as a full-screen sheet over the main view while shown, with the attention slot at its foot so what waits on the user stays in reach. Closing it returns the main view's pane to the active one.
func paneSheet(cx *core.Scope, app *state.AppState, shown func() bool, render func(state.PaneKind) core.Node, paneMeta func(state.PaneKind) (func() *core.SVG, func() string), closeSheet func()) core.Node {
	colors := ui.ColorsOf(cx)
	label := func() string { _, l := paneMeta(app.ActivePane.Get()); return l() }
	return core.Show{
		When: shown,
		Then: func(cx *core.Scope) core.Node {
			return ui.Sheet{
				TestID:    "pane-sheet",
				Open:      shown,
				LabelFunc: label,
				OnClose:   closeSheet,
				Style:     core.Style{Height: core.Pct(100), Padding: core.Edges{Top: 8}, Gap: 0},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(6, 12), Borders: core.Edges{Bottom: 1}, FlexShrink: core.NoShrink},
						StyleFunc: func() core.Style {
							return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}}
						},
						Children: []core.Node{
							ui.Textf(label, 15, ui.Semibold, colors.Text),
							core.View{Style: core.Style{FlexGrow: 1}},
							ui.IconButton{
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
						Children: []core.Node{paneSwitch(app.ActivePane.Get, render)},
					},
					core.View{
						Style:    core.Style{AlignItems: core.AlignCenter, Padding: core.Edges{Top: 6, Right: 12, Left: 12}, FlexShrink: core.NoShrink},
						Children: []core.Node{AttentionSlot(cx, app)},
					},
				},
			}
		},
	}
}
