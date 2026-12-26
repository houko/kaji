package sheets

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	formdata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/modals/forms"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// phoneView is the tab in the phone's sheet.
func githubView(g *formdata.GitHubImport, cx *core.Scope) core.Node {
	colors := phone.ColorsOf(cx)
	note := func(text func() string) core.Node { return phone.Label(text, phone.TypeBody, colors.Muted, 0) }
	return core.Group{
		g.States(func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Padding: core.All(24), AlignItems: core.AlignCenter}, Children: []core.Node{ui.Spinner{Size: 22, LineWidth: 2, Tint: colors.Muted}}}
		}, func(cx *core.Scope) core.Node {
			return core.Group{
				sheetPart(note(func() string { return locales.ShellGithubIntro(cx) })),
				core.Show{When: g.NeedsClientID, Then: func(cx *core.Scope) core.Node {
					return sheetPart(
						phone.Field{TestID: "add-project-github-client-id", Mono: true, Value: g.ClientID.Get, OnChange: g.ClientID.Set, Placeholder: func() string { return locales.ShellGithubClientId(cx) }},
						note(func() string { return locales.ShellGithubClientIdHint(cx) }),
					)
				}},
				sheetEnd(phone.Button{TestID: "add-project-github-sign-in", Kind: phone.Primary, Text: func() string { return locales.ShellGithubSignIn(cx) }, Busy: g.Busy.Get, Disabled: func() bool { return !g.CanSignIn() }, OnPress: g.SignIn}),
			}
		}, func(cx *core.Scope) core.Node {
			return core.Group{
				sheetPart(
					note(func() string { return locales.ShellGithubCode(cx) }),
					core.Text{TestID: "add-project-github-code", ContentFunc: g.UserCode, Selectable: core.SelectableOn, Style: core.Style{FontSize: 28, FontFamily: ui.Mono, FontWeight: ui.Semibold}, StyleFunc: theme.Colored(colors.Text)},
					note(func() string { return locales.ShellGithubWaiting(cx) }),
				),
				sheetEnd(
					phone.Button{TestID: "add-project-github-open", Kind: phone.Primary, Text: func() string { return locales.ShellGithubCopyOpen(cx) }, OnPress: g.OpenGitHub},
					phone.Button{TestID: "add-project-github-cancel", Text: func() string { return locales.ShellGithubCancel(cx) }, OnPress: g.Cancel},
				),
			}
		}, func(cx *core.Scope) core.Node {
			return core.Group{
				sheetPart(
					note(func() string { return locales.ShellGithubSignedIn(cx, g.Status.Get().Login) }),
					phone.Button{TestID: "add-project-github-sign-out", Text: func() string { return locales.ShellGithubSignOut(cx) }, Busy: g.Busy.Get, OnPress: g.SignOut},
					phone.Field{TestID: "add-project-github-search", Exact: true, Value: g.Query.Get, OnChange: g.Search, Placeholder: func() string { return locales.ShellGithubSearch(cx) }},
				),
				core.View{TestID: "add-project-github-repos", Children: []core.Node{
					core.Each(func() []protocol.ForgeRepoSummary { return g.Repos().Repos }, func(r protocol.ForgeRepoSummary) string { return r.FullName }, func(cx *core.Scope, r func() protocol.ForgeRepoSummary, _ func() int) core.Node {
						name := core.Untracked(cx, r).FullName
						return core.Group{
							choiceRow(cx, "add-project-github-repo-"+name, theme.Icon(lucide.GitBranch, 21, colors.Muted), func() string { return name }, func() string { return g.Detail(cx, r()) }, phone.TypeMeta,
								func() bool { return g.Chose.Get() == name }, func() { g.Choose(core.Untracked(cx, r)) }),
							phone.Hairline(cx, phone.LabelEdge),
						}
					}),
				}},
				core.Show{When: func() bool { return g.Summary(cx) != "" }, Then: func(cx *core.Scope) core.Node {
					return sheetPart(note(func() string { return g.Summary(cx) }))
				}},
			}
		}),
		sheetError(cx, g.Problem),
	}
}
