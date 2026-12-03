package workspace

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/ui/commitgraph"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/internal/ui/theme"
	"github.com/yldm/kaji/locales"
	"github.com/yldm/kaji/pkg/protocol"
)

// gitPane renders branch switching, push/pull, pull request status & CI checks, open PR list, and NSGo's commitgraph.View.
func gitPane(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	prTitle := core.NewSignal(cx, "")
	prBody := core.NewSignal(cx, "")
	prDraft := core.NewSignal(cx, false)
	generatingPR := core.NewSignal(cx, false)
	creatingPR := core.NewSignal(cx, false)
	showPRForm := core.NewSignal(cx, false)
	showOpenPRs := core.NewSignal(cx, false)
	showPRActivity := core.NewSignal(cx, false)
	showIssues := core.NewSignal(cx, false)
	issueSource := core.NewSignal(cx, "github")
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
	mergeCRLabel := func() string {
		if isGitLab() {
			return locales.GitMergeMR(cx)
		}
		return locales.GitMergePR(cx)
	}
	activeIssues := func() []protocol.ForgeIssue {
		if issueSource.Get() == "jira" {
			return app.JiraIssues.Get()
		}
		if issueSource.Get() == "linear" {
			return app.LinearIssues.Get()
		}
		return app.ForgeIssues.Get()
	}

	loadOpenPRs := func() {
		cl := app.Client()
		ws := app.SelectedWorkspace()
		if cl == nil || ws == nil {
			return
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
			defer cancel()
			if prs, err := cl.ListGitHubPRs(ctx, ws.Cwd, "open"); err == nil {
				app.Scope.Post(func() { openPRs.Set(prs) })
			}
		}()
	}

	// Git operation goroutines call this after their RPC, so the selection is read on the graph goroutine.
	refresh := func() {
		app.Scope.Post(func() {
			if ws := app.SelectedWorkspace(); ws != nil {
				app.RefreshWorkspaceSurface(ws.ID, ws.Cwd, ws.BaseBranch)
			}
		})
	}
	ops := newGitOps(cx, app, refresh, selection)

	graphCommits := core.NewMemoFunc(cx, func() []commitgraph.Commit {
		raw := app.GitCommits.Get()
		out := make([]commitgraph.Commit, 0, len(raw))
		for i, c := range raw {
			var refs []commitgraph.Ref
			for _, r := range c.Refs {
				kind := commitgraph.RefBranch
				name := r
				curr := false
				switch {
				case strings.HasPrefix(r, "HEAD -> "):
					kind = commitgraph.RefHead
					name = strings.TrimPrefix(r, "HEAD -> ")
					curr = true
				case strings.HasPrefix(r, "tag: "):
					kind = commitgraph.RefTag
					name = strings.TrimPrefix(r, "tag: ")
				case strings.Contains(r, "/"):
					kind = commitgraph.RefRemote
				}
				refs = append(refs, commitgraph.Ref{Name: name, Kind: kind, Current: curr})
			}
			out = append(out, commitgraph.Commit{
				Hash:    c.Hash,
				Parents: c.Parents,
				Short:   c.ShortHash,
				Subject: c.Subject,
				Author:  c.Author,
				Date:    c.Timestamp,
				Refs:    refs,
				Head:    i == 0,
			})
		}
		return out
	}, nil)

	return core.View{
		TestID: "pane-git",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			// Branch + Push/Pull toolbar
			core.View{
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
							ui.Icon(lucide.GitBranch, 15, colors.Muted),
							ui.Select[string]{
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
									ws := app.SelectedWorkspace()
									if cl == nil || ws == nil || branch == "" {
										return
									}
									go func() {
										ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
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
							ui.IconButton{
								TestID:    "git-new-branch-btn",
								Icon:      lucide.Plus,
								Size:      26,
								LabelFunc: func() string { return locales.GitNewBranch(cx) },
								OnPress:   func() { showNewBranch.Update(func(v bool) bool { return !v }) },
							},
							ops.baseBranchSelect(cx),
							ops.mergeMenu(cx),
						},
					},
					core.View{
						// Unset FlexShrink is 0 in NSGo, so without it the row keeps its one-line width and runs past a narrow pane instead of wrapping its buttons.
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Wrap: core.Wrap, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
						Children: []core.Node{
							ops.ship.button(cx),
							ui.Button{
								Text:    "Stash",
								Icon:    lucide.Archive,
								Variant: ui.ButtonOutline,
								Size:    ui.SizeSmall,
								OnPress: func() {
									cl := app.Client()
									ws := app.SelectedWorkspace()
									if cl == nil || ws == nil {
										return
									}
									go func() {
										ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
										defer cancel()
										if _, err := cl.Stash(ctx, ws.Cwd, "push", ""); err != nil {
											app.Scope.Post(func() { app.NotifyError(err.Error()) })
											return
										}
										refresh()
									}()
								},
							},
							ui.Button{
								TextFunc: func() string { return locales.GitPull(cx) },
								Icon:     lucide.ArrowDown,
								Variant:  ui.ButtonOutline,
								Size:     ui.SizeSmall,
								OnPress: func() {
									cl := app.Client()
									ws := app.SelectedWorkspace()
									if cl == nil || ws == nil {
										return
									}
									go func() {
										ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
										defer cancel()
										if err := cl.Pull(ctx, ws.Cwd); err != nil {
											app.Scope.Post(func() { app.NotifyError(err.Error()) })
											return
										}
										app.Scope.Post(func() { app.NotifyInfo("Pulled latest commits") })
										refresh()
									}()
								},
							},
							ui.Button{
								TextFunc: func() string { return locales.GitPush(cx) },
								Icon:     lucide.ArrowUp,
								Variant:  ui.ButtonOutline,
								Size:     ui.SizeSmall,
								OnPress: func() {
									cl := app.Client()
									ws := app.SelectedWorkspace()
									if cl == nil || ws == nil {
										return
									}
									w := *ws
									done := app.GitRecovery.BeginCheckoutOp(w.ID)
									go func() {
										// Pre-push hooks may run a test suite, so the push gets as long as a merge.
										ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
										defer cancel()
										err := cl.Push(ctx, w.Cwd)
										app.Scope.Post(func() {
											done()
											if err != nil {
												app.GitRecovery.RecordFailure(w, err, "", "")
												app.NotifyError(describeErr(cx, err))
												return
											}
											app.NotifyInfo("Pushed to remote")
										})
										refresh()
									}()
								},
							},
							ui.Button{
								TestID:   "git-issues-btn",
								TextFunc: func() string { return locales.GitIssuesTitle(cx) },
								Icon:     lucide.CircleDot,
								Variant:  ui.ButtonOutline,
								Size:     ui.SizeSmall,
								OnPress: func() {
									showIssues.Set(true)
									issueSource.Set("github")
									if ws := app.SelectedWorkspace(); ws != nil {
										app.RefreshForgeIssues(ws.Cwd)
									}
								},
							},
							ui.Button{
								TestID:  "git-linear-btn",
								Text:    "Linear",
								Icon:    lucide.ListTodo,
								Variant: ui.ButtonOutline,
								Size:    ui.SizeSmall,
								OnPress: func() {
									showIssues.Set(true)
									issueSource.Set("linear")
									app.RefreshLinearIssues()
								},
							},
							ui.Button{
								TestID: "git-jira-btn", Text: "Jira", Icon: lucide.ListTodo, Variant: ui.ButtonOutline, Size: ui.SizeSmall,
								OnPress: func() {
									showIssues.Set(true)
									issueSource.Set("jira")
									app.RefreshJiraIssues()
								},
							},
							ui.Button{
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
							ui.Button{
								TestID:   "git-create-pr-toggle",
								TextFunc: createCRLabel,
								Icon:     lucide.GitPullRequest,
								Variant:  ui.ButtonSecondary,
								Size:     ui.SizeSmall,
								OnPress:  func() { showPRForm.Update(func(v bool) bool { return !v }) },
							},
						},
					},
				},
			},
			ops.ship.dialog(cx),
			// New branch inline form
			core.Show{
				When: showNewBranch.Get,
				Then: func(cx *core.Scope) core.Node {
					createBranch := func() {
						cl := app.Client()
						ws := app.SelectedWorkspace()
						name := strings.TrimSpace(newBranchName.GetUntracked())
						if cl == nil || ws == nil || name == "" {
							return
						}
						newBranchName.Set("")
						showNewBranch.Set(false)
						go func() {
							ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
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
							ui.Input{
								TestID:      "git-new-branch-input",
								Value:       newBranchName.Get,
								OnChange:    newBranchName.Set,
								Placeholder: "feat/new-branch",
								OnSubmit:    func(string) { createBranch() },
								Style:       core.Style{FlexGrow: 1, Height: core.Pt(28)},
							},
							ui.Button{
								TextFunc: func() string { return locales.ActionCreate(cx) },
								Variant:  ui.ButtonPrimary,
								Size:     ui.SizeSmall,
								OnPress:  createBranch,
							},
							ui.Button{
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
			gitRecoveryCard(cx, app),

			// PR Status / Create PR card
			core.Show{
				When: func() bool {
					st := app.CheckoutStatus.Get()
					return (st != nil && st.PullRequest != nil) || showPRForm.Get()
				},
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{
							Padding:    core.All(12),
							Borders:    core.Edges{Bottom: 1},
							Gap:        8,
							FlexShrink: core.NoShrink,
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
									pr := app.CheckoutStatus.Get().PullRequest
									return core.View{
										Style: core.Style{Gap: 8},
										Children: []core.Node{
											core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
												Children: []core.Node{
													core.View{
														Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexGrow: 1, Wrap: core.Wrap},
														Children: []core.Node{
															ui.Icon(lucide.GitPullRequest, 15, func() core.Color { return theme.StatusSuccess(cx.Dark()) }),
															ui.Text(pr.Title, 13, ui.Medium, colors.Text),
															ui.Badge{Text: protocol.ForgeItemLabel(pr.Forge, protocol.ForgeItemChangeRequest, pr.Number)},
															ui.Badge{Text: pr.State},
															core.Show{
																When: func() bool { return len(pr.Checks) > 0 },
																Then: func(cx *core.Scope) core.Node {
																	passed, failed, pending := 0, 0, 0
																	for _, c := range pr.Checks {
																		switch c.Conclusion {
																		case "success", "neutral", "skipped":
																			passed++
																		case "failure", "cancelled", "timed_out":
																			failed++
																		default:
																			pending++
																		}
																	}
																	txt := ""
																	if failed > 0 {
																		txt = fmt.Sprintf("%s: %d failed", locales.GitChecks(cx), failed)
																	} else if pending > 0 {
																		txt = fmt.Sprintf("%s: %d running", locales.GitChecks(cx), pending)
																	} else {
																		txt = fmt.Sprintf("%s: %d passed", locales.GitChecks(cx), passed)
																	}
																	return ui.Badge{Text: txt}
																},
															},
														},
													},
													core.View{
														Style: core.Style{Direction: core.Row, Gap: 6, Wrap: core.Wrap},
														Children: []core.Node{
															core.Show{
																When: func() bool {
																	for _, c := range pr.Checks {
																		if c.Conclusion == "failure" || c.Conclusion == "cancelled" || c.Conclusion == "timed_out" {
																			return true
																		}
																	}
																	return false
																},
																Then: func(cx *core.Scope) core.Node {
																	return ui.Button{
																		TestID:   "btn-git-send-failed-checks",
																		TextFunc: func() string { return locales.GitChecksSendAgent(cx) },
																		Icon:     lucide.Bot,
																		Variant:  ui.ButtonSecondary,
																		Size:     ui.SizeSmall,
																		OnPress: func() {
																			var lines []string
																			lines = append(lines, fmt.Sprintf("Please investigate and fix the failing CI checks on %s (%s):", protocol.ForgeItemLabel(pr.Forge, protocol.ForgeItemChangeRequest, pr.Number), pr.Title))
																			for _, c := range pr.Checks {
																				if c.Conclusion == "failure" || c.Conclusion == "cancelled" || c.Conclusion == "timed_out" {
																					lines = append(lines, fmt.Sprintf("- %s (%s) %s", c.Name, c.Conclusion, c.URL))
																				}
																			}
																			app.ActivePane.Set(state.PaneChat)
																			app.SendRawPrompt(strings.Join(lines, "\n"))
																		},
																	}
																},
															},
															ui.Button{
																TestID:   "git-pr-reviews-btn",
																TextFunc: func() string { return locales.GitReviews(cx) },
																Icon:     lucide.MessageSquare,
																Variant:  ui.ButtonOutline,
																Size:     ui.SizeSmall,
																OnPress:  ops.toggleTimeline,
															},
															ui.Button{
																TestID:   "btn-git-pr-activity",
																TextFunc: func() string { return locales.GitPRActivity(cx) },
																Icon:     lucide.MessageSquare,
																Variant:  ui.ButtonOutline,
																Size:     ui.SizeSmall,
																OnPress:  func() { showPRActivity.Update(func(v bool) bool { return !v }) },
															},
															ui.Button{
																Text:    "Open",
																Variant: ui.ButtonOutline,
																Size:    ui.SizeSmall,
																OnPress: func() {
																	if pr.URL != "" {
																		cx.OpenURL(pr.URL, nil)
																	}
																},
															},
															ui.Button{
																TextFunc: mergeCRLabel,
																Variant:  ui.ButtonPrimary,
																Size:     ui.SizeSmall,
																OnPress: func() {
																	cl := app.Client()
																	ws := app.SelectedWorkspace()
																	if cl == nil || ws == nil {
																		return
																	}
																	go func() {
																		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
																		defer cancel()
																		if err := cl.MergePR(ctx, ws.Cwd, pr.Number); err != nil {
																			app.Scope.Post(func() { app.NotifyError(err.Error()) })
																			return
																		}
																		app.Scope.Post(func() { app.NotifyInfo("Merged " + protocol.LookupForgeDefinition(pr.Forge).ChangeRequestNoun) })
																		refresh()
																	}()
																},
															},
														},
													},
												},
											},
											// Clickable individual CI Check pills
											core.Show{
												When: func() bool { return len(pr.Checks) > 0 },
												Then: func(cx *core.Scope) core.Node {
													return core.View{
														Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6},
														Children: []core.Node{
															core.Each(func() []protocol.CICheck { return pr.Checks },
																func(c protocol.CICheck) string { return c.Name },
																func(cx *core.Scope, cFn func() protocol.CICheck, _ func() int) core.Node {
																	chk := cFn()
																	st := chk.Conclusion
																	if st == "" {
																		st = chk.Status
																	}
																	return base.Button{
																		Label: chk.Name,
																		OnPress: func(core.PressEvent) {
																			if isFailedCheck(chk) {
																				ops.openCheckDetails(chk)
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
																					switch st {
																					case "success", "neutral", "skipped":
																						return core.Style{Background: theme.DotSuccess(cx.Dark())}
																					case "failure", "cancelled", "timed_out":
																						return core.Style{Background: theme.DotDanger(cx.Dark())}
																					default:
																						return core.Style{Background: theme.DotRunning(cx.Dark())}
																					}
																				},
																			},
																			ui.Text(chk.Name, 11.5, ui.Regular, colors.Text),
																		},
																	}
																}),
														},
													}
												},
											},
											ops.timelineSection(cx),
											core.Show{
												When: showPRActivity.Get,
												Then: func(cx *core.Scope) core.Node {
													return core.Scroll{
														Style:    core.Style{MaxHeight: core.Pt(320)},
														Children: []core.Node{prActivityPanel(cx, app, *pr)},
													}
												},
											},
										},
									}
								},
							},
							core.Show{
								When: showPRForm.Get,
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										Style: core.Style{Gap: 8},
										Children: []core.Node{
											ui.Input{TestID: "git-pr-title", Value: prTitle.Get, OnChange: prTitle.Set, PlaceholderFunc: func() string { return locales.MetadataPRTitlePlaceholder(cx) }, Label: "PR title"},
											ui.Input{TestID: "git-pr-body", Value: prBody.Get, OnChange: prBody.Set, Multiline: true, PlaceholderFunc: func() string { return locales.MetadataPRBodyPlaceholder(cx) }, Label: "PR body"},
											ui.Checkbox{
												Checked:  prDraft.Get,
												OnChange: prDraft.Set,
												Label:    "Draft PR",
											},
											core.View{
												Style: core.Style{Direction: core.Row, Gap: 6},
												Children: []core.Node{
													ui.Button{
														TestID:   "git-pr-submit",
														TextFunc: createCRLabel,
														Variant:  ui.ButtonPrimary,
														Size:     ui.SizeSmall,
														Busy:     creatingPR.Get,
														Disabled: generatingPR.Get,
														OnPress: func() {
															cl := app.Client()
															ws := app.SelectedWorkspace()
															if cl == nil || ws == nil {
																return
															}
															// Blank title or body is drafted by the daemon from the branch diff.
															title := strings.TrimSpace(prTitle.GetUntracked())
															body := prBody.GetUntracked()
															draft := prDraft.GetUntracked()
															creatingPR.Set(true)
															go func() {
																ctx, cancel := context.WithTimeout(context.Background(), metadataRequestTimeout)
																defer cancel()
																_, err := cl.CreatePR(ctx, ws.Cwd, title, body, ws.BaseBranch, draft)
																app.Scope.Post(func() { creatingPR.Set(false) })
																if err != nil {
																	app.Scope.Post(func() { app.NotifyError(err.Error()) })
																	return
																}
																app.Scope.Post(func() {
																	showPRForm.Set(false)
																	prTitle.Set("")
																	prBody.Set("")
																	app.NotifyInfo("Created pull request")
																})
																refresh()
															}()
														},
													},
													ui.Button{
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
															ws := app.SelectedWorkspace()
															if cl == nil || ws == nil {
																return
															}
															generatingPR.Set(true)
															go func() {
																ctx, cancel := context.WithTimeout(context.Background(), metadataRequestTimeout)
																defer cancel()
																pr, err := cl.GeneratePullRequestText(ctx, ws.Cwd, ws.BaseBranch)
																app.Scope.Post(func() {
																	generatingPR.Set(false)
																	if err != nil {
																		app.NotifyError(err.Error())
																		return
																	}
																	prTitle.Set(pr.Title)
																	prBody.Set(pr.Body)
																})
															}()
														},
													},
													ui.Button{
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
			core.Show{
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
									ui.Textf(openCRsLabel, 12, ui.Semibold, colors.Text),
									ui.Button{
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
									return ui.Textf(func() string {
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
																	base.Button{
																		Label: p.Title,
																		OnPress: func(core.PressEvent) {
																			if p.URL != "" {
																				cx.OpenURL(p.URL, nil)
																			}
																		},
																		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8, Padding: core.Symmetric(4, 8), FlexGrow: 1, FlexShrink: core.Shrink(1)},
																		Children: []core.Node{
																			ui.Text(protocol.LookupForgeDefinition(p.Forge).ChangeRequestPrefix+strconv.Itoa(p.Number)+" "+p.Title, 12, ui.Medium, colors.Text),
																			ui.Badge{Text: p.HeadBranch},
																		},
																	},
																	ui.Button{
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

			// Unified GitHub and Linear task drawer.
			core.Show{
				When: showIssues.Get,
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
									ui.Textf(func() string {
										label := locales.GitIssuesTitle(cx)
										if f := app.CurrentForge(); f != nil {
											label = locales.GitForgeIssuesTitle(cx, protocol.LookupForgeDefinition(f.ID).DisplayName)
										}
										if issueSource.Get() == "linear" {
											label = "Linear"
										}
										if issueSource.Get() == "jira" {
											label = "Jira"
										}
										return fmt.Sprintf("%s (%d)", label, len(activeIssues()))
									}, 12.5, ui.Semibold, colors.Text),
									ui.IconButton{
										Icon:    lucide.X,
										Size:    20,
										Label:   "Close",
										OnPress: func() { showIssues.Set(false) },
									},
								},
							},
							core.Show{
								When: func() bool { return len(activeIssues()) == 0 },
								Then: func(cx *core.Scope) core.Node {
									return ui.Textf(func() string { return locales.GitIssuesEmpty(cx) }, 12, ui.Regular, colors.Muted)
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
																		Content:   fmt.Sprintf("%s %s", nonEmptyIssueID(is), is.Title),
																		MaxLines:  1,
																		Style:     core.Style{FontSize: 12, FontWeight: core.FontWeightMedium, FlexGrow: 1, FlexShrink: core.Shrink(1)},
																		StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} },
																	},
																	ui.Button{
																		TestID:   "btn-issue-start-" + nonEmptyIssueID(is),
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
					commitgraph.View{
						TestID:    "git-commit-graph",
						Commits:   graphCommits.Get,
						Selection: selection,
						Label:     locales.GitCommits(cx),
						Empty: core.View{
							Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
							Children: []core.Node{
								ui.Text("No Git commits in this workspace", 13, ui.Regular, colors.Muted),
							},
						},
						Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
					},
					ops.commitDiffPanel(cx, selection),
				},
			},
			ops.checkDetailsDialog(cx),
		},
	}
}

func nonEmptyIssueID(issue protocol.ForgeIssue) string {
	if issue.Identifier != "" {
		return issue.Identifier
	}
	return fmt.Sprintf("#%d", issue.Number)
}
