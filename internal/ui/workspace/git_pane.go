package workspace

import (
	"context"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/ui/commitgraph"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/internal/ui/theme"
	"github.com/yldm/kaji/locales"
)

// gitPane renders branch switching, push/pull, pull request status & CI checks, and NSGo's commitgraph.View.
func gitPane(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	prTitle := core.NewSignal(cx, "")
	prBody := core.NewSignal(cx, "")
	prDraft := core.NewSignal(cx, false)
	showPRForm := core.NewSignal(cx, false)
	showNewBranch := core.NewSignal(cx, false)
	newBranchName := core.NewSignal(cx, "")
	selection := ui.NewSelection(cx, false)

	refresh := func() {
		if ws := app.SelectedWorkspace(); ws != nil {
			app.RefreshWorkspaceSurface(ws.ID, ws.Cwd, ws.BaseBranch)
		}
	}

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
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Wrap: core.Wrap},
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
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Wrap: core.Wrap},
						Children: []core.Node{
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
									go func() {
										ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
										defer cancel()
										if err := cl.Push(ctx, ws.Cwd); err != nil {
											app.Scope.Post(func() { app.NotifyError(err.Error()) })
											return
										}
										app.Scope.Post(func() { app.NotifyInfo("Pushed to remote") })
										refresh()
									}()
								},
							},
							ui.Button{
								TextFunc: func() string { return locales.GitCreatePR(cx) },
								Icon:     lucide.GitPullRequest,
								Variant:  ui.ButtonSecondary,
								Size:     ui.SizeSmall,
								OnPress:  func() { showPRForm.Update(func(v bool) bool { return !v }) },
							},
						},
					},
				},
			},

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
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
										Children: []core.Node{
											core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexGrow: 1, Wrap: core.Wrap},
												Children: []core.Node{
													ui.Icon(lucide.GitPullRequest, 15, func() core.Color { return theme.StatusSuccess(cx.Dark()) }),
													ui.Text(pr.Title, 13, ui.Medium, colors.Text),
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
																txt = "Checks: failing"
															} else if pending > 0 {
																txt = "Checks: running"
															} else {
																txt = "Checks: passing"
															}
															return ui.Badge{Text: txt}
														},
													},
												},
											},
											core.View{
												Style: core.Style{Direction: core.Row, Gap: 6},
												Children: []core.Node{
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
														TextFunc: func() string { return locales.GitMergePR(cx) },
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
																app.Scope.Post(func() { app.NotifyInfo("Merged pull request") })
																refresh()
															}()
														},
													},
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
											ui.Input{Value: prTitle.Get, OnChange: prTitle.Set, Placeholder: "Pull request title", Label: "PR title"},
											ui.Input{Value: prBody.Get, OnChange: prBody.Set, Multiline: true, Placeholder: "Describe your changes...", Label: "PR body"},
											ui.Checkbox{
												Checked:  prDraft.Get,
												OnChange: prDraft.Set,
												Label:    "Draft PR",
											},
											core.View{
												Style: core.Style{Direction: core.Row, Gap: 6},
												Children: []core.Node{
													ui.Button{
														TextFunc: func() string { return locales.GitCreatePR(cx) },
														Variant:  ui.ButtonPrimary,
														Size:     ui.SizeSmall,
														OnPress: func() {
															cl := app.Client()
															ws := app.SelectedWorkspace()
															if cl == nil || ws == nil {
																return
															}
															title := strings.TrimSpace(prTitle.GetUntracked())
															body := prBody.GetUntracked()
															draft := prDraft.GetUntracked()
															if title == "" {
																app.NotifyError("Enter a PR title")
																return
															}
															go func() {
																ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
																defer cancel()
																if _, err := cl.CreatePR(ctx, ws.Cwd, title, body, ws.BaseBranch, draft); err != nil {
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
						Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
					},
				},
			},
		},
	}
}
