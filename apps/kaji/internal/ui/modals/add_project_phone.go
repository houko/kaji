package modals

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// addProjectForm is what the add project dialog and its phone sheet share.
type addProjectForm struct {
	folder, repo, cloneDir, parent, name *core.Signal[string]
	github                               *gitHubImport
	err                                  func() string
	busy                                 func() bool
	tabs                                 func() []ui.Option[string]
	setTab                               func(string)
	// tab is what shows on one of the tabs.
	tab         func(id string, build func(cx *core.Scope) core.Node) core.Node
	submit      func()
	submitLabel func() string
	close       func()
	// added runs once suggested folders have become projects.
	added func()
}

// addProjectSheet is addProjectDialog on a phone.
func addProjectSheet(cx *core.Scope, app *state.AppState, f addProjectForm) core.Node {
	sh := app.Shell
	blank := func(s *core.Signal[string]) bool { return strings.TrimSpace(s.Get()) == "" }
	submit := func(cx *core.Scope) core.Node {
		return sheetEnd(phone.Button{TestID: "add-project-submit", Kind: phone.Primary, Text: f.submitLabel, Busy: f.busy, OnPress: f.submit, Disabled: func() bool {
			switch sh.AddProjectTab.Get() {
			case state.AddProjectGitHub:
				return f.github.repo() == "" || !phone.Online(app)
			case state.AddProjectClone:
				return blank(f.repo) || !phone.Online(app)
			case state.AddProjectNewFolder:
				return blank(f.name) || !phone.Online(app)
			}
			return blank(f.folder) || !phone.Online(app)
		}})
	}
	return phone.Sheet{TestID: "add-project-dialog", Open: sh.AddProjectOpen.Get, OnClose: f.close, Title: func() string { return locales.ShellAddProject(cx) }, Children: []core.Node{
		sheetPart(phone.TabStrip(cx, "add-project-tabs", f.tabs, sh.AddProjectTab.Get, f.setTab)),
		f.tab(state.AddProjectFolder, func(cx *core.Scope) core.Node {
			return core.Group{
				sheetPath{App: app, TestID: "add-project-path", Label: func() string { return locales.ProjectsPath(cx) }, Value: f.folder},
				sheetError(cx, f.err),
				// The suggestions are for whoever has not named a folder, and bring their own action.
				core.Show{When: func() bool { return blank(f.folder) }, Then: func(cx *core.Scope) core.Node { return projectSuggestions(cx, app, f.added) }, Else: submit},
			}
		}),
		f.tab(state.AddProjectGitHub, func(cx *core.Scope) core.Node {
			return core.Group{
				f.github.phoneView(cx),
				sheetError(cx, f.err),
				core.Show{When: func() bool { return f.github.status.Get().Connected }, Then: submit},
			}
		}),
		f.tab(state.AddProjectClone, func(cx *core.Scope) core.Node {
			hits, pick := shellkit.RepoHits(cx, app, f.repo)
			colors := phone.ColorsOf(cx)
			return core.Group{
				sheetPart(phone.Field{TestID: "add-project-repo", Exact: true, Value: f.repo.Get, OnChange: f.repo.Set, Placeholder: func() string { return locales.ShellRepoPlaceholder(cx) }}),
				core.Show{When: func() bool { return len(hits()) > 0 }, Then: func(cx *core.Scope) core.Node {
					return core.View{TestID: "add-project-repo-suggestions", Children: []core.Node{
						core.Each(hits, func(r protocol.ForgeRepoSummary) string { return r.FullName }, func(cx *core.Scope, r func() protocol.ForgeRepoSummary, _ func() int) core.Node {
							name := core.Untracked(cx, r).FullName
							return core.Group{choiceRow(cx, "add-project-repo-hit-"+name, theme.Icon(lucide.GitBranch, 21, colors.Muted), func() string { return r().FullName }, func() string { return r().Description }, phone.TypeMeta, nil, func() { pick(name) }), phone.Hairline(cx, phone.LabelEdge)}
						}),
					}}
				}},
				sheetPath{App: app, TestID: "add-project-clone-dir", Label: func() string { return locales.ShellCloneIntoPlaceholder(cx) }, Value: f.cloneDir},
				sheetError(cx, f.err),
				submit(cx),
			}
		}),
		f.tab(state.AddProjectNewFolder, func(cx *core.Scope) core.Node {
			return core.Group{
				sheetPart(phone.Field{TestID: "add-project-name", Exact: true, Value: f.name.Get, OnChange: f.name.Set, Placeholder: func() string { return locales.ProjectsName(cx) }}),
				sheetPath{App: app, TestID: "add-project-parent", Label: func() string { return locales.ShellParentFolder(cx) }, Value: f.parent},
				sheetError(cx, f.err),
				submit(cx),
			}
		}),
	}}
}

// projectSuggestions is shellkit.SuggestionList on a phone: the folders sessions already ran in, to check and add at once.
func projectSuggestions(cx *core.Scope, app *state.AppState, added func()) core.Node {
	sh, colors := app.Shell, phone.ColorsOf(cx)
	picks := shellkit.NewSuggestionPicks(cx, app, added)
	some := func() bool { return len(sh.ProjectSuggestions.Get()) > 0 }
	return core.View{TestID: "add-project-suggestions", Children: []core.Node{
		core.Show{When: some, Then: func(cx *core.Scope) core.Node {
			return core.Group{
				phone.SectionHeader(cx, func() string { return locales.ShellSuggested(cx) }, nil),
				core.Each(sh.ProjectSuggestions.Get, func(s protocol.ProjectSuggestion) string { return s.RootPath }, func(cx *core.Scope, s func() protocol.ProjectSuggestion, _ func() int) core.Node {
					folder := core.Untracked(cx, s)
					return core.Group{checkRow(cx, "suggestion-check-"+folder.DisplayName, nil, func() string { return s().DisplayName }, func() string { return s().RootPath }, phone.TypeMono,
						func() bool { return picks.Checked(s()) }, func(on bool) { picks.Check(folder.RootPath, on) }), phone.Hairline(cx, phone.Inset)}
				}),
				sheetEnd(phone.Button{TestID: "suggestions-add", Kind: phone.Primary, Text: func() string { return locales.ShellAddSelected(cx, len(picks.Paths())) }, Busy: picks.Busy, Disabled: func() bool { return len(picks.Paths()) == 0 || !phone.Online(app) }, OnPress: picks.Add}),
			}
		}, Else: func(cx *core.Scope) core.Node {
			return core.Show{When: sh.ProjectSuggestionsLoading.Get, Then: func(cx *core.Scope) core.Node {
				return core.View{Style: core.Style{Padding: core.All(24), AlignItems: core.AlignCenter}, Children: []core.Node{ui.Spinner{Size: 22, LineWidth: 2, Tint: colors.Muted}}}
			}, Else: func(cx *core.Scope) core.Node {
				return sheetEnd(phone.Label(func() string { return locales.ShellNoSuggestions(cx) }, phone.TypeBody, colors.Muted, 0))
			}}
		}},
	}}
}
