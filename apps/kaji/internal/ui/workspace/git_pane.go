package workspace

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/ui/commitgraph"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// gitPane renders the Ship primary action, branch switching, pull, pull request status & CI checks, open PR list, and NSGo's commitgraph.View.
func gitPane(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	prTitle := core.NewSignal(cx, "")
	prBody := core.NewSignal(cx, "")
	prDraft := core.NewSignal(cx, false)
	generatingPR := core.NewSignal(cx, false)
	creatingPR := core.NewSignal(cx, false)
	showPRForm := app.Ship.PRFormOpen
	showOpenPRs := core.NewSignal(cx, false)
	showPRActivity := core.NewSignal(cx, false)
	openPRs := core.NewSignalFunc(cx, []protocol.PullRequestInfo(nil), nil)
	showNewBranch := core.NewSignal(cx, false)
	newBranchName := core.NewSignal(cx, "")
	selection := ui.NewSelection(cx, false)
	// isGitLab switches change-request wording to GitLab's "merge request".
	isGitLab := func() bool {
		f := app.CurrentForge()
		return f != nil && f.ID == "gitlab"
	}
	openCRsLabel := func() string {
		if isGitLab() {
			return locales.GitOpenMRs(cx)
		}
		return locales.GitOpenPRs(cx)
	}
	createCRLabel := func() string {
		if isGitLab() {
			return locales.GitCreateMR(cx)
		}
		return locales.GitCreatePR(cx)
	}
	activeIssues := func() []protocol.ForgeIssue {
		switch app.TaskDrawer.Get() {
		case state.TaskSourceJira:
			return app.JiraIssues.Get()
		case state.TaskSourceLinear:
			return app.LinearIssues.Get()
		}
		return app.ForgeIssues.Get()
	}

	loadOpenPRs := func() {
		cl := app.Client()
		ws := app.GitWorkspace()
		if cl == nil || ws == nil {
			return
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()
			if prs, err := cl.ListGitHubPRs(ctx, ws.Cwd, "open"); err == nil {
				app.Scope.Post(func() {
					if app.InCheckout(*ws) {
						openPRs.Set(prs)
					}
				})
			}
		}()
	}

	// Git operation goroutines call this after their RPC, so the selection is read on the graph goroutine.
	refresh := func() {
		app.Scope.Post(func() {
			if ws := app.GitWorkspace(); ws != nil {
				app.RefreshWorkspaceSurface(ws.ID, ws.Cwd, ws.BaseBranch)
			}
		})
	}
	ops := NewGitOps(cx, app, refresh, selection)

	graphCommits := core.NewMemoFunc(cx, func() []commitgraph.Commit {
		raw := app.GitCommits.Get()
		out := make([]commitgraph.Commit, 0, len(raw))
		for _, c := range raw {
			refs := graphRefs(c)
			out = append(out, commitgraph.Commit{
				Hash:    c.Hash,
				Parents: c.Parents,
				Short:   c.ShortHash,
				Subject: c.Subject,
				Author:  c.Author,
				Date:    c.Timestamp,
				Refs:    refs,
				Head:    slices.ContainsFunc(refs, func(r commitgraph.Ref) bool { return r.Kind == commitgraph.RefHead }),
			})
		}
		return out
	}, nil)

	instrumentOpen, toggleInstrument := instrumentState(cx)
	details := toolDetails.Use(cx)
	return core.View{
		TestID: "pane-git",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			// Keep the delivery controls reachable when Studio opens a workspace with its desktop header collapsed.
			core.Show{
				When: func() bool {
					if details() {
						return false
					}
					id := app.SelectedWorkspaceID.Get()
					for _, item := range app.Bots.StudioItems.Get() {
						if item.WorkspaceID == id && item.Studio != nil && item.Studio.BaseTree != "" {
							return true
						}
					}
					return false
				},
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.Symmetric(8, 12), Borders: core.Edges{Bottom: 1}, FlexShrink: core.NoShrink},
						StyleFunc: func() core.Style {
							return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}}
						},
						Children: []core.Node{PrimaryAction(cx, app)},
					}
				},
			},
			// Branch + Pull toolbar
			equipment(cx, state.PaneGit, instrumentOpen, toggleInstrument, core.View{
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Padding:        core.Symmetric(8, 12),
					Borders:        core.Edges{Bottom: 1},
					Gap:            8,
					Wrap:           core.Wrap,
					FlexShrink:     core.NoShrink,
				},
				StyleFunc: func() core.Style {
					return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}}
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Wrap: core.Wrap, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
						Children: []core.Node{
							theme.Icon(lucide.GitBranch, 15, colors.Muted),
							motion.Select[string]{
								TestID: "git-branch-select",
								Style:  core.Style{Width: core.Pt(148), Height: core.Pt(28), FontSize: 12},
								Value: func() string {
									if st := app.CheckoutStatus.Get(); st != nil {
										return st.Branch
									}
									return ""
								},
								OnChange: func(branch string) {
									cl := app.Client()
									ws := app.GitWorkspace()
									if cl == nil || ws == nil || branch == "" {
										return
									}
									go func() {
										ctx, cancel := context.WithTimeout(context.Background(), state.GitSwitchTimeout)
										defer cancel()
										if err := cl.SwitchBranch(ctx, ws.Cwd, branch, false); err != nil {
											app.Scope.Post(func() { app.NotifyError(err.Error()) })
											return
										}
										app.Scope.Post(func() { app.NotifyInfo(branch) })
										refresh()
									}()
								},
								OptionsFunc: func() []ui.Option[string] {
									branches := app.GitBranches.Get()
									out := make([]ui.Option[string], 0, len(branches))
									for _, b := range branches {
										out = append(out, ui.Option[string]{Value: b, Label: b})
									}
									return out
								},
							},
							motion.IconButton{
								TestID:    "git-new-branch-btn",
								Icon:      lucide.Plus,
								Size:      26,
								LabelFunc: func() string { return locales.GitNewBranch(cx) },
								OnPress:   func() { showNewBranch.Update(func(v bool) bool { return !v }) },
							},
							core.Show{When: func() bool { return app.ActiveRepository() == "" }, Then: ops.baseBranchSelect},
							ops.mergeMenu(cx),
						},
					},
					core.View{
						// Unset FlexShrink is 0 in NSGo, so without it the row keeps its one-line width and runs past a narrow pane instead of wrapping its buttons.
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Wrap: core.Wrap, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
						Children: []core.Node{
							ops.Ship.button(cx),
							motion.Action{
								TextFunc: func() string { return locales.ShipStash(cx) },
								Icon:     lucide.Archive,
								Variant:  ui.ButtonOutline,
								Size:     ui.SizeSmall,
								OnPress: func() {
									cl := app.Client()
									ws := app.GitWorkspace()
									if cl == nil || ws == nil {
										return
									}
									go func() {
										ctx, cancel := context.WithTimeout(context.Background(), state.GitChangeTimeout)
										defer cancel()
										if _, err := cl.Stash(ctx, ws.Cwd, "push", ""); err != nil {
											app.Scope.Post(func() { app.NotifyError(err.Error()) })
											return
										}
										refresh()
									}()
								},
							},
							motion.Action{
								TestID:   "git-pull",
								TextFunc: func() string { return PullLabel(cx, app) },
								Icon:     lucide.ArrowDown,
								Variant:  ui.ButtonOutline,
								Size:     ui.SizeSmall,
								Disabled: app.Ship.Running,
								Busy:     func() bool { r := app.Ship.Current(); return r.Phase == state.ShipRunning && r.Kind == state.ShipPull },
								OnPress:  func() { app.Ship.Run(state.ShipPull, shipTimeout, shipPullOp(false)) },
							},
							core.Show{When: app.RepositoryPaneAvailable, Then: func(cx *core.Scope) core.Node {
								icon, label := shellkit.PaneMeta(cx, state.PaneRepository)
								return motion.Action{TestID: "git-open-repository", TextFunc: label, Icon: icon, Variant: ui.ButtonOutline, Size: ui.SizeSmall, OnPress: func() { app.OpenPane(state.PaneRepository) }}
							}},
							motion.Action{
								TestID:   "git-open-prs-btn",
								TextFunc: openCRsLabel,
								Icon:     lucide.ListChecks,
								Variant:  ui.ButtonOutline,
								Size:     ui.SizeSmall,
								OnPress: func() {
									next := !showOpenPRs.GetUntracked()
									showOpenPRs.Set(next)
									if next {
										loadOpenPRs()
									}
								},
							},
						},
					},
				},
			}),
			ForgeSignInHint(cx, app, refresh, core.Style{Padding: core.Symmetric(8, 12), Borders: core.Edges{Bottom: 1}}),
			repositoryLimits(cx, app),
			ops.Ship.dialog(cx),
			// New branch inline form
			motion.Reveal{
				When: showNewBranch.Get,
				Then: func(cx *core.Scope) core.Node {
					createBranch := func() {
						cl := app.Client()
						ws := app.GitWorkspace()
						name := strings.TrimSpace(newBranchName.GetUntracked())
						if cl == nil || ws == nil || name == "" {
							return
						}
						newBranchName.Set("")
						showNewBranch.Set(false)
						go func() {
							ctx, cancel := context.WithTimeout(context.Background(), state.GitSwitchTimeout)
							defer cancel()
							if err := cl.SwitchBranch(ctx, ws.Cwd, name, true); err != nil {
								app.Scope.Post(func() { app.NotifyError(err.Error()) })
								return
							}
							refresh()
						}()
					}
					return core.View{
						Style: core.Style{
							Direction:  core.Row,
							AlignItems: core.AlignCenter,
							Gap:        6,
							Padding:    core.Symmetric(6, 12),
							Borders:    core.Edges{Bottom: 1},
							FlexShrink: core.NoShrink,
						},
						StyleFunc: func() core.Style {
							return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Bottom: colors.Line()}}
						},
						Children: []core.Node{
							motion.Input{
								TestID:      "git-new-branch-input",
								Value:       newBranchName.Get,
								OnChange:    newBranchName.Set,
								Placeholder: "feat/new-branch",
								OnSubmit:    func(string) { createBranch() },
								Style:       core.Style{FlexGrow: 1, Height: core.Pt(28)},
							},
							motion.Action{
								TextFunc: func() string { return locales.ActionCreate(cx) },
								Variant:  ui.ButtonPrimary,
								Size:     ui.SizeSmall,
								OnPress:  createBranch,
							},
							motion.Action{
								TextFunc: func() string { return locales.ActionCancel(cx) },
								Variant:  ui.ButtonGhost,
								Size:     ui.SizeSmall,
								OnPress:  func() { showNewBranch.Set(false) },
							},
						},
					}
				},
			},

			ops.renameForm(cx),

			// PR Status / Create PR card
			core.Show{
				When: func() bool {
					st := app.CheckoutStatus.Get()
					return (st != nil && st.PullRequest != nil) || showPRForm.Get()
				},
				Then: func(cx *core.Scope) core.Node {
					// The section gives up height to its activity list, which scrolls, rather than run past the pane's bottom under the composer when the list is open in a short pane.
					return core.View{
						Style: core.Style{
							Padding:    core.All(12),
							Borders:    core.Edges{Bottom: 1},
							Gap:        8,
							FlexShrink: core.Shrink(1),
							MinHeight:  core.Pt(0),
						},
						StyleFunc: func() core.Style {
							return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Bottom: colors.Line()}}
						},
						Children: []core.Node{
							core.Show{
								When: func() bool {
									st := app.CheckoutStatus.Get()
									return st != nil && st.PullRequest != nil
								},
								Then: func(cx *core.Scope) core.Node {
									// The card stays mounted while the branch has a change request, so it reads the request each time the status refreshes: its checks finish and its state changes under it.
									pr := func() protocol.PullRequestInfo {
										if st := app.CheckoutStatus.Get(); st != nil && st.PullRequest != nil {
											return *st.PullRequest
										}
										return protocol.PullRequestInfo{}
									}
									return core.View{
										Style: core.Style{Gap: 8, FlexShrink: core.Shrink(1), MinHeight: core.Pt(0)},
										Children: []core.Node{
											core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
												Children: []core.Node{
													core.View{
														Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexGrow: 1, Wrap: core.Wrap},
														Children: []core.Node{
															theme.Icon(lucide.GitPullRequest, 15, func() core.Color { return theme.StatusSuccess(cx.Dark()) }),
															theme.Textf(func() string { return pr().Title }, 13, ui.Medium, colors.Text),
															motion.Badge{TextFunc: func() string {
																p := pr()
																return protocol.ForgeItemLabel(p.Forge, protocol.ForgeItemChangeRequest, p.Number)
															}},
															motion.Badge{TextFunc: func() string { return pr().State }},
															core.Show{
																When: func() bool { return len(pr().Checks) > 0 },
																Then: func(cx *core.Scope) core.Node {
																	return motion.Badge{TextFunc: func() string {
																		passed, failed, pending := 0, 0, 0
																		for _, c := range pr().Checks {
																			switch c.Conclusion {
																			case "success", "neutral", "skipped":
																				passed++
																			case "failure", "cancelled", "timed_out":
																				failed++
																			default:
																				pending++
																			}
																		}
																		if failed > 0 {
																			return locales.GitChecksFailedCount(cx, failed)
																		} else if pending > 0 {
																			return locales.GitChecksRunningCount(cx, pending)
																		}
																		return locales.GitChecksPassedCount(cx, passed)
																	}}
																},
															},
														},
													},
													core.View{
														Style: core.Style{Direction: core.Row, Gap: 6, Wrap: core.Wrap},
														Children: []core.Node{
															core.Show{
																When: func() bool {
																	for _, c := range pr().Checks {
																		if c.Conclusion == "failure" || c.Conclusion == "cancelled" || c.Conclusion == "timed_out" {
																			return true
																		}
																	}
																	return false
																},
																Then: func(cx *core.Scope) core.Node {
																	return motion.Action{
																		TestID:   "btn-git-send-failed-checks",
																		TextFunc: func() string { return locales.GitChecksSendSession(cx) },
																		Icon:     lucide.Bot,
																		Variant:  ui.ButtonSecondary,
																		Size:     ui.SizeSmall,
																		OnPress: func() {
																			app.ActivePane.Set(state.PaneChat)
																			app.SendRawPrompt(app.InRepository(failedChecksPrompt(pr())))
																		},
																	}
																},
															},
															motion.Action{
																TestID:   "git-pr-reviews-btn",
																TextFunc: func() string { return locales.GitReviews(cx) },
																Icon:     lucide.MessageSquare,
																Variant:  ui.ButtonOutline,
																Size:     ui.SizeSmall,
																OnPress:  ops.toggleTimeline,
															},
															motion.Action{
																TestID:   "btn-git-pr-activity",
																TextFunc: func() string { return locales.GitPRActivity(cx) },
																Icon:     lucide.MessageSquare,
																Variant:  ui.ButtonOutline,
																Size:     ui.SizeSmall,
																OnPress:  func() { showPRActivity.Update(func(v bool) bool { return !v }) },
															},
															motion.Action{
																TextFunc: func() string { return locales.ShellOpen(cx) },
																Variant:  ui.ButtonOutline,
																Size:     ui.SizeSmall,
																OnPress: func() {
																	if url := pr().URL; url != "" {
																		cx.OpenURL(url, nil)
																	}
																},
															},
														},
													},
												},
											},
											// Clickable individual CI Check pills
											core.Show{
												When: func() bool { return len(pr().Checks) > 0 },
												Then: func(cx *core.Scope) core.Node {
													return core.View{
														Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6},
														Children: []core.Node{
															core.Each(func() []protocol.CICheck { return pr().Checks },
																func(c protocol.CICheck) string { return c.Name },
																func(cx *core.Scope, cFn func() protocol.CICheck, _ func() int) core.Node {
																	// The row is kept by the check's name while its status and conclusion change.
																	chk := core.Untracked(cx, cFn)
																	st := func() string {
																		c := cFn()
																		if c.Conclusion != "" {
																			return c.Conclusion
																		}
																		return c.Status
																	}
																	return motion.Button{
																		Label: chk.Name,
																		OnPress: func(core.PressEvent) {
																			chk := core.Untracked(cx, cFn)
																			if isFailedCheck(chk) {
																				ops.OpenCheckDetails(chk)
																				return
																			}
																			if chk.URL != "" {
																				cx.OpenURL(chk.URL, nil)
																			}
																		},
																		Style: core.Style{
																			Direction:    core.Row,
																			AlignItems:   core.AlignCenter,
																			Gap:          5,
																			Padding:      core.Symmetric(3, 8),
																			CornerRadius: 6,
																			BorderWidth:  1,
																		},
																		StyleFunc: func() core.Style {
																			return core.Style{Background: colors.Surface(), BorderColor: colors.Line()}
																		},
																		Children: []core.Node{
																			core.View{
																				Style: core.Style{Width: core.Pt(6), Height: core.Pt(6), CornerRadius: 3},
																				StyleFunc: func() core.Style {
																					switch st() {
																					case "success", "neutral", "skipped":
																						return core.Style{Background: theme.DotSuccess(cx.Dark())}
																					case "failure", "cancelled", "timed_out":
																						return core.Style{Background: theme.DotDanger(cx.Dark())}
																					default:
																						return core.Style{Background: theme.DotRunning(cx.Dark())}
																					}
																				},
																			},
																			theme.Text(chk.Name, 11.5, ui.Regular, colors.Text),
																		},
																	}
																}),
														},
													}
												},
											},
											prThreadsLink(cx, app),
											ops.timelineSection(cx),
											motion.Reveal{
												When: showPRActivity.Get,
												Then: func(cx *core.Scope) core.Node {
													return core.Scroll{
														Style:    core.Style{MaxHeight: core.Pt(320), FlexShrink: core.Shrink(1), MinHeight: core.Pt(0)},
														Children: []core.Node{prActivityPanel(cx, app, pr)},
													}
												},
											},
										},
									}
								},
							},
							motion.Reveal{
								When: showPRForm.Get,
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										Style: core.Style{Gap: 8},
										Children: []core.Node{
											motion.Input{TestID: "git-pr-title", Value: prTitle.Get, OnChange: prTitle.Set, PlaceholderFunc: func() string { return locales.MetadataPRTitlePlaceholder(cx) }, LabelFunc: func() string { return locales.GitPRTitleLabel(cx) }},
											motion.Input{TestID: "git-pr-body", Value: prBody.Get, OnChange: prBody.Set, Multiline: true, PlaceholderFunc: func() string { return locales.MetadataPRBodyPlaceholder(cx) }, LabelFunc: func() string { return locales.GitPRBodyLabel(cx) }},
											motion.Checkbox{
												Checked:   prDraft.Get,
												OnChange:  prDraft.Set,
												LabelFunc: func() string { return locales.GitPRDraftLabel(cx) },
											},
											core.View{
												Style: core.Style{Direction: core.Row, Gap: 6},
												Children: []core.Node{
													motion.Action{
														TestID:   "git-pr-submit",
														TextFunc: createCRLabel,
														Variant:  ui.ButtonPrimary,
														Size:     ui.SizeSmall,
														Busy:     creatingPR.Get,
														Disabled: generatingPR.Get,
														OnPress: func() {
															cl := app.Client()
															ws := app.GitWorkspace()
															if cl == nil || ws == nil {
																return
															}
															// Blank title or body is drafted by the daemon from the branch diff.
															title := strings.TrimSpace(prTitle.GetUntracked())
															body := prBody.GetUntracked()
															draft, session := prDraft.GetUntracked(), app.SelectedSessionID.GetUntracked()
															creatingPR.Set(true)
															go func() {
																ctx, cancel := context.WithTimeout(context.Background(), MetadataRequestTimeout)
																defer cancel()
																_, err := cl.CreatePR(ctx, ws.Cwd, title, body, ws.BaseBranch, draft, session)
																app.Scope.Post(func() { creatingPR.Set(false) })
																if err != nil {
																	app.Scope.Post(func() { app.NotifyError(err.Error()) })
																	return
																}
																app.Scope.Post(func() {
																	if app.InCheckout(*ws) {
																		showPRForm.Set(false)
																		prTitle.Set("")
																		prBody.Set("")
																	}
																	app.NotifyInfo(locales.GitPRCreated(cx))
																})
																refresh()
															}()
														},
													},
													motion.Action{
														TestID:        "git-pr-generate",
														TextFunc:      func() string { return locales.MetadataGenerate(cx) },
														Icon:          lucide.Sparkles,
														Variant:       ui.ButtonOutline,
														Size:          ui.SizeSmall,
														Busy:          generatingPR.Get,
														BusyLabelFunc: func() string { return locales.MetadataGenerating(cx) },
														Disabled:      creatingPR.Get,
														OnPress: func() {
															cl := app.Client()
															ws := app.GitWorkspace()
															if cl == nil || ws == nil {
																return
															}
															generatingPR.Set(true)
															go func() {
																ctx, cancel := context.WithTimeout(context.Background(), MetadataRequestTimeout)
																defer cancel()
																pr, err := cl.GeneratePullRequestText(ctx, ws.Cwd, ws.BaseBranch)
																app.Scope.Post(func() {
																	generatingPR.Set(false)
																	if err != nil {
																		app.NotifyError(err.Error())
																		return
																	}
																	if app.InCheckout(*ws) {
																		prTitle.Set(pr.Title)
																		prBody.Set(pr.Body)
																	}
																})
															}()
														},
													},
													motion.Action{
														TextFunc: func() string { return locales.ActionCancel(cx) },
														Variant:  ui.ButtonGhost,
														Size:     ui.SizeSmall,
														OnPress:  func() { showPRForm.Set(false) },
													},
												},
											},
										},
									}
								},
							},
						},
					}
				},
			},

			// Open Pull Requests drawer (GitHub Forge)
			motion.Reveal{
				When: showOpenPRs.Get,
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						TestID: "git-open-prs-drawer",
						Style: core.Style{
							Padding:    core.All(10),
							Borders:    core.Edges{Bottom: 1},
							Gap:        6,
							MaxHeight:  core.Pt(180),
							FlexShrink: core.NoShrink,
						},
						StyleFunc: func() core.Style {
							return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Bottom: colors.Line()}}
						},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
								Children: []core.Node{
									theme.Textf(openCRsLabel, 12, ui.Semibold, colors.Text),
									motion.Action{
										TextFunc: func() string { return locales.GitLoadPRs(cx) },
										Icon:     lucide.RefreshCw,
										Variant:  ui.ButtonGhost,
										Size:     ui.SizeSmall,
										OnPress:  loadOpenPRs,
									},
								},
							},
							core.Show{
								When: func() bool { return len(openPRs.Get()) == 0 },
								Then: func(cx *core.Scope) core.Node {
									return theme.Textf(func() string {
										if isGitLab() {
											return locales.GitNoOpenMRs(cx)
										}
										return locales.GitNoOpenPRs(cx)
									}, 12, ui.Regular, colors.Muted)
								},
								Else: func(cx *core.Scope) core.Node {
									return core.Scroll{
										Style: core.Style{MaxHeight: core.Pt(130)},
										Children: []core.Node{
											core.View{
												Style: core.Style{Gap: 4},
												Children: []core.Node{
													core.Each(openPRs.Get, func(p protocol.PullRequestInfo) string { return fmt.Sprintf("#%d", p.Number) },
														func(cx *core.Scope, pFn func() protocol.PullRequestInfo, _ func() int) core.Node {
															p := pFn()
															return core.View{
																Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Edges{Right: 6}, CornerRadius: 6},
																StyleFunc: func() core.Style {
																	return core.Style{Background: colors.Surface()}
																},
																Children: []core.Node{
																	motion.Button{
																		Label: p.Title,
																		OnPress: func(core.PressEvent) {
																			if p.URL != "" {
																				cx.OpenURL(p.URL, nil)
																			}
																		},
																		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8, Padding: core.Symmetric(4, 8), FlexGrow: 1, FlexShrink: core.Shrink(1)},
																		Children: []core.Node{
																			theme.Text(protocol.LookupForgeDefinition(p.Forge).ChangeRequestPrefix+strconv.Itoa(p.Number)+" "+p.Title, 12, ui.Medium, colors.Text),
																			motion.Badge{Text: p.HeadBranch},
																		},
																	},
																	motion.Action{
																		TestID:   fmt.Sprintf("btn-pr-checkout-%d", p.Number),
																		TextFunc: func() string { return locales.GitPRCheckout(cx) },
																		Icon:     lucide.GitPullRequestArrow,
																		Variant:  ui.ButtonGhost,
																		Size:     ui.SizeSmall,
																		OnPress:  func() { app.StartWorkspaceFromPR(p) },
																	},
																},
															}
														}),
												},
											},
										},
									}
								},
							},
						},
					}
				},
			},

			// Unified forge, Linear and Jira task drawer, which the header's ⋯ → Tasks opens.
			core.Show{
				When: func() bool { return app.TaskDrawer.Get() != "" },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						TestID: "git-issues-section",
						Style: core.Style{
							Padding:    core.Symmetric(8, 12),
							Borders:    core.Edges{Bottom: 1},
							Gap:        6,
							FlexShrink: core.NoShrink,
						},
						StyleFunc: func() core.Style {
							return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Bottom: colors.Line()}}
						},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
								Children: []core.Node{
									theme.Textf(func() string {
										label := locales.GitIssuesTitle(cx)
										if f := app.CurrentForge(); f != nil {
											label = locales.GitForgeIssuesTitle(cx, protocol.LookupForgeDefinition(f.ID).DisplayName)
										}
										switch app.TaskDrawer.Get() {
										case state.TaskSourceLinear:
											label = "Linear"
										case state.TaskSourceJira:
											label = "Jira"
										}
										return fmt.Sprintf("%s (%d)", label, len(activeIssues()))
									}, 12.5, ui.Semibold, colors.Text),
									motion.IconButton{
										Icon:      lucide.X,
										Size:      20,
										LabelFunc: func() string { return locales.ActionClose(cx) },
										OnPress:   func() { app.TaskDrawer.Set("") },
									},
								},
							},
							core.Show{
								When: func() bool { return len(activeIssues()) == 0 },
								Then: func(cx *core.Scope) core.Node {
									return theme.Textf(func() string { return locales.GitIssuesEmpty(cx) }, 12, ui.Regular, colors.Muted)
								},
								Else: func(cx *core.Scope) core.Node {
									return core.Scroll{
										Style: core.Style{MaxHeight: core.Pt(160)},
										Children: []core.Node{
											core.View{
												Style: core.Style{Gap: 5},
												Children: []core.Node{
													core.Each(activeIssues, func(is protocol.ForgeIssue) string {
														if is.Identifier != "" {
															return is.Identifier
														}
														return fmt.Sprintf("#%d", is.Number)
													},
														func(cx *core.Scope, item func() protocol.ForgeIssue, _ func() int) core.Node {
															is := item()
															return core.View{
																Style: core.Style{
																	Direction:      core.Row,
																	AlignItems:     core.AlignCenter,
																	JustifyContent: core.JustifySpaceBetween,
																	Padding:        core.Symmetric(6, 8),
																	CornerRadius:   6,
																	Gap:            8,
																},
																StyleFunc: func() core.Style { return core.Style{Background: colors.Surface()} },
																Children: []core.Node{
																	core.Text{
																		Content:   fmt.Sprintf("%s %s", NonEmptyIssueID(is), is.Title),
																		MaxLines:  1,
																		Style:     core.Style{FontSize: 12, FontWeight: core.FontWeightMedium, FlexGrow: 1, FlexShrink: core.Shrink(1)},
																		StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} },
																	},
																	issueBoardAction(cx, app, is),
																	motion.Action{
																		TestID:   "btn-issue-start-" + NonEmptyIssueID(is),
																		TextFunc: func() string { return locales.GitIssueStartWorktree(cx) },
																		Icon:     lucide.GitFork,
																		Variant:  ui.ButtonSecondary,
																		Size:     ui.SizeSmall,
																		OnPress:  func() { app.StartWorkspaceFromIssue(is) },
																	},
																},
															}
														}),
												},
											},
										},
									}
								},
							},
						},
					}
				},
			},

			// Commit Graph
			core.View{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8, Padding: core.Symmetric(6, 12), FlexShrink: core.NoShrink},
						Children: []core.Node{
							theme.Textf(func() string { return locales.GitCommits(cx) }, 12, ui.Medium, colors.Muted),
							motion.Checkbox{
								TestID:   "git-all-branches",
								TextFunc: func() string { return locales.GitAllBranches(cx) },
								Checked:  app.GitHistory.AllBranches.Get,
								OnChange: app.GitHistory.SetAllBranches,
							},
						},
					},
					commitgraph.View{
						TestID:     "git-commit-graph",
						Commits:    graphCommits.Get,
						Selection:  selection,
						OnLoadMore: app.GitHistory.LoadMore,
						Label:      locales.GitCommits(cx),
						Empty:      commitsEmptyState(cx, app),
						Style:      core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
					},
					ops.commitDiffPanel(cx, selection),
				},
			},
			ops.checkDetailsDialog(cx),
		},
	}
}

// commitsEmptyState stands for the commit graph while it has no commit: they are being read, could not be, or there are none.
func commitsEmptyState(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	centered := core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 8, Padding: core.All(16)}
	return core.Show{
		When: app.GitHistory.Loading.Get,
		Then: func(cx *core.Scope) core.Node {
			return PaneLoading("git-commits-loading", colors.Muted, func() string { return locales.GitCommitsLoading(cx) })
		},
		Else: func(cx *core.Scope) core.Node {
			return core.Show{
				When: func() bool { return app.GitHistory.Error.Get() != "" },
				Then: func(cx *core.Scope) core.Node {
					return core.View{TestID: "git-commits-failed", Style: centered, Children: []core.Node{
						theme.IconOf(lucide.TriangleAlert, 24, func() core.Color { return theme.StatusWarning(cx.Dark()) }),
						theme.Textf(app.GitHistory.Error.Get, 14, ui.Medium, colors.Text),
						motion.Action{TestID: "git-commits-retry", TextFunc: func() string { return locales.GitReadRetry(cx) }, Variant: ui.ButtonOutline, Size: ui.SizeSmall, OnPress: app.GitHistory.Retry},
					}}
				},
				Else: func(cx *core.Scope) core.Node {
					return core.View{Style: centered, Children: []core.Node{
						motion.Dial(cx, "pane-git"),
						theme.Textf(func() string { return locales.GitNoCommits(cx) }, 14, ui.Medium, colors.Text),
					}}
				},
			}
		},
	}
}

// graphRefs are the refs of a commit as the graph draws them.
func graphRefs(c protocol.GitCommit) []commitgraph.Ref {
	if c.RefList == nil {
		return shortRefs(c.Refs)
	}
	kinds := map[string]commitgraph.RefKind{protocol.GitRefBranch: commitgraph.RefBranch, protocol.GitRefRemote: commitgraph.RefRemote, protocol.GitRefTag: commitgraph.RefTag, protocol.GitRefHead: commitgraph.RefHead}
	refs := make([]commitgraph.Ref, 0, len(c.RefList))
	for _, r := range c.RefList {
		kind, known := kinds[r.Kind]
		if !known {
			continue
		}
		if r.Current {
			kind = commitgraph.RefHead
		}
		refs = append(refs, commitgraph.Ref{Name: r.Name, Kind: kind, Current: r.Current})
	}
	return refs
}

// shortRefs guesses the kinds of refs from a daemon that sends only their short names, where any branch with a slash looks like a remote's.
func shortRefs(short []string) []commitgraph.Ref {
	var refs []commitgraph.Ref
	for _, r := range short {
		ref := commitgraph.Ref{Name: r}
		if r == "HEAD" {
			ref.Kind, ref.Current = commitgraph.RefHead, true
		} else if name, ok := strings.CutPrefix(r, "HEAD -> "); ok {
			ref = commitgraph.Ref{Name: name, Kind: commitgraph.RefHead, Current: true}
		} else if name, ok := strings.CutPrefix(r, "tag: "); ok {
			ref = commitgraph.Ref{Name: name, Kind: commitgraph.RefTag}
		} else if strings.Contains(r, "/") {
			ref.Kind = commitgraph.RefRemote
		}
		refs = append(refs, ref)
	}
	return refs
}

// PullLabel is Pull with the number of commits it brings.
func PullLabel(cx *core.Scope, app *state.AppState) string {
	if st := app.CheckoutStatus.Get(); st != nil && st.Behind > 0 {
		return locales.GitPullCount(cx, strconv.Itoa(st.Behind))
	}
	return locales.GitPull(cx)
}

func NonEmptyIssueID(issue protocol.ForgeIssue) string {
	if issue.Identifier != "" {
		return issue.Identifier
	}
	return fmt.Sprintf("#%d", issue.Number)
}
