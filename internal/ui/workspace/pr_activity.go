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

// prActivityPanel shows a pull request's checks one per row and its GitHub-style timeline of reviews and comments; each can be added to the chat composer as context, as Paseo's pull-request-panel does. Its review threads are handled in the Review pane's comment column, which the PR card links to; the review form submits a comment, approval or change request (T3 Code's PullRequestReviewForm).
func prActivityPanel(cx *core.Scope, app *state.AppState, pr protocol.PullRequestInfo) core.Node {
	colors := ui.ColorsOf(cx)
	notes := app.ReviewNotes
	reviewOpen := core.NewSignal(cx, false)
	reviewBody := core.NewSignal(cx, "")
	reviewEvent := core.NewSignal(cx, protocol.PRReviewComment)
	submittingReview := core.NewSignal(cx, false)

	// entries are the timeline's reviews and comments; the threads live in the comment column.
	entries := core.NewMemoFunc(cx, func() []protocol.PRTimelineEntry {
		tl := notes.PRTimeline()
		if tl == nil {
			return nil
		}
		var out []protocol.PRTimelineEntry
		for _, e := range protocol.BuildPRTimeline(tl.Items) {
			if e.Item == nil {
				continue
			}
			e.Threads = nil
			out = append(out, e)
		}
		return out
	}, nil)
	submitReview := func() {
		req := protocol.ForgePRReviewRequest{Number: pr.Number, Event: reviewEvent.GetUntracked(), Body: reviewBody.GetUntracked()}
		submittingReview.Set(true)
		app.SubmitPRReview(req, func(err error) {
			submittingReview.Set(false)
			if err != nil {
				return
			}
			reviewOpen.Set(false)
			reviewBody.Set("")
			reviewEvent.Set(protocol.PRReviewComment)
			app.NotifyInfo(locales.GitPRReviewSubmitted(cx))
			notes.ReloadPR()
		})
	}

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

	entryView := func(cx *core.Scope, e protocol.PRTimelineEntry) core.Node {
		it := *e.Item
		children := []core.Node{
			itemHeader(cx, it, attachButton("btn-pr-item-attach-"+it.ID, it.Author, fmt.Sprintf("pr:%d:%s", pr.Number, it.ID), func() string { return state.PRActivityContext(pr, it) })),
		}
		if body := strings.TrimSpace(it.Body); body != "" {
			children = append(children, core.Text{
				Content:   body,
				MaxLines:  8,
				Style:     core.Style{FontSize: 12, LineHeightMultiple: 1.4},
				StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} },
			})
		}
		return core.View{
			TestID: "pr-entry-" + e.ID,
			Style:  core.Style{Gap: 6, Padding: core.All(8), CornerRadius: 8, BorderWidth: 1},
			StyleFunc: func() core.Style {
				return core.Style{Background: colors.Surface(), BorderColor: colors.Line()}
			},
			Children: children,
		}
	}

	reviewForm := func(cx *core.Scope) core.Node {
		return core.View{
			TestID: "pr-review-form",
			Style:  core.Style{Gap: 6, Padding: core.All(8), CornerRadius: 8, BorderWidth: 1},
			StyleFunc: func() core.Style {
				return core.Style{Background: colors.Surface(), BorderColor: colors.Line()}
			},
			Children: []core.Node{
				ui.Input{
					TestID:          "pr-review-body",
					Value:           reviewBody.Get,
					OnChange:        reviewBody.Set,
					Multiline:       true,
					PlaceholderFunc: func() string { return locales.GitPRReviewBodyPlaceholder(cx) },
					Label:           locales.GitPRReview(cx),
					Style:           core.Style{MinHeight: core.Pt(64)},
				},
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyEnd, Gap: 6},
					Children: []core.Node{
						ui.Select[string]{
							TestID:   "pr-review-event",
							Style:    core.Style{Width: core.Pt(150), Height: core.Pt(28), FontSize: 12},
							Value:    reviewEvent.Get,
							OnChange: reviewEvent.Set,
							Label:    locales.GitPRReview(cx),
							Options: []ui.Option[string]{
								{Value: protocol.PRReviewComment, Label: locales.GitPRReviewEventComment(cx)},
								{Value: protocol.PRReviewApprove, Label: locales.GitPRReviewEventApprove(cx)},
								{Value: protocol.PRReviewRequestChanges, Label: locales.GitPRReviewEventRequestChanges(cx)},
							},
						},
						ui.Button{
							TestID:   "btn-pr-review-submit",
							TextFunc: func() string { return locales.GitPRReviewSubmit(cx) },
							Variant:  ui.ButtonPrimary,
							Size:     ui.SizeSmall,
							Busy:     submittingReview.Get,
							Disabled: func() bool {
								// Approving needs no summary; a comment or change request does (inline comments go through the Review pane).
								return reviewEvent.Get() != protocol.PRReviewApprove && strings.TrimSpace(reviewBody.Get()) == ""
							},
							OnPress: submitReview,
						},
					},
				},
			},
		}
	}

	activityHeader := core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, MinHeight: core.Pt(26)},
		Children: []core.Node{
			sectionTitle(func() string { return locales.GitPRActivity(cx) }),
			core.View{Style: core.Style{FlexGrow: 1}},
			ui.Button{
				TestID:   "btn-pr-review",
				TextFunc: func() string { return locales.GitPRReview(cx) },
				Icon:     lucide.ListChecks,
				Variant:  ui.ButtonOutline,
				Size:     ui.SizeSmall,
				OnPress:  func() { reviewOpen.Update(func(v bool) bool { return !v }) },
			},
		},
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
			activityHeader,
			core.Show{
				When: reviewOpen.Get,
				Then: reviewForm,
			},
			core.Show{
				When: func() bool { return notes.PRTimeline() == nil && notes.PRError.Get() == "" },
				Then: func(cx *core.Scope) core.Node {
					return ui.Textf(func() string { return locales.GitPRActivityLoading(cx) }, 12, ui.Regular, colors.Muted)
				},
				Else: func(cx *core.Scope) core.Node {
					return core.Show{
						When: func() bool { return notes.PRTimeline() == nil },
						Then: func(cx *core.Scope) core.Node {
							return ui.Textf(notes.PRError.Get, 12, ui.Regular, func() core.Color { return theme.StatusDanger(cx.Dark()) })
						},
						Else: func(cx *core.Scope) core.Node {
							return core.Show{
								When: func() bool { return len(entries.Get()) == 0 },
								Then: func(cx *core.Scope) core.Node {
									return ui.Textf(func() string { return locales.GitPRActivityEmpty(cx) }, 12, ui.Regular, colors.Muted)
								},
								Else: func(cx *core.Scope) core.Node {
									return core.View{
										TestID: "git-pr-activity-timeline",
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

// prThreadsLink is the PR card's line for the request's open review threads, which opens the Review pane's comment column on them.
func prThreadsLink(cx *core.Scope, app *state.AppState) core.Node {
	return core.Show{
		When: func() bool { return app.ReviewNotes.UnresolvedThreads() > 0 },
		Then: func(cx *core.Scope) core.Node {
			return ui.Button{
				TestID:   "git-pr-threads-review",
				TextFunc: func() string { return locales.GitPRThreadsUnresolved(cx, app.ReviewNotes.UnresolvedThreads()) },
				Icon:     lucide.MessageSquareText,
				Variant:  ui.ButtonGhost,
				Size:     ui.SizeSmall,
				Style:    core.Style{AlignSelf: core.AlignStart},
				OnPress:  app.ReviewNotes.ShowThreads,
			}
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
