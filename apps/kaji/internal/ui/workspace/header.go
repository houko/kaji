package workspace

import (
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/apps/kaji/internal/state"
	"github.com/yldm/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm/kaji/apps/kaji/internal/ui/shellkit"
	"github.com/yldm/kaji/apps/kaji/internal/ui/shortcuts"
	"github.com/yldm/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm/kaji/apps/kaji/locales"
	"github.com/yldm/kaji/packages/protocol"
)

// Temporary tools get a closable tab. The four primary panes are always in the switcher.
var toolPanes = []state.PaneKind{state.PaneTerminal, state.PaneEditor, state.PaneBrowser, state.PaneScripts}

func desktopHeader(cx *core.Scope, app *state.AppState, paneMeta func(state.PaneKind) (func() *core.SVG, func() string)) core.Node {
	colors := ui.ColorsOf(cx)
	// Measure the workspace itself: the sidebar and the open tool tabs can leave far less room than the window width suggests.
	width := core.NewSignal(cx, core.Points(0))
	// Keep navigation on one line at laptop widths. Below that, put the workspace and Git controls above it.
	stacked := core.NewMemo(cx, func() bool { return width.Get() > 0 && width.Get() < 700 })
	shortPath := func() bool { return width.Get() < 1140 }
	inlineTools := core.NewMemo(cx, func() bool {
		return width.Get() >= 960+core.Points(116*len(app.OpenToolPanes.Get()))
	})
	divider := func() core.Node {
		return core.View{
			Style:     core.Style{Width: core.Pt(1), Height: core.Pt(16), Margin: core.Symmetric(0, 5), FlexShrink: core.NoShrink},
			StyleFunc: func() core.Style { return core.Style{Background: colors.Line()} },
		}
	}
	tools := func(inline bool) core.Node {
		return core.Show{
			When: func() bool { return len(app.OpenToolPanes.Get()) > 0 && inlineTools.Get() == inline },
			Then: func(cx *core.Scope) core.Node { return toolTabs(cx, app, paneMeta) },
		}
	}
	return core.Group{
		core.View{
			TestID:   "ws-header",
			Desktop:  core.DesktopViewProps{WindowDrag: core.WindowDragOn},
			OnLayout: func(b core.Bounds) { width.Set(b.Size.Width) },
			Style:    core.Style{Padding: core.Symmetric(0, 10), Borders: core.Edges{Bottom: 1}, FlexShrink: core.NoShrink},
			StyleFunc: func() core.Style {
				s := core.Style{Background: colors.Surface(), BorderColors: core.EdgeColors{Bottom: colors.Line()}}
				if !stacked.Get() {
					s.Direction = core.Row
					s.AlignItems = core.AlignCenter
				}
				return s
			},
			Children: []core.Node{
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, MinHeight: core.Pt(40), FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
					StyleFunc: func() core.Style {
						if stacked.Get() {
							return core.Style{}
						}
						return core.Style{FlexGrow: 1}
					},
					Children: []core.Node{
						motion.IconButton{
							TestID:    "btn-toggle-sidebar",
							Icon:      lucide.PanelLeft,
							Size:      28,
							LabelFunc: func() string { return locales.SidebarToggle(cx) },
							Tooltip:   shortcuts.Tooltip(cx, app, "sidebar.toggle.left"),
							OnPress:   func() { app.SidebarOpen.Update(func(open bool) bool { return !open }) },
						},
						shellkit.HistoryButtons(cx, app),
						shellkit.TintBar(cx, "ws-header-tint", headerTint(app)),
						core.View{
							Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, MinWidth: core.Pt(52), FlexShrink: core.Shrink(1), MaxWidth: core.Pt(280)},
							Children: []core.Node{headerBreadcrumbs(app, shortPath), headerStatusGlyph(cx, app)},
						},
						headerAutomations(cx, app),
						divider(),
						branchMenu(cx, app),
						shipControls(cx, app, shipToolbar),
					},
				},
				core.View{
					Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2, MinWidth: core.Pt(0), FlexShrink: core.NoShrink},
					Children: []core.Node{
						paneSegments(cx, app, paneMeta),
						tools(true),
						core.Show{When: stacked.Get, Then: func(cx *core.Scope) core.Node { return core.View{Style: core.Style{FlexGrow: 1}} }},
						divider(),
						headerMoreMenu(cx, app, paneMeta),
						splitMenu(cx, app),
						motion.IconButton{
							TestID:    "btn-toggle-explorer",
							Icon:      lucide.PanelRight,
							Size:      28,
							Selected:  app.ExplorerOpen.Get,
							LabelFunc: func() string { return locales.ExplorerToggle(cx) },
							Tooltip:   shortcuts.Tooltip(cx, app, "sidebar.toggle.right"),
							OnPress:   func() { app.ExplorerOpen.Update(func(open bool) bool { return !open }) },
						},
					},
				},
			},
		},
		tools(false),
	}
}

// headerBreadcrumbs is where the workspace is: its host, its project when it has one, and its title. The host opens the hosts settings and the project the Projects screen on it.
func headerBreadcrumbs(app *state.AppState, short func() bool) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		ws := app.SelectedWorkspace()
		if ws == nil {
			return core.Group{}
		}
		project := ""
		for _, p := range app.Projects.Get() {
			if p.ID == ws.ProjectID {
				project = p.Name
			}
		}
		items := []string{app.ActiveHostName()}
		if project != "" {
			items = append(items, project)
		}
		items = append(items, ws.Title)
		projectID := ws.ProjectID
		selectParent := func(i int) {
			if i == 0 {
				app.SettingsSection.Set("hosts")
				app.ActiveNav.Set(state.NavSettings)
				return
			}
			app.SelectedProjID.Set(projectID)
			app.OpenProjects(state.ProjectsTabList)
		}
		if !short() && project != ws.Title {
			return ui.Breadcrumbs{TestID: "ws-breadcrumbs", Items: items, OnSelect: selectParent}
		}
		// A single title stays legible when each part of a breadcrumb would be truncated.
		open := core.NewSignal(cx, false)
		var parents []core.Node
		for i, title := range items[:len(items)-1] {
			parents = append(parents, ui.MenuItem{Text: title, OnSelect: func() { open.Set(false); selectParent(i) }})
		}
		return ui.Menu{
			Open: open.Get, OnOpenChange: func(v bool, _ base.Reason) { open.Set(v) },
			Label: ws.Title,
			Face: motion.MenuFace{TestID: "ws-breadcrumbs", Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, MinWidth: core.Pt(0), FlexShrink: core.Shrink(1)}, Children: []core.Node{
				core.Text{Content: ws.Title, MaxLines: 1, Style: core.Style{FontWeight: ui.Medium, FontSize: 13, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}, StyleFunc: ui.Colored(ui.ColorsOf(cx).Text)},
				ui.Icon(lucide.ChevronDown, 11, ui.ColorsOf(cx).Muted),
			}},
			Children: parents,
		}
	})
}

// A named menu shows a chevron. Icon-only layout controls share the same 28 pt hit area.
func headerMenuFace(cx *core.Scope, testID string, icon func() *core.SVG, text func() string, selected func() bool) core.Node {
	colors := ui.ColorsOf(cx)
	size := core.Points(16)
	if text != nil {
		size = 14
	}
	children := []core.Node{ui.Icon(icon, size, colors.Muted)}
	if text != nil {
		children = append(children, core.Text{
			ContentFunc: text,
			MaxLines:    1,
			Style:       core.Style{FontSize: 12.5, FontWeight: core.FontWeightMedium, FlexShrink: core.Shrink(1), MaxWidth: core.Pt(180)},
			StyleFunc:   ui.Colored(colors.Text),
		}, ui.Icon(lucide.ChevronDown, 11, colors.Muted))
	}
	return motion.MenuFace{
		TestID: testID,
		Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Height: core.Pt(28), Gap: 4, Padding: core.Symmetric(0, 6), CornerRadius: 6, FlexShrink: core.Shrink(1), MinWidth: core.Pt(28)},
		StyleFunc: func() core.Style {
			if selected != nil && selected() {
				return core.Style{Background: colors.Now().Selection}
			}
			return core.Style{}
		},
		Children: children,
	}
}

// branchMenu is the checkout's branch, which switches to another branch or opens the PR pane to create one.
func branchMenu(cx *core.Scope, app *state.AppState) core.Node {
	open := core.NewSignal(cx, false)
	return core.Show{
		When: func() bool {
			st := app.CheckoutStatus.Get()
			return st != nil && st.Branch != ""
		},
		Then: func(cx *core.Scope) core.Node {
			return ui.Menu{
				Open:         open.Get,
				OnOpenChange: func(o bool, _ base.Reason) { open.Set(o) },
				LabelFunc:    func() string { return locales.GitBranch(cx) },
				Trigger:      ui.Button{Style: core.Style{FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}},
				Face: headerMenuFace(cx, "btn-branch-switcher", lucide.GitBranch, func() string {
					if st := app.CheckoutStatus.Get(); st != nil {
						return st.Branch
					}
					return ""
				}, nil),
				Children: []core.Node{
					core.Each(app.GitBranches.Get, func(b string) string { return b },
						func(cx *core.Scope, item func() string, _ func() int) core.Node {
							br := item()
							return ui.MenuItem{
								Text:    br,
								Icon:    lucide.GitBranch,
								Checked: func() bool { st := app.CheckoutStatus.Get(); return st != nil && st.Branch == br },
								OnSelect: func() {
									open.Set(false)
									app.SwitchWorkspaceBranch(br, false)
								},
							}
						}),
					ui.MenuSeparator{},
					ui.MenuItem{
						TextFunc: func() string { return locales.GitNewBranch(cx) },
						Icon:     lucide.Plus,
						OnSelect: func() {
							open.Set(false)
							app.ActivePane.Set(state.PaneGit)
						},
					},
				},
			}
		},
	}
}

// headerStatusGlyph is the workspace's attention glyph, as its sidebar row shows it, named by its tooltip.
func headerStatusGlyph(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	kind := func() state.AttentionKind {
		if ws := app.SelectedWorkspace(); ws != nil {
			return app.WorkspaceAttentionKind(*ws)
		}
		return state.AttentionIdle
	}
	return ui.Tooltip{
		TextFunc: func() string { return theme.AttentionLabel(cx, kind()) },
		Trigger: core.Icon{
			TestID: "ws-header-status",
			SVGFunc: func() *core.SVG {
				if kind() == state.AttentionIdle && !app.CompactLayout.Get() {
					return lucide.Dot()
				}
				return theme.AttentionGlyph(kind())()
			},
			LabelFunc: func() string { return theme.AttentionLabel(cx, kind()) },
			Style:     core.Style{Width: core.Pt(14), Height: core.Pt(14), FlexShrink: core.NoShrink},
			StyleFunc: func() core.Style { return core.Style{Color: theme.AttentionColor(kind(), cx.Dark(), colors.Faint())} },
		},
	}
}

// paneSegments switches the main view between the four pinned panes.
func paneSegments(cx *core.Scope, app *state.AppState, paneMeta func(state.PaneKind) (func() *core.SVG, func() string)) core.Node {
	segment := func(k state.PaneKind) core.Node {
		_, label := paneMeta(k)
		return paneTab(cx, app, k, nil, label)
	}
	return core.View{
		TestID:   "ws-pane-segments",
		Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 2, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
		Children: []core.Node{segment(state.PaneChat), segment(state.PaneDesign), segment(state.PaneDiff), segment(state.PaneGit)},
	}
}

func toolTabs(cx *core.Scope, app *state.AppState, paneMeta func(state.PaneKind) (func() *core.SVG, func() string)) core.Node {
	return core.View{
		TestID: "ws-tool-tabs",
		Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, Wrap: core.Wrap, Padding: core.Symmetric(3, 6), FlexShrink: core.NoShrink},
		Children: []core.Node{
			core.Each(app.OpenToolPanes.Get, func(k state.PaneKind) string { return string(k) },
				func(cx *core.Scope, item func() state.PaneKind, _ func() int) core.Node {
					k := item()
					icon, label := paneMeta(k)
					return core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
						Children: []core.Node{
							paneTab(cx, app, k, icon, label),
							motion.IconButton{
								TestID:    "tab-close-" + string(k),
								Icon:      lucide.X,
								Size:      18,
								LabelFunc: func() string { return locales.PaneCloseTab(cx) + " " + label() },
								OnPress:   func() { app.Shell.CloseToolPane(k) },
							},
						},
					}
				}),
		},
	}
}

// The Tools menu groups temporary panes with workspace actions.
func headerMoreMenu(cx *core.Scope, app *state.AppState, paneMeta func(state.PaneKind) (func() *core.SVG, func() string)) core.Node {
	open := core.NewSignal(cx, false)
	closeThen := func(run func()) func() {
		return func() {
			open.Set(false)
			run()
		}
	}
	items := make([]core.Node, 0, len(toolPanes)+16)
	for _, k := range toolPanes {
		kind := k
		icon, label := paneMeta(kind)
		key := "pane." + string(kind)
		items = append(items, ui.MenuItem{
			TestID:   "ws-more-pane-" + string(kind),
			TextFunc: label,
			Icon:     icon,
			Shortcut: app.Shell.ShortcutCombo(key),
			Checked:  func() bool { return app.ActivePane.Get() == kind },
			OnSelect: closeThen(func() {
				app.ActiveNav.Set(state.NavWorkspace)
				app.ActivePane.Set(kind)
			}),
		})
	}
	items = append(items, ui.MenuSeparator{})
	menu := ui.Menu{
		TestID:       "ws-header-more",
		Open:         open.Get,
		OnOpenChange: func(o bool, _ base.Reason) { open.Set(o) },
		LabelFunc:    func() string { return locales.WorkspaceHeaderMore(cx) },
		Face:         headerMenuFace(cx, "ws-tools-icon", lucide.LayoutGrid, nil, nil),
		Children:     append(items, workspaceMenuItems(cx, app, closeThen)...),
	}
	return shellkit.IconTip(cx, "ws-tools-tip", func() string { return locales.WorkspaceTools(cx) }, open.Get, menu)
}

// workspaceMenuItems are the workspace's less frequent actions, after the panes in the desktop header's ⋯ and the phone header's: its board status, external editors, labels, a new window, rename, archive, export, copy link, import session and tasks. closeThen closes the menu before an action runs.
func workspaceMenuItems(cx *core.Scope, app *state.AppState, closeThen func(func()) func()) []core.Node {
	withWorkspace := func(run func(ws protocol.Workspace)) func() {
		return closeThen(func() {
			if ws := app.SelectedWorkspace(); ws != nil {
				run(*ws)
			}
		})
	}
	withAgent := func(run func(agentID string)) func() {
		return closeThen(func() {
			if ag := app.SelectedAgent(); ag != nil {
				run(ag.ID)
			}
		})
	}
	noAgent := func() bool { return app.SelectedAgent() == nil }
	return []core.Node{
		boardStatusSubmenu(cx, app, closeThen),
		core.Show{
			When: func() bool { return len(app.ExternalEditors) > 0 },
			Then: func(cx *core.Scope) core.Node { return externalEditorSubmenu(cx, app, closeThen) },
		},
		core.Show{
			When: func() bool {
				ws := app.SelectedWorkspace()
				return ws != nil && len(app.WorkspaceLabels(*ws)) > 0
			},
			Then: func(cx *core.Scope) core.Node { return labelsSubmenu(cx, app, closeThen) },
		},
		ui.MenuSeparator{},
		// A platform without windows, such as a phone, leaves the item out rather than showing it disabled.
		core.Show{When: func() bool { return app.Shell.OpenWindowWithWS != nil }, Then: func(cx *core.Scope) core.Node {
			return ui.MenuItem{
				TestID:   "ws-more-new-window",
				TextFunc: func() string { return locales.ShellOpenInNewWindow(cx) },
				Icon:     lucide.AppWindow,
				OnSelect: withWorkspace(func(ws protocol.Workspace) {
					if fn := app.Shell.OpenWindowWithWS; fn != nil {
						fn(ws.ID)
					}
				}),
			}
		}},
		ui.MenuItem{
			TestID:   "ws-more-rename",
			TextFunc: func() string { return locales.ShellRename(cx) },
			Icon:     lucide.Pencil,
			OnSelect: withWorkspace(func(ws protocol.Workspace) { app.RenameWorkspaceID.Set(ws.ID) }),
		},
		ui.MenuItem{
			TestID:   "ws-more-archive",
			TextFunc: func() string { return locales.ShellArchiveWorkspace(cx) },
			Icon:     lucide.Archive,
			Shortcut: app.Shell.ShortcutCombo("workspace.archive"),
			Disabled: func() bool { ws := app.SelectedWorkspace(); return ws == nil || ws.Archived },
			OnSelect: withWorkspace(func(ws protocol.Workspace) { app.Shell.ConfirmArchiveWorkspace(ws, false) }),
		},
		ui.MenuItem{
			TestID:   "ws-more-export",
			TextFunc: func() string { return locales.ChatExportMarkdown(cx) },
			Icon:     lucide.Download,
			Disabled: noAgent,
			OnSelect: closeThen(app.CopyActiveConversation),
		},
		ui.MenuItem{
			TestID:   "ws-more-copy-link",
			TextFunc: func() string { return locales.ComposerCopyAgentLink(cx) },
			Icon:     lucide.Link,
			Disabled: noAgent,
			OnSelect: withAgent(app.CopyAgentLink),
		},
		ui.MenuItem{
			TestID:   "ws-more-import-session",
			TextFunc: func() string { return locales.ImportSessionTitle(cx) },
			Icon:     lucide.ClockFading,
			OnSelect: closeThen(func() { app.ImportSessionOpen.Set(true) }),
		},
		ui.Submenu{
			TestID: "ws-more-tasks",
			Text:   locales.WorkspaceTasks(cx),
			Icon:   lucide.ListTodo,
			Back:   locales.WorkspaceHeaderMore(cx),
			Children: []core.Node{
				ui.MenuItem{TestID: "ws-more-tasks-" + state.TaskSourceForge, TextFunc: func() string { return locales.GitIssuesTitle(cx) }, Icon: lucide.CircleDot, OnSelect: closeThen(func() { app.OpenTaskDrawer(state.TaskSourceForge) })},
				ui.MenuItem{TestID: "ws-more-tasks-" + state.TaskSourceLinear, Text: "Linear", Icon: lucide.ListTodo, OnSelect: closeThen(func() { app.OpenTaskDrawer(state.TaskSourceLinear) })},
				ui.MenuItem{TestID: "ws-more-tasks-" + state.TaskSourceJira, Text: "Jira", Icon: lucide.ListTodo, OnSelect: closeThen(func() { app.OpenTaskDrawer(state.TaskSourceJira) })},
			},
		},
	}
}

// boardStatusSubmenu moves the workspace across its board's columns.
func boardStatusSubmenu(cx *core.Scope, app *state.AppState, closeThen func(func()) func()) core.Node {
	status := func() protocol.WorkspaceBoardStatus {
		if ws := app.SelectedWorkspace(); ws != nil {
			return app.EffectiveBoardStatus(*ws)
		}
		return protocol.BoardTodo
	}
	item := func(s protocol.WorkspaceBoardStatus, icon func() *core.SVG) core.Node {
		return ui.MenuItem{
			TestID:   "ws-board-" + string(s),
			TextFunc: func() string { return boardStatusLabel(cx, s) },
			Icon:     icon,
			Checked:  func() bool { return status() == s },
			OnSelect: closeThen(func() {
				if ws := app.SelectedWorkspace(); ws != nil {
					app.SetWorkspaceBoardStatus(ws.ID, s)
				}
			}),
		}
	}
	// The submenu's text names the column, so it is made again as the selected workspace moves or another one opens; the menu itself stays mounted with the header.
	current := core.NewMemo(cx, status)
	return core.Dynamic(func(cx *core.Scope) core.Node {
		return ui.Submenu{
			TestID: "btn-ws-board-status",
			Text:   locales.WorkspaceBoardStatus(cx, boardStatusLabel(cx, current.Get())),
			Icon:   lucide.SquareKanban,
			Back:   locales.WorkspaceHeaderMore(cx),
			Children: []core.Node{
				item(protocol.BoardTodo, lucide.Circle),
				item(protocol.BoardInProgress, lucide.Play),
				item(protocol.BoardInReview, lucide.GitPullRequest),
				item(protocol.BoardDone, lucide.Check),
			},
		}
	})
}

// boardStatusLabel names a board column.
func boardStatusLabel(cx *core.Scope, s protocol.WorkspaceBoardStatus) string {
	switch s {
	case protocol.BoardInProgress:
		return locales.BoardInProgress(cx)
	case protocol.BoardInReview:
		return locales.BoardInReview(cx)
	case protocol.BoardDone:
		return locales.BoardDone(cx)
	}
	return locales.BoardTodo(cx)
}

// externalEditorSubmenu opens the workspace's directory in an installed editor. Workspaces of a remote host live on that machine: only editors that open SSH folders can reach them (Orca remote-ssh-editor-launch.ts).
func externalEditorSubmenu(cx *core.Scope, app *state.AppState, closeThen func(func()) func()) core.Node {
	items := make([]core.Node, 0, len(app.ExternalEditors))
	for _, ed := range app.ExternalEditors {
		editor := ed
		unavailable := func() bool {
			_, isSSH, remote := app.ActiveHostLocation()
			return remote && !(isSSH && editor.SupportsRemoteSSH())
		}
		item := ui.MenuItem{
			TextFunc: func() string { return locales.HeaderOpenInEditor(cx, editor.Label) },
			Icon:     lucide.ExternalLink,
			TestID:   "open-external-editor-" + editor.ID,
			Disabled: unavailable,
			OnSelect: closeThen(func() {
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
			}),
		}
		items = append(items, core.Show{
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
	return ui.Submenu{
		TestID:   "btn-open-external-editor",
		Text:     locales.WorkspaceOpenExternal(cx),
		Icon:     lucide.ExternalLink,
		Back:     locales.WorkspaceHeaderMore(cx),
		Children: items,
	}
}

// labelsSubmenu lists the workspace's labels; choosing one filters the sidebar by it.
func labelsSubmenu(cx *core.Scope, app *state.AppState, closeThen func(func()) func()) core.Node {
	labels := func() []protocol.WorkspaceLabel {
		if ws := app.SelectedWorkspace(); ws != nil {
			return app.WorkspaceLabels(*ws)
		}
		return nil
	}
	return ui.Submenu{
		TestID: "ws-more-labels",
		Text:   locales.WorkspaceLabelsMenu(cx),
		Icon:   lucide.Tag,
		Back:   locales.WorkspaceHeaderMore(cx),
		Children: []core.Node{
			core.Each(labels, func(l protocol.WorkspaceLabel) string { return l.ID },
				func(cx *core.Scope, item func() protocol.WorkspaceLabel, _ func() int) core.Node {
					l := item()
					return ui.MenuItem{
						TestID: "ws-header-label-" + l.ID,
						Text:   l.Name,
						Leading: core.View{
							Style:     core.Style{Width: core.Pt(8), Height: core.Pt(8), CornerRadius: 4},
							StyleFunc: func() core.Style { return core.Style{Background: theme.IdentityTint(l.Color, cx.Dark())} },
						},
						OnSelect: closeThen(func() { app.FilterByLabel(l.ID) }),
					}
				}),
		},
	}
}

// splitMenu is the header's ⧉ ▾: Review beside the main view, the most recent other agent beside it, or the split closed.
func splitMenu(cx *core.Scope, app *state.AppState) core.Node {
	open := core.NewSignal(cx, false)
	closeThen := func(run func()) func() {
		return func() {
			open.Set(false)
			run()
		}
	}
	menu := ui.Menu{
		Open:         open.Get,
		OnOpenChange: func(o bool, _ base.Reason) { open.Set(o) },
		LabelFunc:    func() string { return locales.WorkspaceSplitMenu(cx) },
		Face:         headerMenuFace(cx, "btn-split-pane", lucide.Columns2, nil, func() bool { return app.SplitPane.Get() != "" }),
		Children: []core.Node{
			ui.MenuItem{
				TestID:   "split-review",
				TextFunc: func() string { return locales.PaneSplitReview(cx) },
				Icon:     lucide.GitCompare,
				Shortcut: app.Shell.ShortcutCombo("split.review"),
				Checked:  func() bool { return app.SplitPane.Get() == state.PaneDiff },
				OnSelect: closeThen(func() { app.ToggleReviewSplit() }),
			},
			ui.MenuItem{
				TestID:   "split-agent",
				TextFunc: func() string { return locales.AgentSplitToggle(cx) },
				Icon:     lucide.Columns2,
				Shortcut: app.Shell.ShortcutCombo("agent.split.toggle"),
				Checked:  func() bool { return app.SplitPane.Get() == state.PaneAgentChat },
				OnSelect: closeThen(app.ToggleAgentSplit),
			},
			ui.MenuSeparator{},
			ui.MenuItem{
				TestID:   "split-close",
				TextFunc: func() string { return locales.PaneSplitClose(cx) },
				Icon:     lucide.X,
				Shortcut: app.Shell.ShortcutCombo("split.close"),
				Disabled: func() bool { return app.SplitPane.Get() == "" },
				OnSelect: closeThen(func() { app.CloseSplit() }),
			},
		},
	}
	return shellkit.IconTip(cx, "ws-split-tip", func() string { return locales.WorkspaceSplitMenu(cx) }, open.Get, menu)
}
