package modals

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
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// gitHubPoll is how often the dialog asks the host whether the user has entered the code on GitHub.
const gitHubPoll = 2 * time.Second

// gitHubImport is the GitHub tab of the add project dialog: the host's sign-in, and which of its repositories to import.
type gitHubImport struct {
	app *state.AppState
	cx  *core.Scope

	status *core.Signal[protocol.GitHubStatus]
	// loaded is set once the host said whether it is signed in.
	loaded *core.Signal[bool]
	// failed is why the host could not be asked, or refused.
	failed                 *core.Signal[string]
	busy                   *core.Signal[bool]
	clientID, query, chose *core.Signal[string]
	// choseURL is the address GitHub gave for the chosen repository.
	choseURL string
	repos    func() shellkit.GitHubRepos

	timer *time.Timer
	// asked counts the requests, so that only the last answer counts.
	asked int
}

func newGitHubImport(cx *core.Scope, app *state.AppState) *gitHubImport {
	g := &gitHubImport{
		app: app, cx: cx,
		status:   core.NewSignalFunc(cx, protocol.GitHubStatus{}, nil),
		loaded:   core.NewSignal(cx, false),
		failed:   core.NewSignal(cx, ""),
		busy:     core.NewSignal(cx, false),
		clientID: core.NewSignal(cx, ""),
		query:    core.NewSignal(cx, ""),
		chose:    core.NewSignal(cx, ""),
	}
	g.repos = shellkit.SearchGitHubRepos(cx, app, g.query.Get, func() bool { return g.showing() && g.status.Get().Connected })
	cx.Effect(func() {
		showing := g.showing()
		app.ActiveHostID.Get()
		cx.Untrack(func() {
			g.stop()
			if !showing {
				return
			}
			g.loaded.Set(false)
			g.status.Set(protocol.GitHubStatus{})
			g.chose.Set("")
			g.call(func(context.Context, *client.Client) error { return nil })
		})
	})
	// The host forgets a token that GitHub no longer accepts, so its sign-in has changed.
	cx.Effect(func() {
		if g.repos().Err != nil {
			cx.Untrack(func() { g.call(func(context.Context, *client.Client) error { return nil }) })
		}
	})
	// A host without the feature has no such tab.
	cx.Effect(func() {
		if app.ConnStatus.Get() == "connected" && !app.ServerInfo.Get().Features.ProjectImport && app.Shell.AddProjectTab.Get() == state.AddProjectGitHub {
			app.Shell.AddProjectTab.Set(state.AddProjectFolder)
		}
	})
	cx.Cleanup(g.stop)
	return g
}

func (g *gitHubImport) showing() bool {
	return g.app.Shell.AddProjectOpen.Get() && g.app.Shell.AddProjectTab.Get() == state.AddProjectGitHub && g.app.ConnStatus.Get() == "connected"
}

// stop ends the polling and drops the answer still on its way.
func (g *gitHubImport) stop() {
	g.asked++
	g.busy.Set(false)
	if g.timer != nil {
		g.timer.Stop()
	}
}

// call runs do on the host and then shows how its sign-in stands, again and again while that waits for the user.
func (g *gitHubImport) call(do func(context.Context, *client.Client) error) {
	cl := g.app.Client()
	if cl == nil {
		return
	}
	g.stop()
	mine := g.asked
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
		defer cancel()
		err := do(ctx, cl)
		st, statusErr := cl.GitHubStatus(ctx)
		if err == nil {
			err = statusErr
		}
		g.cx.Post(func() {
			if g.asked != mine {
				return
			}
			g.busy.Set(false)
			g.failed.Set("")
			if err != nil {
				g.failed.Set(err.Error())
			}
			if statusErr == nil {
				g.status.Set(st)
				g.loaded.Set(true)
			}
			if g.status.GetUntracked().Pending != nil {
				g.timer = time.AfterFunc(gitHubPoll, func() {
					g.cx.Post(func() {
						if g.asked == mine {
							g.call(func(context.Context, *client.Client) error { return nil })
						}
					})
				})
			}
		})
	}()
}

// act is call for a button.
func (g *gitHubImport) act(do func(context.Context, *client.Client) error) {
	if g.busy.GetUntracked() {
		return
	}
	g.call(do)
	g.busy.Set(true)
}

func (g *gitHubImport) canSignIn() bool {
	st := g.status.Get()
	return g.loaded.Get() && st.Pending == nil && (st.ClientID != "" || strings.TrimSpace(g.clientID.Get()) != "")
}

func (g *gitHubImport) signIn() {
	id := strings.TrimSpace(g.clientID.GetUntracked())
	g.act(func(ctx context.Context, cl *client.Client) error {
		_, err := cl.GitHubConnectStart(ctx, id)
		return err
	})
}

func (g *gitHubImport) cancel() {
	g.act(func(ctx context.Context, cl *client.Client) error { return cl.GitHubConnectCancel(ctx) })
}

func (g *gitHubImport) signOut() {
	g.chose.Set("")
	g.act(func(ctx context.Context, cl *client.Client) error { return cl.GitHubDisconnect(ctx) })
}

// openGitHub puts the code on the clipboard and opens the page that asks for it.
func (g *gitHubImport) openGitHub() {
	if p := g.status.GetUntracked().Pending; p != nil {
		g.cx.SetClipboard(p.UserCode)
		g.cx.OpenURL(p.VerificationURL, nil)
	}
}

// repo is what to import: the chosen repository, or the one named in the search field, which can belong to anyone.
func (g *gitHubImport) repo() string {
	if !g.status.Get().Connected {
		return ""
	}
	if r := g.chose.Get(); r != "" {
		return r
	}
	if q := strings.TrimSpace(g.query.Get()); strings.Contains(q, "/") && !strings.ContainsAny(q, " \t") && !strings.HasSuffix(q, "/") {
		return q
	}
	return ""
}

// address is where repo is cloned from.
func (g *gitHubImport) address() string {
	if g.chose.GetUntracked() != "" && g.choseURL != "" {
		return g.choseURL
	}
	return g.repo()
}

func (g *gitHubImport) choose(r protocol.ForgeRepoSummary) {
	g.choseURL = r.CloneURL
	g.chose.Set(r.FullName)
}

func (g *gitHubImport) search(q string) {
	g.chose.Set("")
	g.query.Set(q)
}

func (g *gitHubImport) clear() {
	g.chose.Set("")
	g.query.Set("")
}

func (g *gitHubImport) needsClientID() bool { return g.status.Get().ClientID == "" }

func (g *gitHubImport) userCode() string {
	if p := g.status.Get().Pending; p != nil {
		return p.UserCode
	}
	return ""
}

// problem is what kept the sign-in or the list of repositories from working.
func (g *gitHubImport) problem() string {
	if f := g.failed.Get(); f != "" {
		return f
	}
	if err := g.repos().Err; err != nil {
		return err.Error()
	}
	return g.status.Get().Error
}

// summary is what stands below the repositories.
func (g *gitHubImport) summary(cx *core.Scope) string {
	r := g.repos()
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
func (g *gitHubImport) detail(cx *core.Scope, r protocol.ForgeRepoSummary) string {
	if !r.Private {
		return r.Description
	}
	if r.Description == "" {
		return locales.ShellGithubPrivate(cx)
	}
	return locales.ShellGithubPrivate(cx) + " · " + r.Description
}

// states shows the part for how the sign-in stands.
func (g *gitHubImport) states(loading, signedOut, pending, signedIn func(cx *core.Scope) core.Node) core.Node {
	return core.Group{
		core.Show{When: func() bool { return !g.loaded.Get() && g.failed.Get() == "" }, Then: loading},
		core.Show{When: func() bool { st := g.status.Get(); return g.loaded.Get() && !st.Connected && st.Pending == nil }, Then: signedOut},
		core.Show{When: func() bool { return g.userCode() != "" }, Then: pending},
		core.Show{When: func() bool { st := g.status.Get(); return st.Connected && st.Pending == nil }, Then: signedIn},
	}
}

// view is the tab on a desktop.
func (g *gitHubImport) view(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	note := func(text func() string) core.Node { return theme.Textf(text, 12.5, ui.Regular, colors.Muted) }
	return core.View{TestID: "add-project-github", Style: core.Style{Gap: 12}, Children: []core.Node{
		g.states(func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Padding: core.All(24), AlignItems: core.AlignCenter}, Children: []core.Node{ui.Spinner{Size: 20, LineWidth: 2, Tint: colors.Muted}}}
		}, func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Gap: 12}, Children: []core.Node{
				note(func() string { return locales.ShellGithubIntro(cx) }),
				core.Show{When: g.needsClientID, Then: func(cx *core.Scope) core.Node {
					return core.View{Style: core.Style{Gap: 6}, Children: []core.Node{
						modalField(cx, func() string { return locales.ShellGithubClientId(cx) }, "", motion.Input{
							TestID: "add-project-github-client-id", Value: g.clientID.Get, OnChange: g.clientID.Set,
							LabelFunc: func() string { return locales.ShellGithubClientId(cx) },
						}),
						note(func() string { return locales.ShellGithubClientIdHint(cx) }),
					}}
				}},
				core.View{Style: core.Style{Direction: core.Row}, Children: []core.Node{motion.Action{
					TestID: "add-project-github-sign-in", Icon: lucide.LogIn, TextFunc: func() string { return locales.ShellGithubSignIn(cx) },
					Variant: ui.ButtonPrimary, Busy: g.busy.Get, Disabled: func() bool { return !g.canSignIn() }, OnPress: g.signIn,
				}}},
			}}
		}, func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Gap: 12}, Children: []core.Node{
				note(func() string { return locales.ShellGithubCode(cx) }),
				core.Text{TestID: "add-project-github-code", ContentFunc: g.userCode, Selectable: core.SelectableOn, Style: core.Style{FontSize: 26, FontFamily: ui.Mono, FontWeight: ui.Semibold}, StyleFunc: theme.Colored(colors.Text)},
				core.View{Style: core.Style{Direction: core.Row, Gap: 8, AlignItems: core.AlignCenter}, Children: []core.Node{
					motion.Action{TestID: "add-project-github-open", Icon: lucide.ExternalLink, TextFunc: func() string { return locales.ShellGithubCopyOpen(cx) }, Variant: ui.ButtonPrimary, OnPress: g.openGitHub},
					motion.Action{TestID: "add-project-github-cancel", TextFunc: func() string { return locales.ShellGithubCancel(cx) }, Variant: ui.ButtonOutline, OnPress: g.cancel},
				}},
				note(func() string { return locales.ShellGithubWaiting(cx) }),
			}}
		}, func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Gap: 10}, Children: []core.Node{
				core.View{Style: core.Style{Direction: core.Row, Gap: 8, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween}, Children: []core.Node{
					note(func() string { return locales.ShellGithubSignedIn(cx, g.status.Get().Login) }),
					motion.Action{TestID: "add-project-github-sign-out", TextFunc: func() string { return locales.ShellGithubSignOut(cx) }, Size: ui.SizeSmall, Variant: ui.ButtonOutline, Busy: g.busy.Get, OnPress: g.signOut},
				}},
				motion.Input{
					TestID: "add-project-github-search", Value: g.query.Get, OnChange: g.search,
					PlaceholderFunc: func() string { return locales.ShellGithubSearch(cx) }, LabelFunc: func() string { return locales.ShellGithubSearch(cx) },
				},
				core.Scroll{TestID: "add-project-github-repos", StyleFunc: func() core.Style {
					// The dialog keeps its height while the list changes.
					return core.Style{Height: core.Pt(min(240, max(96, cx.Env().Window().Height-420))), MinHeight: core.Pt(0)}
				}, Children: []core.Node{
					core.Show{When: func() bool { return !g.repos().Loaded }, Then: func(cx *core.Scope) core.Node {
						return core.View{Style: core.Style{Padding: core.All(24), AlignItems: core.AlignCenter}, Children: []core.Node{ui.Spinner{Size: 20, LineWidth: 2, Tint: colors.Muted}}}
					}},
					core.Each(func() []protocol.ForgeRepoSummary { return g.repos().Repos }, func(r protocol.ForgeRepoSummary) string { return r.FullName }, g.row),
					core.Show{When: func() bool { return g.summary(cx) != "" }, Then: func(cx *core.Scope) core.Node {
						return core.View{Style: core.Style{Padding: core.Symmetric(8, 8)}, Children: []core.Node{note(func() string { return g.summary(cx) })}}
					}},
				}},
			}}
		}),
		core.Show{When: func() bool { return g.problem() != "" }, Then: func(cx *core.Scope) core.Node {
			return theme.Textf(g.problem, 12, ui.Regular, colors.Danger)
		}},
	}}
}

// row is a repository to choose on a desktop.
func (g *gitHubImport) row(cx *core.Scope, r func() protocol.ForgeRepoSummary, _ func() int) core.Node {
	colors := ui.ColorsOf(cx)
	name := core.Untracked(cx, r).FullName
	chosen := func() bool { return g.chose.Get() == name }
	return base.Button{
		TestID: "add-project-github-repo-" + name, LabelFunc: func() string { return name }, Selected: chosen,
		OnPress: func(core.PressEvent) { g.choose(core.Untracked(cx, r)) },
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
				core.Show{When: func() bool { return g.detail(cx, r()) != "" }, Then: func(cx *core.Scope) core.Node {
					return core.Text{ContentFunc: func() string { return g.detail(cx, r()) }, MaxLines: 1, Style: core.Style{FontSize: 11}, StyleFunc: theme.Colored(colors.Faint)}
				}},
			}},
			core.Show{When: chosen, Then: func(*core.Scope) core.Node { return theme.Icon(lucide.Check, 14, colors.Accent) }},
		},
	}
}

// phoneView is the tab in the phone's sheet.
func (g *gitHubImport) phoneView(cx *core.Scope) core.Node {
	colors := phone.ColorsOf(cx)
	note := func(text func() string) core.Node { return phone.Label(text, phone.TypeBody, colors.Muted, 0) }
	return core.Group{
		g.states(func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Padding: core.All(24), AlignItems: core.AlignCenter}, Children: []core.Node{ui.Spinner{Size: 22, LineWidth: 2, Tint: colors.Muted}}}
		}, func(cx *core.Scope) core.Node {
			return core.Group{
				sheetPart(note(func() string { return locales.ShellGithubIntro(cx) })),
				core.Show{When: g.needsClientID, Then: func(cx *core.Scope) core.Node {
					return sheetPart(
						phone.Field{TestID: "add-project-github-client-id", Mono: true, Value: g.clientID.Get, OnChange: g.clientID.Set, Placeholder: func() string { return locales.ShellGithubClientId(cx) }},
						note(func() string { return locales.ShellGithubClientIdHint(cx) }),
					)
				}},
				sheetEnd(phone.Button{TestID: "add-project-github-sign-in", Kind: phone.Primary, Text: func() string { return locales.ShellGithubSignIn(cx) }, Busy: g.busy.Get, Disabled: func() bool { return !g.canSignIn() }, OnPress: g.signIn}),
			}
		}, func(cx *core.Scope) core.Node {
			return core.Group{
				sheetPart(
					note(func() string { return locales.ShellGithubCode(cx) }),
					core.Text{TestID: "add-project-github-code", ContentFunc: g.userCode, Selectable: core.SelectableOn, Style: core.Style{FontSize: 28, FontFamily: ui.Mono, FontWeight: ui.Semibold}, StyleFunc: theme.Colored(colors.Text)},
					note(func() string { return locales.ShellGithubWaiting(cx) }),
				),
				sheetEnd(
					phone.Button{TestID: "add-project-github-open", Kind: phone.Primary, Text: func() string { return locales.ShellGithubCopyOpen(cx) }, OnPress: g.openGitHub},
					phone.Button{TestID: "add-project-github-cancel", Text: func() string { return locales.ShellGithubCancel(cx) }, OnPress: g.cancel},
				),
			}
		}, func(cx *core.Scope) core.Node {
			return core.Group{
				sheetPart(
					note(func() string { return locales.ShellGithubSignedIn(cx, g.status.Get().Login) }),
					phone.Button{TestID: "add-project-github-sign-out", Text: func() string { return locales.ShellGithubSignOut(cx) }, Busy: g.busy.Get, OnPress: g.signOut},
					phone.Field{TestID: "add-project-github-search", Exact: true, Value: g.query.Get, OnChange: g.search, Placeholder: func() string { return locales.ShellGithubSearch(cx) }},
				),
				core.View{TestID: "add-project-github-repos", Children: []core.Node{
					core.Each(func() []protocol.ForgeRepoSummary { return g.repos().Repos }, func(r protocol.ForgeRepoSummary) string { return r.FullName }, func(cx *core.Scope, r func() protocol.ForgeRepoSummary, _ func() int) core.Node {
						name := core.Untracked(cx, r).FullName
						return core.Group{
							choiceRow(cx, "add-project-github-repo-"+name, theme.Icon(lucide.GitBranch, 21, colors.Muted), func() string { return name }, func() string { return g.detail(cx, r()) }, phone.TypeMeta,
								func() bool { return g.chose.Get() == name }, func() { g.choose(core.Untracked(cx, r)) }),
							phone.Hairline(cx, phone.LabelEdge),
						}
					}),
				}},
				core.Show{When: func() bool { return g.summary(cx) != "" }, Then: func(cx *core.Scope) core.Node {
					return sheetPart(note(func() string { return g.summary(cx) }))
				}},
			}
		}),
		sheetError(cx, g.problem),
	}
}
