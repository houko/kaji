package screens

import (
	"context"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/internal/ui/theme"
	"github.com/yldm/kaji/locales"
	"github.com/yldm/kaji/pkg/protocol"
)

// ProjectsScreen implements Paseo's canonical list+detail Projects manager.
func ProjectsScreen(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	setupDraft := core.NewSignal(cx, "")
	nameDraft := core.NewSignal(cx, "")
	showClone := core.NewSignal(cx, false)
	cloneRepo := core.NewSignal(cx, "")
	cloneDir := core.NewSignal(cx, "")

	selectedProj := core.NewMemo(cx, func() *protocol.Project {
		id := app.SelectedProjID.Get()
		for _, p := range app.Projects.Get() {
			if p.ID == id {
				cp := p
				return &cp
			}
		}
		if list := app.Projects.Get(); len(list) > 0 {
			cp := list[0]
			return &cp
		}
		return nil
	})

	cx.Effect(func() {
		p := selectedProj.Get()
		cx.Untrack(func() {
			if p != nil {
				nameDraft.Set(p.Name)
				setupDraft.Set(p.WorktreeSetup)
			}
		})
	})

	isCompact := core.NewMemo(cx, func() bool {
		w := cx.Env().Window().Width
		return w > 0 && w < theme.CompactBreakpoint
	})

	return core.View{
		TestID: "screen-projects",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			screenHeader(cx, app, lucide.FolderGit2, func() string { return locales.ProjectsTitle(cx) },
				core.View{
					Style: core.Style{Direction: core.Row, Gap: 6},
					Children: []core.Node{
						ui.Button{
							TestID:  "projects-clone-toggle",
							Text:    "Clone GitHub",
							Icon:    lucide.GitBranch,
							Variant: ui.ButtonOutline,
							Size:    ui.SizeSmall,
							OnPress: func() { showClone.Update(func(v bool) bool { return !v }) },
						},
						ui.Button{
							TestID:   "projects-add-btn",
							TextFunc: func() string { return locales.ProjectsAdd(cx) },
							Icon:     lucide.Plus,
							Variant:  ui.ButtonSecondary,
							Size:     ui.SizeSmall,
							OnPress:  func() { app.NewWorkspaceOpen.Set(true) },
						},
					},
				}),
			core.Show{
				When: showClone.Get,
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						TestID: "projects-clone-bar",
						Style: core.Style{
							Direction:  core.Row,
							AlignItems: core.AlignCenter,
							Gap:        8,
							Padding:    core.Symmetric(8, 16),
							Borders:    core.Edges{Bottom: 1},
							Wrap:       core.Wrap,
							FlexShrink: core.NoShrink,
						},
						StyleFunc: func() core.Style {
							return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Bottom: colors.Line()}}
						},
						Children: []core.Node{
							ui.Input{
								Value:       cloneRepo.Get,
								OnChange:    cloneRepo.Set,
								Placeholder: "owner/repo or https://github.com/...",
								Label:       "GitHub repository",
								Style:       core.Style{Width: core.Pt(240), Height: core.Pt(28)},
							},
							ui.Input{
								Value:       cloneDir.Get,
								OnChange:    cloneDir.Set,
								Placeholder: "Target folder (optional)",
								Label:       "Target folder",
								Style:       core.Style{Width: core.Pt(200), Height: core.Pt(28)},
							},
							ui.Button{
								Text:    "Clone",
								Variant: ui.ButtonPrimary,
								Size:    ui.SizeSmall,
								OnPress: func() {
									cl := app.Client()
									repo := strings.TrimSpace(cloneRepo.GetUntracked())
									dir := strings.TrimSpace(cloneDir.GetUntracked())
									if cl == nil || repo == "" {
										return
									}
									app.NotifyInfo("Cloning " + repo + "…")
									go func() {
										ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
										defer cancel()
										path, _, err := cl.CloneRepo(ctx, repo, dir, "https")
										app.Scope.Post(func() {
											if err != nil {
												app.NotifyError(err.Error())
												return
											}
											cloneRepo.Set("")
											cloneDir.Set("")
											showClone.Set(false)
											app.NotifyInfo("Cloned into " + path)
										})
										app.RefreshAll()
									}()
								},
							},
						},
					}
				},
			},
			core.Show{
				When: func() bool { return len(app.Projects.Get()) == 0 },
				Then: func(cx *core.Scope) core.Node {
					return centeredEmpty(cx, lucide.FolderGit2, func() string { return locales.ProjectsEmpty(cx) },
						ui.Button{
							TextFunc: func() string { return locales.ProjectsAdd(cx) },
							Variant:  ui.ButtonGhost,
							OnPress:  func() { app.NewWorkspaceOpen.Set(true) },
						})
				},
				Else: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
						StyleFunc: func() core.Style {
							if isCompact.Get() {
								return core.Style{Direction: core.Column}
							}
							return core.Style{Direction: core.Row}
						},
						Children: []core.Node{
							// Left list (desktop) / Top strip (mobile)
							core.Scroll{
								StyleFunc: func() core.Style {
									if isCompact.Get() {
										return core.Style{
											Height:       core.Pt(110),
											FlexShrink:   core.NoShrink,
											Borders:      core.Edges{Bottom: 1},
											Background:   theme.SidebarSurface(cx),
											BorderColors: core.EdgeColors{Bottom: colors.Line()},
										}
									}
									return core.Style{
										Width:        core.Pt(240),
										FlexShrink:   core.NoShrink,
										Borders:      core.Edges{Right: 1},
										Background:   theme.SidebarSurface(cx),
										BorderColors: core.EdgeColors{Right: colors.Line()},
									}
								},
								Children: []core.Node{
									core.View{
										Style: core.Style{Padding: core.All(8), Gap: 2},
										Children: []core.Node{
											core.Each(app.Projects.Get, func(p protocol.Project) string { return p.ID },
												func(cx *core.Scope, item func() protocol.Project, _ func() int) core.Node {
													sel := func() bool {
														sp := selectedProj.Get()
														return sp != nil && sp.ID == item().ID
													}
													return base.Button{
														LabelFunc: func() string { return item().Name },
														OnPress:   func(core.PressEvent) { app.SelectedProjID.Set(item().ID) },
														Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(8, 10), CornerRadius: 8},
														StyleFunc: func() core.Style {
															if sel() {
																return core.Style{Background: colors.Now().Selection, Color: colors.Text()}
															}
															return core.Style{Color: colors.Muted()}
														},
														Children: []core.Node{
															core.View{
																Style: core.Style{Width: core.Pt(22), Height: core.Pt(22), CornerRadius: 5, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
																StyleFunc: func() core.Style {
																	return core.Style{Background: theme.IdentityFill(theme.DeriveIdentityName(item().ID))}
																},
																Children: []core.Node{
																	core.Text{
																		ContentFunc: func() string {
																			n := strings.TrimSpace(item().Name)
																			if n == "" {
																				return "P"
																			}
																			return strings.ToUpper(string([]rune(n)[0]))
																		},
																		Style: core.Style{FontSize: 11, FontWeight: core.FontWeightSemibold, Color: core.RGB(0xffffff)},
																	},
																},
															},
															core.Text{ContentFunc: func() string { return item().Name }, MaxLines: 1, Style: core.Style{FontSize: 13}},
														},
													}
												}),
										},
									},
								},
							},
							// Right detail column (max 720pt)
							core.Scroll{
								Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
								Children: []core.Node{
									core.View{
										Style: core.Style{Padding: core.All(24), AlignItems: core.AlignCenter},
										Children: []core.Node{
											core.View{
												Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(720), Gap: 20},
												Children: []core.Node{
													ui.FormSection{
														TitleFunc: func() string { return locales.ProjectsTitle(cx) },
														Children: []core.Node{
															ui.FormRow{
																TitleFunc: func() string { return locales.ProjectsName(cx) },
																Control: core.View{
																	Style: core.Style{Width: core.Pt(260)},
																	Children: []core.Node{
																		ui.Input{Value: nameDraft.Get, OnChange: nameDraft.Set, LabelFunc: func() string { return locales.ProjectsName(cx) }},
																	},
																},
															},
															ui.FormRow{
																TitleFunc: func() string { return locales.ProjectsPath(cx) },
																DetailFunc: func() string {
																	if p := selectedProj.Get(); p != nil {
																		return p.Path
																	}
																	return ""
																},
															},
															ui.FormRow{
																TitleFunc: func() string { return locales.ProjectsWorktreeSetup(cx) },
																Control: core.View{
																	Style: core.Style{Width: core.Pt(260)},
																	Children: []core.Node{
																		ui.Input{Value: setupDraft.Get, OnChange: setupDraft.Set, Placeholder: "e.g. npm install", LabelFunc: func() string { return locales.ProjectsWorktreeSetup(cx) }},
																	},
																},
															},
														},
													},
													core.View{
														Style: core.Style{Direction: core.Row, Gap: 8},
														Children: []core.Node{
															ui.Button{
																TextFunc: func() string { return locales.ActionSave(cx) },
																Variant:  ui.ButtonPrimary,
																OnPress: func() {
																	p := selectedProj.GetUntracked()
																	cl := app.Client()
																	if p == nil || cl == nil {
																		return
																	}
																	updated := *p
																	updated.Name = strings.TrimSpace(nameDraft.GetUntracked())
																	updated.WorktreeSetup = strings.TrimSpace(setupDraft.GetUntracked())
																	go func() {
																		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
																		defer cancel()
																		if _, err := cl.UpdateProject(ctx, updated); err != nil {
																			app.Scope.Post(func() { app.NotifyError(err.Error()) })
																			return
																		}
																		app.Scope.Post(func() { app.NotifyInfo("Saved project") })
																		app.RefreshAll()
																	}()
																},
															},
															ui.Button{
																TextFunc: func() string { return locales.NewWorkspace(cx) },
																Variant:  ui.ButtonSecondary,
																OnPress: func() {
																	if p := selectedProj.GetUntracked(); p != nil {
																		app.CreateWorkspace(protocol.CreateWorkspaceRequest{
																			ProjectID:      p.ID,
																			Cwd:            p.Path,
																			CreateWorktree: p.IsGitRepo,
																		})
																	}
																},
															},
															ui.Button{
																TextFunc: func() string { return locales.ProjectsRemove(cx) },
																Variant:  ui.ButtonOutline,
																OnPress: func() {
																	p := selectedProj.GetUntracked()
																	cl := app.Client()
																	if p == nil || cl == nil {
																		return
																	}
																	go func() {
																		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
																		defer cancel()
																		_ = cl.RemoveProject(ctx, p.ID)
																		app.RefreshAll()
																	}()
																},
															},
														},
													},
												},
											},
										},
									},
								},
							},
						},
					}
				},
			},
		},
	}
}
