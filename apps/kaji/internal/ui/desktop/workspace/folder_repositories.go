package workspace

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// repositoriesOr is pane, about the workspace's checkout or the repository chosen in its folder, or the list to choose one from. Choosing another repository starts pane anew, so that no form, question or late answer of the one before stays in it.
func repositoriesOr(cx *core.Scope, app *state.AppState, testID string, pane func(*core.Scope, *state.AppState) core.Node) core.Node {
	return workspace.PerRepository(cx, app, func(cx *core.Scope) core.Node { return repositoriesPane(cx, app, testID) }, func(cx *core.Scope) core.Node { return pane(cx, app) })
}

func repositoriesCount(cx *core.Scope, app *state.AppState) func() string {
	return func() string { return locales.FolderRepositories(cx, len(app.FolderRepositories.Get().Repositories)) }
}

// repositoriesButton stands in the header where a checkout has its branch: how many repositories the folder holds, which opens their list, or before the branch the one that was chosen, which switches to another. A workspace that is a repository itself has the menu while its further folders have others.
func repositoriesButton(cx *core.Scope, app *state.AppState) core.Node {
	return core.Show{When: func() bool { return app.ActiveRepository() != "" || app.ChoosesRepositories() }, Then: func(cx *core.Scope) core.Node { return repositoryMenu(cx, app) }, Else: func(cx *core.Scope) core.Node {
		return core.Show{When: app.HoldsRepositories, Then: func(cx *core.Scope) core.Node {
			return motion.Action{TestID: "btn-folder-repositories", TextFunc: repositoriesCount(cx, app), Icon: lucide.FolderGit2, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: func() { app.OpenPane(state.PaneDiff) }}
		}}
	}}
}

func repositoryMenu(cx *core.Scope, app *state.AppState) core.Node {
	open := core.NewSignal(cx, false)
	choose := func(repository string) func() {
		return func() {
			open.Set(false)
			app.ChooseRepository(repository)
		}
	}
	return motion.Menu{
		Open:         open.Get,
		OnOpenChange: func(o bool, _ base.Reason) { open.Set(o) },
		LabelFunc:    func() string { return locales.PaneRepository(cx) },
		Trigger:      ui.Button{Style: core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}},
		Face:         headerMenuFace(cx, "btn-repository-switcher", lucide.FolderGit2, func() string { return app.RepositoryName(app.ActiveRepository()) }, nil),
		Children: []core.Node{
			core.Show{When: app.ChoosesRepositories, Then: func(cx *core.Scope) core.Node {
				return motion.MenuItem{TestID: "repository-choose-own", TextFunc: func() string { return app.RepositoryName("") }, Icon: lucide.FolderGit2, Checked: func() bool { return app.ActiveRepository() == "" }, OnSelect: choose("")}
			}},
			core.Each(func() []protocol.FolderRepository { return app.FolderRepositories.Get().Repositories }, func(r protocol.FolderRepository) string { return r.Path }, func(cx *core.Scope, item func() protocol.FolderRepository, _ func() int) core.Node {
				name := core.Untracked(cx, item).Path
				return motion.MenuItem{TestID: "repository-choose-" + name, TextFunc: func() string { return app.RepositoryName(name) }, Icon: lucide.FolderGit2, Checked: func() bool { return app.ActiveRepository() == name }, OnSelect: choose(name)}
			}),
			core.Show{When: func() bool { return !app.ChoosesRepositories() }, Then: func(cx *core.Scope) core.Node {
				return core.Group{
					ui.MenuSeparator{},
					motion.MenuItem{TestID: "repository-choose-all", TextFunc: func() string { return locales.FolderRepositoriesAll(cx) }, Icon: lucide.List, OnSelect: choose("")},
				}
			}},
		},
	}
}

// repositoryLimits says in the Git pane what a repository chosen in a folder does without, because it works on a whole workspace, and offers to make it one.
func repositoryLimits(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Show{When: func() bool { return app.ActiveRepository() != "" }, Then: func(cx *core.Scope) core.Node {
		return noticeRow("git-repository-limits",
			core.Text{ContentFunc: func() string { return locales.FolderRepositoryLimits(cx) }, Style: core.Style{FontSize: 12, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: theme.Colored(colors.Muted)},
			motion.Action{TestID: "git-repository-open", TextFunc: func() string { return locales.FolderRepositoryOpen(cx) }, Variant: ui.ButtonSecondary, Size: ui.SizeSmall, OnPress: func() { workspace.OpenRepositoryWorkspace(app) }},
		)
	}}
}

func repositoriesPane(cx *core.Scope, app *state.AppState, testID string) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{TestID: testID, Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)}, Children: []core.Node{
		core.View{
			Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8, Padding: core.Symmetric(6, 12), Borders: core.Edges{Bottom: 1}, FlexShrink: core.NoShrink},
			StyleFunc: func() core.Style { return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}} },
			Children: []core.Node{
				theme.Textf(repositoriesCount(cx, app), 12, ui.Medium, colors.Muted),
				motion.IconButton{TestID: "folder-repositories-refresh", Icon: lucide.RefreshCw, Size: 26, LabelFunc: func() string { return locales.ExplorerRefresh(cx) }, OnPress: func() { workspace.SearchRepositories(app) }},
			},
		},
		core.Scroll{TestID: "folder-repositories", Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}, Children: []core.Node{
			workspace.EachRepository(app, func(cx *core.Scope, id string, item func() protocol.FolderRepository) core.Node {
				line := func(text func() string, size core.Points, tint func() core.Color, style core.Style) core.Text {
					style.FontSize = size
					return core.Text{ContentFunc: text, MaxLines: 1, Style: style, StyleFunc: theme.Colored(tint)}
				}
				return motion.Button{
					TestID: id, LabelFunc: func() string { return workspace.RepositoryLabel(cx, app, item()) }, OnPress: func(core.PressEvent) { app.ChooseRepository(core.Untracked(cx, item).Path) },
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, Padding: core.Symmetric(9, 14), Borders: core.Edges{Bottom: 1}},
					StyleFunc: func() core.Style {
						return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}, Hover: &core.Style{Background: colors.Hover()}}
					},
					Children: []core.Node{
						theme.Icon(lucide.FolderGit2, 16, colors.Muted),
						core.View{Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Gap: 2}, Children: []core.Node{
							line(func() string { return app.RepositoryName(item().Path) }, 13, colors.Text, core.Style{FontWeight: ui.Medium}),
							line(func() string { return item().Status.Branch }, 12, colors.Muted, core.Style{}),
						}},
						line(func() string { return workspace.RepositoryStanding(cx, item().Status) }, 12, colors.Muted, core.Style{FlexShrink: core.NoShrink}),
					},
				}
			}),
			workspace.RepositoriesIncomplete(cx, app, func(text func() string) core.Node { return theme.Textf(text, 12, ui.Regular, colors.Muted) }),
		}},
	}}
}
