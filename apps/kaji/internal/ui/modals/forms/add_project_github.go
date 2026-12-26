package forms

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// gitHubPoll is how often the dialog asks the host whether the user has entered the code on GitHub.
const gitHubPoll = 2 * time.Second

// GitHubImport is the GitHub tab of the add project dialog: the host's sign-in, and which of its repositories to import.
type GitHubImport struct {
	App *state.AppState
	Cx  *core.Scope

	Status *core.Signal[protocol.GitHubStatus]
	// loaded is set once the host said whether it is signed in.
	Loaded *core.Signal[bool]
	// failed is why the host could not be asked, or refused.
	Failed                 *core.Signal[string]
	Busy                   *core.Signal[bool]
	ClientID, Query, Chose *core.Signal[string]
	// choseURL is the address GitHub gave for the chosen repository.
	choseURL string
	Repos    func() shellkit.GitHubRepos

	timer *time.Timer
	// asked counts the requests, so that only the last answer counts.
	asked int
}

func (g *GitHubImport) Showing() bool {
	return g.App.Shell.AddProjectOpen.Get() && g.App.Shell.AddProjectTab.Get() == state.AddProjectGitHub && g.App.ConnStatus.Get() == "connected"
}

// stop ends the polling and drops the answer still on its way.
func (g *GitHubImport) Stop() {
	g.asked++
	g.Busy.Set(false)
	if g.timer != nil {
		g.timer.Stop()
	}
}

// call runs do on the host and then shows how its sign-in stands, again and again while that waits for the user.
func (g *GitHubImport) Call(do func(context.Context, *client.Client) error) {
	cl := g.App.Client()
	if cl == nil {
		return
	}
	g.Stop()
	mine := g.asked
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
		defer cancel()
		err := do(ctx, cl)
		st, statusErr := cl.GitHubStatus(ctx)
		if err == nil {
			err = statusErr
		}
		g.Cx.Post(func() {
			if g.asked != mine {
				return
			}
			g.Busy.Set(false)
			g.Failed.Set("")
			if err != nil {
				g.Failed.Set(err.Error())
			}
			if statusErr == nil {
				g.Status.Set(st)
				g.Loaded.Set(true)
			}
			if g.Status.GetUntracked().Pending != nil {
				g.timer = time.AfterFunc(gitHubPoll, func() {
					g.Cx.Post(func() {
						if g.asked == mine {
							g.Call(func(context.Context, *client.Client) error { return nil })
						}
					})
				})
			}
		})
	}()
}

// act is call for a button.
func (g *GitHubImport) act(do func(context.Context, *client.Client) error) {
	if g.Busy.GetUntracked() {
		return
	}
	g.Call(do)
	g.Busy.Set(true)
}

func (g *GitHubImport) CanSignIn() bool {
	st := g.Status.Get()
	return g.Loaded.Get() && st.Pending == nil && (st.ClientID != "" || strings.TrimSpace(g.ClientID.Get()) != "")
}

func (g *GitHubImport) SignIn() {
	id := strings.TrimSpace(g.ClientID.GetUntracked())
	g.act(func(ctx context.Context, cl *client.Client) error {
		_, err := cl.GitHubConnectStart(ctx, id)
		return err
	})
}

func (g *GitHubImport) Cancel() {
	g.act(func(ctx context.Context, cl *client.Client) error { return cl.GitHubConnectCancel(ctx) })
}

func (g *GitHubImport) SignOut() {
	g.Chose.Set("")
	g.act(func(ctx context.Context, cl *client.Client) error { return cl.GitHubDisconnect(ctx) })
}

// openGitHub puts the code on the clipboard and opens the page that asks for it.
func (g *GitHubImport) OpenGitHub() {
	if p := g.Status.GetUntracked().Pending; p != nil {
		g.Cx.SetClipboard(p.UserCode)
		g.Cx.OpenURL(p.VerificationURL, nil)
	}
}

// repo is what to import: the chosen repository, or the one named in the search field, which can belong to anyone.
func (g *GitHubImport) Repo() string {
	if !g.Status.Get().Connected {
		return ""
	}
	if r := g.Chose.Get(); r != "" {
		return r
	}
	if q := strings.TrimSpace(g.Query.Get()); strings.Contains(q, "/") && !strings.ContainsAny(q, " \t") && !strings.HasSuffix(q, "/") {
		return q
	}
	return ""
}

// address is where repo is cloned from.
func (g *GitHubImport) Address() string {
	if g.Chose.GetUntracked() != "" && g.choseURL != "" {
		return g.choseURL
	}
	return g.Repo()
}

func (g *GitHubImport) Choose(r protocol.ForgeRepoSummary) {
	g.choseURL = r.CloneURL
	g.Chose.Set(r.FullName)
}

func (g *GitHubImport) Search(q string) {
	g.Chose.Set("")
	g.Query.Set(q)
}

func (g *GitHubImport) Clear() {
	g.Chose.Set("")
	g.Query.Set("")
}

func (g *GitHubImport) NeedsClientID() bool { return g.Status.Get().ClientID == "" }

func (g *GitHubImport) UserCode() string {
	if p := g.Status.Get().Pending; p != nil {
		return p.UserCode
	}
	return ""
}

// problem is what kept the sign-in or the list of repositories from working.
func (g *GitHubImport) Problem() string {
	if f := g.Failed.Get(); f != "" {
		return f
	}
	if err := g.Repos().Err; err != nil {
		return err.Error()
	}
	return g.Status.Get().Error
}

// summary is what stands below the repositories.
func (g *GitHubImport) Summary(cx *core.Scope) string {
	r := g.Repos()
	switch {
	case !r.Loaded || r.Err != nil:
		return ""
	case len(r.Repos) == 0:
		return locales.ShellGithubNone(cx)
	case r.Total > len(r.Repos):
		return locales.ShellGithubMore(cx, strconv.Itoa(len(r.Repos)), strconv.Itoa(r.Total))
	}
	return ""
}

// detail describes a repository in one line.
func (g *GitHubImport) Detail(cx *core.Scope, r protocol.ForgeRepoSummary) string {
	if !r.Private {
		return r.Description
	}
	if r.Description == "" {
		return locales.ShellGithubPrivate(cx)
	}
	return locales.ShellGithubPrivate(cx) + " · " + r.Description
}

// states shows the part for how the sign-in stands.
func (g *GitHubImport) States(loading, signedOut, pending, signedIn func(cx *core.Scope) core.Node) core.Node {
	return core.Group{
		core.Show{When: func() bool { return !g.Loaded.Get() && g.Failed.Get() == "" }, Then: loading},
		core.Show{When: func() bool { st := g.Status.Get(); return g.Loaded.Get() && !st.Connected && st.Pending == nil }, Then: signedOut},
		core.Show{When: func() bool { return g.UserCode() != "" }, Then: pending},
		core.Show{When: func() bool { st := g.Status.Get(); return st.Connected && st.Pending == nil }, Then: signedIn},
	}
}

// view is the tab on a desktop.
func (g *GitHubImport) View(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	note := func(text func() string) core.Node { return theme.Textf(text, 12.5, ui.Regular, colors.Muted) }
	return core.View{TestID: "add-project-github", Style: core.Style{Gap: 12}, Children: []core.Node{
		g.States(func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Padding: core.All(24), AlignItems: core.AlignCenter}, Children: []core.Node{ui.Spinner{Size: 20, LineWidth: 2, Tint: colors.Muted}}}
		}, func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Gap: 12}, Children: []core.Node{
				note(func() string { return locales.ShellGithubIntro(cx) }),
				core.Show{When: g.NeedsClientID, Then: func(cx *core.Scope) core.Node {
					return core.View{Style: core.Style{Gap: 6}, Children: []core.Node{
						ModalField(cx, func() string { return locales.ShellGithubClientId(cx) }, "", motion.Input{
							TestID: "add-project-github-client-id", Value: g.ClientID.Get, OnChange: g.ClientID.Set,
							LabelFunc: func() string { return locales.ShellGithubClientId(cx) },
						}),
						note(func() string { return locales.ShellGithubClientIdHint(cx) }),
					}}
				}},
				core.View{Style: core.Style{Direction: core.Row}, Children: []core.Node{motion.Action{
					TestID: "add-project-github-sign-in", Icon: lucide.LogIn, TextFunc: func() string { return locales.ShellGithubSignIn(cx) },
					Variant: ui.ButtonPrimary, Busy: g.Busy.Get, Disabled: func() bool { return !g.CanSignIn() }, OnPress: g.SignIn,
				}}},
			}}
		}, func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Gap: 12}, Children: []core.Node{
				note(func() string { return locales.ShellGithubCode(cx) }),
				core.Text{TestID: "add-project-github-code", ContentFunc: g.UserCode, Selectable: core.SelectableOn, Style: core.Style{FontSize: 26, FontFamily: ui.Mono, FontWeight: ui.Semibold}, StyleFunc: theme.Colored(colors.Text)},
				core.View{Style: core.Style{Direction: core.Row, Gap: 8, AlignItems: core.AlignCenter}, Children: []core.Node{
					motion.Action{TestID: "add-project-github-open", Icon: lucide.ExternalLink, TextFunc: func() string { return locales.ShellGithubCopyOpen(cx) }, Variant: ui.ButtonPrimary, OnPress: g.OpenGitHub},
					motion.Action{TestID: "add-project-github-cancel", TextFunc: func() string { return locales.ShellGithubCancel(cx) }, Variant: ui.ButtonOutline, OnPress: g.Cancel},
				}},
				note(func() string { return locales.ShellGithubWaiting(cx) }),
			}}
		}, func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Gap: 10}, Children: []core.Node{
				core.View{Style: core.Style{Direction: core.Row, Gap: 8, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween}, Children: []core.Node{
					note(func() string { return locales.ShellGithubSignedIn(cx, g.Status.Get().Login) }),
					motion.Action{TestID: "add-project-github-sign-out", TextFunc: func() string { return locales.ShellGithubSignOut(cx) }, Size: ui.SizeSmall, Variant: ui.ButtonOutline, Busy: g.Busy.Get, OnPress: g.SignOut},
				}},
				motion.Input{
					TestID: "add-project-github-search", Value: g.Query.Get, OnChange: g.Search,
					PlaceholderFunc: func() string { return locales.ShellGithubSearch(cx) }, LabelFunc: func() string { return locales.ShellGithubSearch(cx) },
				},
				core.Scroll{TestID: "add-project-github-repos", StyleFunc: func() core.Style {
					// The dialog keeps its height while the list changes.
					return core.Style{Height: core.Pt(min(240, max(96, cx.Env().Window().Height-420))), MinHeight: core.Pt(0)}
				}, Children: []core.Node{
					core.Show{When: func() bool { return !g.Repos().Loaded }, Then: func(cx *core.Scope) core.Node {
						return core.View{Style: core.Style{Padding: core.All(24), AlignItems: core.AlignCenter}, Children: []core.Node{ui.Spinner{Size: 20, LineWidth: 2, Tint: colors.Muted}}}
					}},
					core.Each(func() []protocol.ForgeRepoSummary { return g.Repos().Repos }, func(r protocol.ForgeRepoSummary) string { return r.FullName }, g.row),
					core.Show{When: func() bool { return g.Summary(cx) != "" }, Then: func(cx *core.Scope) core.Node {
						return core.View{Style: core.Style{Padding: core.Symmetric(8, 8)}, Children: []core.Node{note(func() string { return g.Summary(cx) })}}
					}},
				}},
			}}
		}),
		core.Show{When: func() bool { return g.Problem() != "" }, Then: func(cx *core.Scope) core.Node {
			return theme.Textf(g.Problem, 12, ui.Regular, colors.Danger)
		}},
	}}
}

// row is a repository to choose on a desktop.
func (g *GitHubImport) row(cx *core.Scope, r func() protocol.ForgeRepoSummary, _ func() int) core.Node {
	colors := ui.ColorsOf(cx)
	name := core.Untracked(cx, r).FullName
	chosen := func() bool { return g.Chose.Get() == name }
	return base.Button{
		TestID: "add-project-github-repo-" + name, LabelFunc: func() string { return name }, Selected: chosen,
		OnPress: func(core.PressEvent) { g.Choose(core.Untracked(cx, r)) },
		Style:   core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(6, 8), CornerRadius: 6, Hover: &core.Style{Background: core.RGBA(0x808080, .12)}},
		StyleFunc: func() core.Style {
			if chosen() {
				return core.Style{Background: colors.Inset()}
			}
			return core.Style{}
		},
		Children: []core.Node{
			theme.Icon(lucide.GitBranch, 13, colors.Muted),
			core.View{Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, Children: []core.Node{
				core.Text{ContentFunc: func() string { return name }, MaxLines: 1, Style: core.Style{FontSize: 12.5}, StyleFunc: theme.Colored(colors.Text)},
				core.Show{When: func() bool { return g.Detail(cx, r()) != "" }, Then: func(cx *core.Scope) core.Node {
					return core.Text{ContentFunc: func() string { return g.Detail(cx, r()) }, MaxLines: 1, Style: core.Style{FontSize: 11}, StyleFunc: theme.Colored(colors.Faint)}
				}},
			}},
			core.Show{When: chosen, Then: func(*core.Scope) core.Node { return theme.Icon(lucide.Check, 14, colors.Accent) }},
		},
	}
}
