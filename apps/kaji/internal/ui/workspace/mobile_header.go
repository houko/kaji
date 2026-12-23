package workspace

import (
	"strconv"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// mobileHeader is the phone's workspace header, one row: back, the title, its status glyph, the diff stat, Design and the tools menu. A tool opens as a page over the conversation (PhonePane).
func mobileHeader(cx *core.Scope, app *state.AppState) core.Node {
	colors := phone.ColorsOf(cx)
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
	return core.View{TestID: "mobile-workspace-header", Style: core.Style{FlexShrink: core.NoShrink}, Children: []core.Node{
		core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, MinHeight: core.Pt(52), MinWidth: core.Pt(0), Padding: core.Edges{Left: 4, Right: 4}}, Children: []core.Node{
			phone.IconButton{TestID: "btn-mobile-back", Icon: lucide.ChevronLeft, Size: 26, Tint: colors.Text, Label: func() string { return locales.ShellBack(cx) }, OnPress: phone.Back(cx, app)},
			core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Padding: core.Edges{Right: 6}}, Children: []core.Node{
				shellkit.TintBar(cx, "ws-header-tint", headerTint(app)),
				core.Text{
					TestID: "mobile-workspace-title",
					Role:   core.RoleHeader,
					ContentFunc: func() string {
						if ws := app.SelectedWorkspace(); ws != nil {
							return ws.Title
						}
						return ""
					},
					MaxLines:  1,
					Style:     phone.TypeName.Merge(core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}),
					StyleFunc: ui.Colored(colors.Text),
				},
				headerStatusGlyph(cx, app),
			}},
			core.Show{
				When: func() bool { return diffStat() != "" },
				Then: func(cx *core.Scope) core.Node {
					return base.Button{TestID: "ws-mobile-review", LabelFunc: func() string { return locales.PaneDiff(cx) + " " + diffStat() }, OnPress: func(core.PressEvent) { app.OpenPane(state.PaneDiff) },
						Style:     core.Style{MinWidth: core.Pt(phone.Target), MinHeight: core.Pt(phone.Target), Padding: core.Edges{Left: 6, Right: 6}, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, FlexShrink: core.NoShrink, CornerRadius: 8},
						StyleFunc: mobilePressed(cx),
						Children:  []core.Node{phone.Label(diffStat, phone.TypeMono, colors.Muted, 1)}}
				},
			},
			phone.IconButton{TestID: "ws-mobile-design", Icon: lucide.PencilRuler, Label: func() string { return locales.PaneDesign(cx) }, OnPress: func() { app.OpenPane(state.PaneDesign) }},
			mobileMoreMenu(cx, app, diffStat),
		}},
		// Not a kit hairline: that hides as the last child.
		core.View{Style: core.Style{Height: core.Pt(1)}, StyleFunc: ui.Filled(colors.Line)},
	}}
}

// mobilePressed is the pressed and focused look of the phone header's own buttons, the same as the kit's.
func mobilePressed(cx *core.Scope) func() core.Style {
	return func() core.Style {
		return core.Style{Active: &core.Style{Opacity: core.Alpha(.7)}, FocusVisible: ui.FocusRing(cx, -2)}
	}
}

// mobileMoreMenu opens the remaining panes and workspace actions.
func mobileMoreMenu(cx *core.Scope, app *state.AppState, diffStat func() string) core.Node {
	open := core.NewSignal(cx, false)
	closeThen := func(run func()) func() {
		return func() {
			open.Set(false)
			run()
		}
	}
	pane := func(kind state.PaneKind) core.Node {
		icon, label := shellkit.PaneMeta(cx, kind)
		return motion.MenuItem{TestID: "ws-mobile-pane-" + string(kind), TextFunc: label, Icon: icon, OnSelect: closeThen(func() { app.OpenPane(kind) })}
	}
	items := []core.Node{
		mobileBranchSubmenu(cx, app, closeThen),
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
		Face:         phone.MenuIcon(cx, lucide.LayoutGrid, 22, phone.Target),
		Children:     append(items, workspaceMenuItems(cx, app, closeThen)...),
	}
}

// mobileBranchSubmenu is the tools menu's Branch, shown in a git checkout: the branches to switch to, then New branch, which opens the PR pane. Its title is fixed, so the open submenu does not rebuild when the branch changes (https://github.com/nsgo-dev/nsgo/issues/3362).
func mobileBranchSubmenu(cx *core.Scope, app *state.AppState, closeThen func(func()) func()) core.Node {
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
						OnSelect: closeThen(func() { app.OpenPane(state.PaneGit) }),
					},
				},
			}
		},
	}
}
