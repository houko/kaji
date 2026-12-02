package workspace

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/internal/ui/theme"
	"github.com/yldm/kaji/locales"
	"github.com/yldm/kaji/pkg/protocol"
)

// prActivityPanel shows a pull request's checks one per row and its GitHub-style timeline: reviews with the threads submitted with them, standalone threads with their file position and resolution, and comments. Each item can be added to the chat composer as context, as Paseo's pull-request-panel does.
func prActivityPanel(cx *core.Scope, app *state.AppState, pr protocol.PullRequestInfo) core.Node {
	colors := ui.ColorsOf(cx)
	timeline := core.NewSignalFunc(cx, (*protocol.PRTimeline)(nil), nil)
	loadErr := core.NewSignal(cx, "")
	loading := core.NewSignal(cx, true)
	if ws := app.SelectedWorkspace(); ws != nil {
		app.LoadPRTimeline(ws.Cwd, pr.Number, func(tl *protocol.PRTimeline, err error) {
			loading.Set(false)
			if err != nil {
				loadErr.Set(err.Error())
				return
			}
			timeline.Set(tl)
		})
	}
	entries := core.NewMemoFunc(cx, func() []protocol.PRTimelineEntry {
		tl := timeline.Get()
		if tl == nil {
			return nil
		}
		return protocol.BuildPRTimeline(tl.Items)
	}, nil)

	attachButton := func(testID, name, key string, text func() string) core.Node {
		return ui.IconButton{
			TestID:    testID,
			Icon:      lucide.MessageSquarePlus,
			Size:      22,
			LabelFunc: func() string { return locales.GitPRAddToChat(cx) },
			OnPress: func() {
				app.AttachPRContext(name, key, text())
				app.NotifyInfo(locales.GitPRAddToChat(cx) + ": " + name)
			},
		}
	}

	sectionTitle := func(text func() string) core.Node {
		return ui.Textf(text, 11.5, ui.Semibold, colors.Muted)
	}

	checkRow := func(cx *core.Scope, c protocol.CICheck) core.Node {
		st := state.CheckState(c)
		children := []core.Node{
			core.View{
				Style: core.Style{Width: core.Pt(7), Height: core.Pt(7), CornerRadius: 3.5, FlexShrink: core.NoShrink},
				StyleFunc: func() core.Style {
					switch st {
					case "success":
						return core.Style{Background: theme.DotSuccess(cx.Dark())}
					case "failure":
						return core.Style{Background: theme.DotDanger(cx.Dark())}
					default:
						return core.Style{Background: theme.DotRunning(cx.Dark())}
					}
				},
			},
			core.Text{
				Content:   c.Name,
				MaxLines:  1,
				Style:     core.Style{FontSize: 12, FlexGrow: 1, FlexShrink: core.Shrink(1)},
				StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} },
			},
			ui.Text(st, 11, ui.Regular, colors.Muted),
		}
		if st == "failure" {
			children = append(children, attachButton("btn-pr-check-attach-"+c.Name, c.Name, fmt.Sprintf("pr:%d:check:%s", pr.Number, c.Name), func() string { return state.PRCheckContext(pr, c) }))
		}
		if c.URL != "" {
			children = append(children, ui.IconButton{
				Icon:  lucide.ExternalLink,
				Size:  22,
				Label: c.Name,
				OnPress: func() {
					cx.OpenURL(c.URL, nil)
				},
			})
		}
		return core.View{
			Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(2, 0), MinHeight: core.Pt(24)},
			Children: children,
		}
	}

	reviewBadge := func(cx *core.Scope, stateName string) core.Node {
		switch stateName {
		case "approved":
			return ui.Badge{TextFunc: func() string { return locales.GitPRReviewApproved(cx) }, Variant: ui.BadgeSuccess}
		case "changes_requested":
			return ui.Badge{TextFunc: func() string { return locales.GitPRReviewChangesRequested(cx) }, Variant: ui.BadgeDanger}
		default:
			return ui.Badge{TextFunc: func() string { return locales.GitPRReviewCommented(cx) }}
		}
	}

	itemHeader := func(cx *core.Scope, it protocol.PRTimelineItem, extra ...core.Node) core.Node {
		children := []core.Node{
			ui.Text(it.Author, 12, ui.Semibold, colors.Text),
		}
		if it.Kind == "review" {
			children = append(children, reviewBadge(cx, it.ReviewState))
		}
		children = append(children, core.View{Style: core.Style{FlexGrow: 1}})
		if !it.CreatedAt.IsZero() {
			children = append(children, ui.Text(it.CreatedAt.Local().Format("Jan 2 15:04"), 11, ui.Regular, colors.Muted))
		}
		children = append(children, extra...)
		return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6}, Children: children}
	}

	body := func(text string) core.Node {
		return core.Text{
			Content:   strings.TrimSpace(text),
			MaxLines:  8,
			Style:     core.Style{FontSize: 12, LineHeightMultiple: 1.4},
			StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} },
		}
	}

	card := func(testID string, children ...core.Node) core.Node {
		return core.View{
			TestID: testID,
			Style:  core.Style{Gap: 6, Padding: core.All(8), CornerRadius: 8, BorderWidth: 1},
			StyleFunc: func() core.Style {
				return core.Style{Background: colors.Surface(), BorderColor: colors.Line()}
			},
			Children: children,
		}
	}

	threadView := func(cx *core.Scope, th protocol.PRThread) core.Node {
		head := []core.Node{
			ui.Icon(lucide.FileCode, 12, colors.Muted),
			core.Text{
				Content:   state.PRLocation(th.Path, th.StartLine, th.Line),
				MaxLines:  1,
				Style:     core.Style{FontSize: 11.5, FontFamily: core.FontMonospace, FlexGrow: 1, FlexShrink: core.Shrink(1)},
				StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
			},
		}
		if th.IsResolved {
			head = append(head, ui.Badge{TextFunc: func() string { return locales.GitPRThreadResolved(cx) }, Variant: ui.BadgeSuccess})
		}
		if th.IsOutdated {
			head = append(head, ui.Badge{TextFunc: func() string { return locales.GitPRThreadOutdated(cx) }, Variant: ui.BadgeWarn})
		}
		name := state.PRLocation(th.Path, th.StartLine, th.Line)
		head = append(head, attachButton("btn-pr-thread-attach-"+th.ID, name, fmt.Sprintf("pr:%d:%s", pr.Number, th.ID), func() string { return state.PRThreadContext(pr, th) }))
		children := []core.Node{core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6}, Children: head}}
		for _, c := range th.Comments {
			children = append(children, core.View{
				Style: core.Style{Gap: 3, Padding: core.Edges{Left: 10}, Borders: core.Edges{Left: 2}},
				StyleFunc: func() core.Style {
					return core.Style{BorderColors: core.EdgeColors{Left: colors.Line()}}
				},
				Children: []core.Node{itemHeader(cx, c), body(c.Body)},
			})
		}
		return core.View{
			TestID: "pr-thread-" + th.ID,
			Style:  core.Style{Gap: 6, Padding: core.All(8), CornerRadius: 6},
			StyleFunc: func() core.Style {
				return core.Style{Background: colors.Inset()}
			},
			Children: children,
		}
	}

	entryView := func(cx *core.Scope, e protocol.PRTimelineEntry) core.Node {
		switch e.Kind {
		case "thread":
			return card("pr-entry-"+e.ID, threadView(cx, *e.Thread))
		default:
			it := *e.Item
			children := []core.Node{
				itemHeader(cx, it, attachButton("btn-pr-item-attach-"+it.ID, it.Author, fmt.Sprintf("pr:%d:%s", pr.Number, it.ID), func() string { return state.PRActivityContext(pr, it) })),
			}
			if strings.TrimSpace(it.Body) != "" {
				children = append(children, body(it.Body))
			}
			for _, th := range e.Threads {
				children = append(children, threadView(cx, th))
			}
			return card("pr-entry-"+e.ID, children...)
		}
	}

	return core.View{
		TestID: "git-pr-activity",
		Style:  core.Style{Gap: 8},
		Children: []core.Node{
			core.Show{
				When: func() bool { return len(pr.Checks) > 0 },
				Then: func(cx *core.Scope) core.Node {
					rows := []core.Node{sectionTitle(func() string { return fmt.Sprintf("%s (%d)", locales.GitPRChecks(cx), len(pr.Checks)) })}
					for _, c := range pr.Checks {
						rows = append(rows, checkRow(cx, c))
					}
					return core.View{TestID: "git-pr-checks", Style: core.Style{Gap: 2}, Children: rows}
				},
			},
			sectionTitle(func() string { return locales.GitPRActivity(cx) }),
			core.Show{
				When: loading.Get,
				Then: func(cx *core.Scope) core.Node {
					return ui.Textf(func() string { return locales.GitPRActivityLoading(cx) }, 12, ui.Regular, colors.Muted)
				},
				Else: func(cx *core.Scope) core.Node {
					return core.Show{
						When: func() bool { return loadErr.Get() != "" },
						Then: func(cx *core.Scope) core.Node {
							return ui.Textf(loadErr.Get, 12, ui.Regular, func() core.Color { return theme.StatusDanger(cx.Dark()) })
						},
						Else: func(cx *core.Scope) core.Node {
							return core.Show{
								When: func() bool { return len(entries.Get()) == 0 },
								Then: func(cx *core.Scope) core.Node {
									return ui.Textf(func() string { return locales.GitPRActivityEmpty(cx) }, 12, ui.Regular, colors.Muted)
								},
								Else: func(cx *core.Scope) core.Node {
									return core.View{
										TestID: "git-pr-timeline",
										Style:  core.Style{Gap: 6},
										Children: []core.Node{
											core.Each(entries.Get, func(e protocol.PRTimelineEntry) string { return e.ID },
												func(cx *core.Scope, eFn func() protocol.PRTimelineEntry, _ func() int) core.Node {
													return entryView(cx, eFn())
												}),
										},
									}
								},
							}
						},
					}
				},
			},
		},
	}
}

// untrustedWorkspaceBanner names the fork a checkout came from and offers to allow its scripts, as Paseo's workspace automation gate does.
func untrustedWorkspaceBanner(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		TestID: "untrusted-workspace-banner",
		Style: core.Style{
			Direction:      core.Row,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifySpaceBetween,
			Padding:        core.Symmetric(6, 14),
			Borders:        core.Edges{Bottom: 1},
			Gap:            10,
			FlexShrink:     core.NoShrink,
		},
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Bottom: colors.Line()}}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexShrink: core.Shrink(1)},
				Children: []core.Node{
					ui.Icon(lucide.ShieldAlert, 14, func() core.Color { return core.RGB(0xd97706) }),
					ui.Textf(func() string {
						ws := app.SelectedWorkspace()
						if ws == nil || ws.UntrustedSource == nil {
							return ""
						}
						return locales.WorkspaceUntrustedBanner(cx, strconv.Itoa(ws.UntrustedSource.Number), ws.UntrustedSource.HeadRepository)
					}, 12, ui.Medium, colors.Text),
				},
			},
			ui.Button{
				TestID:   "btn-trust-workspace",
				TextFunc: func() string { return locales.WorkspaceTrustAction(cx) },
				Icon:     lucide.ShieldCheck,
				Variant:  ui.ButtonSecondary,
				Size:     ui.SizeSmall,
				OnPress: func() {
					if ws := app.SelectedWorkspace(); ws != nil {
						app.TrustWorkspace(ws.ID)
					}
				},
			},
		},
	}
}
