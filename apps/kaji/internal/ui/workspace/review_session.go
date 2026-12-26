package workspace

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// reviewRunBar sits above the composer of a session under review (Amp's code review): a progress chip while the reviewer works, then the findings card with the verdict, which sends the findings to the session, opens them in the diff or dismisses the review.
func reviewRunBar(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	current := core.NewMemo(cx, func() *protocol.ReviewRun { return app.Reviews.ForSession(app.SelectedSessionID.Get()) })
	run := func() protocol.ReviewRun {
		if r := current.Get(); r != nil {
			return *r
		}
		return protocol.ReviewRun{}
	}
	openReviewer := motion.Action{
		TestID:   "review-open-reviewer",
		TextFunc: func() string { return locales.ReviewOpenReviewer(cx) },
		Icon:     lucide.Bot,
		Variant:  ui.ButtonGhost,
		Size:     ui.SizeSmall,
		OnPress:  func() { app.Reviews.OpenReviewer(run()) },
	}
	frame := func(testID string, accent func() core.Color, children ...core.Node) core.Node {
		return core.View{
			TestID: testID,
			Style:  core.Style{Padding: core.Symmetric(8, 16), FlexShrink: core.NoShrink, AlignItems: core.AlignCenter},
			Children: []core.Node{
				core.View{
					Style: core.Style{
						Width: core.Pct(100), MaxWidth: app.Chat.MaxWidth(760), Gap: 6,
						Padding: core.Symmetric(10, 12), CornerRadius: 10, BorderWidth: 1,
					},
					StyleFunc: func() core.Style { return core.Style{Background: colors.Raised(), BorderColor: accent()} },
					Children:  children,
				},
			},
		}
	}
	row := func(children ...core.Node) core.Node {
		return core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Wrap: core.Wrap, Gap: 8}, Children: children}
	}
	return core.Group{
		core.Show{
			When: func() bool { r := current.Get(); return r != nil && !r.Finished() },
			Then: func(cx *core.Scope) core.Node {
				return frame("review-progress", colors.Border, row(
					ui.Spinner{Size: 14},
					core.Text{
						TestID: "review-progress-text",
						ContentFunc: func() string {
							if n := run().Findings.Total; n > 0 {
								return locales.ReviewProgress(cx, n)
							}
							return locales.ReviewRunning(cx)
						},
						Style:     core.Style{FontSize: 13, FontWeight: core.FontWeightMedium, FlexGrow: 1, FlexShrink: core.Shrink(1)},
						StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} },
					},
					openReviewer,
				))
			},
		},
		core.Show{
			When: func() bool { r := current.Get(); return r != nil && r.Finished() },
			Then: func(cx *core.Scope) core.Node {
				accent := func() core.Color {
					switch r := run(); {
					case r.Status == protocol.ReviewStatusStopped:
						return colors.Border()
					case r.Verdict == protocol.ReviewVerdictPass:
						return colors.Up()
					default:
						return colors.Warn()
					}
				}
				icon := func() *core.SVG {
					switch r := run(); {
					case r.Status == protocol.ReviewStatusStopped:
						return lucide.CircleSlash()
					case r.Verdict == protocol.ReviewVerdictPass:
						return lucide.CircleCheck()
					default:
						return lucide.TriangleAlert()
					}
				}
				hasFindings := func() bool { return run().Findings.Total > 0 }
				return frame("review-card", accent,
					row(
						theme.Icon(icon, 16, accent),
						core.Text{
							TestID:      "review-card-text",
							ContentFunc: func() string { return ReviewCardText(cx, run()) },
							Style:       core.Style{FontSize: 13, FontWeight: core.FontWeightMedium, FlexGrow: 1, FlexShrink: core.Shrink(1)},
							StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
						},
						core.Show{
							When: func() bool { return run().SendPending },
							Then: func(cx *core.Scope) core.Node {
								return motion.Badge{TextFunc: func() string { return locales.ReviewSendPending(cx) }}
							},
						},
						core.Show{
							When: func() bool { return !run().SentAt.IsZero() },
							Then: func(cx *core.Scope) core.Node {
								return motion.Badge{TextFunc: func() string { return locales.DiffNoteSent(cx) }, Variant: ui.BadgeSuccess}
							},
						},
						motion.IconButton{
							TestID:    "review-dismiss",
							Icon:      lucide.X,
							Size:      24,
							LabelFunc: func() string { return locales.ReviewDismiss(cx) },
							OnPress:   func() { app.Reviews.Dismiss(run().ID) },
						},
					),
					core.Show{
						When: func() bool { return run().Summary != "" },
						Then: func(cx *core.Scope) core.Node {
							return core.Text{
								TestID:      "review-card-summary",
								ContentFunc: func() string { return run().Summary },
								MaxLines:    3,
								Style:       core.Style{FontSize: 12.5},
								StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
							}
						},
					},
					row(
						core.View{Style: core.Style{FlexGrow: 1}},
						openReviewer,
						core.Show{
							When: hasFindings,
							Then: func(cx *core.Scope) core.Node {
								return motion.Action{
									TestID:   "review-open-diff",
									TextFunc: func() string { return locales.ReviewOpenInDiff(cx) },
									Icon:     lucide.FileDiff,
									Variant:  ui.ButtonOutline,
									Size:     ui.SizeSmall,
									OnPress:  func() { app.Reviews.OpenInDiff(run()) },
								}
							},
						},
						core.Show{
							When: func() bool { r := run(); return hasFindings() && r.SentAt.IsZero() && !r.SendPending },
							Then: func(cx *core.Scope) core.Node {
								return motion.Action{
									TestID:   "review-send",
									TextFunc: func() string { return locales.ReviewSendToSession(cx) },
									Icon:     lucide.Send,
									Variant:  ui.ButtonPrimary,
									Size:     ui.SizeSmall,
									OnPress:  func() { app.Reviews.SendToSession(run().ID) },
								}
							},
						},
					),
				)
			},
		},
	}
}

// ReviewCardText is the findings card's headline: "Review: 4 findings (1 error) · changes requested", or that the reviewer stopped without a verdict.
func ReviewCardText(cx *core.Scope, r protocol.ReviewRun) string {
	text := locales.ReviewSummary(cx, r.Findings.Total)
	if r.Findings.Errors > 0 {
		text += " (" + locales.ReviewSummaryErrors(cx, r.Findings.Errors) + ")"
	}
	switch {
	case r.Status == protocol.ReviewStatusStopped:
		if r.Findings.Total == 0 {
			return locales.ReviewStopped(cx)
		}
		return text + " · " + locales.ReviewStopped(cx)
	case r.Verdict == protocol.ReviewVerdictPass:
		return text + " · " + locales.ReviewVerdictPass(cx)
	default:
		return text + " · " + locales.ReviewVerdictChanges(cx)
	}
}

// reviewSessionMenu is the diff toolbar's Review menu: the workspace's checks to pick from (none picked applies every check that covers the changes) and Run review, which reviews the selected session's changes in the scope the pane shows.
func reviewSessionMenu(cx *core.Scope, app *state.AppState) core.Node {
	open := core.NewSignal(cx, false)
	reviewable := func() bool {
		a := app.SelectedSession()
		return a != nil && a.SideChatOf == "" && !protocol.IsReviewSession(*a) && !a.Archived
	}
	return motion.Menu{
		TestID: "btn-review-session",
		Open:   open.Get,
		OnOpenChange: func(v bool, _ base.Reason) {
			open.Set(v)
			if v {
				app.Reviews.LoadChecks()
			}
		},
		Trigger: ui.Button{
			TextFunc: func() string { return locales.DiffReviewSession(cx) },
			Icon:     lucide.ScanSearch,
			Variant:  ui.ButtonOutline,
			Size:     ui.SizeSmall,
			Disabled: func() bool { return !reviewable() },
		},
		Children: []core.Node{
			ui.MenuLabel{Text: locales.DiffReviewSessionChecks(cx)},
			motion.MenuItem{
				TestID:          "review-check-all",
				TextFunc:        func() string { return locales.DiffReviewSessionAllChecks(cx) },
				Checked:         func() bool { return len(app.Reviews.Picked.Get()) == 0 },
				NoCloseOnSelect: true,
				OnSelect:        func() { app.Reviews.Picked.Set(nil) },
			},
			core.Each(app.Reviews.Checks.Get, func(c protocol.ReviewCheck) string { return c.Name },
				func(cx *core.Scope, item func() protocol.ReviewCheck, _ func() int) core.Node {
					name := core.Untracked(cx, item).Name
					return motion.MenuItem{
						TestID:   "review-check-" + name,
						TextFunc: func() string { return item().Name },
						Trailing: core.Show{
							When: func() bool { return item().Description != "" },
							Then: func(cx *core.Scope) core.Node {
								return theme.Textf(func() string { return item().Description }, 11.5, ui.Regular, ui.ColorsOf(cx).Muted)
							},
						},
						Checked: func() bool {
							for _, p := range app.Reviews.Picked.Get() {
								if p == name {
									return true
								}
							}
							return false
						},
						NoCloseOnSelect: true,
						OnSelect:        func() { app.Reviews.TogglePicked(name) },
					}
				}),
			core.Show{
				When: func() bool { return app.Reviews.ChecksError.Get() != "" },
				Then: func(cx *core.Scope) core.Node {
					return ui.MenuLabel{Text: locales.DiffReviewSessionChecksSkipped(cx)}
				},
			},
			ui.MenuSeparator{},
			core.Show{When: func() bool { return app.ActiveRepository() != "" }, Then: func(cx *core.Scope) core.Node { return ui.MenuLabel{Text: locales.ReviewNeedsWorkspace(cx)} }},
			motion.MenuItem{
				TestID:   "review-run",
				TextFunc: func() string { return locales.DiffReviewSessionRun(cx) },
				Icon:     lucide.ScanSearch,
				Disabled: func() bool { return app.ActiveRepository() != "" },
				OnSelect: func() {
					open.Set(false)
					app.Reviews.StartFromDiff()
				},
			},
		},
	}
}

// reviewNoteAuthor is the line under a note's header naming the reviewer session that wrote it, with the check and severity of its finding; a note a person wrote shows nothing. The name's TestID is testID followed by the note's ID, as the inline card and the comment column show the same note at once.
func reviewNoteAuthor(cx *core.Scope, app *state.AppState, note func() protocol.ReviewNote, testID string) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Show{
		When: func() bool { return note().AuthorSessionID != "" },
		Then: func(cx *core.Scope) core.Node {
			author := theme.Textf(func() string {
				n := note()
				name := locales.ReviewNoteReviewer(cx)
				for _, a := range app.Sessions.Get() {
					if a.ID == n.AuthorSessionID && a.Title != "" {
						name = a.Title
						break
					}
				}
				if n.Check != "" {
					name += " · " + n.Check
				}
				return name
			}, 11.5, ui.Medium, colors.Muted)
			author.TestID = testID + core.Untracked(cx, note).ID
			author.MaxLines = 1
			author.Style.FlexShrink = core.Shrink(1)
			return core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
				Children: []core.Node{
					theme.Icon(lucide.Bot, 12, colors.Muted),
					author,
					core.Show{
						When: func() bool { return note().Severity != "" },
						Then: func(cx *core.Scope) core.Node {
							return motion.Badge{
								TextFunc: func() string {
									switch note().Severity {
									case protocol.ReviewSeverityError:
										return locales.ReviewSeverityError(cx)
									case protocol.ReviewSeverityWarning:
										return locales.ReviewSeverityWarning(cx)
									}
									return locales.ReviewSeverityInfo(cx)
								},
								VariantFunc: func() ui.BadgeVariant {
									switch note().Severity {
									case protocol.ReviewSeverityError:
										return ui.BadgeDanger
									case protocol.ReviewSeverityWarning:
										return ui.BadgeWarn
									}
									return ui.BadgeNeutral
								},
							}
						},
					},
				},
			}
		},
	}
}
