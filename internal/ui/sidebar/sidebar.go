package sidebar

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/internal/ui/theme"
	"github.com/yldm/kaji/internal/ui/usageview"
	"github.com/yldm/kaji/locales"
	"github.com/yldm/kaji/pkg/protocol"
)

// View renders Paseo's quiet, spacious left sidebar with host selector, workspace list, and bottom navigation.
type View struct {
	App       *state.AppState
	OnDismiss func() // called on compact screens when a workspace or section is chosen
}

func (v View) Render(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	app := v.App

	selectNav := func(sec state.NavSection) {
		app.ActiveNav.Set(sec)
		if v.OnDismiss != nil {
			v.OnDismiss()
		}
	}

	filteredWorkspaces := core.NewMemoFunc(cx, func() []protocol.Workspace {
		all := app.Workspaces.Get()
		agents := app.Agents.Get()
		query := strings.ToLower(strings.TrimSpace(app.SidebarFilter.Get()))
		labelID := app.SelectedLabelID.Get()
		showArch := app.ShowArchived.Get()
		activeFirst := app.SidebarActiveFirst.Get()

		wsUrgency := func(wsID string) int {
			best := 2
			for _, a := range agents {
				if a.WorkspaceID != wsID || a.Archived {
					continue
				}
				if protocol.AgentNeedsInput(a) {
					return 0
				}
				if a.Status == protocol.AgentStatusRunning || a.Status == protocol.AgentStatusInitializing {
					if best > 1 {
						best = 1
					}
				}
			}
			return best
		}

		var pinned, regular []protocol.Workspace
		for _, w := range all {
			if w.Archived != showArch {
				continue
			}
			if labelID != "" && !containsStr(w.LabelIDs, labelID) {
				continue
			}
			if query != "" && !strings.Contains(strings.ToLower(w.Title+" "+w.Branch+" "+w.Cwd), query) {
				continue
			}
			if w.Pinned {
				pinned = append(pinned, w)
			} else {
				regular = append(regular, w)
			}
		}
		if activeFirst {
			sort.SliceStable(regular, func(i, j int) bool {
				ui, uj := wsUrgency(regular[i].ID), wsUrgency(regular[j].ID)
				if ui != uj {
					return ui < uj
				}
				return regular[i].UpdatedAt.After(regular[j].UpdatedAt)
			})
		}
		return append(pinned, regular...)
	}, nil)

	return core.View{
		TestID: "left-sidebar",
		Style: core.Style{
			FlexGrow:   1,
			MinWidth:   core.Pt(0),
			Borders:    core.Edges{Right: 1},
			PaddingEnv: core.EnvEdges{Top: core.EnvSafeArea, Bottom: core.EnvSafeArea},
		},
		StyleFunc: func() core.Style {
			return core.Style{
				Background:   theme.SidebarSurface(cx),
				BorderColors: core.EdgeColors{Right: colors.Line()},
			}
		},
		Children: []core.Node{
			// Top header: Kaji wordmark + Command Center + New Workspace
			core.View{
				Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOn},
				Style: core.Style{
					Direction:      core.Row,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifySpaceBetween,
					Padding:        core.Edges{Top: 12, Right: 10, Bottom: 8, Left: 14},
					FlexShrink:     core.NoShrink,
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
						Children: []core.Node{
							core.View{
								Style: core.Style{
									Width:          core.Pt(22),
									Height:         core.Pt(22),
									CornerRadius:   6,
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifyCenter,
									Background:     theme.IdentityFill("indigo"),
								},
								Children: []core.Node{
									core.Text{
										Content: "K",
										Style:   core.Style{FontSize: 12, FontWeight: core.FontWeightSemibold, Color: core.RGB(0xffffff)},
									},
								},
							},
							ui.Textf(func() string { return locales.AppName(cx) }, 14, ui.Semibold, colors.Text),
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2},
						Children: []core.Node{
							ui.IconButton{
								TestID:    "btn-command-center",
								Icon:      lucide.Search,
								LabelFunc: func() string { return locales.CommandCenter(cx) },
								OnPress:   func() { app.CommandOpen.Set(true) },
							},
							ui.IconButton{
								TestID:    "btn-sidebar-arena",
								Icon:      lucide.GitFork,
								LabelFunc: func() string { return locales.FleetLaunchArena(cx) },
								OnPress:   func() { app.ArenaLauncherOpen.Set(true) },
							},
							ui.IconButton{
								TestID:    "btn-new-workspace",
								Icon:      lucide.Plus,
								LabelFunc: func() string { return locales.NewWorkspace(cx) },
								OnPress:   func() { app.NewWorkspaceOpen.Set(true) },
							},
						},
					},
				},
			},

			// Filter bar + Show Archived toggle
			core.View{
				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, Padding: core.Symmetric(4, 10), FlexShrink: core.NoShrink},
				Children: []core.Node{
					ui.Input{
						TestID:          "sidebar-filter",
						Value:           app.SidebarFilter.Get,
						OnChange:        app.SidebarFilter.Set,
						PlaceholderFunc: func() string { return locales.SidebarFilterPlaceholder(cx) },
						LabelFunc:       func() string { return locales.SidebarFilterPlaceholder(cx) },
						Style:           core.Style{FlexGrow: 1, Height: core.Pt(30)},
					},
					ui.IconButton{
						TestID:    "btn-sidebar-active-first",
						Icon:      lucide.Zap,
						Size:      28,
						Selected:  app.SidebarActiveFirst.Get,
						LabelFunc: func() string { return locales.SidebarActiveFirst(cx) },
						OnPress:   func() { app.SidebarActiveFirst.Update(func(v bool) bool { return !v }) },
					},
					ui.IconButton{
						TestID:    "btn-manage-labels",
						Icon:      lucide.Tag,
						Size:      28,
						LabelFunc: func() string { return locales.LabelsTitle(cx) },
						OnPress:   func() { app.LabelManagerOpen.Set(true) },
					},
					ui.IconButton{
						TestID:    "btn-toggle-archived",
						Icon:      lucide.Archive,
						Size:      28,
						Selected:  app.ShowArchived.Get,
						LabelFunc: func() string { return locales.SidebarArchived(cx) },
						OnPress:   func() { app.ShowArchived.Update(func(v bool) bool { return !v }) },
					},
				},
			},

			// Label filter chips (shown when labels exist)
			core.Show{
				When: func() bool { return len(app.Labels.Get()) > 0 },
				Then: func(cx *core.Scope) core.Node {
					return core.Scroll{
						Horizontal: true,
						NoShrink:   true,
						Style:      core.Style{FlexShrink: core.NoShrink},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, Gap: 4, Padding: core.Symmetric(4, 10)},
								Children: []core.Node{
									labelChip(cx, app, "", locales.SidebarAllLabels(cx), ""),
									core.Each(app.Labels.Get, func(l protocol.WorkspaceLabel) string { return l.ID },
										func(cx *core.Scope, item func() protocol.WorkspaceLabel, _ func() int) core.Node {
											l := item()
											return labelChip(cx, app, l.ID, l.Name, l.Color)
										}),
								},
							},
						},
					}
				},
			},

			// Workspace list
			core.Scroll{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
				Children: []core.Node{
					core.View{
						Style: core.Style{Padding: core.Edges{Top: 6, Right: 8, Bottom: 12, Left: 8}, Gap: 2},
						Children: []core.Node{
							core.Show{
								When: func() bool { return len(filteredWorkspaces.Get()) == 0 },
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										Style: core.Style{
											Padding:      core.All(12),
											CornerRadius: 10,
											BorderWidth:  1,
											Gap:          6,
											Margin:       core.Edges{Top: 8},
										},
										StyleFunc: func() core.Style {
											return core.Style{
												Background:  colors.Surface(),
												BorderColor: colors.Border(),
											}
										},
										Children: []core.Node{
											ui.Textf(func() string { return locales.SidebarNoWorkspaces(cx) }, 13, ui.Medium, colors.Text),
											ui.Textf(func() string { return locales.SidebarNoWorkspacesDesc(cx) }, 12, ui.Regular, colors.Muted),
											core.View{
												Style: core.Style{Direction: core.Row, Gap: 6, Margin: core.Edges{Top: 4}},
												Children: []core.Node{
													ui.Button{
														TestID:   "sidebar-empty-new",
														TextFunc: func() string { return locales.NewWorkspace(cx) },
														Variant:  ui.ButtonSecondary,
														Size:     ui.SizeSmall,
														OnPress:  func() { app.NewWorkspaceOpen.Set(true) },
													},
													ui.Button{
														TestID:   "sidebar-empty-demo",
														TextFunc: func() string { return locales.WelcomeStartDemo(cx) },
														Variant:  ui.ButtonOutline,
														Size:     ui.SizeSmall,
														OnPress:  func() { app.CreateDemoWorkspace() },
													},
												},
											},
										},
									}
								},
								Else: func(cx *core.Scope) core.Node {
									return core.Each(filteredWorkspaces.Get, func(w protocol.Workspace) string { return w.ID },
										func(cx *core.Scope, item func() protocol.Workspace, _ func() int) core.Node {
											return workspaceRow(cx, app, item, v.OnDismiss)
										})
								},
							},
							otherHostWorkspaces(cx, app, v.OnDismiss),
						},
					},
				},
			},

			// Bottom navigation items
			core.View{
				Style: core.Style{
					Borders:    core.Edges{Top: 1},
					Padding:    core.Symmetric(6, 8),
					Gap:        2,
					FlexShrink: core.NoShrink,
				},
				StyleFunc: func() core.Style {
					return core.Style{BorderColors: core.EdgeColors{Top: colors.Line()}}
				},
				Children: []core.Node{
					navItem(cx, app, state.NavBots, lucide.Bot, func() string { return "Agent Bots" }, "nav-bots", selectNav),
					navItem(cx, app, state.NavFleet, lucide.LayoutGrid, func() string { return locales.NavFleet(cx) }, "nav-fleet", selectNav),
					navItem(cx, app, state.NavProjects, lucide.FolderGit2, func() string { return locales.NavProjects(cx) }, "nav-projects", selectNav),
					navItem(cx, app, state.NavSessions, lucide.ClockFading, func() string { return locales.NavSessions(cx) }, "nav-sessions", selectNav),
					navItem(cx, app, state.NavSchedules, lucide.Clock, func() string { return locales.NavSchedules(cx) }, "nav-schedules", selectNav),
					navItem(cx, app, state.NavWorkflows, lucide.Workflow, func() string { return locales.NavWorkflows(cx) }, "nav-workflows", selectNav),
					navItem(cx, app, state.NavUsage, lucide.Gauge, func() string { return locales.NavUsage(cx) }, "nav-usage", selectNav),
					usageview.SidebarSummary(cx, app, func() { selectNav(state.NavUsage) }),
					navItem(cx, app, state.NavPlugins, lucide.Puzzle, func() string { return locales.NavPlugins(cx) }, "nav-plugins", selectNav),
					navItem(cx, app, state.NavSettings, lucide.Settings, func() string { return locales.NavSettings(cx) }, "nav-settings", selectNav),
				},
			},

			// Host footer bar (status dot + host name + pair button)
			hostFooter(cx, app),
		},
	}
}

func labelChip(cx *core.Scope, app *state.AppState, id, label, colorName string) core.Node {
	colors := ui.ColorsOf(cx)
	selected := func() bool { return app.SelectedLabelID.Get() == id }
	return base.Button{
		Label:   label,
		OnPress: func(core.PressEvent) { app.SelectedLabelID.Set(id) },
		Style: core.Style{
			Padding:      core.Symmetric(3, 8),
			CornerRadius: 999,
			BorderWidth:  1,
		},
		StyleFunc: func() core.Style {
			if selected() {
				bg := colors.Raised()
				fg := colors.Text()
				if colorName != "" {
					bg = theme.IdentityTint(colorName, cx.Dark())
					fg = theme.IdentityForeground(colorName, cx.Dark())
				}
				return core.Style{Background: bg, BorderColor: colors.Border(), Color: fg}
			}
			return core.Style{BorderColor: colors.Line(), Color: colors.Muted()}
		},
		Children: []core.Node{
			core.Text{Content: label, MaxLines: 1, Style: core.Style{FontSize: 11.5}},
		},
	}
}

func workspaceRow(cx *core.Scope, app *state.AppState, item func() protocol.Workspace, onDismiss func()) core.Node {
	colors := ui.ColorsOf(cx)
	isSelected := func() bool {
		return app.ActiveNav.Get() == state.NavWorkspace && app.SelectedWorkspaceID.Get() == item().ID
	}

	// Status dot from the workspace's most urgent agent state: an unread finish shows green until read, a read workspace fades.
	bucket := func() string { return app.WorkspaceStateBucket(item().ID) }
	dotColor := func() core.Color {
		return theme.StateBucketDot(bucket(), cx.Dark(), colors.Faint())
	}

	row := base.Button{
		TestID: "ws-row-" + item().ID,
		LabelFunc: func() string {
			w := item()
			return w.Title
		},
		OnPress: func(core.PressEvent) {
			app.SelectWorkspace(item().ID)
			if onDismiss != nil {
				onDismiss()
			}
		},
		Style: core.Style{
			Direction:    core.Row,
			AlignItems:   core.AlignCenter,
			Gap:          8,
			Padding:      core.Symmetric(8, 8),
			CornerRadius: 8,
			MinWidth:     core.Pt(0),
		},
		StyleFunc: func() core.Style {
			if isSelected() {
				return core.Style{Background: colors.Now().Selection}
			}
			return core.Style{}
		},
		Children: []core.Node{
			// Project identity initial square
			core.View{
				Style: core.Style{
					Width:          core.Pt(22),
					Height:         core.Pt(22),
					CornerRadius:   5,
					FlexShrink:     core.NoShrink,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
				},
				StyleFunc: func() core.Style {
					w := item()
					key := w.ProjectID
					if key == "" {
						key = w.Title
					}
					return core.Style{Background: theme.IdentityFill(theme.DeriveIdentityName(key))}
				},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string {
							t := strings.TrimSpace(item().Title)
							if t == "" {
								return "W"
							}
							return strings.ToUpper(string([]rune(t)[0]))
						},
						Style: core.Style{FontSize: 11, FontWeight: core.FontWeightSemibold, Color: core.RGB(0xffffff)},
					},
				},
			},
			// Title + Branch + Diff stats
			core.View{
				Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 2},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string { return item().Title },
						MaxLines:    1,
						Style:       core.Style{FontSize: 13},
						StyleFunc: func() core.Style {
							if isSelected() {
								return core.Style{Color: colors.Text()}
							}
							return core.Style{Color: colors.Muted()}
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, MinWidth: core.Pt(0)},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string {
									w := item()
									if w.Branch != "" {
										return w.Branch
									}
									return string(w.Kind)
								},
								MaxLines: 1,
								Style:    core.Style{FontSize: 11, FlexShrink: core.Shrink(1)},
								StyleFunc: func() core.Style {
									return core.Style{Color: colors.Faint()}
								},
							},
							core.Show{
								When: func() bool {
									st := item().CheckoutStatus
									return st != nil && (st.Additions > 0 || st.Deletions > 0)
								},
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										Style: core.Style{Direction: core.Row, Gap: 3, FlexShrink: core.NoShrink},
										Children: []core.Node{
											core.Text{
												ContentFunc: func() string {
													if st := item().CheckoutStatus; st != nil {
														return fmt.Sprintf("+%d", st.Additions)
													}
													return ""
												},
												Style:     core.Style{FontSize: 10.5, FontFamily: ui.Mono},
												StyleFunc: func() core.Style { return core.Style{Color: theme.StatusSuccess(cx.Dark())} },
											},
											core.Text{
												ContentFunc: func() string {
													if st := item().CheckoutStatus; st != nil {
														return fmt.Sprintf("-%d", st.Deletions)
													}
													return ""
												},
												Style:     core.Style{FontSize: 10.5, FontFamily: ui.Mono},
												StyleFunc: func() core.Style { return core.Style{Color: theme.StatusDanger(cx.Dark())} },
											},
										},
									}
								},
							},
						},
					},
				},
			},
			// Status dot
			core.View{
				Style: core.Style{
					Width:        core.Pt(7),
					Height:       core.Pt(7),
					CornerRadius: 4,
					FlexShrink:   core.NoShrink,
				},
				StyleFunc: func() core.Style {
					return core.Style{Background: dotColor()}
				},
			},
		},
	}

	return ui.ContextMenu{
		Trigger: row,
		Children: []core.Node{
			core.Show{
				When: func() bool { b := bucket(); return b == protocol.BucketAttention || b == protocol.BucketFailed },
				Then: func(cx *core.Scope) core.Node {
					return ui.MenuItem{
						TestID:   "ws-mark-read-" + item().ID,
						TextFunc: func() string { return locales.WorkspaceMarkRead(cx) },
						Icon:     lucide.CheckCheck,
						OnSelect: func() { app.MarkWorkspaceRead(item().ID) },
					}
				},
			},
			core.Show{
				When: func() bool { return bucket() == protocol.BucketDone && hasSettledAgent(app, item().ID) },
				Then: func(cx *core.Scope) core.Node {
					return ui.MenuItem{
						TestID:   "ws-mark-unread-" + item().ID,
						TextFunc: func() string { return locales.WorkspaceMarkUnread(cx) },
						Icon:     lucide.CircleDot,
						OnSelect: func() { app.MarkWorkspaceUnread(item().ID) },
					}
				},
			},
			ui.MenuItem{
				TextFunc: func() string {
					if item().Pinned {
						return locales.ActionUnpin(cx)
					}
					return locales.ActionPin(cx)
				},
				Icon: lucide.Pin,
				OnSelect: func() {
					w := item()
					cl := app.Client()
					if cl == nil {
						return
					}
					go func() {
						ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
						defer cancel()
						_, _ = cl.PinWorkspace(ctx, w.ID, !w.Pinned)
					}()
				},
			},
			ui.MenuItem{
				TextFunc: func() string { return locales.AgentArchive(cx) },
				Icon:     lucide.Archive,
				OnSelect: func() {
					w := item()
					if w.CheckoutStatus != nil && w.CheckoutStatus.Dirty {
						cp := w
						app.ArchiveConfirmWS.Set(&cp)
						return
					}
					archiveWorkspaceNow(app, w, false)
				},
			},
		},
	}
}

// hasSettledAgent reports whether the workspace has a root agent that finished or failed, which Mark as unread can bring back.
func hasSettledAgent(app *state.AppState, wsID string) bool {
	for _, a := range app.Agents.Get() {
		if a.WorkspaceID != wsID || a.Archived || a.ParentAgentID != "" {
			continue
		}
		switch a.Status {
		case protocol.AgentStatusIdle, protocol.AgentStatusClosed, protocol.AgentStatusError:
			return true
		}
	}
	return false
}

func archiveWorkspaceNow(app *state.AppState, w protocol.Workspace, force bool) {
	cl := app.Client()
	if cl == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, err := cl.ArchiveWorkspace(ctx, w.ID, w.Kind == protocol.WorkspaceKindWorktree, force)
		app.Scope.Post(func() {
			if err != nil {
				app.NotifyError(err.Error())
				return
			}
			app.Toasts.Show(ui.ToastContent{
				Title:  "Archived " + w.Title,
				Action: "Undo",
				OnAction: func() {
					go func() {
						uctx, ucancel := context.WithTimeout(context.Background(), 5*time.Second)
						defer ucancel()
						_, _ = cl.UndoArchiveWorkspace(uctx, w.ID)
					}()
				},
			})
		})
	}()
}

func navItem(cx *core.Scope, app *state.AppState, sec state.NavSection, icon func() *core.SVG, labelFn func() string, testID string, onSelect func(state.NavSection)) core.Node {
	colors := ui.ColorsOf(cx)
	selected := func() bool { return app.ActiveNav.Get() == sec }
	return base.Button{
		TestID:    testID,
		LabelFunc: labelFn,
		OnPress:   func(core.PressEvent) { onSelect(sec) },
		Style: core.Style{
			Direction:    core.Row,
			AlignItems:   core.AlignCenter,
			Gap:          8,
			Padding:      core.Symmetric(6, 8),
			CornerRadius: 7,
		},
		StyleFunc: func() core.Style {
			if selected() {
				return core.Style{Background: colors.Now().Selection, Color: colors.Text()}
			}
			return core.Style{Color: colors.Muted()}
		},
		Children: []core.Node{
			ui.Icon(icon, 15, ui.Inherited),
			core.Text{ContentFunc: labelFn, MaxLines: 1, Style: core.Style{FontSize: 13}},
		},
	}
}

func hostFooter(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	hostMenuOpen := core.NewSignal(cx, false)
	statusColor := func() core.Color {
		switch app.ConnStatus.Get() {
		case "connected":
			return theme.DotSuccess(cx.Dark())
		case "connecting":
			return theme.DotWarning(cx.Dark())
		default:
			return theme.DotDanger(cx.Dark())
		}
	}
	activeHostName := func() string {
		id := app.ActiveHostID.Get()
		for _, h := range app.Hosts.Get() {
			if h.ID == id {
				return h.Name
			}
		}
		for _, h := range app.HubHosts.Get() {
			if h.ID == id {
				return h.Name
			}
		}
		return locales.HostLocal(cx)
	}

	return core.View{
		Style: core.Style{
			Direction:      core.Row,
			AlignItems:     core.AlignCenter,
			JustifyContent: core.JustifySpaceBetween,
			Padding:        core.Symmetric(8, 10),
			Borders:        core.Edges{Top: 1},
			FlexShrink:     core.NoShrink,
		},
		StyleFunc: func() core.Style {
			return core.Style{BorderColors: core.EdgeColors{Top: colors.Line()}}
		},
		Children: []core.Node{
			ui.Menu{
				Open:         hostMenuOpen.Get,
				OnOpenChange: func(open bool, _ base.Reason) { hostMenuOpen.Set(open) },
				Face: base.Button{
					TestID:    "btn-host-status",
					LabelFunc: activeHostName,
					Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 7, FlexGrow: 1, MinWidth: core.Pt(0)},
					Children: []core.Node{
						core.View{
							Style:     core.Style{Width: core.Pt(8), Height: core.Pt(8), CornerRadius: 4, FlexShrink: core.NoShrink},
							StyleFunc: func() core.Style { return core.Style{Background: statusColor()} },
						},
						core.Text{
							ContentFunc: activeHostName,
							MaxLines:    1,
							Style:       core.Style{FontSize: 12.5, FlexShrink: core.Shrink(1)},
							StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
						},
						ui.Icon(lucide.ChevronsUpDown, 12, colors.Muted),
					},
				},
				Children: []core.Node{
					core.Each(app.Hosts.Get, func(h state.HostEntry) string { return h.ID },
						func(cx *core.Scope, item func() state.HostEntry, _ func() int) core.Node {
							h := item()
							return ui.MenuItem{
								Text: h.Name,
								OnSelect: func() {
									hostMenuOpen.Set(false)
									app.ActiveHostID.Set(h.ID)
									app.ConnectHost(h)
								},
							}
						}),
					core.Each(app.HubHosts.Get, func(h protocol.ConnectedHost) string { return h.ID },
						func(cx *core.Scope, item func() protocol.ConnectedHost, _ func() int) core.Node {
							h := item()
							return ui.MenuItem{
								Text: h.Name + " (" + h.Status + ")",
								OnSelect: func() {
									hostMenuOpen.Set(false)
									app.ConnectToHubHost(h)
								},
							}
						}),
					ui.MenuItem{
						Text: locales.SettingsHosts(cx) + "…",
						OnSelect: func() {
							hostMenuOpen.Set(false)
							app.SettingsSection.Set("hosts")
							app.ActiveNav.Set(state.NavSettings)
						},
					},
				},
			},
			core.View{
				Style: core.Style{Direction: core.Row, Gap: 2},
				Children: []core.Node{
					ui.IconButton{
						TestID:    "btn-pair-device",
						Icon:      lucide.QrCode,
						LabelFunc: func() string { return locales.HostPair(cx) },
						OnPress:   func() { app.PairDialogOpen.Set(true) },
					},
					ui.IconButton{
						TestID:    "btn-add-host",
						Icon:      lucide.Server,
						LabelFunc: func() string { return locales.HostAdd(cx) },
						OnPress:   func() { app.AddHostOpen.Set(true) },
					},
				},
			},
		},
	}
}

func containsStr(list []string, target string) bool {
	for _, s := range list {
		if s == target {
			return true
		}
	}
	return false
}
