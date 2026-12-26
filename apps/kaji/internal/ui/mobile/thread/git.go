package thread

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	basediff "github.com/nsgo-dev/nsgo/base/diff"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	reviewui "github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/review"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace/reviewdata"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// commitPrefix starts the ID of a commit's page.
const commitPrefix = "commit:"

// phoneGit is the page of commits and the pull request: how the work stands and the one step on, then the checks, what people said and the commits. Everything rarer is behind its menu.
type phoneGit struct {
	app    *state.AppState
	colors phone.Colors
	ops    *workspace.GitOps
	ship   *phoneShip
	// Each is a sheet: the menu, merging, the branches to switch to or compare with, a new branch's name, a review and the open pull requests.
	menu, merge, branches, bases, naming, review, requests *core.Signal[bool]
	name                                                   *core.Signal[string]
	open                                                   *core.Signal[[]protocol.PullRequestInfo]
	loading                                                *core.Signal[bool]
	// into is how the branch is about to be merged into its base, and merging whether that is asked.
	into    *core.Signal[string]
	merging *core.Signal[bool]
}

func phoneGitPage(cx *core.Scope, app *state.AppState) core.Node {
	sheet := func() *core.Signal[bool] { return core.NewSignal(cx, false) }
	g := &phoneGit{app: app, colors: phone.ColorsOf(cx), ops: workspace.NewGitOps(cx, app, func() { app.Scope.Post(func() { workspace.RefreshCheckout(app) }) }, ui.NewSelection(cx, false)), ship: newPhoneShip(cx, app),
		menu: sheet(), merge: sheet(), branches: sheet(), bases: sheet(), naming: sheet(), review: sheet(), requests: sheet(),
		name: core.NewSignal(cx, ""), open: core.NewSignalFunc(cx, []protocol.PullRequestInfo(nil), nil), loading: sheet(), into: core.NewSignal(cx, ""), merging: sheet()}
	return core.View{TestID: "pane-git", Style: phone.Fill, Children: []core.Node{
		toolHeader(cx, app, state.PaneGit, phone.IconButton{TestID: "git-more", Icon: lucide.Ellipsis, Label: reviewdata.Saying(cx, locales.WorkspaceHeaderMore), OnPress: func() { g.menu.Set(true) }}),
		phone.OfflineBar(cx, app),
		phoneRepository(cx, app),
		phoneRepositoryLimits(cx, app),
		phone.Column("git-page", g.standing(cx), g.checks(cx), g.activity(cx), g.commits(cx)),
		g.sheets(cx),
		g.ship.layers(cx),
	}}
}

func (g *phoneGit) offline() bool { return !phone.Online(g.app) }

// request is the change request of the branch, a blank one without any (tracked).
func (g *phoneGit) request() protocol.PullRequestInfo {
	if pr := g.app.Ship.ChangeRequest(); pr != nil {
		return *pr
	}
	return protocol.PullRequestInfo{}
}

// standing is where the work is: its pull request or its branch, what went wrong, and the next step.
func (g *phoneGit) standing(cx *core.Scope) core.Node {
	app, colors := g.app, g.colors
	return core.View{TestID: "git-standing", Style: core.Style{Margin: core.Edges{Left: phone.DeckInset, Right: phone.DeckInset, Top: 4, Bottom: 8}, Padding: core.All(14), Gap: 12}.Merge(phone.Rounded(phone.RadiusDeck)), StyleFunc: theme.Filled(colors.Surface), Children: []core.Node{
		core.Show{When: func() bool { return app.Ship.ChangeRequest() != nil }, Then: func(cx *core.Scope) core.Node {
			return core.View{Style: core.Style{Gap: 4}, Children: []core.Node{
				phoneChangeRequest(cx, app, "git-pr", func() {
					if url := core.Untracked(cx, g.request).URL; url != "" {
						cx.OpenURL(url, nil)
					}
				}),
				phone.Label(func() string { return g.request().Title }, phone.TypeBody, colors.Muted, 3),
			}}
		}},
		g.branch(cx),
		g.ship.failure(cx, 0),
		workspace.ForgeSignInHint(cx, app, g.ops.Refresh, core.Style{}),
		core.Show{When: func() bool { return !app.Ship.Next().Disabled() || app.Ship.Running() }, Then: func(cx *core.Scope) core.Node { return g.ship.button(cx) }},
	}}
}

// branch names the branch and how far it is from its upstream. It opens the ones to switch to.
func (g *phoneGit) branch(cx *core.Scope) core.Node {
	app, colors := g.app, g.colors
	name := func() string {
		if st := g.ops.Status(); st != nil {
			return st.Branch
		}
		return ""
	}
	detail := func() string {
		if app.Ship.Running() {
			return workspace.ShipProgressLabel(cx, app.Ship.Current(), app, workspace.ChangeRequestAbbrev(app))
		}
		st := g.ops.Status()
		if st == nil {
			return ""
		}
		var parts []string
		if st.Ahead > 0 {
			parts = append(parts, "↑"+strconv.Itoa(st.Ahead))
		}
		if st.Behind > 0 {
			parts = append(parts, "↓"+strconv.Itoa(st.Behind))
		}
		if next := app.Ship.Next(); app.Ship.ChangeRequest() == nil && next.Disabled() {
			parts = append(parts, next.ReasonText(locales.For(cx)))
		}
		return strings.Join(parts, " · ")
	}
	return base.Button{TestID: "git-branch-select", LabelFunc: func() string { return locales.GitBranch(cx) + ", " + name() }, Disabled: g.offline, OnPress: func(core.PressEvent) { g.branches.Set(true) },
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12, MinHeight: core.Pt(phone.Target)}, StyleFunc: phone.Pressed(cx), Children: []core.Node{
			theme.Icon(lucide.GitBranch, 21, colors.Muted),
			core.View{Style: phone.Grow, Children: []core.Node{
				phone.Label(name, phone.TypeMonoName, colors.Text, 1),
				core.Show{When: func() bool { return detail() != "" }, Then: func(*core.Scope) core.Node { return phone.Label(detail, phone.TypeMeta, colors.Muted, 1) }},
			}},
			theme.Icon(lucide.ChevronsUpDown, 17, colors.Faint),
		}}
}

// checks lists the pull request's checks, the failed ones first. A failed one opens what it printed, another its page.
func (g *phoneGit) checks(cx *core.Scope) core.Node {
	colors := g.colors
	list := core.NewMemoFunc(cx, func() []protocol.CICheck {
		order := map[string]int{"failure": 0, "pending": 1, "success": 2}
		out := slices.Clone(g.request().Checks)
		slices.SortStableFunc(out, func(a, b protocol.CICheck) int { return order[state.CheckState(a)] - order[state.CheckState(b)] })
		return out
	}, nil).Get
	return core.Show{When: func() bool { return len(list()) > 0 }, Then: func(cx *core.Scope) core.Node {
		return core.View{TestID: "git-pr-checks", Children: []core.Node{
			phone.SectionHeader(cx, reviewdata.Saying(cx, locales.GitPRChecks), func() string { return strconv.Itoa(len(list())) }),
			core.Each(list, func(c protocol.CICheck) string { return c.Name }, func(cx *core.Scope, c func() protocol.CICheck, _ func() int) core.Node {
				name, st := core.Untracked(cx, c).Name, func() string { return state.CheckState(c()) }
				return core.Group{base.Button{TestID: "git-check-" + name, LabelFunc: func() string { return name + ", " + st() }, OnPress: func(core.PressEvent) {
					switch c := core.Untracked(cx, c); {
					case state.CheckState(c) == "failure":
						g.ops.OpenCheckDetails(c)
					case c.URL != "":
						cx.OpenURL(c.URL, nil)
					}
				}, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12, MinHeight: core.Pt(48), Padding: core.Symmetric(6, phone.Inset)}, StyleFunc: phone.Pressed(cx), Children: []core.Node{
					theme.IconOf(func() *core.SVG {
						switch st() {
						case "failure":
							return lucide.CircleX()
						case "success":
							return lucide.CircleCheck()
						}
						return lucide.CircleDashed()
					}, 19, func() core.Color {
						switch st() {
						case "failure":
							return colors.Danger()
						case "success":
							return colors.Up()
						}
						return colors.Muted()
					}),
					phone.Label(func() string { return name }, phone.TypeLabel.Merge(phone.Grow), colors.Text, 2),
					phone.Push(cx),
				}}, phone.Hairline(cx, 47)}
			}),
		}}
	}}
}

// activity is what people said about the pull request, with the threads still open first.
func (g *phoneGit) activity(cx *core.Scope) core.Node {
	app, notes, colors := g.app, g.app.ReviewNotes, g.colors
	items := core.NewMemoFunc(cx, func() []protocol.PRTimelineItem {
		tl := notes.PRTimeline()
		if tl == nil {
			return nil
		}
		var out []protocol.PRTimelineItem
		for _, e := range protocol.BuildPRTimeline(tl.Items) {
			if e.Item != nil {
				out = append(out, *e.Item)
			}
		}
		return out
	}, nil).Get
	verdict := func(it protocol.PRTimelineItem) string {
		switch {
		case it.Kind != "review":
			return ""
		case it.ReviewState == "approved":
			return locales.GitPRReviewApproved(cx)
		case it.ReviewState == "changes_requested":
			return locales.GitPRReviewChangesRequested(cx)
		}
		return locales.GitPRReviewCommented(cx)
	}
	return core.Show{When: func() bool { return app.Ship.ChangeRequest() != nil }, Then: func(cx *core.Scope) core.Node {
		return core.View{TestID: "git-pr-activity", Children: []core.Node{
			core.Show{When: func() bool { return notes.UnresolvedThreads() > 0 || len(items()) > 0 || notes.PRError.Get() != "" }, Then: func(cx *core.Scope) core.Node {
				return phone.SectionHeader(cx, reviewdata.Saying(cx, locales.GitPRActivity), nil)
			}},
			core.Show{When: func() bool { return notes.PRError.Get() != "" }, Then: func(cx *core.Scope) core.Node {
				return phone.Pad(0, phone.Label(notes.PRError.Get, phone.TypeBody, colors.Danger, 0))
			}},
			core.Show{When: func() bool { return notes.UnresolvedThreads() > 0 }, Then: func(cx *core.Scope) core.Node {
				return phone.Actions(cx, phone.ActionRow{TestID: "git-pr-threads-review", Icon: lucide.MessageSquareText, Text: func() string { return locales.GitPRThreadsUnresolved(cx, notes.UnresolvedThreads()) }, Push: true, OnPress: notes.ShowThreads})
			}},
			core.Each(items, func(it protocol.PRTimelineItem) string { return it.ID }, func(cx *core.Scope, it func() protocol.PRTimelineItem, _ func() int) core.Node {
				id := core.Untracked(cx, it).ID
				return core.Group{core.View{TestID: "pr-entry-" + id, Style: core.Style{Direction: core.Row, AlignItems: core.AlignStart, Gap: 4, Padding: core.Edges{Left: phone.Inset, Right: 4, Top: 4, Bottom: 10}}, Children: []core.Node{
					core.View{Style: phone.Grow.Merge(core.Style{Gap: 2, Padding: core.Edges{Top: 8}}), Children: []core.Node{
						phone.Label(func() string {
							return strings.Join(slices.DeleteFunc([]string{it().Author, verdict(it()), workspace.MessageWhen(cx, it().CreatedAt)}, func(s string) bool { return s == "" }), " · ")
						}, phone.TypeMeta, colors.Muted, 2),
						core.Show{When: func() bool { return strings.TrimSpace(it().Body) != "" }, Then: func(cx *core.Scope) core.Node {
							return reviewui.PhoneText(cx, app, func() string { return strings.TrimSpace(it().Body) }, false, false, nil)
						}},
					}},
					phone.IconButton{TestID: "btn-pr-item-attach-" + id, Icon: lucide.MessageSquarePlus, Label: reviewdata.Saying(cx, locales.GitPRAddToChat), OnPress: func() {
						g.attach(cx, core.Untracked(cx, it).Author, id, state.PRActivityContext(core.Untracked(cx, g.request), core.Untracked(cx, it)))
					}},
				}}, phone.Hairline(cx, phone.Inset)}
			}),
		}}
	}}
}

// attach adds something of the pull request to the next message.
func (g *phoneGit) attach(cx *core.Scope, name, key, text string) {
	g.app.AttachPRContext(name, fmt.Sprintf("pr:%d:%s", core.Untracked(cx, g.request).Number, key), g.app.InRepository(text))
	g.app.NotifyInfo(locales.GitPRAddToChat(cx) + ": " + name)
}

func (g *phoneGit) commits(cx *core.Scope) core.Node {
	app, colors := g.app, g.colors
	return core.Show{When: func() bool { return len(app.GitCommits.Get()) == 0 }, Then: func(cx *core.Scope) core.Node {
		return core.Show{When: app.GitHistory.Loading.Get, Then: func(cx *core.Scope) core.Node {
			return core.View{TestID: "git-commits-loading", Style: core.Style{Padding: core.Edges{Top: 120}, AlignItems: core.AlignCenter}, Children: []core.Node{ui.Spinner{Size: 20, LineWidth: 2, Tint: colors.Muted, LabelFunc: reviewdata.Saying(cx, locales.GitCommitsLoading)}}}
		}, Else: func(cx *core.Scope) core.Node {
			return core.Show{When: func() bool { return app.GitHistory.Error.Get() != "" }, Then: func(cx *core.Scope) core.Node {
				return phone.EmptyList(cx, lucide.TriangleAlert, app.GitHistory.Error.Get, phone.Button{TestID: "git-commits-retry", Text: reviewdata.Saying(cx, locales.GitReadRetry), OnPress: app.GitHistory.Retry})
			}, Else: func(cx *core.Scope) core.Node {
				return phone.EmptyList(cx, lucide.GitCommitHorizontal, reviewdata.Saying(cx, locales.GitNoCommits))
			}}
		}}
	}, Else: func(cx *core.Scope) core.Node {
		return core.View{TestID: "git-commit-graph", Children: []core.Node{
			phone.SectionHeader(cx, reviewdata.Saying(cx, locales.GitCommits), nil),
			core.Each(app.GitCommits.Get, func(c protocol.GitCommit) string { return c.Hash }, func(cx *core.Scope, c func() protocol.GitCommit, _ func() int) core.Node {
				hash := core.Untracked(cx, c).Hash
				refs := func() string {
					var names []string
					for _, r := range c().Refs {
						names = append(names, strings.TrimPrefix(strings.TrimPrefix(r, "HEAD -> "), "tag: "))
					}
					return strings.Join(names, "  ")
				}
				return core.Group{base.Button{TestID: "git-commit-" + core.Untracked(cx, c).ShortHash, LabelFunc: func() string { return c().Subject }, OnPress: func(core.PressEvent) {
					app.Shell.OpenPhoneDetail(state.PhoneThreadDetail, commitPrefix+hash)
				}, Style: core.Style{Gap: 2, MinHeight: core.Pt(phone.Target), Padding: core.Symmetric(9, phone.Inset)}, StyleFunc: phone.Pressed(cx), Children: []core.Node{
					phone.Label(func() string { return c().Subject }, phone.TypeLabel, colors.Text, 2),
					phone.Label(func() string {
						return c().ShortHash + " · " + c().Author + " · " + workspace.MessageWhen(cx, c().Timestamp)
					}, phone.TypeMeta, colors.Faint, 1),
					core.Show{When: func() bool { return refs() != "" }, Then: func(*core.Scope) core.Node { return phone.Label(refs, phone.TypeMonoLine, colors.Muted, 1) }},
				}}, phone.Hairline(cx, phone.Inset)}
			}),
		}}
	}}
}

// row is a line of the page's menu, which closes it.
func (g *phoneGit) row(cx *core.Scope, id string, icon phone.Icon, text func(*core.Scope) string, off func() bool, press func()) phone.ActionRow {
	return closing(g.menu, phone.ActionRow{TestID: id, Icon: icon, Text: reviewdata.Saying(cx, text), Disabled: func() bool { return g.offline() || off != nil && off() }, OnPress: press})
}

// step is a delivery step of the menu, with the reason it cannot run.
func (g *phoneGit) step(cx *core.Scope, kind state.ShipStepKind, id string) phone.ActionRow {
	app := g.app
	at := func() state.ShipStep {
		_, menu := app.Ship.Action()
		if i := slices.IndexFunc(menu, func(s state.ShipStep) bool { return s.Kind == kind }); i >= 0 {
			return menu[i]
		}
		return state.ShipStep{Kind: kind}
	}
	r := g.row(cx, id, workspace.ShipStepIcon(kind), func(cx *core.Scope) string {
		return workspace.ShipStepLabel(cx, app, state.ShipStep{Kind: kind}, workspace.ChangeRequestAbbrev(app))
	}, func() bool { return app.Ship.Running() || at().Disabled() }, func() { g.ship.press(cx, core.Untracked(cx, at)) })
	r.Value = func() string { return at().ReasonText(locales.For(cx)) }
	return r
}

func (g *phoneGit) menuRows(cx *core.Scope) core.Node {
	app, ops := g.app, g.ops
	push := func(r phone.ActionRow) phone.ActionRow { r.Push = true; return r }
	baseRow := push(g.row(cx, "git-base-branch-select", lucide.GitCompare, locales.GitBaseBranch, func() bool { return app.ActiveRepository() != "" }, func() { g.bases.Set(true) }))
	baseRow.Value, baseRow.ValueMono = ops.BaseBranch, true
	noRequest := func() bool { return ops.OpenPR() == nil }
	source := func(id, text string) phone.ActionRow {
		return push(g.row(cx, "ws-more-tasks-"+id, lucide.CircleDot, func(*core.Scope) string { return text }, nil, func() { app.OpenTaskDrawer(id) }))
	}
	return core.Group{
		phone.Actions(cx,
			g.step(cx, state.ShipCommitDialog, "ship-menu-commit"),
			g.step(cx, state.ShipPush, "ship-menu-push"),
			g.row(cx, "git-pull", lucide.ArrowDown, func(cx *core.Scope) string { return workspace.PullLabel(cx, app) }, app.Ship.Running, func() { g.ship.press(cx, state.ShipStep{Kind: state.ShipPull}) }),
			g.step(cx, state.ShipCreatePRForm, "ship-menu-create-pr"),
			core.Show{When: func() bool { _, menu := app.Ship.Action(); return menu[0].Kind == state.ShipRebase }, Then: func(cx *core.Scope) core.Node { return g.step(cx, state.ShipRebase, "ship-menu-rebase") }},
			push(g.row(cx, "git-merge-menu", lucide.GitMerge, locales.GitMergeMenu, func() bool { return noRequest() && ops.OnBaseBranch() }, func() { g.merge.Set(true) })),
			g.row(cx, "git-ship", lucide.Rocket, locales.GitShip, ops.Ship.Disabled, func() { ops.Ship.Start(cx) }),
			g.row(cx, "git-restack", lucide.Layers, locales.GitRestack, func() bool { return ops.Ship.RestackDisabled() || ops.OnBaseBranch() }, func() { ops.Ship.Restack(cx) }),
		),
		phone.SectionHeader(cx, reviewdata.Saying(cx, locales.GitBranch), nil),
		phone.Actions(cx,
			push(g.row(cx, "git-new-branch-btn", lucide.Plus, locales.GitNewBranch, nil, func() { g.name.Set(""); g.naming.Set(true) })),
			baseRow,
			g.step(cx, state.ShipRenameBranch, "ship-menu-rename"),
			g.step(cx, state.ShipStash, "ship-menu-stash"),
			g.step(cx, state.ShipForcePush, "ship-menu-force-push"),
		),
		phone.SectionHeader(cx, reviewdata.Saying(cx, locales.GitPullRequest), nil),
		phone.Actions(cx,
			push(g.row(cx, "btn-pr-review", lucide.ListChecks, locales.GitPRReview, noRequest, func() { g.review.Set(true) })),
			push(g.row(cx, "git-open-prs-btn", lucide.GitPullRequest, func(cx *core.Scope) string {
				if g.gitLab() {
					return locales.GitOpenMRs(cx)
				}
				return locales.GitOpenPRs(cx)
			}, nil, g.list)),
			push(g.row(cx, "ws-more-tasks-"+state.TaskSourceForge, lucide.CircleDot, locales.GitIssuesTitle, nil, func() { app.OpenTaskDrawer(state.TaskSourceForge) })),
			source(state.TaskSourceLinear, "Linear"),
			source(state.TaskSourceJira, "Jira"),
			core.Show{When: func() bool { return ops.MergedPR() && app.ActiveRepository() == "" }, Then: func(cx *core.Scope) core.Node {
				return g.row(cx, "git-archive-workspace", lucide.Archive, locales.GitArchiveWorkspace, nil, func() { g.ship.press(cx, state.ShipStep{Kind: state.ShipArchive}) })
			}},
		),
	}
}

// gitLab switches the wording to GitLab's merge request.
func (g *phoneGit) gitLab() bool {
	f := g.app.CurrentForge()
	return f != nil && f.ID == "gitlab"
}

// mergeRows merge on the forge once the checks pass, or here with the base branch.
func (g *phoneGit) mergeRows(cx *core.Scope) core.Node {
	ops := g.ops
	row := func(id string, icon phone.Icon, text func() string, press func()) phone.ActionRow {
		return closing(g.merge, phone.ActionRow{TestID: id, Icon: icon, Text: text, Disabled: g.offline, OnPress: press})
	}
	auto := func(method string, text func(*core.Scope) string) core.Node {
		return row("git-auto-merge-"+method, lucide.Timer, reviewdata.Saying(cx, text), func() { ops.SetAutoMerge(cx, true, method) })
	}
	into := func(method string) func() { return func() { g.into.Set(method); g.merging.Set(true) } }
	return core.Group{
		core.Show{When: func() bool { return ops.OpenPR() != nil }, Then: func(cx *core.Scope) core.Node {
			return core.Show{When: func() bool { pr := ops.OpenPR(); return pr != nil && pr.AutoMerge }, Then: func(cx *core.Scope) core.Node {
				return phone.Actions(cx, row("git-auto-merge-disable", lucide.TimerOff, reviewdata.Saying(cx, locales.GitAutoMergeDisable), func() { ops.SetAutoMerge(cx, false, "") }))
			}, Else: func(cx *core.Scope) core.Node {
				return phone.Actions(cx, auto(protocol.MergeMethodSquash, locales.GitAutoMergeSquash), auto(protocol.MergeMethodMerge, locales.GitAutoMergeCommit), auto(protocol.MergeMethodRebase, locales.GitAutoMergeRebase))
			}}
		}},
		core.Show{When: func() bool { return !ops.OnBaseBranch() }, Then: func(cx *core.Scope) core.Node {
			return phone.Actions(cx,
				row("git-merge-into-base", lucide.GitMerge, func() string { return locales.GitMergeIntoBase(cx, ops.BaseBranch()) }, into(protocol.MergeMethodMerge)),
				row("git-squash-into-base", lucide.GitMerge, func() string { return locales.GitSquashIntoBase(cx, ops.BaseBranch()) }, into(protocol.MergeMethodSquash)),
				row("git-merge-from-base", lucide.GitPullRequestArrow, func() string { return locales.GitMergeFromBase(cx, ops.BaseBranch()) }, func() { ops.MergeFromBase(cx) }),
			)
		}},
	}
}

// branchRows are the branches of the checkout, for one of them to be chosen.
func (g *phoneGit) branchRows(open *core.Signal[bool], id string, current func() string, choose func(string)) func(*core.Scope) core.Node {
	return func(cx *core.Scope) core.Node {
		return core.Each(g.app.GitBranches.Get, func(b string) string { return b }, func(cx *core.Scope, b func() string, _ func() int) core.Node {
			name := core.Untracked(cx, b)
			on := func() bool { return current() == name }
			return core.Group{base.Button{TestID: id + name, Label: name, Selected: on, OnPress: func(core.PressEvent) {
				open.Set(false)
				if !on() {
					choose(name)
				}
			}, Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12, MinHeight: core.Pt(48), Padding: core.Symmetric(8, phone.Inset)}, StyleFunc: phone.Pressed(cx), Children: []core.Node{
				phone.Label(func() string { return name }, phone.TypeMonoName.Merge(phone.Grow), g.colors.Text, 2),
				core.Show{When: on, Then: func(*core.Scope) core.Node { return theme.Icon(lucide.Check, 18, g.colors.AccentText) }},
			}}, phone.Hairline(cx, phone.Inset)}
		})
	}
}

// nameSheet asks for one name, with below between it and the button.
func nameSheet(cx *core.Scope, id string, open *core.Signal[bool], title func(*core.Scope) string, name *core.Signal[string], action func(*core.Scope) string, run func(), below ...core.Node) core.Node {
	blank := func() bool { return strings.TrimSpace(name.Get()) == "" }
	return phone.Sheet{TestID: id + "-sheet", Open: open.Get, OnClose: func() { open.Set(false) }, Title: reviewdata.Saying(cx, title), Children: []core.Node{phone.Pad(10,
		phone.Field{TestID: id + "-input", Exact: true, Value: name.Get, OnChange: name.Set, Placeholder: reviewdata.Saying(cx, title), OnSubmit: func() {
			if !core.Untracked(cx, blank) {
				run()
			}
		}},
		core.Group(below),
		phone.Button{TestID: id + "-submit", Kind: phone.Primary, Text: reviewdata.Saying(cx, action), Disabled: blank, OnPress: run},
	)}}
}

func (g *phoneGit) sheets(cx *core.Scope) core.Node {
	app, ops := g.app, g.ops
	closes := func(s *core.Signal[bool]) func() { return func() { s.Set(false) } }
	return core.Group{
		phone.Sheet{TestID: "git-menu", Open: g.menu.Get, OnClose: closes(g.menu), Title: reviewdata.Saying(cx, locales.WorkspaceHeaderMore), NoTitle: true, Children: []core.Node{core.Func(g.menuRows)}},
		phone.Sheet{TestID: "git-merge-sheet", Open: g.merge.Get, OnClose: closes(g.merge), Title: reviewdata.Saying(cx, locales.GitMergeMenu), Children: []core.Node{core.Func(g.mergeRows)}},
		phone.Sheet{TestID: "git-branches", Open: g.branches.Get, OnClose: closes(g.branches), Title: reviewdata.Saying(cx, locales.GitBranch), Children: []core.Node{core.Func(g.branchRows(g.branches, "git-branch-", func() string {
			if st := ops.Status(); st != nil {
				return st.Branch
			}
			return ""
		}, func(b string) { app.SwitchWorkspaceBranch(b, false) }))}},
		phone.Sheet{TestID: "git-bases", Open: g.bases.Get, OnClose: closes(g.bases), Title: reviewdata.Saying(cx, locales.GitBaseBranch), Children: []core.Node{core.Func(g.branchRows(g.bases, "git-base-", ops.BaseBranch, func(b string) { ops.SetBaseBranch(cx, b) }))}},
		nameSheet(cx, "git-new-branch", g.naming, locales.GitNewBranch, g.name, locales.ActionCreate, func() {
			g.naming.Set(false)
			app.SwitchWorkspaceBranch(g.name.GetUntracked(), true)
		}),
		nameSheet(cx, "git-rename-branch", ops.ShowRename, locales.GitRenameBranch, ops.RenameText, locales.ActionRename, func() { ops.RenameBranch(cx) }),
		phoneConfirm(cx, "git-merge-base", g.merging, func(cx *core.Scope) string {
			if g.into.Get() == protocol.MergeMethodSquash {
				return locales.GitSquashIntoBase(cx, ops.BaseBranch())
			}
			return locales.GitMergeIntoBase(cx, ops.BaseBranch())
		}, locales.PhThreadMerge, func() { ops.MergeToBase(cx, g.into.GetUntracked()) }),
		g.checkSheet(cx),
		g.requestSheet(cx),
		g.reviewSheet(cx),
		g.openRequests(cx),
		g.tasks(cx),
		g.shipping(cx),
	}
}

// shipping asks before the session delivers, with where to and by whom.
func (g *phoneGit) shipping(cx *core.Scope) core.Node {
	s := g.ops.Ship
	return ui.AlertDialog{TestID: "git-ship-dialog", Open: func() bool { return s.Preview.Get() != nil }, OnOpenChange: func(open bool, _ base.Reason) {
		if !open {
			s.Preview.Set(nil)
		}
	}, TitleFunc: reviewdata.Saying(cx, locales.GitShipTitle), DescriptionFunc: func() string {
		p := s.Preview.Get()
		if p == nil {
			return ""
		}
		who := locales.GitShipNewSession(cx)
		if p.Session != nil {
			who = locales.GitShipSession(cx, p.Session.Title)
		}
		return workspace.ShipTargetText(cx, p.Target) + "\n" + who
	}, Actions: []ui.AlertAction{
		{TestID: "git-ship-cancel", Role: core.AlertCancel, Variant: ui.ButtonOutline, TextFunc: reviewdata.Saying(cx, locales.ActionCancel)},
		{TestID: "git-ship-confirm", Variant: ui.ButtonPrimary, TextFunc: reviewdata.Saying(cx, locales.GitShip), OnPress: func() { s.Confirm(cx) }},
	}}
}

// checkSheet is a failed check with the end of what it printed.
func (g *phoneGit) checkSheet(cx *core.Scope) core.Node {
	app, ops, colors := g.app, g.ops, g.colors
	details := func() protocol.CheckDetails {
		if d := ops.CheckDetails.Get(); d != nil {
			return *d
		}
		return protocol.CheckDetails{}
	}
	none := func() bool { return len(details().FailedJobs) == 0 }
	return phone.Sheet{TestID: "git-check-details-dialog", Open: ops.CheckOpen.Get, OnClose: func() { ops.CheckOpen.Set(false) }, Title: ops.CheckName.Get, Children: []core.Node{
		core.Show{When: ops.CheckLoading.Get, Then: func(*core.Scope) core.Node {
			return core.View{Style: core.Style{Padding: core.All(24), AlignItems: core.AlignCenter}, Children: []core.Node{ui.Spinner{}}}
		}, Else: func(cx *core.Scope) core.Node {
			return phone.Pad(10,
				core.Show{When: none, Then: func(cx *core.Scope) core.Node {
					return phone.Label(reviewdata.Saying(cx, locales.GitCheckNoFailedJobs), phone.TypeBody, colors.Muted, 0)
				}},
				core.Each(func() []protocol.CheckFailedJob { return details().FailedJobs }, func(j protocol.CheckFailedJob) int64 { return j.JobID }, func(cx *core.Scope, j func() protocol.CheckFailedJob, _ func() int) core.Node {
					id := fmt.Sprintf("git-check-job-%d", core.Untracked(cx, j).JobID)
					return core.View{Style: core.Style{Gap: 6}, Children: []core.Node{
						phone.Label(func() string { return j().Name }, phone.TypeLabel, colors.Text, 2),
						phone.MonoBox(cx, id, func() string { return lastLines(j().LogTail, 40) }),
					}}
				}),
				core.Show{When: func() bool { return !none() }, Then: func(cx *core.Scope) core.Node {
					return phone.Button{TestID: "git-check-send-logs", Kind: phone.Primary, Text: reviewdata.Saying(cx, locales.PhThreadFix), Disabled: g.offline, OnPress: func() {
						d := core.Untracked(cx, details)
						ops.CheckOpen.Set(false)
						app.ActivePane.Set(state.PaneChat)
						app.SendRawPrompt(app.InRepository(workspace.CheckLogsPrompt(d)))
					}}
				}},
			)
		}},
		phone.Actions(cx,
			closing(ops.CheckOpen, phone.ActionRow{TestID: "btn-pr-check-attach", Icon: lucide.MessageSquarePlus, Text: reviewdata.Saying(cx, locales.GitPRAddToChat), OnPress: func() {
				d, pr := core.Untracked(cx, details), core.Untracked(cx, g.request)
				if i := slices.IndexFunc(pr.Checks, func(c protocol.CICheck) bool { return c.Name == d.Name }); i >= 0 {
					g.attach(cx, d.Name, "check:"+d.Name, state.PRCheckContext(pr, pr.Checks[i]))
				}
			}}),
			closing(ops.CheckOpen, phone.ActionRow{TestID: "git-check-open", Icon: lucide.ExternalLink, Text: reviewdata.Saying(cx, locales.GitOpenInBrowser), Disabled: func() bool { return details().URL == "" }, OnPress: func() { cx.OpenURL(core.Untracked(cx, details).URL, nil) }}),
		),
	}}
}

// lastLines keeps the end of a log, where the reason is.
func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	return strings.Join(lines[max(len(lines)-n, 0):], "\n")
}

// requestSheet opens a pull request with its own words. What is left blank the host writes from the diff.
func (g *phoneGit) requestSheet(cx *core.Scope) core.Node {
	app, open := g.app, g.app.Ship.PRFormOpen
	title, body, draft := core.NewSignal(cx, ""), core.NewSignal(cx, ""), core.NewSignal(cx, false)
	writing, creating := core.NewSignal(cx, false), core.NewSignal(cx, false)
	// call asks the host for something about the branch and tells what went wrong.
	call := func(busy *core.Signal[bool], ask func(context.Context, protocol.Workspace) (func(), error)) {
		ws := core.Untracked(cx, app.GitWorkspace)
		if app.Client() == nil || ws == nil {
			return
		}
		at := *ws
		busy.Set(true)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), workspace.MetadataRequestTimeout)
			defer cancel()
			done, err := ask(ctx, at)
			app.Scope.Post(func() {
				busy.Set(false)
				if err != nil {
					app.NotifyError(err.Error())
					return
				}
				done()
			})
		}()
	}
	create := func() {
		cl, t, b, d, session := app.Client(), strings.TrimSpace(title.GetUntracked()), body.GetUntracked(), draft.GetUntracked(), app.SelectedSessionID.GetUntracked()
		call(creating, func(ctx context.Context, ws protocol.Workspace) (func(), error) {
			_, err := workspace.ShipCreatePR(ctx, cl, ws, t, b, d, session)
			return func() {
				if app.InCheckout(ws) {
					open.Set(false)
					title.Set("")
					body.Set("")
				}
				app.NotifyInfo(locales.GitPRCreated(cx))
				workspace.RefreshCheckout(app)
			}, err
		})
	}
	write := func() {
		cl := app.Client()
		call(writing, func(ctx context.Context, ws protocol.Workspace) (func(), error) {
			pr, err := cl.GeneratePullRequestText(ctx, ws.Cwd, ws.BaseBranch)
			return func() {
				if app.InCheckout(ws) {
					title.Set(pr.Title)
					body.Set(pr.Body)
				}
			}, err
		})
	}
	name := func(cx *core.Scope) string {
		if g.gitLab() {
			return locales.GitCreateMR(cx)
		}
		return locales.GitCreatePR(cx)
	}
	return phone.Sheet{TestID: "git-pr-form", Open: open.Get, OnClose: func() { open.Set(false) }, Title: reviewdata.Saying(cx, name), Children: []core.Node{
		phone.Pad(10,
			phone.Field{TestID: "git-pr-title", Value: title.Get, OnChange: title.Set, Placeholder: reviewdata.Saying(cx, locales.GitPRTitleLabel), Multiline: true},
			phone.Editor{TestID: "git-pr-body", Value: body.Get, OnChange: body.Set, Placeholder: reviewdata.Saying(cx, locales.GitPRBodyLabel), Height: 132},
		),
		switchRow(cx, "git-pr-draft", reviewdata.Saying(cx, locales.GitPRDraftLabel), draft.Get, draft.Set),
		phone.Pad(0, phone.Halves(cx,
			phone.Button{TestID: "git-pr-generate", Icon: lucide.Sparkles, Text: reviewdata.Saying(cx, locales.MetadataGenerate), Busy: writing.Get, Disabled: func() bool { return creating.Get() || g.offline() }, OnPress: write},
			phone.Button{TestID: "git-pr-submit", Kind: phone.Primary, Text: reviewdata.Saying(cx, locales.ActionCreate), Busy: creating.Get, Disabled: func() bool { return writing.Get() || g.offline() }, OnPress: create},
		)),
	}}
}

// reviewSheet reviews the pull request.
func (g *phoneGit) reviewSheet(cx *core.Scope) core.Node {
	app := g.app
	body, verdict, busy := core.NewSignal(cx, ""), core.NewSignal(cx, protocol.PRReviewComment), core.NewSignal(cx, false)
	// An approval needs no words.
	wordless := func() bool { return verdict.Get() != protocol.PRReviewApprove && strings.TrimSpace(body.Get()) == "" }
	choice := func(event string, text func(*core.Scope) string) core.Node {
		return phone.ActionRow{TestID: "pr-review-" + strings.ToLower(event), Text: reviewdata.Saying(cx, text), Checked: func() bool { return verdict.Get() == event }, OnPress: func() { verdict.Set(event) }}
	}
	return phone.Sheet{TestID: "pr-review-form", Open: g.review.Get, OnClose: func() { g.review.Set(false) }, Title: reviewdata.Saying(cx, locales.GitPRReview), Children: []core.Node{
		phone.Actions(cx, choice(protocol.PRReviewComment, locales.GitPRReviewEventComment), choice(protocol.PRReviewApprove, locales.GitPRReviewEventApprove), choice(protocol.PRReviewRequestChanges, locales.GitPRReviewEventRequestChanges)),
		phone.Pad(10,
			phone.Editor{TestID: "pr-review-body", Value: body.Get, OnChange: body.Set, Placeholder: reviewdata.Saying(cx, locales.GitPRReview), Height: 110},
			phone.Button{TestID: "btn-pr-review-submit", Kind: phone.Primary, Text: reviewdata.Saying(cx, locales.GitPRReviewSubmit), Busy: busy.Get, Disabled: func() bool { return wordless() || g.offline() }, OnPress: func() {
				busy.Set(true)
				app.SubmitPRReview(protocol.ForgePRReviewRequest{Number: core.Untracked(cx, g.request).Number, Event: verdict.GetUntracked(), Body: body.GetUntracked()}, func(err error) {
					busy.Set(false)
					if err != nil {
						return
					}
					g.review.Set(false)
					body.Set("")
					verdict.Set(protocol.PRReviewComment)
					app.NotifyInfo(locales.GitPRReviewSubmitted(cx))
					app.ReviewNotes.ReloadPR()
				})
			}},
		),
	}}
}

// list opens the repository's open pull requests, read afresh.
func (g *phoneGit) list() {
	g.requests.Set(true)
	cl, ws := g.app.Client(), g.app.GitWorkspace()
	if cl == nil || ws == nil {
		return
	}
	cwd := ws.Cwd
	g.loading.Set(true)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
		defer cancel()
		prs, err := cl.ListGitHubPRs(ctx, cwd, "open")
		g.app.Scope.Post(func() {
			g.loading.Set(false)
			if err != nil {
				g.app.NotifyError(err.Error())
				return
			}
			if g.app.InCheckout(*ws) {
				g.open.Set(prs)
			}
		})
	}()
}

// openRequests are the repository's open pull requests, each to check out as work of its own.
func (g *phoneGit) openRequests(cx *core.Scope) core.Node {
	app := g.app
	return phone.Sheet{TestID: "git-open-prs-drawer", Open: g.requests.Get, OnClose: func() { g.requests.Set(false) }, Title: func() string {
		if g.gitLab() {
			return locales.GitOpenMRs(cx)
		}
		return locales.GitOpenPRs(cx)
	}, Children: []core.Node{
		core.Show{When: func() bool { return len(g.open.Get()) == 0 }, Then: func(cx *core.Scope) core.Node {
			return core.Show{When: g.loading.Get, Then: func(*core.Scope) core.Node {
				return core.View{Style: core.Style{Padding: core.All(24), AlignItems: core.AlignCenter}, Children: []core.Node{ui.Spinner{}}}
			}, Else: func(cx *core.Scope) core.Node {
				return phone.Pad(0, phone.Label(func() string {
					if g.gitLab() {
						return locales.GitNoOpenMRs(cx)
					}
					return locales.GitNoOpenPRs(cx)
				}, phone.TypeBody.Merge(core.Style{Padding: core.Symmetric(12, 0)}), g.colors.Muted, 0))
			}}
		}},
		core.Each(g.open.Get, func(p protocol.PullRequestInfo) int { return p.Number }, func(cx *core.Scope, p func() protocol.PullRequestInfo, _ func() int) core.Node {
			n := strconv.Itoa(core.Untracked(cx, p).Number)
			return g.started(cx, "btn-pr-checkout-"+n, func() string { return p().Title }, func() string {
				return protocol.LookupForgeDefinition(p().Forge).ChangeRequestPrefix + n + " · " + p().HeadBranch
			}, locales.GitPRCheckout, func() {
				g.requests.Set(false)
				app.StartWorkspaceFromPR(core.Untracked(cx, p))
			}, func() {
				if url := core.Untracked(cx, p).URL; url != "" {
					cx.OpenURL(url, nil)
				}
			})
		}),
	}}
}

// started is a pull request or an issue: a tap opens it where it lives, when it has an address, and the button starts work on it.
func (g *phoneGit) started(cx *core.Scope, id string, title, detail func() string, action func(*core.Scope) string, start, open func(), more ...core.Node) core.Node {
	colors := g.colors
	text := []core.Node{phone.Label(title, phone.TypeLabel, colors.Text, 2), phone.Label(detail, phone.TypeMeta, colors.Faint, 1)}
	fill := phone.Grow.Merge(core.Style{Gap: 1, MinHeight: core.Pt(phone.Target), JustifyContent: core.JustifyCenter})
	lead := core.Node(core.View{Style: fill, Children: text})
	if open != nil {
		lead = base.Button{TestID: id + "-open", LabelFunc: title, OnPress: func(core.PressEvent) { open() }, Style: fill, StyleFunc: phone.Pressed(cx), Children: text}
	}
	return core.Group{core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Edges{Left: phone.Inset, Right: 8, Top: 6, Bottom: 6}}, Children: append(append([]core.Node{lead}, more...), phone.TextAction(cx, id, reviewdata.Saying(cx, action), start))}, phone.Hairline(cx, phone.Inset)}
}

// tasks are the open issues of the forge, Linear or Jira, each to start work on.
func (g *phoneGit) tasks(cx *core.Scope) core.Node {
	app := g.app
	issues := func() []protocol.ForgeIssue {
		switch app.TaskDrawer.Get() {
		case state.TaskSourceJira:
			return app.JiraIssues.Get()
		case state.TaskSourceLinear:
			return app.LinearIssues.Get()
		}
		return app.ForgeIssues.Get()
	}
	return phone.Sheet{TestID: "git-issues-section", Open: func() bool { return app.TaskDrawer.Get() != "" }, OnClose: func() { app.TaskDrawer.Set("") }, Title: func() string {
		switch app.TaskDrawer.Get() {
		case state.TaskSourceLinear:
			return "Linear"
		case state.TaskSourceJira:
			return "Jira"
		}
		return locales.GitIssuesTitle(cx)
	}, Children: []core.Node{
		core.Show{When: func() bool { return len(issues()) == 0 }, Then: func(cx *core.Scope) core.Node {
			return phone.Pad(0, phone.Label(reviewdata.Saying(cx, locales.GitIssuesEmpty), phone.TypeBody.Merge(core.Style{Padding: core.Symmetric(12, 0)}), g.colors.Muted, 0))
		}},
		core.Each(issues, workspace.NonEmptyIssueID, func(cx *core.Scope, is func() protocol.ForgeIssue, _ func() int) core.Node {
			id := workspace.NonEmptyIssueID(core.Untracked(cx, is))
			return g.started(cx, "btn-issue-start-"+id, func() string { return is().Title }, func() string { return id }, locales.GitIssueStartWorktree, func() {
				app.TaskDrawer.Set("")
				app.StartWorkspaceFromIssue(core.Untracked(cx, is))
			}, nil, core.Show{When: app.Boards.TakesIssues, Then: func(cx *core.Scope) core.Node {
				onBoard := func() bool { _, ok := app.Boards.IssueCard(is()); return ok }
				return core.Show{When: onBoard, Then: func(cx *core.Scope) core.Node {
					return phone.IconButton{TestID: "btn-issue-on-board-" + id, Icon: lucide.SquareCheck, Label: reviewdata.Saying(cx, locales.GitIssueOnBoard), OnPress: func() {
						app.TaskDrawer.Set("")
						workspace.ShowIssueCard(cx, app, core.Untracked(cx, is))
					}}
				}, Else: func(cx *core.Scope) core.Node {
					return phone.IconButton{TestID: "btn-issue-to-board-" + id, Icon: lucide.SquareKanban, Label: reviewdata.Saying(cx, locales.GitIssueToBoard), OnPress: func() { app.Boards.AddIssue(core.Untracked(cx, is)) }}
				}}
			}})
		}),
	}}
}

// commitPage is what one commit changed.
func commitPage(cx *core.Scope, app *state.AppState, sha string) core.Node {
	colors := phone.ColorsOf(cx)
	got, failed := core.NewSignalFunc(cx, protocol.CommitDiffResponse{}, nil), core.NewSignal(cx, "")
	cx.Effect(func() {
		if !phone.Online(app) || got.GetUntracked().Sha != "" {
			return
		}
		cl, ws := app.Client(), core.Untracked(cx, app.GitWorkspace)
		if cl == nil || ws == nil {
			return
		}
		cwd := ws.Cwd
		ctx, cancel := context.WithTimeout(cx.Context(), 20*time.Second)
		cx.Cleanup(cancel)
		go func() {
			res, err := cl.CommitDiff(ctx, cwd, sha)
			cx.Post(func() {
				switch {
				case ctx.Err() != nil && err == nil:
				case err != nil:
					failed.Set(err.Error())
				default:
					failed.Set("")
					got.Set(res)
				}
			})
		}()
	})
	total := func(n func(protocol.CheckoutDiffFile) int) func() int {
		return func() (sum int) {
			for _, f := range got.Get().Files {
				sum += n(f)
			}
			return sum
		}
	}
	return core.View{TestID: "git-commit-diff", Style: phone.Fill, Children: []core.Node{
		phone.PushHeader{Title: func() string {
			if s := got.Get().Subject; s != "" {
				return s
			}
			return sha[:min(len(sha), 7)]
		}, Detail: func() string {
			return sha[:min(len(sha), 7)] + " · " + locales.GitCommitFiles(cx, len(got.Get().Files))
		}, Lined: true, Back: phone.Back(cx, app),
			Trailing: core.View{Style: core.Style{Padding: core.Edges{Left: 8, Right: 10}, FlexShrink: core.NoShrink}, Children: []core.Node{reviewui.PhoneCounts(cx, "", phone.TypeMonoName, total(func(f protocol.CheckoutDiffFile) int { return f.Additions }), total(func(f protocol.CheckoutDiffFile) int { return f.Deletions }))}}},
		phone.OfflineBar(cx, app),
		core.Show{When: func() bool { return got.Get().Sha != "" }, Then: func(cx *core.Scope) core.Node {
			return core.View{Style: phone.Fill, StyleFunc: theme.Filled(colors.CodeFill), Children: []core.Node{basediff.DiffView{
				TestID: "git-commit-diff-viewer", Patch: func() string { return got.Get().Patch }, UnifiedFunc: func() bool { return true }, SoftWrap: true, Indicators: basediff.IndicatorNone, Selectable: true,
				FontFamily: phone.TypeMono.FontFamily, FontSize: phone.TypeMono.FontSize, LineHeight: phone.TypeMono.LineHeight, StylesFunc: diffStyles(cx), Style: phone.Fill,
			}}}
		}, Else: func(cx *core.Scope) core.Node {
			return core.Show{When: func() bool { return failed.Get() != "" }, Then: func(cx *core.Scope) core.Node {
				return phone.EmptyList(cx, lucide.TriangleAlert, failed.Get)
			}, Else: func(cx *core.Scope) core.Node {
				return core.View{Style: phone.Fill.Merge(core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}), Children: []core.Node{core.Show{When: func() bool { return phone.Online(app) }, Then: func(*core.Scope) core.Node { return ui.Spinner{} }}}}
			}}
		}},
	}}
}
