package screens

import (
	"fmt"
	"sort"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/internal/ui/theme"
	"github.com/yldm/kaji/locales"
	"github.com/yldm/kaji/pkg/protocol"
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

	kpiCard := func(testID string, icon func() *core.SVG, label func() string, val func() string, accent func() core.Color) core.Node {
		return core.View{
			TestID: testID,
			Style: core.Style{
				FlexGrow:     1,
				Padding:      core.Symmetric(10, 12),
				CornerRadius: 10,
				BorderWidth:  1,
				Gap:          4,
			},
			StyleFunc: func() core.Style {
				minW := core.Pt(120)
				if isCompact.Get() {
					minW = core.Pt(104)
				}
				return core.Style{MinWidth: minW, Background: colors.Inset(), BorderColor: colors.Line()}
			},
			Children: []core.Node{
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
					Children: []core.Node{
						ui.Icon(icon, 14, accent),
						ui.Textf(label, 11.5, ui.Medium, colors.Muted),
					},
				},
				ui.Textf(val, 20, ui.Semibold, colors.Text),
			},
		}
	}

	viewTab := func(testID, mode string, icon func() *core.SVG, label func() string) core.Node {
		selected := func() bool { return app.FleetViewMode.Get() == mode }
		return base.Button{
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
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			core.Show{
				When: isCompact.Get,
				Then: func(cx *core.Scope) core.Node {
					return screenHeader(cx, app, lucide.LayoutDashboard, func() string { return locales.FleetTitle(cx) },
						ui.Button{
							TestID:   "btn-fleet-launch-arena-mobile",
							TextFunc: func() string { return locales.FleetLaunchArena(cx) },
							Icon:     lucide.GitFork,
							Variant:  ui.ButtonPrimary,
							Size:     ui.SizeSmall,
							OnPress:  func() { app.ArenaLauncherOpen.Set(true) },
						},
					)
				},
			},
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
													viewTab("fleet-tab-cleanup", state.FleetViewCleanup, lucide.BrushCleaning, func() string { return locales.FleetViewCleanup(cx) }),
												},
											},
											core.Show{
												When: func() bool { return !isCompact.Get() },
												Then: func(cx *core.Scope) core.Node {
													return ui.Button{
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
										func() core.Color { return theme.DotRunning(cx.Dark()) }),
									kpiCard("fleet-kpi-attention", lucide.ShieldAlert, func() string { return locales.FleetKpiAttention(cx) },
										func() string { return fmt.Sprintf("%d", kpiCounts.Get().attention) },
										func() core.Color { return theme.DotWarning(cx.Dark()) }),
									kpiCard("fleet-kpi-review", lucide.GitPullRequest, func() string { return locales.FleetKpiReview(cx) },
										func() string { return fmt.Sprintf("%d", kpiCounts.Get().review) },
										colors.Accent),
									kpiCard("fleet-kpi-done", lucide.Check, func() string { return locales.FleetKpiDone(cx) },
										func() string { return fmt.Sprintf("%d", kpiCounts.Get().done) },
										func() core.Color { return theme.DotSuccess(cx.Dark()) }),
									kpiCard("fleet-kpi-ports", lucide.Globe, func() string { return locales.FleetKpiPorts(cx) },
										func() string { return fmt.Sprintf("%d", kpiCounts.Get().ports) },
										colors.Muted),
								},
							},

							// Parallel Worktree Arena Comparison Groups (shown whenever parallel lanes exist, except on the cleanup tab)
							core.Show{
								When: func() bool { return len(arenaGroups.Get()) > 0 && app.FleetViewMode.Get() != state.FleetViewCleanup },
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
																	ui.Badge{Text: fmt.Sprintf("%d lanes", len(g.Lanes))},
																},
															},
															core.View{
																Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 10},
																Children: []core.Node{
																	core.Each(func() []protocol.Workspace { return item().Lanes }, func(w protocol.Workspace) string { return w.ID },
																		func(cx *core.Scope, wItem func() protocol.Workspace, _ func() int) core.Node {
																			w := wItem()
																			return arenaLaneCard(cx, app, w)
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

							// Main Body: Active-First Lanes, 4-Column Kanban Board OR workspace cleanup
							core.Show{
								When: func() bool { return app.FleetViewMode.Get() == state.FleetViewCleanup },
								Then: func(cx *core.Scope) core.Node { return fleetCleanupView(cx, app) },
								Else: func(cx *core.Scope) core.Node {
									return core.Show{
										When: func() bool { return app.FleetViewMode.Get() == "kanban" },
										Then: func(cx *core.Scope) core.Node {
											return fleetKanbanBoard(cx, app, activeWorkspaces.Get, isCompact.Get)
										},
										Else: func(cx *core.Scope) core.Node {
											return fleetActiveLanes(cx, app, activeWorkspaces.Get)
										},
									}
								},
							},
						},
					},
				},
			},
		},
	}
}

func arenaLaneCard(cx *core.Scope, app *state.AppState, w protocol.Workspace) core.Node {
	colors := ui.ColorsOf(cx)
	diffSummary := "clean"
	if w.CheckoutStatus != nil && (w.CheckoutStatus.Additions > 0 || w.CheckoutStatus.Deletions > 0) {
		diffSummary = fmt.Sprintf("+%d -%d", w.CheckoutStatus.Additions, w.CheckoutStatus.Deletions)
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
						Content:   w.Title,
						MaxLines:  1,
						Style:     core.Style{FontSize: 13, FontWeight: core.FontWeightSemibold, FlexShrink: core.Shrink(1)},
						StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} },
					},
					ui.Badge{Text: diffSummary},
				},
			},
			ui.Text(w.Branch, 11.5, ui.Regular, colors.Muted),
			core.View{
				Style: core.Style{Direction: core.Row, Gap: 6, Margin: core.Edges{Top: 2}},
				Children: []core.Node{
					ui.Button{
						TestID:   "arena-open-" + w.ID,
						TextFunc: func() string { return locales.FleetOpenLane(cx) },
						Variant:  ui.ButtonSecondary,
						Size:     ui.SizeSmall,
						OnPress:  func() { app.SelectWorkspace(w.ID) },
					},
					ui.Button{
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
							ui.Button{
								TextFunc: func() string { return locales.WelcomeStartDemo(cx) },
								Variant:  ui.ButtonPrimary,
								Size:     ui.SizeSmall,
								OnPress:  func() { app.CreateDemoWorkspace() },
							},
							ui.Button{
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
	boardSt := app.EffectiveBoardStatus(w)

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
			return fmt.Sprintf("%d agent(s) · %d needs approval", total, attn)
		}
		if running > 0 {
			return fmt.Sprintf("%d agent(s) · %d running", total, running)
		}
		return fmt.Sprintf("%d agent(s) · idle", total)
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
									ui.Badge{Text: boardStatusLabel(cx, boardSt)},
									core.Show{
										When: func() bool {
											st := item().CheckoutStatus
											return st != nil && (st.Additions > 0 || st.Deletions > 0)
										},
										Then: func(cx *core.Scope) core.Node {
											return ui.Badge{Text: fmt.Sprintf("+%d -%d", item().CheckoutStatus.Additions, item().CheckoutStatus.Deletions)}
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
									cur := item()
									meta := cur.Branch
									if meta == "" {
										meta = cur.Cwd
									}
									return meta + "  ·  " + agentSummary()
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
					ui.Button{
						TextFunc: func() string { return locales.BoardInReview(cx) },
						Variant:  ui.ButtonGhost,
						Size:     ui.SizeSmall,
						OnPress:  func() { app.SetWorkspaceBoardStatus(item().ID, protocol.BoardInReview) },
					},
					ui.Button{
						TextFunc: func() string { return locales.BoardDone(cx) },
						Variant:  ui.ButtonGhost,
						Size:     ui.SizeSmall,
						OnPress:  func() { app.SetWorkspaceBoardStatus(item().ID, protocol.BoardDone) },
					},
					ui.Button{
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

func fleetKanbanBoard(cx *core.Scope, app *state.AppState, listFn func() []protocol.Workspace, isCompact func() bool) core.Node {
	colors := ui.ColorsOf(cx)
	columns := []struct {
		Status protocol.WorkspaceBoardStatus
		Label  func() string
	}{
		{protocol.BoardTodo, func() string { return locales.BoardTodo(cx) }},
		{protocol.BoardInProgress, func() string { return locales.BoardInProgress(cx) }},
		{protocol.BoardInReview, func() string { return locales.BoardInReview(cx) }},
		{protocol.BoardDone, func() string { return locales.BoardDone(cx) }},
	}

	colNodes := make([]core.Node, 0, len(columns))
	for idx, col := range columns {
		c := col
		colIdx := idx
		colItems := func() []protocol.Workspace {
			var out []protocol.Workspace
			for _, w := range listFn() {
				if app.EffectiveBoardStatus(w) == c.Status {
					out = append(out, w)
				}
			}
			return out
		}
		colNodes = append(colNodes, core.View{
			TestID: "kanban-col-" + string(c.Status),
			Style: core.Style{
				Padding:      core.All(10),
				CornerRadius: 10,
				BorderWidth:  1,
				Gap:          8,
			},
			StyleFunc: func() core.Style {
				if isCompact != nil && isCompact() {
					return core.Style{
						Width:       core.Pct(100),
						MinWidth:    core.Pt(0),
						Background:  colors.Inset(),
						BorderColor: colors.Line(),
					}
				}
				return core.Style{
					FlexGrow:    1,
					MinWidth:    core.Pt(220),
					Background:  colors.Inset(),
					BorderColor: colors.Line(),
				}
			},
			Children: []core.Node{
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
					Children: []core.Node{
						core.View{
							Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
							Children: []core.Node{
								core.View{
									Style:     core.Style{Width: core.Pt(8), Height: core.Pt(8), CornerRadius: 999},
									StyleFunc: func() core.Style { return core.Style{Background: boardStatusColor(cx, c.Status)} },
								},
								ui.Textf(c.Label, 12.5, ui.Semibold, colors.Text),
							},
						},
						ui.Textf(func() string { return fmt.Sprintf("%d", len(colItems())) }, 11.5, ui.Medium, colors.Muted),
					},
				},
				core.Each(colItems, func(w protocol.Workspace) string { return w.ID },
					func(cx *core.Scope, item func() protocol.Workspace, _ func() int) core.Node {
						w := item()
						return core.View{
							TestID: "kanban-card-" + w.ID,
							Style:  core.Style{Padding: core.All(10), CornerRadius: 8, BorderWidth: 1, Gap: 6},
							StyleFunc: func() core.Style {
								return core.Style{Background: colors.Surface(), BorderColor: colors.Border()}
							},
							Children: []core.Node{
								base.Button{
									Label:   w.Title,
									OnPress: func(core.PressEvent) { app.SelectWorkspace(w.ID) },
									Children: []core.Node{
										core.Text{
											Content:   w.Title,
											MaxLines:  2,
											Style:     core.Style{FontSize: 13, FontWeight: core.FontWeightMedium},
											StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} },
										},
									},
								},
								core.Show{
									When: func() bool { return item().Comment != "" },
									Then: func(cx *core.Scope) core.Node {
										return core.Text{
											TestID:      "kanban-comment-" + w.ID,
											ContentFunc: func() string { return item().Comment },
											MaxLines:    3,
											Style:       core.Style{FontSize: 11.5},
											StyleFunc:   ui.Colored(colors.Muted),
										}
									},
								},
								core.Text{
									Content:   nonEmptyStr(w.Branch, string(w.Kind)),
									MaxLines:  1,
									Style:     core.Style{FontSize: 11},
									StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
								},
								core.View{
									Style: core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween, AlignItems: core.AlignCenter, Gap: 4},
									Children: []core.Node{
										core.View{
											Style: core.Style{Direction: core.Row, Gap: 4},
											Children: []core.Node{
												core.Show{
													When: func() bool { return colIdx > 0 },
													Then: func(cx *core.Scope) core.Node {
														prev := columns[colIdx-1].Status
														return ui.IconButton{
															Icon:    lucide.ChevronLeft,
															Size:    22,
															Label:   "Move left",
															OnPress: func() { app.SetWorkspaceBoardStatus(w.ID, prev) },
														}
													},
												},
												core.Show{
													When: func() bool { return colIdx < len(columns)-1 },
													Then: func(cx *core.Scope) core.Node {
														next := columns[colIdx+1].Status
														return ui.IconButton{
															TestID:  "kanban-advance-" + w.ID,
															Icon:    lucide.ChevronRight,
															Size:    22,
															Label:   "Move right",
															OnPress: func() { app.SetWorkspaceBoardStatus(w.ID, next) },
														}
													},
												},
											},
										},
										ui.Button{
											TextFunc: func() string { return locales.FleetOpenLane(cx) },
											Variant:  ui.ButtonGhost,
											Size:     ui.SizeSmall,
											OnPress:  func() { app.SelectWorkspace(w.ID) },
										},
									},
								},
							},
						}
					}),
			},
		})
	}

	return core.View{
		TestID:   "fleet-kanban-board",
		Style:    core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 10, AlignItems: core.AlignStart},
		Children: colNodes,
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
