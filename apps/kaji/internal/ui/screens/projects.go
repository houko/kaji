package screens

import (
	"context"
	"github.com/yldm/kaji/apps/kaji/internal/ui/motion"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/apps/kaji/internal/state"
	"github.com/yldm/kaji/apps/kaji/internal/ui/secretsview"
	"github.com/yldm/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm/kaji/apps/kaji/locales"
	"github.com/yldm/kaji/packages/protocol"
)

// ProjectsScreen implements Paseo's canonical list+detail Projects manager.
func ProjectsScreen(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	setupDraft := core.NewSignal(cx, "")
	sharedDraft := core.NewSignal(cx, "")
	nameDraft := core.NewSignal(cx, "")
	cleanupModeDraft := core.NewSignal(cx, protocol.ProjectCleanupInherit)
	cleanupRulesDraft := core.NewSignal(cx, protocol.WorkspaceCleanupRules{})
	shipModeDraft := core.NewSignal(cx, protocol.ShipBranchPR)
	shipPromptDraft := core.NewSignal(cx, "")
	openAddProject := func(tab string) {
		app.Shell.AddProjectTab.Set(tab)
		app.Shell.AddProjectOpen.Set(true)
	}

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
				sharedDraft.Set(shellkit.SharedPathsText(p.SharedPaths))
				cleanupModeDraft.Set(protocol.ProjectCleanupInherit)
				if p.Cleanup != nil && p.Cleanup.Mode != "" {
					cleanupModeDraft.Set(p.Cleanup.Mode)
				}
				cleanupRulesDraft.Set(app.CleanupRulesFor(*p))
				shipModeDraft.Set(protocol.ShipBranchPR)
				if p.ShipMode != "" {
					shipModeDraft.Set(p.ShipMode)
				}
				shipPromptDraft.Set(p.ShipPrompt)
			}
		})
	})

	isCompact := core.NewMemo(cx, func() bool {
		w := cx.Env().Window().Width
		return w > 0 && w < theme.CompactBreakpoint
	})
	// On a phone the projects are a list and a project's details open in its place (state.ShellUIState.MoreDetailOpen), with back to the list.
	detailOpen := app.Shell.MoreDetailOpen
	listLevel := func() bool { return !isCompact.Get() || !detailOpen.Get() }
	detailShown := func() bool { return !isCompact.Get() || detailOpen.Get() }

	return core.View{
		TestID: "screen-projects",
		Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0), Animated: motion.Swap(cx, func() {
			if app.ProjectsTab.Get() == state.ProjectsTabList {
				app.SelectedProjID.Get()
				if isCompact.Get() {
					detailOpen.Get()
				}
			}
		})},
		Children: []core.Node{
			screenHeader(cx, app, lucide.BookOpen, func() string {
				if p := selectedProj.Get(); p != nil && !listLevel() {
					return p.Name
				}
				return locales.ProjectsTitle(cx)
			},
				core.View{
					StyleFunc: func() core.Style {
						if !listLevel() {
							return core.Style{Display: core.DisplayNone}
						}
						return core.Style{Direction: core.Row, Gap: 6}
					},
					Children: []core.Node{
						// A phone's header has room for one ＋, which offers both ways to add a project.
						core.Show{When: isCompact.Get, Then: func(cx *core.Scope) core.Node {
							return phoneMenu(cx, "projects-header-add", lucide.Plus, func() string { return locales.ProjectsAdd(cx) }, func(closeThen func(func()) func()) []core.Node {
								return []core.Node{
									ui.MenuItem{TestID: "projects-add-folder-item", Icon: lucide.FolderPlus, TextFunc: func() string { return locales.ProjectsAdd(cx) }, OnSelect: closeThen(func() { openAddProject(state.AddProjectFolder) })},
									ui.MenuItem{TestID: "projects-clone-item", Icon: lucide.GitBranch, TextFunc: func() string { return locales.ProjectsCloneGitHub(cx) }, OnSelect: closeThen(func() { openAddProject(state.AddProjectClone) })},
								}
							})
						}},
						core.Show{When: func() bool { return !isCompact.Get() }, Then: func(cx *core.Scope) core.Node {
							return core.View{Style: core.Style{Direction: core.Row, Gap: 6}, Children: []core.Node{
								motion.Action{
									TestID:   "projects-clone-toggle",
									TextFunc: func() string { return locales.ProjectsCloneGitHub(cx) },
									Icon:     lucide.GitBranch,
									Variant:  ui.ButtonOutline,
									Size:     ui.SizeSmall,
									OnPress:  func() { openAddProject(state.AddProjectClone) },
								},
								motion.Action{
									TestID:   "projects-add-btn",
									TextFunc: func() string { return locales.ProjectsAdd(cx) },
									Icon:     lucide.Plus,
									Variant:  ui.ButtonSecondary,
									Size:     ui.SizeSmall,
									OnPress:  func() { openAddProject(state.AddProjectFolder) },
								},
							}}
						}},
					},
				}),
			core.Show{When: listLevel, Then: func(cx *core.Scope) core.Node {
				return screenTabs(cx, "projects-tabs", func() []ui.Option[string] {
					return []ui.Option[string]{
						{Value: state.ProjectsTabList, Label: locales.NavProjects(cx), TestID: "projects-tab-projects"},
						{Value: state.ProjectsTabCleanup, Label: locales.FleetViewCleanup(cx), TestID: "projects-tab-cleanup"},
						{Value: state.ProjectsTabArchived, Label: locales.SidebarArchived(cx), TestID: "projects-tab-archived"},
					}
				}, app.ProjectsTab, nil)
			}},
			core.Show{
				When: func() bool { return app.ProjectsTab.Get() == state.ProjectsTabCleanup },
				Then: func(cx *core.Scope) core.Node { return projectsCleanup(cx, app) },
				Else: func(cx *core.Scope) core.Node {
					return core.Show{
						When: func() bool { return app.ProjectsTab.Get() == state.ProjectsTabArchived },
						Then: func(cx *core.Scope) core.Node { return projectsArchived(cx, app) },
						Else: func(cx *core.Scope) core.Node {
							return core.Show{
								When: func() bool { return len(app.Projects.Get()) == 0 },
								Then: func(cx *core.Scope) core.Node {
									return core.Scroll{
										Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
										Children: []core.Node{
											core.View{
												Style: core.Style{Padding: core.All(16), AlignItems: core.AlignCenter},
												Children: []core.Node{
													core.View{
														Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(640), Gap: 16},
														Children: []core.Node{
															centeredEmpty(cx, lucide.FolderGit2, func() string { return locales.ProjectsEmpty(cx) },
																motion.Action{
																	TestID:   "projects-empty-add",
																	TextFunc: func() string { return locales.ProjectsAdd(cx) },
																	Variant:  ui.ButtonGhost,
																	OnPress:  func() { openAddProject(state.AddProjectFolder) },
																}),
															// Folders the user already ran agents in (Paseo project-suggestions in the projects empty state).
															motion.FormSection{
																TitleFunc: func() string { return locales.ShellSuggested(cx) },
																Children: []core.Node{
																	core.View{Style: core.Style{Padding: core.All(10)}, Children: []core.Node{shellkit.SuggestionList(cx, app, nil)}},
																},
															},
														},
													},
												},
											},
										},
									}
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
											// Left list (desktop) / the whole page until a project opens (phone)
											core.Show{When: listLevel, Then: func(cx *core.Scope) core.Node {
												return core.Scroll{
													StyleFunc: func() core.Style {
														if isCompact.Get() {
															return core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}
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
																		return motion.Button{
																			TestID:    "projects-row-" + item().ID,
																			LabelFunc: func() string { return item().Name },
																			OnPress: func(core.PressEvent) {
																				app.SelectedProjID.Set(item().ID)
																				if isCompact.GetUntracked() {
																					detailOpen.Set(true)
																				}
																			},
																			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(8, 10), CornerRadius: 8},
																			StyleFunc: func() core.Style {
																				if sel() && !isCompact.Get() { // a phone list has no current row: the project opens in its place
																					return core.Style{Background: colors.Now().Selection, Color: colors.Accent(), BorderWidth: 1, BorderColor: colors.Accent()}
																				}
																				return core.Style{Color: colors.Muted()}
																			},
																			Children: []core.Node{
																				core.View{
																					Style: core.Style{Width: core.Pt(28), Height: core.Pt(28), BorderWidth: 1, BorderColor: motion.Gilt(), CornerRadius: 14, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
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
												}
											}},
											// Right detail column (max 720pt)
											core.Show{When: detailShown, Then: func(cx *core.Scope) core.Node {
												return core.Scroll{
													Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
													Children: []core.Node{
														core.View{
															Style: core.Style{Padding: core.All(24), AlignItems: core.AlignCenter},
															Children: []core.Node{
																core.View{
																	Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(720), Gap: 20},
																	Children: []core.Node{
																		motion.FormSection{
																			TitleFunc: func() string { return locales.ProjectsTitle(cx) },
																			Children: []core.Node{
																				motion.FormRow{
																					TitleFunc: func() string { return locales.ProjectsName(cx) },
																					Control: core.View{
																						StyleFunc: fieldWidth(cx, 260),
																						Children: []core.Node{
																							motion.Input{Value: nameDraft.Get, OnChange: nameDraft.Set, LabelFunc: func() string { return locales.ProjectsName(cx) }},
																						},
																					},
																				},
																				motion.FormRow{
																					TitleFunc: func() string { return locales.ProjectsPath(cx) },
																					DetailFunc: func() string {
																						if p := selectedProj.Get(); p != nil {
																							return p.Path
																						}
																						return ""
																					},
																				},
																				motion.FormRow{
																					TitleFunc: func() string { return locales.ProjectsWorktreeSetup(cx) },
																					Control: core.View{
																						StyleFunc: fieldWidth(cx, 260),
																						Children: []core.Node{
																							motion.Input{Value: setupDraft.Get, OnChange: setupDraft.Set, PlaceholderFunc: func() string { return locales.ProjectsWorktreeSetupPlaceholder(cx) }, LabelFunc: func() string { return locales.ProjectsWorktreeSetup(cx) }},
																						},
																					},
																				},
																				motion.FormRow{
																					TitleFunc: func() string { return locales.ProjectsSharedPaths(cx) },
																					Control: core.View{
																						StyleFunc: fieldWidth(cx, 260),
																						Children: []core.Node{
																							motion.Input{TestID: "projects-shared-paths", Value: sharedDraft.Get, OnChange: sharedDraft.Set, Placeholder: "node_modules, .venv", LabelFunc: func() string { return locales.ProjectsSharedPaths(cx) }},
																						},
																					},
																				},
																				motion.FormRow{
																					TitleFunc: func() string { return locales.ProjectsCleanup(cx) },
																					Control: ui.Select[protocol.ProjectCleanupMode]{
																						TestID:   "projects-cleanup-mode",
																						Value:    cleanupModeDraft.Get,
																						OnChange: cleanupModeDraft.Set,
																						Options: []ui.Option[protocol.ProjectCleanupMode]{
																							{Value: protocol.ProjectCleanupInherit, Label: locales.ProjectsCleanupInherit(cx)},
																							{Value: protocol.ProjectCleanupOff, Label: locales.ProjectsCleanupOff(cx)},
																							{Value: protocol.ProjectCleanupCustom, Label: locales.ProjectsCleanupCustom(cx)},
																						},
																					},
																				},
																				motion.Reveal{
																					When: func() bool { return cleanupModeDraft.Get() == protocol.ProjectCleanupCustom },
																					Then: func(cx *core.Scope) core.Node {
																						return core.Group(workspaceCleanupRuleRows(cx, "projects-cleanup", cleanupRulesDraft.Get, cleanupRulesDraft.Set, func(_ string, row core.Node) core.Node { return row }))
																					},
																				},
																				motion.FormRow{
																					TitleFunc: func() string { return locales.ProjectsShipMode(cx) },
																					Control: ui.Select[protocol.ShipMode]{
																						TestID:   "projects-ship-mode",
																						Value:    shipModeDraft.Get,
																						OnChange: shipModeDraft.Set,
																						Options: []ui.Option[protocol.ShipMode]{
																							{Value: protocol.ShipBranchPR, Label: locales.ProjectsShipBranchPR(cx)},
																							{Value: protocol.ShipTrunk, Label: locales.ProjectsShipTrunk(cx)},
																							{Value: protocol.ShipCustom, Label: locales.ProjectsShipCustom(cx)},
																						},
																					},
																				},
																				motion.Reveal{
																					When: func() bool { return shipModeDraft.Get() == protocol.ShipCustom },
																					Then: func(cx *core.Scope) core.Node {
																						return motion.FormRow{
																							TitleFunc: func() string { return locales.ProjectsShipPrompt(cx) },
																							Control: core.View{
																								StyleFunc: fieldWidth(cx, 260),
																								Children: []core.Node{
																									motion.Input{TestID: "projects-ship-prompt", Value: shipPromptDraft.Get, OnChange: shipPromptDraft.Set, Placeholder: "ship-staging", LabelFunc: func() string { return locales.ProjectsShipPrompt(cx) }},
																								},
																							},
																						}
																					},
																				},
																			},
																		},
																		core.View{
																			Style: core.Style{Direction: core.Row, Gap: 8},
																			Children: []core.Node{
																				motion.Action{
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
																						updated.SharedPaths = shellkit.ParseSharedPaths(sharedDraft.GetUntracked())
																						updated.ShipMode = shipModeDraft.GetUntracked()
																						updated.ShipPrompt = ""
																						if updated.ShipMode == protocol.ShipCustom {
																							updated.ShipPrompt = strings.TrimSpace(shipPromptDraft.GetUntracked())
																						}
																						switch mode := cleanupModeDraft.GetUntracked(); mode {
																						case protocol.ProjectCleanupInherit:
																							updated.Cleanup = nil
																						case protocol.ProjectCleanupCustom:
																							rules := cleanupRulesDraft.GetUntracked()
																							updated.Cleanup = &protocol.ProjectWorkspaceCleanup{Mode: mode, Rules: &rules}
																						default:
																							updated.Cleanup = &protocol.ProjectWorkspaceCleanup{Mode: mode}
																						}
																						go func() {
																							ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
																							defer cancel()
																							if _, err := cl.UpdateProject(ctx, updated); err != nil {
																								app.Scope.Post(func() { app.NotifyError(err.Error()) })
																								return
																							}
																							app.Scope.Post(func() { app.NotifyInfo(locales.ProjectsSaved(cx)) })
																							app.RefreshAll()
																						}()
																					},
																				},
																				motion.Action{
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
																				motion.Action{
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
																							if err := cl.RemoveProject(ctx, p.ID); err != nil {
																								app.Scope.Post(func() { app.NotifyError(err.Error()) })
																								return
																							}
																							app.RefreshAll()
																						}()
																					},
																				},
																			},
																		},
																		secretsview.Section(cx, app, secretsview.Options{
																			TestID: "projects-secrets",
																			Scope:  protocol.SecretScopeProject,
																			ScopeID: func() string {
																				if p := selectedProj.Get(); p != nil {
																					return p.ID
																				}
																				return ""
																			},
																		}),
																	},
																},
															},
														},
													},
												}
											}},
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
