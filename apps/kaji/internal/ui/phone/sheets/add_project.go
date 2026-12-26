package sheets

import (
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	formdata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/modals/forms"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// AddProjectForm is what the add project dialog and its phone sheet share.
type AddProjectForm struct {
	Folder, Repo, CloneDir, Parent, Name *core.Signal[string]
	Github                               *formdata.GitHubImport
	Err                                  func() string
	Busy                                 func() bool
	Tabs                                 func() []ui.Option[string]
	SetTab                               func(string)
	// tab is what shows on one of the tabs.
	Tab         func(id string, build func(cx *core.Scope) core.Node) core.Node
	Submit      func()
	SubmitLabel func() string
	Close       func()
	// added runs once suggested folders have become projects.
	Added func()
}

// AddProjectSheet is addProjectDialog on a phone.
func AddProjectSheet(cx *core.Scope, app *state.AppState, f AddProjectForm) core.Node {
	sh := app.Shell
	blank := func(s *core.Signal[string]) bool { return strings.TrimSpace(s.Get()) == "" }
	submit := func(cx *core.Scope) core.Node {
		return sheetEnd(phone.Button{TestID: "add-project-submit", Kind: phone.Primary, Text: f.SubmitLabel, Busy: f.Busy, OnPress: f.Submit, Disabled: func() bool {
			switch sh.AddProjectTab.Get() {
			case state.AddProjectGitHub:
				return f.Github.Repo() == "" || !phone.Online(app)
			case state.AddProjectClone:
				return blank(f.Repo) || !phone.Online(app)
			case state.AddProjectNewFolder:
				return blank(f.Name) || !phone.Online(app)
			}
			return blank(f.Folder) || !phone.Online(app)
		}})
	}
	return phone.Sheet{TestID: "add-project-dialog", Open: sh.AddProjectOpen.Get, OnClose: f.Close, Title: func() string { return locales.ShellAddProject(cx) }, Children: []core.Node{
		sheetPart(phone.TabStrip(cx, "add-project-tabs", f.Tabs, sh.AddProjectTab.Get, f.SetTab)),
		f.Tab(state.AddProjectFolder, func(cx *core.Scope) core.Node {
			return core.Group{
				sheetPath{App: app, TestID: "add-project-path", Label: func() string { return locales.ProjectsPath(cx) }, Value: f.Folder},
				sheetError(cx, f.Err),
				// The suggestions are for whoever has not named a folder, and bring their own action.
				core.Show{When: func() bool { return blank(f.Folder) }, Then: func(cx *core.Scope) core.Node { return projectSuggestions(cx, app, f.Added) }, Else: submit},
			}
		}),
		f.Tab(state.AddProjectGitHub, func(cx *core.Scope) core.Node {
			return core.Group{
				githubView(f.Github, cx),
				sheetError(cx, f.Err),
				core.Show{When: func() bool { return f.Github.Status.Get().Connected }, Then: submit},
			}
		}),
		f.Tab(state.AddProjectClone, func(cx *core.Scope) core.Node {
			hits, pick := shellkit.RepoHits(cx, app, f.Repo)
			colors := phone.ColorsOf(cx)
			return core.Group{
				sheetPart(phone.Field{TestID: "add-project-repo", Exact: true, Value: f.Repo.Get, OnChange: f.Repo.Set, Placeholder: func() string { return locales.ShellRepoPlaceholder(cx) }}),
				core.Show{When: func() bool { return len(hits()) > 0 }, Then: func(cx *core.Scope) core.Node {
					return core.View{TestID: "add-project-repo-suggestions", Children: []core.Node{
						core.Each(hits, func(r protocol.ForgeRepoSummary) string { return r.FullName }, func(cx *core.Scope, r func() protocol.ForgeRepoSummary, _ func() int) core.Node {
							name := core.Untracked(cx, r).FullName
							return core.Group{choiceRow(cx, "add-project-repo-hit-"+name, theme.Icon(lucide.GitBranch, 21, colors.Muted), func() string { return r().FullName }, func() string { return r().Description }, phone.TypeMeta, nil, func() { pick(name) }), phone.Hairline(cx, phone.LabelEdge)}
						}),
					}}
				}},
				sheetPath{App: app, TestID: "add-project-clone-dir", Label: func() string { return locales.ShellCloneIntoPlaceholder(cx) }, Value: f.CloneDir},
				sheetError(cx, f.Err),
				submit(cx),
			}
		}),
		f.Tab(state.AddProjectNewFolder, func(cx *core.Scope) core.Node {
			return core.Group{
				sheetPart(phone.Field{TestID: "add-project-name", Exact: true, Value: f.Name.Get, OnChange: f.Name.Set, Placeholder: func() string { return locales.ProjectsName(cx) }}),
				sheetPath{App: app, TestID: "add-project-parent", Label: func() string { return locales.ShellParentFolder(cx) }, Value: f.Parent},
				sheetError(cx, f.Err),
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
