package workspace

import (
	"slices"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/nsgo-dev/nsgo/ui/chat"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/design"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/explorer"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/shortcuts"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
)

// View renders the main Workspace surface: the adaptive desktop header or the mobile header, one status bar, the optional workspace tab row, the pane with an optional side-by-side split and the toggleable Explorer (right sidebar on desktop, bottom sheet on mobile), and the composer dock under them.
type View struct {
	App              *state.AppState
	IsCompact        func() bool
	ExplorerSheet    func() bool
	Details, Message func() bool
}

var radioSheet = core.NewKey[func() bool]("kaji.radioSheet", func() bool { return false })
var toolDetails = core.NewKey[func() bool]("kaji.toolDetails", func() bool { return true })

// Keep the controls mounted while the instrument is closed. The editor and terminal retain their own focus and state.
func equipment(cx *core.Scope, kind state.PaneKind, open func() bool, toggle func(), controls core.View) core.Node {
	_, title := shellkit.PaneMeta(cx, kind)
	id := "equipment-" + string(kind)
	colors := ui.ColorsOf(cx)
	controls.TestID = id + "-actions"
	controls.Style.Borders = core.Edges{}
	controls.Style.CornerRadius = 14
	controls.StyleFunc = func() core.Style {
		if !open() {
			return core.Style{Display: core.DisplayNone}
		}
		return core.Style{Gradients: []core.Gradient{core.LinearGradient(95, ui.Alpha(colors.Accent(), .13), ui.Alpha(colors.Inset(), .82))}}
	}
	return core.View{Style: core.Style{FlexShrink: core.NoShrink, MinWidth: core.Pt(0)}, Children: []core.Node{
		core.Show{When: func() bool { return !toolDetails.Use(cx)() && !radioSheet.Use(cx)() }, Then: func(cx *core.Scope) core.Node {
			return motion.Button{TestID: id, LabelFunc: title, Expanded: open, OnPress: func(core.PressEvent) { toggle() }, Style: core.Style{Direction: core.Row, AlignSelf: core.AlignCenter, AlignItems: core.AlignCenter, Gap: 9, Padding: core.Symmetric(1, 16), CornerRadius: 25, Hover: &core.Style{Background: core.RGBA(0x57e5c9, .16)}}, Children: []core.Node{
				motion.Miniature("pane-"+string(kind), 46, 42),
				theme.Textf(title, 15, ui.Semibold, colors.Accent),
				theme.IconOf(func() *core.SVG {
					if open() {
						return lucide.ChevronUp()
					}
					return lucide.ChevronDown()
				}, 16, colors.Accent),
			}}
		}},
		controls,
	}}
}

func instrumentState(cx *core.Scope) (func() bool, func()) {
	details := toolDetails.Use(cx)
	expanded := core.NewSignal(cx, false)
	return func() bool { return details() || expanded.Get() }, func() { expanded.Update(func(old bool) bool { return !old }) }
}

func (v View) Render(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	app := v.App
	details := func() bool { return v.Details == nil || v.Details() }

	explorerSheet := v.ExplorerSheet
	if explorerSheet == nil {
		explorerSheet = v.IsCompact
	}
	// Restoring a workspace can republish the same tabs. Animate changes to visible tabs only.
	workspaceTabs := core.NewMemoFunc(cx, func() []string {
		if !v.IsCompact() && app.ShowWorkspaceTabs.Get() {
			if tabs := app.OpenWorkspaceTabs.Get(); len(tabs) > 1 {
				return tabs
			}
		}
		return nil
	}, slices.Equal)

	// Only a change in dock visibility should reflow the window, not every pane or agent switch.
	dockVisible := core.NewMemo(cx, app.DockVisible)
	motion.Reflow(cx, func() {
		if !v.IsCompact() {
			app.ExplorerOpen.Get()
			app.SplitPane.Get()
			dockVisible.Get()

			workspaceTabs.Get()
		}
		app.SplitTerminalID.Get()
		app.TaskDrawer.Get()
		app.PaneFindOpen.Get()
		app.BrowserDesignMode.Get()
		app.BrowserMobileMode.Get()
	})
	// rowWidth is the pane row's width, which the split's remembered ratio applies to.
	rowWidth := core.NewSignal(cx, core.Points(0))
	// conv is the chat's transcript, which the composer under every pane stands over while the chat shows.
	conv := chat.NewConversationState(cx)
	conversation := newAgentConversation(cx, app, app.SelectedAgentID.Get, conv)

	renderPane := func(kind state.PaneKind) core.Node {
		switch kind {
		case state.PaneTerminal:
			return terminalPane(cx, app, v.IsCompact, "")
		case state.PaneEditor:
			return editorPane(cx, app)
		case state.PaneDiff:
			return diffPane(cx, app)
		case state.PaneGit:
			return gitPane(cx, app)
		case state.PaneBrowser:
			return browserPane(cx, app)
		case state.PaneScripts:
			return scriptsPane(cx, app)
		case state.PaneDesign:
			return design.Pane(cx, app)
		case state.PaneSideChat:
			return sideChatPane(cx, app)
		case state.PaneAgentChat:
			return agentSplitPane(cx, app)
		default:
			return chatPane(cx, app, v.IsCompact, conversation)
		}
	}

	// sheetUnder is the pane a phone keeps in the main view while the active pane shows over it as a full-screen sheet; "" while no sheet shows. The active pane stays the one on screen, so Review in a sheet counts as Review shown.
	sheetUnder := core.NewSignal(cx, state.PaneKind(""))
	sheetShown := func() bool { return v.IsCompact() && sheetUnder.Get() != "" }
	radioOpen := core.NewSignal(cx, false)
	radioSheet.Provide(cx, sheetShown)
	toolDetails.Provide(cx, func() bool {
		if sheetShown() {
			return radioOpen.Get()
		}
		return details()
	})
	cx.Effect(func() {
		if !sheetShown() {
			radioOpen.Set(false)
		}
	})
	mainPane := core.NewMemo(cx, func() state.PaneKind {
		if sheetShown() {
			return sheetUnder.Get()
		}
		return app.ActivePane.Get()
	})
	openSheet := func(k state.PaneKind) {
		under := sheetUnder.GetUntracked()
		if under == "" {
			under = app.ActivePane.GetUntracked()
		}
		if under == k {
			under = state.PaneChat
		}
		cx.Batch(func() {
			app.ActivePane.Set(k)
			sheetUnder.Set(under)
		})
	}
	closeSheet := func() {
		if under := sheetUnder.GetUntracked(); under != "" {
			app.ActivePane.Set(under)
		}
	}
	// A pane shows in one place at a time: the sheet goes once its pane is the main view's again, and with the workspace it opened over or the compact layout.
	cx.Effect(func() {
		under := sheetUnder.Get()
		if under != "" && (app.ActivePane.Get() == under || !v.IsCompact()) {
			cx.Untrack(func() { sheetUnder.Set("") })
		}
	})
	cx.Effect(func() {
		app.SelectedWorkspaceID.Get()
		cx.Untrack(func() { sheetUnder.Set("") })
	})
	// A phone's main view is always the chat: any other pane made active, from a link, a diff chip or the file tree as much as from the tools menu, shows as a sheet over it, and closing the sheet returns to the chat. The side chat and the split have phone presentations of their own.
	cx.Effect(func() {
		k := app.ActivePane.Get()
		if !v.IsCompact() || sheetUnder.Get() != "" {
			return
		}
		switch k {
		case state.PaneChat, state.PaneSideChat, state.PaneAgentChat, "":
			return
		}
		cx.Untrack(func() { sheetUnder.Set(state.PaneChat) })
	})

	paneMeta := func(k state.PaneKind) (func() *core.SVG, func() string) {
		return shellkit.PaneMeta(cx, k)
	}

	return core.Show{
		When: func() bool { return app.SelectedWorkspace() != nil },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "workspace-surface",
				Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
				Children: []core.Node{
					// Desktop navigation adapts to the space beside the sidebar. Phones open panes as sheets.
					core.Show{
						When: v.IsCompact,
						Then: func(cx *core.Scope) core.Node { return mobileHeader(cx, app, paneMeta, openSheet) },
						Else: func(cx *core.Scope) core.Node {
							return core.Show{When: details, Then: func(cx *core.Scope) core.Node { return desktopHeader(cx, app) }}
						},
					},

					// One status bar for the workspace's notices, the most pressing first.
					statusBar(cx, app),

					// Multi-Workspace Tab Strip (desktop, when the setting shows it and 2+ workspaces are open)
					core.Show{
						When: func() bool { return details() && len(workspaceTabs.Get()) > 1 },
						Then: func(cx *core.Scope) core.Node {
							return core.Scroll{
								Horizontal: true,
								Style: core.Style{
									Borders:    core.Edges{Bottom: 1},
									FlexShrink: core.NoShrink,
								},
								StyleFunc: func() core.Style {
									return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Bottom: colors.Line()}}
								},
								Children: []core.Node{
									core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, Padding: core.Symmetric(4, 10)},
										Children: []core.Node{
											core.Each(workspaceTabs.Get, func(id string) string { return id },
												func(cx *core.Scope, item func() string, _ func() int) core.Node {
													wsID := item()
													active := func() bool { return app.SelectedWorkspaceID.Get() == wsID }
													title := func() string {
														for _, w := range app.Workspaces.Get() {
															if w.ID == wsID {
																return w.Title
															}
														}
														return wsID
													}
													chip := core.View{
														TestID: "ws-tab-" + wsID,
														Style: core.Style{
															Direction:    core.Row,
															AlignItems:   core.AlignCenter,
															Gap:          4,
															Padding:      core.Symmetric(2, 8),
															CornerRadius: 6,
															BorderWidth:  1,
														},
														StyleFunc: func() core.Style {
															if active() {
																return core.Style{Background: colors.Surface(), BorderColor: colors.Border()}
															}
															return core.Style{BorderColor: colors.Line()}
														},
														Children: []core.Node{
															motion.Button{
																LabelFunc: title,
																OnPress:   func(core.PressEvent) { app.SelectWorkspace(wsID) },
																Children: []core.Node{
																	core.Text{
																		ContentFunc: title,
																		MaxLines:    1,
																		Style:       core.Style{FontSize: 11.5, MaxWidth: core.Pt(160)},
																		StyleFunc: func() core.Style {
																			if active() {
																				return core.Style{Color: colors.Text()}
																			}
																			return core.Style{Color: colors.Muted()}
																		},
																	},
																},
															},
															motion.IconButton{
																Icon:      lucide.X,
																Size:      14,
																LabelFunc: func() string { return locales.ShellCloseTab(cx) },
																OnPress:   func() { app.CloseWorkspaceTab(wsID) },
															},
														},
													}
													return tabContextMenu(cx, chip, "ws-tab-menu-"+wsID,
														func() { app.CloseWorkspaceTab(wsID) },
														func(side string) { app.Shell.CloseWorkspaceTabs(app.Shell.WorkspaceTabsBeside(wsID, side)) },
														motion.MenuItem{
															TextFunc: func() string { return locales.ShellOpenInNewWindow(cx) },
															Icon:     lucide.AppWindow,
															Disabled: func() bool { return app.Shell.OpenWindowWithWS == nil },
															OnSelect: func() {
																if fn := app.Shell.OpenWindowWithWS; fn != nil {
																	fn(wsID)
																}
															},
														},
														motion.MenuItem{
															TextFunc: func() string { return locales.ShellRename(cx) },
															Icon:     lucide.Pencil,
															OnSelect: func() { app.RenameWorkspaceID.Set(wsID) },
														})
												}),
										},
									},
								},
							}
						},
					},

					// The workspace row stays mounted while the bottom tool window opens and closes.
					core.View{Style: core.Style{Direction: core.Row, FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)}, Children: []core.Node{
						workspacePanels(cx, app, core.View{
							Style: core.Style{Direction: core.Row, FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
							Children: []core.Node{
								ui.ResizablePanelGroup{
									Axis:        base.Horizontal,
									HandleLabel: locales.WorkspaceResizePanes(cx),
									Style:       core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
									OnLayout:    func(b core.Bounds) { rowWidth.Set(b.Size.Width) },
									Panels: []base.ResizablePanel{
										{
											MinSize: 220,
											Style:   core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
											Children: []core.Node{
												core.Show{When: details, Then: func(cx *core.Scope) core.Node { return documentTabs(cx, app, v.IsCompact, conversation) }},
												splitDropTarget(cx, app, mainPane.Get, paneSwitch(mainPane.Get, renderPane)),
												// The attention slot, the tray and the composer stay under whichever pane shows; a phone's pane sheet takes the slot along, and a phone shows Ship over the composer while there is something to deliver, unless the PR pane carries it.
												ComposerDock(cx, app, conv, func() bool { return mainPane.Get() == state.PaneChat || details() || v.Message == nil || v.Message() },
													func() bool { return !sheetShown() },
													func() bool {
														return v.IsCompact() && !sheetShown() && mainPane.Get() != state.PaneGit && app.Ship.ShownOnPhone()
													}),
											},
										},
										{
											TestID:  "split-pane-host",
											MinSize: 220,
											// The workspace remembers the split's share of the row, so it keeps its proportion as the window resizes.
											Size: func() core.Points {
												return core.Points(app.SplitRatio.Get()) * rowWidth.Get()
											},
											OnResize: func(size core.Points) {
												if w := rowWidth.GetUntracked(); w > 0 {
													app.SplitRatio.Set(float64(size / w))
												}
											},
											Visible: func() bool { return !v.IsCompact() && app.SplitPane.Get() != "" },
											Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0), Animated: motion.Swap(cx, func() {
												app.SplitPane.Get()
												app.SplitAgentID.Get()
												app.SideChatID.Get()
											})},
											Children: []core.Node{
												paneSwitch(app.SplitPane.Get, renderPane),
											},
										},
										{
											TestID:  "desktop-explorer-panel",
											Size:    func() core.Points { return 256 },
											MinSize: 180,
											MaxSize: 440,
											Visible: func() bool { return !explorerSheet() && app.ExplorerOpen.Get() },
											Style:   core.Style{MinHeight: core.Pt(0)},
											Children: []core.Node{
												explorer.View{App: app, FullWidth: true, WithStripe: true},
											},
										},
									},
								},
							},
						}),
						core.Show{When: func() bool { return !v.IsCompact() && (details() || app.ExplorerOpen.Get()) }, Then: func(cx *core.Scope) core.Node { return explorer.ToolStripe(cx, app) }},
					}},

					// Keep each sheet mounted while it animates out. NSGo mounts the content only while the sheet is visible.
					core.Show{
						When: v.IsCompact,
						Then: func(cx *core.Scope) core.Node {
							return core.Group{
								sideChatSheet(cx, app),
								paneSheet(cx, app, sheetShown, radioOpen, renderPane, paneMeta, closeSheet),
							}
						},
					},
					core.Show{When: explorerSheet, Then: func(cx *core.Scope) core.Node {
						return motion.Sheet{
							TestID:       "compact-explorer-sheet",
							Open:         app.ExplorerOpen.Get,
							CloseOnSwipe: true,
							Label:        locales.ExplorerToggle(cx),
							OnClose:      func() { app.ExplorerOpen.Set(false) },
							Style:        core.Style{Height: core.Pct(72), Padding: core.All(core.Zero)},
							Children: []core.Node{
								explorer.View{App: app, FullWidth: true, OnNavigate: func() { app.ExplorerOpen.Set(false) }},
							},
						}
					},
					},
				},
			}
		},
		Else: func(cx *core.Scope) core.Node {
			return welcomeHero(cx, app, v.IsCompact)
		},
	}
}

// paneTab uses an underline for the fixed text tabs and a selection fill for closable tool tabs.
func paneSwitch(active func() state.PaneKind, build func(state.PaneKind) core.Node) core.Node {
	kinds := []state.PaneKind{
		state.PaneChat,
		state.PaneTerminal,
		state.PaneEditor,
		state.PaneDiff,
		state.PaneGit,
		state.PaneBrowser,
		state.PaneScripts,
		state.PaneDesign,
		state.PaneSideChat,
		state.PaneAgentChat,
	}
	nodes := make([]core.Node, 0, len(kinds))
	for _, k := range kinds {
		kind := k
		nodes = append(nodes, core.Show{
			When: func() bool { return active() == kind },
			Then: func(*core.Scope) core.Node { return build(kind) },
		})
	}
	return core.Group(nodes)
}

func welcomeHero(cx *core.Scope, app *state.AppState, isCompact func() bool) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		TestID: "welcome-screen",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			core.Show{
				When: isCompact,
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Padding: core.All(12), Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
						Children: []core.Node{
							motion.IconButton{
								TestID:    "btn-toggle-sidebar",
								Icon:      lucide.Menu,
								Size:      30,
								LabelFunc: func() string { return locales.SidebarToggle(cx) },
								Tooltip:   shortcuts.Tooltip(cx, app, "sidebar.toggle.left"),
								OnPress:   func() { app.SidebarOpen.Set(true) },
							},
							motion.Action{
								TestID:   "welcome-pair-host",
								TextFunc: func() string { return locales.HostPair(cx) },
								Icon:     lucide.QrCode,
								Variant:  ui.ButtonOutline,
								Size:     ui.SizeSmall,
								OnPress:  func() { app.PairDialogOpen.Set(true) },
							},
						},
					}
				},
			},
			core.View{
				Style: core.Style{
					FlexGrow:       1,
					AlignItems:     core.AlignCenter,
					JustifyContent: core.JustifyCenter,
					Padding:        core.All(32),
					Gap:            14,
				},
				Children: []core.Node{
					theme.KajiMark{Size: 52, TestID: "welcome-brand-mark"},
					theme.Textf(func() string { return locales.WelcomeTitle(cx) }, 22, ui.Medium, colors.Text),
					core.View{
						Style: core.Style{MaxWidth: core.Pt(460)},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string { return locales.WelcomeSubtitle(cx) },
								Style:       core.Style{FontSize: 14, TextAlign: core.TextAlignCenter},
								StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
							},
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, Wrap: core.Wrap, JustifyContent: core.JustifyCenter, Gap: 10, Margin: core.Edges{Top: 8}},
						Children: []core.Node{
							motion.Action{
								TestID:   "welcome-open-project",
								TextFunc: func() string { return locales.WelcomeGetStarted(cx) },
								Icon:     lucide.FolderOpen,
								Variant:  ui.ButtonPrimary,
								OnPress:  func() { app.NewWorkspaceOpen.Set(true) },
							},
							motion.Action{
								TestID:   "welcome-start-demo",
								TextFunc: func() string { return locales.WelcomeStartDemo(cx) },
								Icon:     lucide.Sparkles,
								Variant:  ui.ButtonSecondary,
								OnPress:  func() { app.CreateDemoWorkspace() },
							},
						},
					},
				},
			},
		},
	}
}

// tabContextMenu wraps a tab in Paseo's tab menu: close, close others, close to the left and to the right (workspace-tabs/close/internal/bulk.ts), plus any extra items.
func tabContextMenu(cx *core.Scope, trigger core.Node, testID string, closeTab func(), closeSide func(side string), extra ...core.Node) core.Node {
	items := []core.Node{
		motion.MenuItem{TestID: testID + "-close", TextFunc: func() string { return locales.ShellCloseTab(cx) }, Icon: lucide.X, OnSelect: closeTab},
		motion.MenuItem{TestID: testID + "-close-others", TextFunc: func() string { return locales.ShellCloseOthers(cx) }, OnSelect: func() { closeSide("others") }},
		motion.MenuItem{TestID: testID + "-close-left", TextFunc: func() string { return locales.ShellCloseLeft(cx) }, Icon: lucide.ArrowLeftToLine, OnSelect: func() { closeSide("left") }},
		motion.MenuItem{TestID: testID + "-close-right", TextFunc: func() string { return locales.ShellCloseRight(cx) }, Icon: lucide.ArrowRightToLine, OnSelect: func() { closeSide("right") }},
	}
	return ui.ContextMenu{Trigger: trigger, Children: append(items, extra...)}
}
