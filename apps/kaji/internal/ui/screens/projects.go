package screens

import (
	"context"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/mcpview"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone"
	prefsui "github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/preferences"
	companydata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/screens/company"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/secretsview"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// ProjectsScreen keeps the field radio's back stack separate from the archive on the host.
func ProjectsScreen(cx *core.Scope, app *state.AppState, editOnOpen bool) core.Node {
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
		return app.CompactLayout.Get() || w > 0 && w < theme.CompactBreakpoint
	})
	// On a phone the projects are a list and a project's details open in its place (state.ShellUIState.MoreDetailOpen), with back to the list.
	detailOpen := app.Shell.MoreDetailOpen
	listLevel := func() bool { return !isCompact.Get() || !detailOpen.Get() }
	editing := core.NewSignal(cx, editOnOpen)
	detailShown := func() bool {
		if isCompact.Get() {
			return detailOpen.Get()
		}
		return editing.Get()
	}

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
			ScreenHeader(cx, app, lucide.BookOpen, func() string {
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
							return prefsui.PhoneMenu(cx, "projects-header-add", lucide.Plus, func() string { return locales.ProjectsAdd(cx) }, func(closeThen func(func()) func()) []core.Node {
								return []core.Node{
									motion.MenuItem{TestID: "projects-add-folder-item", Icon: lucide.FolderPlus, TextFunc: func() string { return locales.ProjectsAdd(cx) }, OnSelect: closeThen(func() { openAddProject(state.AddProjectFolder) })},
									motion.MenuItem{TestID: "projects-clone-item", Icon: lucide.GitBranch, TextFunc: func() string { return locales.ProjectsCloneGitHub(cx) }, OnSelect: closeThen(func() { openAddProject(state.AddProjectClone) })},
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
						{Value: state.ProjectsTabList, Icon: lucide.BookOpen, Label: locales.NavProjects(cx), TestID: "projects-tab-projects"},
						{Value: state.ProjectsTabCleanup, Icon: lucide.BrushCleaning, Label: locales.FleetViewCleanup(cx), TestID: "projects-tab-cleanup"},
						{Value: state.ProjectsTabArchived, Icon: lucide.ClockFading, Label: locales.SidebarArchived(cx), TestID: "projects-tab-archived"},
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
															centeredEmpty(cx, "archive", func() string { return locales.ProjectsEmpty(cx) },
																motion.Action{
																	TestID:   "projects-empty-add",
																	TextFunc: func() string { return locales.ProjectsAdd(cx) },
																	Variant:  ui.ButtonGhost,
																	OnPress:  func() { openAddProject(state.AddProjectFolder) },
																}),
															// Folders the user already ran sessions in (Paseo project-suggestions in the projects empty state).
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
										Children: []core.Node{
											core.Show{When: func() bool { return !detailShown() && isCompact.Get() }, Then: func(cx *core.Scope) core.Node {
												return phone.Column("archive-shelf", core.EachFunc(app.Projects.Get, func(p protocol.Project) string { return p.ID }, companydata.EqualProject, func(cx *core.Scope, item func() protocol.Project, _ func() int) core.Node {
													return phone.Lined(cx, phone.Row{
														TestID: "projects-row-" + item().ID,
														Avatar: phone.Avatar{Name: func() string { return item().Name }, Logo: lucide.Folder},
														Title:  func() string { return item().Name },
														Detail: func() string { return companydata.ProjectPlace(item().Path) }, DetailMono: true,
														OnPress: func() {
															app.SelectedProjID.Set(item().ID)
															detailOpen.Set(true)
														},
													})
												}))
											}},
											core.Show{When: func() bool { return !detailShown() && !isCompact.Get() }, Then: func(cx *core.Scope) core.Node {
												return core.Scroll{TestID: "archive-shelf", Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}, Children: []core.Node{
													core.View{Style: core.Style{Direction: core.Row, Gap: 18, Wrap: core.Wrap, JustifyContent: core.JustifyCenter, Padding: core.All(20)}, StyleFunc: func() core.Style {
														if len(app.Projects.Get()) <= 3 {
															return core.Style{MinHeight: core.Pt(min(650, cx.Env().Window().Height*.65)), AlignItems: core.AlignCenter, AlignContent: core.AlignCenter}
														}
														return core.Style{}
													}, Children: []core.Node{
														core.EachFunc(app.Projects.Get, func(p protocol.Project) string { return p.ID }, companydata.EqualProject, func(cx *core.Scope, item func() protocol.Project, _ func() int) core.Node {
															selected := func() bool { return app.SelectedProjID.Get() == item().ID }
															return motion.Button{TestID: "projects-row-" + item().ID, LabelFunc: func() string { return item().Name }, Selected: selected, OnPress: func(core.PressEvent) {
																app.SelectedProjID.Set(item().ID)
																editing.Set(true)
															}, StyleFunc: func() core.Style {
																if len(app.Projects.Get()) == 1 {
																	return core.Style{Width: core.Pt(380)}
																}
																return core.Style{}
															}, Style: core.Style{Width: core.Pt(238), MaxWidth: core.Pct(100), AlignItems: core.AlignCenter, Gap: 6, Padding: core.All(10), CornerRadius: 24, Hover: &core.Style{Background: core.RGBA(0x55ebcf, .13)}}, Children: []core.Node{
																core.Show{When: func() bool { return len(app.Projects.Get()) == 1 }, Then: func(cx *core.Scope) core.Node { return motion.Dial(cx, "archive") }, Else: func(*core.Scope) core.Node { return motion.Miniature("archive", 218, 155) }},
																core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10}, Children: []core.Node{
																	motion.Crest(lucide.BookOpen, 34, selected),
																	core.Text{ContentFunc: func() string { return item().Name }, MaxLines: 2, Style: core.Style{FlexShrink: core.Shrink(1), FontSize: 16, FontWeight: core.FontWeightSemibold}, StyleFunc: theme.Colored(colors.Text)},
																}},
															}}
														}),
													}},
												}}
											}},
											core.Show{When: func() bool { return !isCompact.Get() && editing.Get() }, Then: func(cx *core.Scope) core.Node {
												return core.View{Style: core.Style{AlignItems: core.AlignCenter}, Children: []core.Node{
													motion.Action{TestID: "archive-return", Icon: lucide.ChevronLeft, TextFunc: func() string { return locales.NavProjects(cx) }, Variant: ui.ButtonOutline, OnPress: func() { editing.Set(false) }},
												}}
											}},
											// The selected volume uses the full reading area.
											core.Show{When: detailShown, Then: func(cx *core.Scope) core.Node {
												return core.Scroll{
													Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
													Children: []core.Node{
														core.View{
															Style:     core.Style{AlignItems: core.AlignCenter},
															StyleFunc: compactPadding(isCompact, core.All(24)),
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
																							motion.Input{TestID: "projects-setup", Value: setupDraft.Get, OnChange: setupDraft.Set, PlaceholderFunc: func() string { return locales.ProjectsWorktreeSetupPlaceholder(cx) }, LabelFunc: func() string { return locales.ProjectsWorktreeSetup(cx) }},
																							setupSuggestion(cx, app, selectedProj.Get, setupDraft),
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
																					Control: motion.Select[protocol.ProjectCleanupMode]{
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
																					Control: motion.Select[protocol.ShipMode]{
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
																			StyleFunc: func() core.Style {
																				if isCompact.Get() {
																					return core.Style{Wrap: core.Wrap}
																				}
																				return core.Style{}
																			},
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
																		mcpview.Section(cx, app, mcpview.Options{
																			TestID: "projects-mcp",
																			Title:  func() string { return locales.McpTitle(cx) },
																			Scope:  protocol.SecretScopeProject,
																			ScopeID: func() string {
																				if p := selectedProj.Get(); p != nil {
																					return p.ID
																				}
																				return ""
																			},
																			Footer: func() string { return locales.McpProjectSubtitle(cx) },
																		}),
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
