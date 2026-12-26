package workspace

import (
	"path/filepath"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// repositoriesOr is pane, about the workspace's checkout or the repository chosen in its folder, or the list to choose one from. Choosing another repository starts pane anew, so that no form, question or late answer of the one before stays in it.
func repositoriesOr(cx *core.Scope, app *state.AppState, testID string, pane func(*core.Scope, *state.AppState) core.Node) core.Node {
	return perRepository(cx, app, func(cx *core.Scope) core.Node { return repositoriesPane(cx, app, testID) }, func(cx *core.Scope) core.Node { return pane(cx, app) })
}

func perRepository(cx *core.Scope, app *state.AppState, list, pane func(*core.Scope) core.Node) core.Node {
	repository := core.NewMemo(cx, app.ActiveRepository)
	return core.Dynamic(func(*core.Scope) core.Node {
		repository.Get()
		return core.Show{When: app.HoldsRepositories, Then: list, Else: pane}
	})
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

// openRepositoryWorkspace opens the chosen repository as a workspace of its own, the one it has or a new one.
func openRepositoryWorkspace(app *state.AppState) {
	ws := core.Untracked(app.Scope, app.GitWorkspace)
	if ws == nil {
		return
	}
	for _, w := range app.Workspaces.GetUntracked() {
		if filepath.Clean(w.Cwd) == filepath.Clean(ws.Cwd) && !w.Archived {
			app.SelectWorkspace(w.ID)
			return
		}
	}
	app.CreateWorkspace(protocol.CreateWorkspaceRequest{Cwd: ws.Cwd})
}

// repositoryLimits says in the Git pane what a repository chosen in a folder does without, because it works on a whole workspace, and offers to make it one.
func repositoryLimits(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Show{When: func() bool { return app.ActiveRepository() != "" }, Then: func(cx *core.Scope) core.Node {
		return noticeRow("git-repository-limits",
			core.Text{ContentFunc: func() string { return locales.FolderRepositoryLimits(cx) }, Style: core.Style{FontSize: 12, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: theme.Colored(colors.Muted)},
			motion.Action{TestID: "git-repository-open", TextFunc: func() string { return locales.FolderRepositoryOpen(cx) }, Variant: ui.ButtonSecondary, Size: ui.SizeSmall, OnPress: func() { openRepositoryWorkspace(app) }},
		)
	}}
}

// phoneRepository is the line under a page's header that names the repository the page is about and goes back to the others.
func phoneRepository(cx *core.Scope, app *state.AppState) core.Node {
	return core.Show{When: func() bool { return app.ActiveRepository() != "" }, Then: func(cx *core.Scope) core.Node {
		return phoneNotice{TestID: "folder-repository-chosen", Icon: lucide.FolderGit2, Tint: phone.ColorsOf(cx).Muted, Text: func() string { return app.RepositoryName(app.ActiveRepository()) }, ActionID: "folder-repositories-all", Action: saying(cx, locales.FolderRepositoriesAll), Run: func() { app.ChooseRepository("") }}
	}}
}

func phoneRepositoryLimits(cx *core.Scope, app *state.AppState) core.Node {
	return core.Show{When: func() bool { return app.ActiveRepository() != "" }, Then: func(cx *core.Scope) core.Node {
		return phoneNotice{TestID: "git-repository-limits", Icon: lucide.Info, Tint: phone.ColorsOf(cx).Muted, Text: saying(cx, locales.FolderRepositoryLimitsPhone), ActionID: "git-repository-open", Action: saying(cx, locales.FolderRepositoryOpen), Run: func() { openRepositoryWorkspace(app) }}
	}}
}

// repositoriesIncomplete says under the list that the folder may hold more, when it was too large to search.
func repositoriesIncomplete(cx *core.Scope, app *state.AppState, text func(func() string) core.Node) core.Node {
	return core.Show{When: func() bool { return app.FolderRepositories.Get().Incomplete }, Then: func(cx *core.Scope) core.Node {
		return core.View{TestID: "folder-repositories-incomplete", Style: core.Style{Padding: core.Symmetric(10, 14)}, Children: []core.Node{text(func() string { return locales.FolderRepositoriesIncomplete(cx) })}}
	}}
}

// searchRepositories is the list's Refresh: it looks for the repositories anew and reads the folder again, which may be a repository itself by now.
func searchRepositories(app *state.AppState) {
	app.SearchRepositories()
	refreshCheckout(app)
}

func eachRepository(app *state.AppState, row func(cx *core.Scope, id string, item func() protocol.FolderRepository) core.Node) core.Node {
	return core.EachFunc(func() []protocol.FolderRepository { return app.FolderRepositories.Get().Repositories }, func(r protocol.FolderRepository) string { return r.Path }, equalFolderRepository, func(cx *core.Scope, item func() protocol.FolderRepository, _ func() int) core.Node {
		return row(cx, "folder-repository-"+core.Untracked(cx, item).Path, item)
	})
}

// equalFolderRepository compares what a row shows.
func equalFolderRepository(a, b protocol.FolderRepository) bool {
	return a.Path == b.Path && a.Status.Branch == b.Status.Branch && a.Status.ChangedFiles == b.Status.ChangedFiles && a.Status.Ahead == b.Status.Ahead && a.Status.Behind == b.Status.Behind
}

// repositoryStanding says in words how many files of a repository changed, and in arrows how far it is from its upstream.
func repositoryStanding(cx *core.Scope, st protocol.CheckoutStatus) string {
	parts := []string{locales.DiffNoChanges(cx)}
	if st.ChangedFiles > 0 {
		parts[0] = locales.FolderRepositoryChanged(cx, st.ChangedFiles)
	}
	if st.Ahead > 0 {
		parts = append(parts, "↑"+strconv.Itoa(st.Ahead))
	}
	if st.Behind > 0 {
		parts = append(parts, "↓"+strconv.Itoa(st.Behind))
	}
	return strings.Join(parts, " · ")
}

// repositoryLabel is a row as a screen reader says it, with words for the arrows.
func repositoryLabel(cx *core.Scope, app *state.AppState, r protocol.FolderRepository) string {
	parts := []string{app.RepositoryName(r.Path), r.Status.Branch, locales.DiffNoChanges(cx)}
	if r.Status.ChangedFiles > 0 {
		parts[2] = locales.FolderRepositoryChanged(cx, r.Status.ChangedFiles)
	}
	if r.Status.Ahead > 0 {
		parts = append(parts, locales.FolderRepositoryAhead(cx, r.Status.Ahead))
	}
	if r.Status.Behind > 0 {
		parts = append(parts, locales.FolderRepositoryBehind(cx, r.Status.Behind))
	}
	return strings.Join(parts, ", ")
}

func repositoriesPane(cx *core.Scope, app *state.AppState, testID string) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{TestID: testID, Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)}, Children: []core.Node{
		core.View{
			Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8, Padding: core.Symmetric(6, 12), Borders: core.Edges{Bottom: 1}, FlexShrink: core.NoShrink},
			StyleFunc: func() core.Style { return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}} },
			Children: []core.Node{
				theme.Textf(repositoriesCount(cx, app), 12, ui.Medium, colors.Muted),
				motion.IconButton{TestID: "folder-repositories-refresh", Icon: lucide.RefreshCw, Size: 26, LabelFunc: func() string { return locales.ExplorerRefresh(cx) }, OnPress: func() { searchRepositories(app) }},
			},
		},
		core.Scroll{TestID: "folder-repositories", Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}, Children: []core.Node{
			eachRepository(app, func(cx *core.Scope, id string, item func() protocol.FolderRepository) core.Node {
				line := func(text func() string, size core.Points, tint func() core.Color, style core.Style) core.Text {
					style.FontSize = size
					return core.Text{ContentFunc: text, MaxLines: 1, Style: style, StyleFunc: theme.Colored(tint)}
				}
				return motion.Button{
					TestID: id, LabelFunc: func() string { return repositoryLabel(cx, app, item()) }, OnPress: func(core.PressEvent) { app.ChooseRepository(core.Untracked(cx, item).Path) },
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
						line(func() string { return repositoryStanding(cx, item().Status) }, 12, colors.Muted, core.Style{FlexShrink: core.NoShrink}),
					},
				}
			}),
			repositoriesIncomplete(cx, app, func(text func() string) core.Node { return theme.Textf(text, 12, ui.Regular, colors.Muted) }),
		}},
	}}
}

// phoneRepositoriesOr is repositoriesOr for a phone's page.
func phoneRepositoriesOr(cx *core.Scope, app *state.AppState, kind state.PaneKind, page func(*core.Scope) core.Node) core.Node {
	return perRepository(cx, app, func(cx *core.Scope) core.Node {
		return core.View{TestID: "pane-" + string(kind), Style: phone.Fill, Children: []core.Node{
			toolHeader(cx, app, kind, phone.IconButton{TestID: "folder-repositories-refresh", Icon: lucide.RefreshCw, Label: saying(cx, locales.ExplorerRefresh), Disabled: func() bool { return !phone.Online(app) }, OnPress: func() { searchRepositories(app) }}),
			phone.OfflineBar(cx, app),
			phone.Column("folder-repositories", eachRepository(app, func(cx *core.Scope, id string, item func() protocol.FolderRepository) core.Node {
				colors := phone.ColorsOf(cx)
				return base.Button{TestID: id, LabelFunc: func() string { return repositoryLabel(cx, app, item()) }, OnPress: func(core.PressEvent) { app.ChooseRepository(core.Untracked(cx, item).Path) }, Style: core.Style{Padding: core.Symmetric(9, phone.Inset), Gap: 2}, StyleFunc: phone.Pressed(cx), Children: []core.Node{
					core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignBaseline, Gap: 10}, Children: []core.Node{
						phone.Label(func() string { return app.RepositoryName(item().Path) }, phone.TypeName.Merge(phone.Grow), colors.Text, 1),
						phone.Label(func() string { return item().Status.Branch }, phone.TypeMeta.Merge(core.Style{MaxWidth: core.Pct(45), FlexShrink: core.NoShrink}), colors.Muted, 1),
					}},
					phone.Label(func() string { return repositoryStanding(cx, item().Status) }, phone.TypeBody, colors.Muted, 1),
				}}
			}), repositoriesIncomplete(cx, app, func(text func() string) core.Node {
				return phone.Label(text, phone.TypeMeta, phone.ColorsOf(cx).Muted, 0)
			})),
		}}
	}, page)
}
