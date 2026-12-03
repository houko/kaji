package sidebar

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/dragdrop"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/internal/ui/shellkit"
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

	sh := app.Shell
	sections := core.NewMemoFunc(cx, sh.SidebarSections, nil)
	order := core.NewMemoFunc(cx, sh.VisibleWorkspaceOrder, nil)
	isEmpty := func() bool {
		for _, sec := range sections.Get() {
			if len(sec.Workspaces) > 0 {
				return false
			}
		}
		return true
	}
	groupMenuOpen := core.NewSignal(cx, false)
	anchors := newSidebarAnchors()
	ticks := core.NewMemoFunc(cx, func() []state.SidebarScrubberTick { return state.SidebarScrubber(sections.Get()) }, nil)
	focused := core.NewSignal(cx, false)

	return core.View{
		TestID: "left-sidebar",
		// PageUp and PageDown move between time buckets while the keyboard focus is in the sidebar.
		OnFocusIn:  func() { focused.Set(true) },
		OnFocusOut: func() { focused.Set(false) },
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
			core.Show{
				When: focused.Get,
				Then: func(cx *core.Scope) core.Node { return pageKeys(cx, app, sections.Get, anchors) },
			},
			// Top header: Kaji mark and name + Command Center + New Workspace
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
							theme.KajiMark{Size: 22, TestID: "sidebar-brand-mark"},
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
							modeToggle(cx, app),
							core.Show{
								When: func() bool { return !inboxMode(app) },
								Then: func(cx *core.Scope) core.Node { return groupMenu(cx, app, groupMenuOpen) },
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
					// The inbox orders rows by whose move it is and lists archived workspaces under Done, so it has no use for this toggle or the archived one.
					core.Show{
						When: func() bool { return !inboxMode(app) },
						Then: func(cx *core.Scope) core.Node {
							return ui.IconButton{
								TestID:    "btn-sidebar-active-first",
								Icon:      lucide.Zap,
								Size:      28,
								Selected:  app.SidebarActiveFirst.Get,
								LabelFunc: func() string { return locales.SidebarActiveFirst(cx) },
								OnPress:   func() { app.SidebarActiveFirst.Update(func(v bool) bool { return !v }) },
							}
						},
					},
					ui.IconButton{
						TestID:    "btn-manage-labels",
						Icon:      lucide.Tag,
						Size:      28,
						LabelFunc: func() string { return locales.LabelsTitle(cx) },
						OnPress:   func() { app.LabelManagerOpen.Set(true) },
					},
					core.Show{
						When: func() bool { return !inboxMode(app) },
						Then: func(cx *core.Scope) core.Node {
							return ui.IconButton{
								TestID:    "btn-toggle-archived",
								Icon:      lucide.Archive,
								Size:      28,
								Selected:  app.ShowArchived.Get,
								LabelFunc: func() string { return locales.SidebarArchived(cx) },
								OnPress:   func() { app.ShowArchived.Update(func(v bool) bool { return !v }) },
							}
						},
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

			// The label the list is filtered by, clearable wherever the filter came from (a chip in the bar above, on a row or in the workspace header).
			shellkit.LabelFilterChip(cx, app),

			// Quick filters (the inbox orders by whose move it is, so it has no use for them)
			core.Show{
				When: func() bool { return !inboxMode(app) },
				Then: func(cx *core.Scope) core.Node { return quickFilterChips(cx, app) },
			},

			// Workspace list, with the time scrubber on its right edge
			core.View{
				Style: core.Style{Direction: core.Row, FlexGrow: 1, MinHeight: core.Pt(0)},
				Children: []core.Node{
					core.Scroll{
						Ref:      anchors.scroll,
						OnScroll: func(ev core.ScrollEvent) { anchors.offset = ev.Offset.Y },
						Style:    core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
						Children: []core.Node{
							core.View{
								Ref:   anchors.content,
								Style: core.Style{Padding: core.Edges{Top: 6, Right: 8, Bottom: 12, Left: 8}, Gap: 2},
								Children: []core.Node{
									core.Show{
										When: isEmpty,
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
											return core.Each(sections.Get, func(sec state.SidebarSection) string { return sec.Key },
												func(cx *core.Scope, item func() state.SidebarSection, _ func() int) core.Node {
													return sidebarSection(cx, app, item, order.Get, v.OnDismiss, anchors)
												})
										},
									},
									otherHostWorkspaces(cx, app, v.OnDismiss),
								},
							},
						},
					},
					core.Show{
						When: func() bool { return scrubberShown(app, v.OnDismiss != nil, ticks.Get) },
						Then: func(cx *core.Scope) core.Node { return scrubberRail(cx, app, ticks.Get, anchors) },
					},
				},
			},

			// Multi-select bulk actions (Paseo sidebar-selection)
			core.Show{
				When: sh.SelectionActive,
				Then: func(cx *core.Scope) core.Node { return selectionBar(cx, app, order.Get) },
			},

			hostPressureNotice(cx, app),
			daemonUpdateNotice(cx, app),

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
					navItem(cx, app, state.NavBots, lucide.Bot, func() string { return locales.ShellNavBots(cx) }, "nav-bots", selectNav),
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

// workspaceRow renders one workspace. inboxSection is the row's inbox section in inbox mode, nil in the workspace list; nest reports the row's place in the workspace tree of a section that shows it, nil in flat sections.
func workspaceRow(cx *core.Scope, app *state.AppState, item func() protocol.Workspace, order func() []string, onDismiss func(), inboxSection func() string, nest func() treeSlot) core.Node {
	colors := ui.ColorsOf(cx)
	sh := app.Shell
	isSelected := func() bool {
		return app.ActiveNav.Get() == state.NavWorkspace && app.SelectedWorkspaceID.Get() == item().ID
	}
	isPicked := func() bool { return sh.IsWorkspaceSelected(item().ID) }

	// Status dot from the workspace's most urgent agent state: an unread finish shows green until read, a read workspace fades.
	bucket := func() string { return app.WorkspaceStateBucket(item().ID) }
	preview := func() string { return state.WorkspacePreview(app.Agents.Get(), item().ID) }
	dotColor := func() core.Color {
		return theme.StateBucketDot(bucket(), cx.Dark(), colors.Faint())
	}

	row := base.Button{
		TestID: "ws-row-" + item().ID,
		LabelFunc: func() string {
			w := item()
			return w.Title
		},
		OnPress: func(ev core.PressEvent) {
			if sh.PressWorkspaceRow(item().ID, ev.Modifiers, cx.Env().AppleKeys(), core.Untracked(cx, order)) {
				return
			}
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
			if isPicked() {
				return core.Style{Background: colors.Now().Selection, BorderWidth: 1, BorderColor: colors.Accent()}
			}
			if isSelected() {
				return core.Style{Background: colors.Now().Selection, BorderWidth: 1, BorderColor: core.Transparent}
			}
			return core.Style{BorderWidth: 1, BorderColor: core.Transparent}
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
					return core.Style{Background: rowIdentityColor(app, item())}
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
					core.Show{
						When: func() bool { return item().Comment != "" },
						Then: func(cx *core.Scope) core.Node {
							return core.Text{
								TestID:      "ws-comment-" + item().ID,
								ContentFunc: func() string { return item().Comment },
								MaxLines:    1,
								Style:       core.Style{FontSize: 11.5},
								StyleFunc:   ui.Colored(colors.Muted),
							}
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, MinWidth: core.Pt(0)},
						Children: []core.Node{
							core.Show{
								When: func() bool { return inboxSection != nil && inboxSection() == state.InboxSnoozed },
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 3, FlexShrink: core.NoShrink},
										Children: []core.Node{
											ui.Icon(lucide.AlarmClock, 11, colors.Faint),
											core.Text{
												TestID:      "ws-wake-label-" + item().ID,
												ContentFunc: func() string { return snoozedLabel(cx, item()) },
												MaxLines:    1,
												Style:       core.Style{FontSize: 11},
												StyleFunc:   ui.Colored(colors.Muted),
											},
										},
									}
								},
							},
							rowMutedGlyph(cx, item),
							provenanceBadge(cx, app, item),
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
					core.Show{
						When: func() bool { return inboxSection != nil && preview() != "" },
						Then: func(cx *core.Scope) core.Node {
							return core.Text{
								TestID:      "ws-preview-" + item().ID,
								ContentFunc: preview,
								MaxLines:    2,
								Style:       core.Style{FontSize: 11.5, Margin: core.Edges{Top: 1}},
								StyleFunc:   ui.Colored(colors.Faint),
							}
						},
					},
				},
			},
		},
	}
	// Status dot; an inbox row with actions shows it in their place while they are hidden.
	dot := core.View{
		Style: core.Style{
			Width:        core.Pt(7),
			Height:       core.Pt(7),
			CornerRadius: 4,
			FlexShrink:   core.NoShrink,
		},
		StyleFunc: func() core.Style {
			return core.Style{Background: dotColor()}
		},
	}

	var trigger core.Node
	if inboxSection != nil && inboxActionable(inboxSection()) {
		trigger = inboxRow(cx, app, item, inboxSection, row, dot, isSelected)
	} else {
		row.Children = append(row.Children, dot)
		trigger = row
		if nest != nil {
			row.Style.FlexGrow = 1
			row.Style.FlexShrink = core.Shrink(1)
			trigger = treeRow(cx, app, item, nest, row)
		}
	}
	trigger = withLabelChips(cx, app, item, nest, trigger)
	return ui.ContextMenu{
		Trigger: trigger,
		Children: []core.Node{
			core.Show{
				When: func() bool {
					return app.ActiveNav.Get() == state.NavWorkspace && app.CanOpenWorkspaceInSplit(item().ID)
				},
				Then: func(cx *core.Scope) core.Node {
					return ui.MenuItem{
						TestID:   "ws-menu-split-" + item().ID,
						TextFunc: func() string { return locales.AgentSplitOpen(cx) },
						Icon:     lucide.Columns2,
						OnSelect: func() { app.OpenWorkspaceInSplit(item().ID) },
					}
				},
			},
			core.Show{
				When: func() bool {
					b := bucket()
					return b == protocol.BucketAttention || b == protocol.BucketFailed || b == protocol.BucketWaitingReset
				},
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
			core.Show{
				When: func() bool { return !item().Archived },
				Then: func(cx *core.Scope) core.Node { return snoozeSubmenu(cx, app, item) },
			},
			core.Show{
				When: func() bool { return !item().Archived },
				Then: func(cx *core.Scope) core.Node { return rowMuteMenu(cx, app, item) },
			},
			core.Show{
				When: func() bool { return !item().Archived },
				Then: func(cx *core.Scope) core.Node { return shellkit.ColorMenu(cx, app, item) },
			},
			ui.MenuItem{
				TestID:   "ws-menu-rename-" + item().ID,
				TextFunc: func() string { return locales.ShellRename(cx) },
				Icon:     lucide.Pencil,
				OnSelect: func() { app.RenameWorkspaceID.Set(item().ID) },
			},
			ui.MenuItem{
				TestID:   "ws-menu-regenerate-title-" + item().ID,
				TextFunc: func() string { return locales.TitleRegenerate(cx) },
				Icon:     lucide.Sparkles,
				Disabled: func() bool { return app.Titles.WorkspaceRunning(item().ID) },
				OnSelect: func() { app.Titles.RegenerateWorkspace(item().ID) },
			},
			ui.MenuItem{
				TextFunc: func() string { return locales.ShellOpenInNewWindow(cx) },
				Icon:     lucide.AppWindow,
				Disabled: func() bool { return sh.OpenWindowWithWS == nil },
				OnSelect: func() {
					if sh.OpenWindowWithWS != nil {
						sh.OpenWindowWithWS(item().ID)
					}
				},
			},
			ui.MenuItem{
				TextFunc: func() string { return locales.ShellSelect(cx) },
				Icon:     lucide.SquareCheck,
				OnSelect: func() { sh.PressWorkspaceRow(item().ID, core.Modifiers{Shift: true}, false, nil) },
			},
			core.Show{
				// While another host is active, its workspaces can be mirrored into a checkout on this machine when the local daemon is linked to it.
				When: func() bool {
					return app.ActiveHostID.Get() != "local" && !item().Archived && app.Mirror.CanMirror(app.ServerInfo.Get().ServerID)
				},
				Then: func(cx *core.Scope) core.Node {
					return ui.MenuItem{
						TestID:   "ws-menu-mirror-" + item().ID,
						TextFunc: func() string { return locales.WorkspaceMirrorAction(cx) },
						Icon:     lucide.FolderSync,
						OnSelect: func() {
							app.Mirror.OpenActive(item())
						},
					}
				},
			},
			ui.MenuItem{
				TextFunc: func() string { return locales.ShellArchiveProject(cx) },
				Icon:     lucide.FolderArchive,
				Disabled: func() bool { return item().ProjectID == "" },
				OnSelect: func() { sh.ArchiveProjectWorkspaces(item().ProjectID) },
			},
			ui.MenuItem{
				TestID:   "ws-menu-archive-" + item().ID,
				TextFunc: func() string { return locales.AgentArchive(cx) },
				Icon:     lucide.Archive,
				OnSelect: func() { sh.ConfirmArchiveWorkspace(item(), false) },
			},
			core.Show{
				When: func() bool { return !item().Archived && len(sh.ActiveDescendants([]string{item().ID})) > 0 },
				Then: func(cx *core.Scope) core.Node {
					return ui.MenuItem{
						TestID:   "ws-menu-archive-tree-" + item().ID,
						TextFunc: func() string { return locales.ShellArchiveWithDescendants(cx) },
						Icon:     lucide.FolderTree,
						OnSelect: func() { sh.RequestArchiveWithDescendants([]string{item().ID}) },
					}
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
					keepAwakeIndicator(cx, app),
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

// groupMenu picks how the workspace list is grouped: not at all, by project or by status (Paseo sidebar-workspace-list and sidebar-status-list), and which workspaces it hides by origin (Orca sidebar layout filters).
func groupMenu(cx *core.Scope, app *state.AppState, open *core.Signal[bool]) core.Node {
	sh := app.Shell
	item := func(mode, testID string, label func() string) core.Node {
		return ui.MenuItem{
			TestID:   testID,
			TextFunc: label,
			Checked:  func() bool { return sh.SidebarGroupMode.Get() == mode },
			OnSelect: func() { _ = sh.SidebarGroupMode.Set(mode) },
		}
	}
	filter := func(name, testID string, label func() string) core.Node {
		return ui.MenuItem{
			TestID:   testID,
			TextFunc: label,
			Checked:  func() bool { return sh.ProvenanceHidden(name) },
			OnSelect: func() { sh.ToggleProvenanceFilter(name) },
		}
	}
	colors := ui.ColorsOf(cx)
	return ui.Menu{
		TestID:       "btn-sidebar-group",
		LabelFunc:    func() string { return locales.ShellSidebarView(cx) },
		Open:         open.Get,
		OnOpenChange: func(o bool, _ base.Reason) { open.Set(o) },
		// The menu owns the trigger's press, so the face is a plain view: an IconButton here would take the press with no handler (https://github.com/nsgo-dev/nsgo/issues/2978).
		Face: core.View{
			Style: core.Style{Width: core.Pt(28), Height: core.Pt(28), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, CornerRadius: 8},
			StyleFunc: func() core.Style {
				if sh.SidebarGroupMode.Get() != state.SidebarGroupNone || len(sh.HiddenProvenance.Get()) > 0 {
					return core.Style{Background: colors.Now().Selection}
				}
				return core.Style{}
			},
			Children: []core.Node{ui.Icon(lucide.LayoutList, 15, colors.Text)},
		},
		Children: []core.Node{
			item(state.SidebarGroupNone, "sidebar-group-none", func() string { return locales.ShellGroupByNone(cx) }),
			item(state.SidebarGroupProject, "sidebar-group-project", func() string { return locales.ShellGroupByProject(cx) }),
			item(state.SidebarGroupStatus, "sidebar-group-status", func() string { return locales.ShellGroupByStatus(cx) }),
			ui.MenuSeparator{},
			filter(state.SidebarHideAutomation, "sidebar-hide-automation", func() string { return locales.SidebarHideAutomation(cx) }),
			filter(state.SidebarHideCLI, "sidebar-hide-cli", func() string { return locales.SidebarHideCLI(cx) }),
			filter(state.SidebarHideOtherClient, "sidebar-hide-other-client", func() string { return locales.SidebarHideOtherClient(cx) }),
		},
	}
}

// sectionTitle names a sidebar group.
func sectionTitle(cx *core.Scope, sec state.SidebarSection) string {
	switch sec.Kind {
	case "pinned":
		return locales.ShellPinned(cx)
	case "time":
		return bucketTitle(cx, sec.Name)
	case "project":
		if sec.Name == "" {
			return locales.ShellNoProject(cx)
		}
		return sec.Name
	case "status":
		switch sec.Name {
		case "attention":
			return locales.ShellStatusAttention(cx)
		case "running":
			return locales.ShellStatusRunning(cx)
		case "idle":
			return locales.ShellStatusIdle(cx)
		}
		return locales.ShellStatusInactive(cx)
	case "inbox":
		return inboxSectionTitle(cx, sec.Name)
	}
	return ""
}

// sidebarSection renders one group: a collapsible header that remembers its state across launches, then its rows, under time bucket sub-headers in a project section, which ends with its Show all row when capped.
func sidebarSection(cx *core.Scope, app *state.AppState, item func() state.SidebarSection, order func() []string, onDismiss func(), anchors *sidebarAnchors) core.Node {
	if item().Kind == "empty" {
		return emptyProjectsSection(cx, app, item)
	}
	colors := ui.ColorsOf(cx)
	sh := app.Shell
	rows := func() []protocol.Workspace { return item().Workspaces }
	var inboxSection func() string
	if item().Kind == "inbox" {
		inboxSection = func() string { return item().Name }
	}
	nested := item().Depth != nil
	// Rows of the ungrouped list's time sections are where the scrubber's projects scroll to.
	anchored := item().Kind == "time"
	row := func(cx *core.Scope, w func() protocol.Workspace) core.Node {
		var nest func() treeSlot
		if nested {
			nest = func() treeSlot {
				sec, id := item(), w().ID
				return treeSlot{Depth: sec.Depth[id], Children: sec.Children[id], Nested: len(sec.Children) > 0}
			}
		}
		r := workspaceRow(cx, app, w, order, onDismiss, inboxSection, nest)
		if anchored {
			return core.View{Ref: anchors.ref(cx, state.SidebarRowAnchor(w().ID)), Children: []core.Node{r}}
		}
		return r
	}
	var list core.Node = core.Each(rows, func(w protocol.Workspace) string { return w.ID },
		func(cx *core.Scope, w func() protocol.Workspace, _ func() int) core.Node { return row(cx, w) })
	if item().Kind == "project" {
		list = core.View{
			Style:    core.Style{Gap: 2},
			Children: []core.Node{bucketedRows(cx, item, anchors, row), moreRow(cx, app, item)},
		}
	}
	if item().Kind == "inbox" && item().Name == state.InboxNeedsYou {
		rowsList := list
		list = core.Show{
			When: func() bool {
				return len(rows()) == 0 && app.SidebarFilter.Get() == "" && app.SelectedLabelID.Get() == ""
			},
			Then: func(cx *core.Scope) core.Node { return allClear(cx) },
			Else: func(*core.Scope) core.Node { return rowsList },
		}
	}
	collapsed := func() bool { return sh.SectionCollapsed(item().Key) }
	filtered := func() bool { return item().Kind == "project" && sh.ProjectFiltered(item().ProjectID) }
	header := base.Button{
		TestID:    "sidebar-section-" + item().Key,
		Ref:       anchors.ref(cx, item().Key),
		LabelFunc: func() string { return sectionTitle(cx, item()) },
		Expanded:  func() bool { return !collapsed() },
		OnPress:   func(core.PressEvent) { sh.ToggleSection(item().Key) },
		Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, Padding: core.Edges{Top: 8, Right: 6, Bottom: 3, Left: 6}},
		Children: []core.Node{
			core.Dynamic(func(cx *core.Scope) core.Node {
				icon := lucide.ChevronDown
				if collapsed() {
					icon = lucide.ChevronRight
				}
				return ui.Icon(icon, 12, colors.Faint)
			}),
			core.Text{
				ContentFunc: func() string { return sectionTitle(cx, item()) },
				MaxLines:    1,
				Style:       core.Style{FontSize: 11.5, FontWeight: core.FontWeightMedium, FlexGrow: 1, FlexShrink: core.Shrink(1)},
				StyleFunc:   ui.Colored(colors.Muted),
			},
			core.Show{
				When: filtered,
				Then: func(cx *core.Scope) core.Node {
					return core.View{TestID: "sidebar-section-filtered-" + item().Key, Children: []core.Node{ui.Icon(lucide.ListFilter, 11, colors.Accent)}}
				},
			},
			core.Text{
				ContentFunc: func() string { sec := item(); return fmt.Sprintf("%d", len(sec.Workspaces)+sec.More) },
				Style:       core.Style{FontSize: 11, FontFamily: ui.Mono},
				StyleFunc:   ui.Colored(colors.Faint),
			},
		},
	}
	var headerNode core.Node = header
	if item().Kind == "project" {
		menu := []core.Node{
			core.Show{
				When: func() bool { return item().ProjectID != "" },
				Then: func(cx *core.Scope) core.Node {
					return core.Group{
						ui.MenuItem{
							TextFunc: func() string { return locales.ShellArchiveProject(cx) },
							Icon:     lucide.FolderArchive,
							OnSelect: func() { sh.ArchiveProjectWorkspaces(item().ProjectID) },
						},
						ui.MenuSeparator{},
					}
				},
			},
		}
		headerNode = ui.ContextMenu{
			Trigger:  header,
			Children: append(menu, projectFilterItems(cx, app, func() string { return item().ProjectID })...),
		}
	}
	return core.View{
		Style: core.Style{Gap: 2},
		Children: []core.Node{
			headerNode,
			core.Show{When: func() bool { return !collapsed() }, Then: func(*core.Scope) core.Node { return list }},
		},
	}
}

// selectionBar is shown while workspaces are selected: count, select all, archive the selection, leave select mode.
func selectionBar(cx *core.Scope, app *state.AppState, order func() []string) core.Node {
	colors := ui.ColorsOf(cx)
	sh := app.Shell
	return core.View{
		TestID: "sidebar-selection-bar",
		Style: core.Style{
			Direction:  core.Row,
			AlignItems: core.AlignCenter,
			Gap:        4,
			Padding:    core.Symmetric(6, 10),
			Borders:    core.Edges{Top: 1},
			FlexShrink: core.NoShrink,
		},
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Top: colors.Line()}}
		},
		Children: []core.Node{
			core.Text{
				ContentFunc: func() string { return locales.ShellSelectedCount(cx, len(sh.SelectedWorkspaceIDs.Get())) },
				MaxLines:    1,
				Style:       core.Style{FontSize: 12, FlexGrow: 1, FlexShrink: core.Shrink(1)},
				StyleFunc:   ui.Colored(colors.Text),
			},
			ui.IconButton{
				TestID:    "btn-selection-all",
				Icon:      lucide.CheckCheck,
				Size:      26,
				LabelFunc: func() string { return locales.ShellSelectAll(cx) },
				OnPress:   func() { sh.SelectAllWorkspaces(core.Untracked(cx, order)) },
			},
			ui.IconButton{
				TestID:    "btn-selection-archive",
				Icon:      lucide.Archive,
				Size:      26,
				LabelFunc: func() string { return locales.ShellArchiveSelected(cx, len(sh.SelectedWorkspaceIDs.Get())) },
				OnPress:   func() { sh.RequestArchiveWorkspaces(sh.SelectedWorkspaceIDs.GetUntracked()) },
			},
			core.Show{
				When: func() bool { return len(sh.ActiveDescendants(sh.SelectedWorkspaceIDs.Get())) > 0 },
				Then: func(cx *core.Scope) core.Node {
					return ui.IconButton{
						TestID:    "btn-selection-archive-tree",
						Icon:      lucide.FolderTree,
						Size:      26,
						LabelFunc: func() string { return locales.ShellArchiveWithDescendants(cx) },
						OnPress:   func() { sh.RequestArchiveWithDescendants(sh.SelectedWorkspaceIDs.GetUntracked()) },
					}
				},
			},
			ui.IconButton{
				TestID:    "btn-selection-clear",
				Icon:      lucide.X,
				Size:      26,
				LabelFunc: func() string { return locales.ActionCancel(cx) },
				OnPress:   sh.ClearSelection,
			},
		},
	}
}

// splitDragPreview follows the pointer while a sidebar row is dragged towards the agent split.
func splitDragPreview(cx *core.Scope, title string) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Symmetric(5, 10), CornerRadius: 8, BorderWidth: 1},
		StyleFunc: func() core.Style { return core.Style{Background: colors.Raised(), BorderColor: colors.Border()} },
		Children: []core.Node{
			ui.Icon(lucide.Columns2, 13, colors.Muted),
			core.Text{Content: title, MaxLines: 1, Style: core.Style{FontSize: 12.5, MaxWidth: core.Pt(220)}, StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} }},
		},
	}
}
