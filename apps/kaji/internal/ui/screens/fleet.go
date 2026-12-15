package screens

import (
	"fmt"
	"sort"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/apps/kaji/internal/state"
	"github.com/yldm/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm/kaji/apps/kaji/locales"
	"github.com/yldm/kaji/packages/protocol"
)

type arenaGroupView struct {
	GroupID string
	Prompt  string
	Lanes   []protocol.Workspace
}

type fleetKPI struct {
	running   int
	attention int
	review    int
	done      int
	ports     int
}

func boardStatusLabel(cx *core.Scope, st protocol.WorkspaceBoardStatus) string {
	switch st {
	case protocol.BoardTodo:
		return locales.BoardTodo(cx)
	case protocol.BoardInProgress:
		return locales.BoardInProgress(cx)
	case protocol.BoardInReview:
		return locales.BoardInReview(cx)
	case protocol.BoardDone:
		return locales.BoardDone(cx)
	default:
		return locales.BoardTodo(cx)
	}
}

func boardStatusColor(cx *core.Scope, st protocol.WorkspaceBoardStatus) core.Color {
	dark := cx.Dark()
	switch st {
	case protocol.BoardInProgress:
		return theme.DotRunning(dark)
	case protocol.BoardInReview:
		return theme.DotWarning(dark)
	case protocol.BoardDone:
		return theme.DotSuccess(dark)
	default:
		return ui.ColorsOf(cx).Muted()
	}
}

// FleetScreen renders Orca's Agent Fleet Dashboard + Parallel Worktree Arena comparison + 4-column Kanban Board.
func FleetScreen(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)

	// Refresh live listening ports when opening the Fleet screen.
	cx.Effect(func() {
		if app.ActiveNav.Get() == state.NavFleet {
			cx.Untrack(func() { app.RefreshListeningPorts() })
		}
	})

	activeWorkspaces := core.NewMemoFunc(cx, func() []protocol.Workspace {
		var out []protocol.Workspace
		for _, w := range app.Workspaces.Get() {
			if !w.Archived {
				out = append(out, w)
			}
		}
		agents := app.Agents.Get()
		rank := func(w protocol.Workspace) int {
			best := 3
			for _, a := range agents {
				if a.WorkspaceID != w.ID || a.Archived {
					continue
				}
				if protocol.AgentNeedsInput(a) {
					return 0
				}
				if a.Status == protocol.AgentStatusRunning || a.Status == protocol.AgentStatusInitializing {
					if best > 1 {
						best = 1
					}
				} else if best > 2 {
					best = 2
				}
			}
			return best
		}
		sort.SliceStable(out, func(i, j int) bool {
			ri, rj := rank(out[i]), rank(out[j])
			if ri != rj {
				return ri < rj
			}
			return out[i].UpdatedAt.After(out[j].UpdatedAt)
		})
		return out
	}, nil)

	arenaGroups := core.NewMemoFunc(cx, func() []arenaGroupView {
		byGroup := make(map[string]*arenaGroupView)
		order := make([]string, 0)
		for _, w := range activeWorkspaces.Get() {
			if w.ArenaGroupID == "" {
				continue
			}
			g, ok := byGroup[w.ArenaGroupID]
			if !ok {
				g = &arenaGroupView{GroupID: w.ArenaGroupID, Prompt: w.ArenaPrompt}
				byGroup[w.ArenaGroupID] = g
				order = append(order, w.ArenaGroupID)
			}
			g.Lanes = append(g.Lanes, w)
		}
		res := make([]arenaGroupView, 0, len(order))
		for _, gid := range order {
			res = append(res, *byGroup[gid])
		}
		return res
	}, nil)

	kpiCounts := core.NewMemoFunc(cx, func() fleetKPI {
		var k fleetKPI
		for _, a := range app.Agents.Get() {
			if a.Archived {
				continue
			}
			if protocol.AgentNeedsInput(a) {
				k.attention++
			}
			if a.Status == protocol.AgentStatusRunning || a.Status == protocol.AgentStatusInitializing {
				k.running++
			}
		}
		for _, w := range activeWorkspaces.Get() {
			switch app.EffectiveBoardStatus(w) {
			case protocol.BoardInReview:
				k.review++
			case protocol.BoardDone:
				k.done++
			}
		}
		k.ports = len(app.ListeningPorts.Get())
		return k
	}, nil)

	isCompact := core.NewMemo(cx, func() bool {
		w := cx.Env().Window().Width
		return w > 0 && w < theme.CompactBreakpoint
	})

	// kpiCard is one counter; one with a Home section opens Home on that section alone (HomeState.Filter).
	kpiCard := func(testID string, icon func() *core.SVG, label func() string, val func() string, accent func() core.Color, homeSection string) core.Node {
		style := core.Style{
			FlexGrow:     1,
			Padding:      core.Symmetric(10, 12),
			CornerRadius: 10,
			BorderWidth:  1,
			Gap:          4,
		}
		styleFunc := func() core.Style {
			minW := core.Pt(120)
			if isCompact.Get() {
				minW = core.Pt(104)
			}
			st := core.Style{MinWidth: minW, Background: colors.Inset(), BorderColor: colors.Line()}
			if homeSection != "" {
				st.Hover = &core.Style{BorderColor: colors.Border()}
			}
			return st
		}
		children := []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
				Children: []core.Node{
					motion.Crest(icon, 24, func() bool { return val() != "0" }),
					ui.Textf(label, 11.5, ui.Medium, colors.Muted),
				},
			},
			ui.Textf(val, 22, ui.Semibold, accent),
		}
		if homeSection == "" {
			return core.View{TestID: testID, Style: style, StyleFunc: styleFunc, Children: children}
		}
		return motion.Button{
			TestID:    testID,
			LabelFunc: func() string { return label() + " " + val() },
			OnPress:   func(core.PressEvent) { app.Home.ShowFiltered(homeSection) },
			Style:     style,
			StyleFunc: styleFunc,
			Children:  children,
		}
	}

	viewTab := func(testID, mode string, icon func() *core.SVG, label func() string) core.Node {
		selected := func() bool { return app.FleetViewMode.Get() == mode }
		return motion.Button{
			TestID:    testID,
			LabelFunc: label,
			OnPress:   func(core.PressEvent) { app.FleetViewMode.Set(mode) },
			Style: core.Style{
				Direction:    core.Row,
				AlignItems:   core.AlignCenter,
				Gap:          6,
				Padding:      core.Symmetric(5, 10),
				CornerRadius: 7,
			},
			StyleFunc: func() core.Style {
				if selected() {
					return core.Style{Background: colors.Now().Selection, Color: colors.Text()}
				}
				return core.Style{Color: colors.Muted()}
			},
			Children: []core.Node{
				ui.Icon(icon, 13, ui.Inherited),
				core.Text{ContentFunc: label, Style: core.Style{FontSize: 12.5, FontWeight: core.FontWeightMedium}},
			},
		}
	}

	return core.View{
		TestID: "screen-fleet",
		Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0), Animated: motion.Swap(cx, func() {
			if app.FleetViewMode.Get() == "kanban" {
				app.Boards.ProjectID.Get()
				app.Boards.BoardID.Get()
				if isCompact.Get() {
					app.Boards.Column.Get()
				}
			}
		})},
		Children: []core.Node{
			screenHeader(cx, app, lucide.Telescope, func() string { return locales.NavFleet(cx) },
				core.Show{
					When: isCompact.Get,
					Then: func(cx *core.Scope) core.Node {
						return motion.Action{
							TestID:   "btn-fleet-launch-arena-mobile",
							TextFunc: func() string { return locales.FleetLaunchArena(cx) },
							Icon:     lucide.GitFork,
							Variant:  ui.ButtonSecondary,
							Size:     ui.SizeSmall,
							OnPress:  func() { app.ArenaLauncherOpen.Set(true) },
						}
					},
				},
			),
			core.Scroll{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
				Children: []core.Node{
					core.View{
						Style: core.Style{MaxWidth: core.Pt(1240), Width: core.Pct(100), AlignSelf: core.AlignCenter},
						StyleFunc: func() core.Style {
							if isCompact.Get() {
								return core.Style{Padding: core.All(12), Gap: 12}
							}
							return core.Style{Padding: core.All(20), Gap: 16}
						},
						Children: []core.Node{
							// Header
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Wrap: core.Wrap, Gap: 10},
								Children: []core.Node{
									core.Show{
										When: func() bool { return !isCompact.Get() },
										Then: func(cx *core.Scope) core.Node {
											return core.View{
												Style: core.Style{Gap: 3, FlexShrink: core.Shrink(1)},
												Children: []core.Node{
													ui.Textf(func() string { return locales.FleetTitle(cx) }, 20, ui.Semibold, colors.Text),
													ui.Textf(func() string { return locales.FleetSubtitle(cx) }, 12.5, ui.Regular, colors.Muted),
												},
											}
										},
									},
									core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Wrap: core.Wrap, Gap: 8},
										Children: []core.Node{
											core.View{
												Style: core.Style{Direction: core.Row, Gap: 2, Padding: core.All(3), CornerRadius: 9, BorderWidth: 1},
												StyleFunc: func() core.Style {
													return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
												},
												Children: []core.Node{
													viewTab("fleet-tab-lanes", "lanes", lucide.Activity, func() string { return locales.FleetViewLanes(cx) }),
													viewTab("fleet-tab-kanban", "kanban", lucide.LayoutGrid, func() string { return locales.FleetViewKanban(cx) }),
												},
											},
											motion.Action{
												TestID:   "fleet-open-cleanup",
												TextFunc: func() string { return locales.FleetViewCleanup(cx) },
												Icon:     lucide.BrushCleaning,
												Variant:  ui.ButtonGhost,
												Size:     ui.SizeSmall,
												OnPress:  func() { app.OpenProjects(state.ProjectsTabCleanup) },
											},
											core.Show{
												When: func() bool { return !isCompact.Get() },
												Then: func(cx *core.Scope) core.Node {
													return motion.Action{
														TestID:   "btn-fleet-launch-arena",
														TextFunc: func() string { return locales.FleetLaunchArena(cx) },
														Icon:     lucide.GitFork,
														Variant:  ui.ButtonPrimary,
														Size:     ui.SizeSmall,
														OnPress:  func() { app.ArenaLauncherOpen.Set(true) },
													}
												},
											},
										},
									},
								},
							},

							// 5-Card Fleet KPI Strip
							core.View{
								Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 10},
								Children: []core.Node{
									kpiCard("fleet-kpi-running", lucide.Play, func() string { return locales.FleetKpiRunning(cx) },
										func() string { return fmt.Sprintf("%d", kpiCounts.Get().running) },
										func() core.Color { return theme.DotRunning(cx.Dark()) }, state.HomeWorking),
									kpiCard("fleet-kpi-attention", lucide.ShieldAlert, func() string { return locales.FleetKpiAttention(cx) },
										func() string { return fmt.Sprintf("%d", kpiCounts.Get().attention) },
										func() core.Color { return theme.DotWarning(cx.Dark()) }, state.HomeNeedsYou),
									kpiCard("fleet-kpi-review", lucide.GitPullRequest, func() string { return locales.FleetKpiReview(cx) },
										func() string { return fmt.Sprintf("%d", kpiCounts.Get().review) },
										colors.Accent, state.HomeReady),
									kpiCard("fleet-kpi-done", lucide.Check, func() string { return locales.FleetKpiDone(cx) },
										func() string { return fmt.Sprintf("%d", kpiCounts.Get().done) },
										func() core.Color { return theme.DotSuccess(cx.Dark()) }, ""),
									kpiCard("fleet-kpi-ports", lucide.Globe, func() string { return locales.FleetKpiPorts(cx) },
										func() string { return fmt.Sprintf("%d", kpiCounts.Get().ports) },
										colors.Muted, ""),
								},
							},

							// Parallel Worktree Arena Comparison Groups (shown whenever parallel lanes exist)
							core.Show{
								When: func() bool { return len(arenaGroups.Get()) > 0 },
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										TestID: "fleet-arena-section",
										Style:  core.Style{Gap: 10},
										Children: []core.Node{
											core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
												Children: []core.Node{
													ui.Icon(lucide.GitFork, 15, colors.Accent),
													ui.Textf(func() string { return locales.FleetArenaGroups(cx) }, 14, ui.Semibold, colors.Text),
												},
											},
											core.Each(arenaGroups.Get, func(g arenaGroupView) string { return g.GroupID },
												func(cx *core.Scope, item func() arenaGroupView, _ func() int) core.Node {
													g := item()
													return core.View{
														TestID: "arena-group-" + g.GroupID,
														Style:  core.Style{Padding: core.All(14), CornerRadius: 12, BorderWidth: 1, Gap: 10},
														StyleFunc: func() core.Style {
															return core.Style{Background: colors.Inset(), BorderColor: colors.Border()}
														},
														Children: []core.Node{
															core.View{
																Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
																Children: []core.Node{
																	core.Text{
																		Content:   g.Prompt,
																		MaxLines:  2,
																		Style:     core.Style{FontSize: 13.5, FontWeight: core.FontWeightSemibold, FlexGrow: 1, FlexShrink: core.Shrink(1)},
																		StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} },
																	},
																	ui.Badge{TextFunc: func() string { return locales.FleetArenaLaneCount(cx, len(item().Lanes)) }},
																},
															},
															core.View{
																Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 10},
																Children: []core.Node{
																	core.Each(func() []protocol.Workspace { return item().Lanes }, func(w protocol.Workspace) string { return w.ID },
																		func(cx *core.Scope, wItem func() protocol.Workspace, _ func() int) core.Node {
																			return arenaLaneCard(cx, app, wItem)
																		}),
																},
															},
														},
													}
												}),
										},
									}
								},
							},

							// Main Body: Active-First Lanes or 4-Column Kanban Board
							core.Show{
								When: func() bool { return app.FleetViewMode.Get() == "kanban" },
								Then: func(cx *core.Scope) core.Node {
									return fleetKanbanBoard(cx, app, activeWorkspaces.Get, isCompact.Get)
								},
								Else: func(cx *core.Scope) core.Node {
									return fleetActiveLanes(cx, app, activeWorkspaces.Get)
								},
							},
						},
					},
				},
			},
		},
	}
}

// arenaLaneCard is one lane of an arena; its title, diff and branch follow the workspace as its agent works.
func arenaLaneCard(cx *core.Scope, app *state.AppState, item func() protocol.Workspace) core.Node {
	colors := ui.ColorsOf(cx)
	w := item()
	diffSummary := func() string {
		if st := item().CheckoutStatus; st != nil && (st.Additions > 0 || st.Deletions > 0) {
			return fmt.Sprintf("+%d -%d", st.Additions, st.Deletions)
		}
		return locales.CleanupGitClean(cx)
	}
	return core.View{
		TestID: "arena-lane-" + w.ID,
		Style:  core.Style{FlexGrow: 1, MinWidth: core.Pt(240), Padding: core.All(12), CornerRadius: 10, BorderWidth: 1, Gap: 8},
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Surface(), BorderColor: colors.Line()}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 6},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string { return item().Title },
						MaxLines:    1,
						Style:       core.Style{FontSize: 13, FontWeight: core.FontWeightSemibold, FlexShrink: core.Shrink(1)},
						StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
					},
					core.View{TestID: "arena-diff-" + w.ID, Children: []core.Node{ui.Badge{TextFunc: diffSummary}}},
				},
			},
			ui.Textf(func() string { return item().Branch }, 11.5, ui.Regular, colors.Muted),
			core.View{
				Style: core.Style{Direction: core.Row, Gap: 6, Margin: core.Edges{Top: 2}},
				Children: []core.Node{
					motion.Action{
						TestID:   "arena-open-" + w.ID,
						TextFunc: func() string { return locales.FleetOpenLane(cx) },
						Variant:  ui.ButtonSecondary,
						Size:     ui.SizeSmall,
						OnPress:  func() { app.SelectWorkspace(w.ID) },
					},
					motion.Action{
						TestID:   "arena-adopt-" + w.ID,
						TextFunc: func() string { return locales.FleetAdoptWinner(cx) },
						Icon:     lucide.Check,
						Variant:  ui.ButtonPrimary,
						Size:     ui.SizeSmall,
						OnPress:  func() { app.AdoptArenaWinner(w.ID, true) },
					},
				},
			},
		},
	}
}

func fleetActiveLanes(cx *core.Scope, app *state.AppState, listFn func() []protocol.Workspace) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Show{
		When: func() bool { return len(listFn()) == 0 },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				Style: core.Style{Padding: core.All(28), CornerRadius: 12, BorderWidth: 1, AlignItems: core.AlignCenter, Gap: 8},
				StyleFunc: func() core.Style {
					return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
				},
				Children: []core.Node{
					ui.Textf(func() string { return locales.SidebarNoWorkspaces(cx) }, 14, ui.Medium, colors.Text),
					ui.Textf(func() string { return locales.SidebarNoWorkspacesDesc(cx) }, 12.5, ui.Regular, colors.Muted),
					core.View{
						Style: core.Style{Direction: core.Row, Gap: 8, Margin: core.Edges{Top: 4}},
						Children: []core.Node{
							motion.Action{
								TextFunc: func() string { return locales.WelcomeStartDemo(cx) },
								Variant:  ui.ButtonPrimary,
								Size:     ui.SizeSmall,
								OnPress:  func() { app.CreateDemoWorkspace() },
							},
							motion.Action{
								TextFunc: func() string { return locales.FleetLaunchArena(cx) },
								Icon:     lucide.GitFork,
								Variant:  ui.ButtonSecondary,
								Size:     ui.SizeSmall,
								OnPress:  func() { app.ArenaLauncherOpen.Set(true) },
							},
						},
					},
				},
			}
		},
		Else: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "fleet-lanes-list",
				Style:  core.Style{Gap: 8},
				Children: []core.Node{
					core.Each(listFn, func(w protocol.Workspace) string { return w.ID },
						func(cx *core.Scope, item func() protocol.Workspace, _ func() int) core.Node {
							return fleetWorkspaceRow(cx, app, item)
						}),
				},
			}
		},
	}
}

func fleetWorkspaceRow(cx *core.Scope, app *state.AppState, item func() protocol.Workspace) core.Node {
	colors := ui.ColorsOf(cx)
	w := item()

	agentSummary := func() string {
		cur := item()
		total, running, attn := 0, 0, 0
		for _, a := range app.Agents.Get() {
			if a.WorkspaceID != cur.ID || a.Archived {
				continue
			}
			total++
			if a.Status == protocol.AgentStatusRunning || a.Status == protocol.AgentStatusInitializing {
				running++
			}
			if protocol.AgentNeedsInput(a) {
				attn++
			}
		}
		if attn > 0 {
			return locales.FleetLaneApprovalSummary(cx, total, fmt.Sprint(attn))
		}
		if running > 0 {
			return locales.FleetLaneRunningSummary(cx, total, fmt.Sprint(running))
		}
		return locales.FleetLaneIdleSummary(cx, total)
	}

	return core.View{
		TestID: "fleet-lane-" + w.ID,
		Style: core.Style{
			Direction:      core.Row,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifySpaceBetween,
			Wrap:           core.Wrap,
			Padding:        core.Symmetric(12, 14),
			CornerRadius:   10,
			BorderWidth:    1,
			Gap:            12,
		},
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(200)},
				Children: []core.Node{
					core.View{
						Style: core.Style{Width: core.Pt(9), Height: core.Pt(9), CornerRadius: 999, FlexShrink: core.NoShrink},
						StyleFunc: func() core.Style {
							return core.Style{Background: boardStatusColor(cx, app.EffectiveBoardStatus(item()))}
						},
					},
					core.View{
						Style: core.Style{Gap: 2, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Wrap: core.Wrap},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string { return item().Title },
										MaxLines:    1,
										Style:       core.Style{FontSize: 13.5, FontWeight: core.FontWeightSemibold},
										StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
									},
									ui.Badge{TextFunc: func() string { return boardStatusLabel(cx, app.EffectiveBoardStatus(item())) }},
									core.Show{
										When: func() bool {
											st := item().CheckoutStatus
											return st != nil && (st.Additions > 0 || st.Deletions > 0)
										},
										Then: func(cx *core.Scope) core.Node {
											return ui.Badge{TextFunc: func() string {
												if st := item().CheckoutStatus; st != nil {
													return fmt.Sprintf("+%d -%d", st.Additions, st.Deletions)
												}
												return ""
											}}
										},
									},
								},
							},
							core.Show{
								When: func() bool { return item().Comment != "" },
								Then: func(cx *core.Scope) core.Node {
									return core.Text{
										TestID:      "fleet-comment-" + w.ID,
										ContentFunc: func() string { return item().Comment },
										MaxLines:    2,
										Style:       core.Style{FontSize: 12},
										StyleFunc:   ui.Colored(colors.Muted),
									}
								},
							},
							core.Text{
								ContentFunc: func() string {
									// The branch names the lane; a workspace without one shows only its agents, never its directory path.
									if b := item().Branch; b != "" {
										return b + "  ·  " + agentSummary()
									}
									return agentSummary()
								},
								MaxLines:  1,
								Style:     core.Style{FontSize: 11.5},
								StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
							},
						},
					},
				},
			},
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
				Children: []core.Node{
					// The badge already names the lane's status, so only the moves to another status are offered.
					core.Show{
						When: func() bool { return app.EffectiveBoardStatus(item()) != protocol.BoardInReview },
						Then: func(cx *core.Scope) core.Node {
							return motion.Action{
								TextFunc: func() string { return locales.BoardInReview(cx) },
								Variant:  ui.ButtonGhost,
								Size:     ui.SizeSmall,
								OnPress:  func() { app.SetWorkspaceBoardStatus(item().ID, protocol.BoardInReview) },
							}
						},
					},
					core.Show{
						When: func() bool { return app.EffectiveBoardStatus(item()) != protocol.BoardDone },
						Then: func(cx *core.Scope) core.Node {
							return motion.Action{
								TextFunc: func() string { return locales.BoardDone(cx) },
								Variant:  ui.ButtonGhost,
								Size:     ui.SizeSmall,
								OnPress:  func() { app.SetWorkspaceBoardStatus(item().ID, protocol.BoardDone) },
							}
						},
					},
					motion.Action{
						TestID:   "fleet-open-" + w.ID,
						TextFunc: func() string { return locales.FleetOpenLane(cx) },
						Variant:  ui.ButtonSecondary,
						Size:     ui.SizeSmall,
						OnPress:  func() { app.SelectWorkspace(item().ID) },
					},
				},
			},
		},
	}
}

func nonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}
