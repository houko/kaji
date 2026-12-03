package workspace

import (
	"fmt"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/internal/ui/explorer"
	"github.com/yldm/kaji/internal/ui/shellkit"
	"github.com/yldm/kaji/internal/ui/theme"
	"github.com/yldm/kaji/locales"
	"github.com/yldm/kaji/pkg/protocol"
)

// View renders the main Workspace surface with responsive desktop/mobile header chrome,
// multi-pane tab strip, optional side-by-side split pane, and toggleable Explorer (right sidebar on desktop, bottom sheet on mobile).
type View struct {
	App       *state.AppState
	IsCompact func() bool
}

func (v View) Render(cx *core.Scope) core.Node {
	colors := ui.ColorsOf(cx)
	app := v.App
	paneMenuOpen := core.NewSignal(cx, false)
	editorMenuOpen := core.NewSignal(cx, false)
	branchMenuOpen := core.NewSignal(cx, false)
	boardMenuOpen := core.NewSignal(cx, false)
	// rowWidth is the pane row's width, which the split's remembered ratio applies to.
	rowWidth := core.NewSignal(cx, core.Points(0))

	renderPane := func(kind state.PaneKind) core.Node {
		switch kind {
		case state.PaneTerminal:
			return terminalPane(cx, app, v.IsCompact)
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
		case state.PaneSideChat:
			return sideChatPane(cx, app)
		case state.PaneAgentChat:
			return agentSplitPane(cx, app)
		default:
			return chatPane(cx, app, v.IsCompact)
		}
	}

	paneMeta := func(k state.PaneKind) (func() *core.SVG, func() string) {
		switch k {
		case state.PaneTerminal:
			return lucide.Terminal, func() string { return locales.PaneTerminal(cx) }
		case state.PaneEditor:
			return lucide.FileCode, func() string { return locales.PaneEditor(cx) }
		case state.PaneDiff:
			return lucide.GitCompare, func() string { return locales.PaneDiff(cx) }
		case state.PaneGit:
			return lucide.GitBranch, func() string { return locales.PaneGit(cx) }
		case state.PaneBrowser:
			return lucide.Globe, func() string { return locales.PaneBrowser(cx) }
		case state.PaneScripts:
			return lucide.Play, func() string { return locales.PaneScripts(cx) }
		case state.PaneSideChat:
			return lucide.MessagesSquare, func() string { return locales.SideChatTitle(cx) }
		case state.PaneAgentChat:
			return lucide.Columns2, func() string { return locales.AgentSplitOpen(cx) }
		default:
			return lucide.MessageSquare, func() string { return locales.PaneChat(cx) }
		}
	}

	return core.Show{
		When: func() bool { return app.SelectedWorkspace() != nil },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "workspace-surface",
				Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
				Children: []core.Node{
					// Top Workspace Header: Desktop vs Mobile Compact Chrome
					core.Show{
						When: v.IsCompact,
						Then: func(cx *core.Scope) core.Node {
							allPanes := []state.PaneKind{
								state.PaneChat, state.PaneTerminal, state.PaneEditor,
								state.PaneDiff, state.PaneGit, state.PaneBrowser, state.PaneScripts,
							}
							menuItems := make([]core.Node, 0, len(allPanes))
							for _, k := range allPanes {
								kind := k
								icon, label := paneMeta(kind)
								menuItems = append(menuItems, ui.MenuItem{
									TestID:   "mobile-tab-" + string(kind),
									TextFunc: label,
									Icon:     icon,
									OnSelect: func() {
										paneMenuOpen.Set(false)
										app.ActivePane.Set(kind)
									},
								})
							}
							return core.View{
								TestID: "mobile-workspace-header",
								Style: core.Style{
									Direction:      core.Row,
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifySpaceBetween,
									Padding:        core.Symmetric(8, 10),
									Borders:        core.Edges{Bottom: 1},
									Gap:            8,
									FlexShrink:     core.NoShrink,
								},
								StyleFunc: func() core.Style {
									return core.Style{Background: colors.Surface(), BorderColors: core.EdgeColors{Bottom: colors.Line()}}
								},
								Children: []core.Node{
									core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
										Children: []core.Node{
											ui.IconButton{
												TestID:    "btn-toggle-sidebar",
												Icon:      lucide.Menu,
												Size:      30,
												LabelFunc: func() string { return locales.SidebarToggle(cx) },
												OnPress:   func() { app.SidebarOpen.Update(func(open bool) bool { return !open }) },
											},
											shellkit.TintBar(cx, "ws-header-tint", headerTint(app)),
											core.View{
												Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
												Children: []core.Node{
													core.Text{
														ContentFunc: func() string {
															if ws := app.SelectedWorkspace(); ws != nil {
																return ws.Title
															}
															return ""
														},
														MaxLines:  1,
														Style:     core.Style{FontSize: 14, FontWeight: core.FontWeightSemibold},
														StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} },
													},
													core.Show{
														When: func() bool {
															st := app.CheckoutStatus.Get()
															return st != nil && st.Branch != ""
														},
														Then: func(cx *core.Scope) core.Node {
															return core.Text{
																ContentFunc: func() string {
																	if st := app.CheckoutStatus.Get(); st != nil {
																		if st.Additions > 0 || st.Deletions > 0 {
																			return fmt.Sprintf("%s  +%d -%d", st.Branch, st.Additions, st.Deletions)
																		}
																		return st.Branch
																	}
																	return ""
																},
																MaxLines:  1,
																Style:     core.Style{FontSize: 11},
																StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
															}
														},
													},
												},
											},
										},
									},
									core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, FlexShrink: core.NoShrink},
										Children: []core.Node{
											ui.Menu{
												TestID:       "mobile-pane-switcher",
												Open:         paneMenuOpen.Get,
												OnOpenChange: func(open bool, _ base.Reason) { paneMenuOpen.Set(open) },
												Presentation: base.PresentSheet,
												Trigger: ui.Button{
													TestID:  "btn-mobile-pane-switcher",
													Variant: ui.ButtonSecondary,
													Size:    ui.SizeSmall,
													Icon: func() *core.SVG {
														ic, _ := paneMeta(app.ActivePane.Get())
														return ic()
													},
													TextFunc: func() string {
														_, lbl := paneMeta(app.ActivePane.Get())
														return lbl()
													},
												},
												Children: menuItems,
											},
											ui.IconButton{
												TestID:    "btn-toggle-explorer",
												Icon:      lucide.PanelRight,
												Size:      30,
												Selected:  app.ExplorerOpen.Get,
												LabelFunc: func() string { return locales.ExplorerToggle(cx) },
												OnPress:   func() { app.ExplorerOpen.Update(func(open bool) bool { return !open }) },
											},
										},
									},
								},
							}
						},
						Else: func(cx *core.Scope) core.Node {
							return core.View{
								Desktop: core.DesktopViewProps{WindowDrag: core.WindowDragOn},
								Style: core.Style{
									Direction:      core.Row,
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifySpaceBetween,
									Padding:        core.Symmetric(6, 12),
									Borders:        core.Edges{Bottom: 1},
									Gap:            8,
									FlexShrink:     core.NoShrink,
								},
								StyleFunc: func() core.Style {
									return core.Style{Background: colors.Surface(), BorderColors: core.EdgeColors{Bottom: colors.Line()}}
								},
								Children: []core.Node{
									// Left: Sidebar toggle + Workspace Title + Branch pill. It takes the free width, so the pane tabs keep their place beside the right-hand buttons while the branch pill's diff stats and the board status change length.
									core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
										Children: []core.Node{
											ui.IconButton{
												TestID:    "btn-toggle-sidebar",
												Icon:      lucide.PanelLeft,
												Size:      28,
												LabelFunc: func() string { return locales.SidebarToggle(cx) },
												OnPress:   func() { app.SidebarOpen.Update(func(open bool) bool { return !open }) },
											},
											shellkit.TintBar(cx, "ws-header-tint", headerTint(app)),
											core.Text{
												ContentFunc: func() string {
													if ws := app.SelectedWorkspace(); ws != nil {
														return ws.Title
													}
													return ""
												},
												MaxLines:  1,
												Style:     core.Style{FontSize: 14, FontWeight: core.FontWeightMedium, FlexShrink: core.Shrink(1)},
												StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} },
											},
											core.Show{
												When: func() bool {
													st := app.CheckoutStatus.Get()
													return st != nil && st.Branch != ""
												},
												Then: func(cx *core.Scope) core.Node {
													return ui.Menu{
														Open:         branchMenuOpen.Get,
														OnOpenChange: func(open bool, _ base.Reason) { branchMenuOpen.Set(open) },
														Trigger: ui.Button{
															TestID: "btn-branch-switcher",
															Icon:   lucide.GitBranch,
															TextFunc: func() string {
																if st := app.CheckoutStatus.Get(); st != nil {
																	if st.Additions > 0 || st.Deletions > 0 {
																		return fmt.Sprintf("%s  +%d -%d", st.Branch, st.Additions, st.Deletions)
																	}
																	return st.Branch
																}
																return ""
															},
															Variant: ui.ButtonOutline,
															Size:    ui.SizeSmall,
														},
														Children: []core.Node{
															core.Each(app.GitBranches.Get, func(b string) string { return b },
																func(cx *core.Scope, item func() string, _ func() int) core.Node {
																	br := item()
																	return ui.MenuItem{
																		Text: br,
																		Icon: lucide.GitBranch,
																		OnSelect: func() {
																			branchMenuOpen.Set(false)
																			app.SwitchWorkspaceBranch(br, false)
																		},
																	}
																}),
															ui.MenuSeparator{},
															ui.MenuItem{
																TextFunc: func() string { return locales.GitNewBranch(cx) },
																Icon:     lucide.Plus,
																OnSelect: func() {
																	branchMenuOpen.Set(false)
																	app.ActivePane.Set(state.PaneGit)
																},
															},
														},
													}
												},
											},
											// Orca-style clickable Kanban Board Status pill
											ui.Menu{
												Open:         boardMenuOpen.Get,
												OnOpenChange: func(open bool, _ base.Reason) { boardMenuOpen.Set(open) },
												Trigger: ui.Button{
													TestID: "btn-ws-board-status",
													TextFunc: func() string {
														ws := app.SelectedWorkspace()
														if ws == nil {
															return ""
														}
														switch app.EffectiveBoardStatus(*ws) {
														case protocol.BoardInProgress:
															return locales.BoardInProgress(cx)
														case protocol.BoardInReview:
															return locales.BoardInReview(cx)
														case protocol.BoardDone:
															return locales.BoardDone(cx)
														default:
															return locales.BoardTodo(cx)
														}
													},
													Variant: ui.ButtonGhost,
													Size:    ui.SizeSmall,
												},
												Children: []core.Node{
													ui.MenuItem{
														TextFunc: func() string { return locales.BoardTodo(cx) },
														Icon:     lucide.Circle,
														OnSelect: func() {
															boardMenuOpen.Set(false)
															if ws := app.SelectedWorkspace(); ws != nil {
																app.SetWorkspaceBoardStatus(ws.ID, protocol.BoardTodo)
															}
														},
													},
													ui.MenuItem{
														TextFunc: func() string { return locales.BoardInProgress(cx) },
														Icon:     lucide.Play,
														OnSelect: func() {
															boardMenuOpen.Set(false)
															if ws := app.SelectedWorkspace(); ws != nil {
																app.SetWorkspaceBoardStatus(ws.ID, protocol.BoardInProgress)
															}
														},
													},
													ui.MenuItem{
														TextFunc: func() string { return locales.BoardInReview(cx) },
														Icon:     lucide.GitPullRequest,
														OnSelect: func() {
															boardMenuOpen.Set(false)
															if ws := app.SelectedWorkspace(); ws != nil {
																app.SetWorkspaceBoardStatus(ws.ID, protocol.BoardInReview)
															}
														},
													},
													ui.MenuItem{
														TextFunc: func() string { return locales.BoardDone(cx) },
														Icon:     lucide.Check,
														OnSelect: func() {
															boardMenuOpen.Set(false)
															if ws := app.SelectedWorkspace(); ws != nil {
																app.SetWorkspaceBoardStatus(ws.ID, protocol.BoardDone)
															}
														},
													},
												},
											},
											headerLabels(cx, app),
										},
									},

									// Center: Workspace Pane Tabs
									core.Scroll{
										Horizontal: true,
										NoShrink:   true,
										Children: []core.Node{
											core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2},
												Children: []core.Node{
													paneTab(cx, app, state.PaneChat, lucide.MessageSquare, func() string { return locales.PaneChat(cx) }),
													paneTab(cx, app, state.PaneTerminal, lucide.Terminal, func() string { return locales.PaneTerminal(cx) }),
													paneTab(cx, app, state.PaneEditor, lucide.FileCode, func() string { return locales.PaneEditor(cx) }),
													paneTab(cx, app, state.PaneDiff, lucide.GitCompare, func() string { return locales.PaneDiff(cx) }),
													paneTab(cx, app, state.PaneGit, lucide.GitBranch, func() string { return locales.PaneGit(cx) }),
													paneTab(cx, app, state.PaneBrowser, lucide.Globe, func() string { return locales.PaneBrowser(cx) }),
													paneTab(cx, app, state.PaneScripts, lucide.Play, func() string { return locales.PaneScripts(cx) }),
												},
											},
										},
									},

									// Right: Open-in-Editor + Split toggle + Explorer toggle
									core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, FlexShrink: core.NoShrink},
										Children: []core.Node{
											core.Show{
												When: func() bool { return len(app.ExternalEditors) > 0 },
												Then: func(cx *core.Scope) core.Node {
													edItems := make([]core.Node, 0, len(app.ExternalEditors))
													for _, ed := range app.ExternalEditors {
														editor := ed
														// Workspaces of a remote host live on that machine: only editors that open SSH folders can reach them (Orca remote-ssh-editor-launch.ts).
														unavailable := func() bool {
															_, isSSH, remote := app.ActiveHostLocation()
															return remote && !(isSSH && editor.SupportsRemoteSSH())
														}
														item := ui.MenuItem{
															Text:     "Open in " + editor.Label,
															Icon:     lucide.ExternalLink,
															TestID:   "open-external-editor-" + editor.ID,
															Disabled: unavailable,
															OnSelect: func() {
																editorMenuOpen.Set(false)
																ws := app.SelectedWorkspace()
																if ws == nil {
																	return
																}
																var err error
																if t, isSSH, remote := app.ActiveHostLocation(); isSSH {
																	err = state.OpenRemoteInExternalEditor(editor, t, ws.Cwd)
																} else if !remote {
																	err = state.OpenInExternalEditor(editor, ws.Cwd)
																}
																if err != nil {
																	app.NotifyError(err.Error())
																}
															},
														}
														edItems = append(edItems, core.Show{
															When: unavailable,
															Then: func(cx *core.Scope) core.Node {
																return ui.Tooltip{
																	TextFunc: func() string {
																		if _, isSSH, _ := app.ActiveHostLocation(); isSSH {
																			return locales.EditorRemoteUnsupported(cx)
																		}
																		return locales.EditorRemoteNoSSH(cx)
																	},
																	Trigger: item,
																}
															},
															Else: func(cx *core.Scope) core.Node { return item },
														})
													}
													return ui.Menu{
														Open:         editorMenuOpen.Get,
														OnOpenChange: func(open bool, _ base.Reason) { editorMenuOpen.Set(open) },
														Trigger: ui.Button{
															TestID:  "btn-open-external-editor",
															Icon:    lucide.ExternalLink,
															Variant: ui.ButtonGhost,
															Size:    ui.SizeSmall,
															Label:   "Open in external editor",
														},
														Children: edItems,
													}
												},
											},
											ui.IconButton{
												TestID:    "btn-split-pane",
												Icon:      lucide.Columns2,
												Size:      28,
												Selected:  func() bool { return app.SplitPane.Get() != "" },
												LabelFunc: func() string { return locales.PaneSplitRight(cx) },
												OnPress: func() {
													if app.SplitPane.GetUntracked() == state.PaneSideChat {
														app.CloseSideChat()
														return
													}
													if app.SplitPane.GetUntracked() == state.PaneAgentChat {
														app.CloseAgentSplit()
														return
													}
													if app.SplitPane.GetUntracked() != "" {
														app.SplitPane.Set("")
														return
													}
													if app.ActivePane.GetUntracked() == state.PaneChat {
														app.DiffUnified.Set(true)
														app.SplitPane.Set(state.PaneDiff)
													} else {
														app.SplitPane.Set(state.PaneChat)
													}
												},
											},
											ui.IconButton{
												TestID:    "btn-toggle-explorer",
												Icon:      lucide.PanelRight,
												Size:      28,
												Selected:  app.ExplorerOpen.Get,
												LabelFunc: func() string { return locales.ExplorerToggle(cx) },
												OnPress:   func() { app.ExplorerOpen.Update(func(open bool) bool { return !open }) },
											},
										},
									},
								},
							}
						},
					},

					// Archived Workspace Banner with one-click restore
					core.Show{
						When: func() bool {
							ws := app.SelectedWorkspace()
							return ws != nil && ws.Archived && !recoveryNeedsBanner(app.SelectedWorkspaceRecovery())
						},
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								TestID: "archived-workspace-banner",
								Style: core.Style{
									Direction:      core.Row,
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifySpaceBetween,
									Padding:        core.Symmetric(6, 14),
									Borders:        core.Edges{Bottom: 1},
									Gap:            10,
									FlexShrink:     core.NoShrink,
								},
								StyleFunc: func() core.Style {
									return core.Style{
										Background:   colors.Inset(),
										BorderColors: core.EdgeColors{Bottom: colors.Line()},
									}
								},
								Children: []core.Node{
									core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
										Children: []core.Node{
											ui.Icon(lucide.Archive, 14, func() core.Color { return core.RGB(0xd97706) }),
											ui.Text(locales.ArchivedWorkspaceBanner(cx), 12, ui.Medium, colors.Text),
										},
									},
									ui.Button{
										TestID:   "btn-unarchive-workspace",
										TextFunc: func() string { return locales.ActionUnarchive(cx) },
										Icon:     lucide.RotateCcw,
										Variant:  ui.ButtonSecondary,
										Size:     ui.SizeSmall,
										OnPress: func() {
											if ws := app.SelectedWorkspace(); ws != nil {
												app.UnarchiveWorkspace(ws.ID)
											}
										},
									},
								},
							}
						},
					},

					// Worktree recovery (removed or deleted worktree) and setup status banners
					recoveryBanner(cx, app),
					setupBanner(cx, app),
					mirrorBar(cx, app),

					// Untrusted checkout banner: a fork's PR keeps setup hooks and scripts blocked until allowed.
					core.Show{
						When: func() bool {
							ws := app.SelectedWorkspace()
							return ws != nil && ws.UntrustedSource != nil
						},
						Then: func(cx *core.Scope) core.Node {
							return untrustedWorkspaceBanner(cx, app)
						},
					},

					// Multi-Workspace Tab Strip (desktop, shown when 2+ workspaces are open)
					core.Show{
						When: func() bool { return !v.IsCompact() && len(app.OpenWorkspaceTabs.Get()) > 1 },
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
											core.Each(app.OpenWorkspaceTabs.Get, func(id string) string { return id },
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
															base.Button{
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
															ui.IconButton{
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
														ui.MenuItem{
															TextFunc: func() string { return locales.ShellOpenInNewWindow(cx) },
															Icon:     lucide.AppWindow,
															Disabled: func() bool { return app.Shell.OpenWindowWithWS == nil },
															OnSelect: func() {
																if fn := app.Shell.OpenWindowWithWS; fn != nil {
																	fn(wsID)
																}
															},
														},
														ui.MenuItem{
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

					// Workspace Body: Resizable Primary Pane + optional Split Pane + optional Right Explorer
					core.View{
						Style: core.Style{Direction: core.Row, FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
						Children: []core.Node{
							ui.ResizablePanelGroup{
								Axis:        base.Horizontal,
								HandleLabel: "Resize workspace panes",
								Style:       core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
								OnLayout:    func(b core.Bounds) { rowWidth.Set(b.Size.Width) },
								Panels: []base.ResizablePanel{
									{
										MinSize: 220,
										Style:   core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
										Children: []core.Node{
											splitDropTarget(cx, app, paneSwitch(app.ActivePane.Get, renderPane)),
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
										Style:   core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
										Children: []core.Node{
											paneSwitch(app.SplitPane.Get, renderPane),
										},
									},
									{
										TestID:  "desktop-explorer-panel",
										Size:    func() core.Points { return 256 },
										MinSize: 180,
										MaxSize: 440,
										Visible: func() bool { return !v.IsCompact() && app.ExplorerOpen.Get() },
										Style:   core.Style{MinHeight: core.Pt(0)},
										Children: []core.Node{
											explorer.View{App: app, FullWidth: true},
										},
									},
								},
							},
						},
					},

					sideChatSheet(cx, app, v.IsCompact),

					// Compact/Mobile Explorer Bottom Sheet (so tapping Explorer on mobile works smoothly!)
					core.Show{
						When: func() bool { return v.IsCompact() && app.ExplorerOpen.Get() },
						Then: func(cx *core.Scope) core.Node {
							return ui.Sheet{
								TestID:       "compact-explorer-sheet",
								Open:         func() bool { return v.IsCompact() && app.ExplorerOpen.Get() },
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

func paneTab(cx *core.Scope, app *state.AppState, kind state.PaneKind, icon func() *core.SVG, label func() string) core.Node {
	colors := ui.ColorsOf(cx)
	active := func() bool { return app.ActivePane.Get() == kind }
	return base.Button{
		TestID:    "tab-" + string(kind),
		LabelFunc: label,
		OnPress: func(core.PressEvent) {
			app.ActivePane.Set(kind)
		},
		Style: core.Style{
			Direction:    core.Row,
			AlignItems:   core.AlignCenter,
			Gap:          5,
			Padding:      core.Symmetric(5, 9),
			CornerRadius: 6,
		},
		StyleFunc: func() core.Style {
			if active() {
				return core.Style{Background: colors.Now().Selection, Color: colors.Text()}
			}
			return core.Style{Color: colors.Muted()}
		},
		Children: []core.Node{
			ui.Icon(icon, 13.5, ui.Inherited),
			core.Text{ContentFunc: label, MaxLines: 1, Style: core.Style{FontSize: 12.5}},
		},
	}
}

func paneSwitch(active func() state.PaneKind, build func(state.PaneKind) core.Node) core.Node {
	kinds := []state.PaneKind{
		state.PaneChat,
		state.PaneTerminal,
		state.PaneEditor,
		state.PaneDiff,
		state.PaneGit,
		state.PaneBrowser,
		state.PaneScripts,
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
							ui.IconButton{
								TestID:    "btn-toggle-sidebar",
								Icon:      lucide.Menu,
								Size:      30,
								LabelFunc: func() string { return locales.SidebarToggle(cx) },
								OnPress:   func() { app.SidebarOpen.Set(true) },
							},
							ui.Button{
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
					ui.Textf(func() string { return locales.WelcomeTitle(cx) }, 22, ui.Medium, colors.Text),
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
							ui.Button{
								TestID:   "welcome-open-project",
								TextFunc: func() string { return locales.WelcomeGetStarted(cx) },
								Icon:     lucide.FolderOpen,
								Variant:  ui.ButtonPrimary,
								OnPress:  func() { app.NewWorkspaceOpen.Set(true) },
							},
							ui.Button{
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
		ui.MenuItem{TestID: testID + "-close", TextFunc: func() string { return locales.ShellCloseTab(cx) }, Icon: lucide.X, OnSelect: closeTab},
		ui.MenuItem{TestID: testID + "-close-others", TextFunc: func() string { return locales.ShellCloseOthers(cx) }, OnSelect: func() { closeSide("others") }},
		ui.MenuItem{TestID: testID + "-close-left", TextFunc: func() string { return locales.ShellCloseLeft(cx) }, Icon: lucide.ArrowLeftToLine, OnSelect: func() { closeSide("left") }},
		ui.MenuItem{TestID: testID + "-close-right", TextFunc: func() string { return locales.ShellCloseRight(cx) }, Icon: lucide.ArrowRightToLine, OnSelect: func() { closeSide("right") }},
	}
	return ui.ContextMenu{Trigger: trigger, Children: append(items, extra...)}
}
