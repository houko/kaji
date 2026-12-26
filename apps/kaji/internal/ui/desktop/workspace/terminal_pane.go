package workspace

import (
	"strings"

	"github.com/nsgo-dev/nsgo-terminal/pkg/workspace"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	shared "github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func workspacePanels(cx *core.Scope, app *state.AppState, body core.Node) core.Node {
	sh := app.Shell
	stretch := core.Style{FlexGrow: 1, MinWidth: core.Pt(0), MinHeight: core.Pt(0)}
	return ui.ResizablePanelGroup{
		Axis: base.Vertical, HandleLabel: locales.WorkspaceResizePanes(cx), Style: stretch,
		Panels: []base.ResizablePanel{
			{MinSize: 240, Style: stretch, Children: []core.Node{body}},
			{TestID: "terminal-dock", MinSize: 130, MaxSize: 520, Size: sh.TerminalHeight.Get, OnResize: sh.TerminalHeight.Set, Visible: app.DockVisible,
				Style: core.Style{MinWidth: core.Pt(0), MinHeight: core.Pt(0)},
				Children: []core.Node{core.Show{When: app.DockVisible, Then: func(cx *core.Scope) core.Node {
					return terminalPane(cx, app, sh.TerminalDock.GetUntracked())
				}}},
			},
		},
	}
}

// showTerminals asks for the desk of the workspace whose Terminal pane or dock this is, starts a shell in a workspace without any, and clears the attention of the terminals on screen. gone reports that the view no longer belongs to a workspace.
func showTerminals(cx *core.Scope, app *state.AppState, gone func(workspace string) bool) {
	cx.Effect(func() {
		ws := app.SelectedWorkspaceID.Get()
		cx.Untrack(func() {
			if ws != "" && !gone(ws) {
				app.ShowTerminals()
			}
		})
	})
	cx.Effect(func() {
		if app.TerminalDesk.Get() == nil {
			return
		}
		cx.Untrack(func() {
			if gone(app.SelectedWorkspaceID.GetUntracked()) || len(app.Terminals.GetUntracked()) > 0 {
				return
			}
			// A workspace created with a terminal launch target starts that profile's terminal.
			profileID, _ := app.TakeTerminalLaunchProfile()
			app.CreateAndAttachTerminalWithProfile(profileID)
		})
	})

	// Looking at a terminal clears its finished or needs-input attention.
	onScreen := core.NewMemo(cx, func() string {
		var ids []string
		for _, tab := range terminalTabs(app) {
			for _, t := range tab.Terminals {
				if tab.Active {
					ids = append(ids, t.ID)
				}
			}
		}
		return strings.Join(ids, " ")
	})
	cx.Effect(func() {
		ids := strings.Fields(onScreen.Get())
		cx.Untrack(func() {
			for _, id := range ids {
				app.FocusTerminal(id)
			}
		})
	})
	cx.Cleanup(func() { app.FocusedTerminalID.Set("") })
}

// terminalTabs are the desk's tabs (tracked), none before there is a desk.
func terminalTabs(app *state.AppState) []state.TerminalTab {
	if d := app.TerminalDesk.Get(); d != nil {
		return d.Tabs()
	}
	return nil
}

// terminalTabKey names a tab after its first terminal.
func terminalTabKey(t state.TerminalTab) string {
	if len(t.Terminals) > 0 {
		return t.Terminals[0].ID
	}
	return t.ID
}

// terminalPane shows the workspace's terminals in tabs of nested splits, under Kaji's own toolbar.
func terminalPane(cx *core.Scope, app *state.AppState, dockOwner string) core.Node {
	colors := ui.ColorsOf(cx)
	renameID := core.NewSignal(cx, "")
	renameDraft := core.NewSignal(cx, "")

	// A workspace change can reach the effect before the old dock unmounts.
	showTerminals(cx, app, func(ws string) bool { return dockOwner != "" && (ws != dockOwner || !app.DockVisible()) })

	hasTerminals := core.NewMemo(cx, func() bool { return len(terminalTabs(app)) > 0 })
	do := func(a workspace.Action) func() {
		return func() {
			if d := app.TerminalDesk.GetUntracked(); d != nil {
				d.Do(a)
			}
		}
	}
	instrumentOpen, toggleInstrument := instrumentState(cx)
	return core.View{
		TestID: "pane-terminal",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			// Terminal tabs toolbar
			equipment(cx, state.PaneTerminal, instrumentOpen, toggleInstrument, core.View{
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
					return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}}
				},
				Children: []core.Node{
					core.Scroll{
						Horizontal: true,
						Style:      core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
								Children: []core.Node{
									core.EachFunc(func() []state.TerminalTab { return terminalTabs(app) }, terminalTabKey, equalTerminalTab,
										func(cx *core.Scope, item func() state.TerminalTab, _ func() int) core.Node {
											return motion.Button{
												TestID:    "terminal-tab-" + terminalTabKey(core.Untracked(cx, item)),
												LabelFunc: func() string { return item().Title },
												OnPress: func(core.PressEvent) {
													if d := app.TerminalDesk.GetUntracked(); d != nil {
														d.SelectTab(core.Untracked(cx, item).ID)
													}
												},
												Style: core.Style{
													Direction:    core.Row,
													AlignItems:   core.AlignCenter,
													Gap:          6,
													Padding:      core.Symmetric(4, 10),
													CornerRadius: 999,
													BorderWidth:  1,
												},
												StyleFunc: func() core.Style {
													if item().Active {
														return core.Style{Background: colors.Raised(), BorderColor: colors.Border(), Color: colors.Text()}
													}
													return core.Style{BorderColor: colors.Line(), Color: colors.Muted()}
												},
												Children: []core.Node{
													core.EachFunc(func() []protocol.TerminalInfo { return item().Terminals }, func(t protocol.TerminalInfo) string { return t.ID }, shared.EqualTerminalInfo,
														func(cx *core.Scope, t func() protocol.TerminalInfo, _ func() int) core.Node {
															return shared.TerminalActivityDot(cx, t)
														}),
													theme.Icon(lucide.Terminal, 12, theme.Inherited),
													core.Text{ContentFunc: func() string { return item().Title }, MaxLines: 1, Style: core.Style{FontSize: 12, MaxWidth: core.Pt(200), FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)}},
												},
											}
										}),
									motion.Action{
										TestID:   "btn-new-terminal",
										TextFunc: func() string { return locales.TerminalNew(cx) },
										Icon:     lucide.Plus,
										Variant:  ui.ButtonOutline,
										Size:     ui.SizeSmall,
										OnPress:  func() { app.CreateAndAttachTerminal() },
									},
									terminalProfileMenu(cx, app),
								},
							},
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexShrink: core.NoShrink},
						Children: []core.Node{
							core.Show{
								When: func() bool { d := app.TerminalDesk.Get(); return d != nil && d.Selected() },
								Then: func(cx *core.Scope) core.Node {
									return motion.Action{
										TestID:   "btn-terminal-quote",
										TextFunc: func() string { return locales.ComposerQuote(cx) },
										Icon:     lucide.TextQuote,
										Variant:  ui.ButtonSecondary,
										Size:     ui.SizeSmall,
										OnPress: func() {
											if d := app.TerminalDesk.GetUntracked(); d != nil {
												d.Quote()
											}
										},
									}
								},
							},
							core.Show{
								When: hasTerminals.Get,
								Then: func(cx *core.Scope) core.Node {
									return core.Group{
										motion.IconButton{
											TestID:    "btn-terminal-split-right",
											Icon:      lucide.Columns2,
											LabelFunc: func() string { return locales.TerminalSplitRight(cx) },
											OnPress:   do(workspace.SplitRight),
										},
										motion.IconButton{
											TestID:    "btn-terminal-split-down",
											Icon:      lucide.Rows2,
											LabelFunc: func() string { return locales.TerminalSplitDown(cx) },
											OnPress:   do(workspace.SplitDown),
										},
										motion.IconButton{
											TestID:    "btn-terminal-find",
											Icon:      lucide.Search,
											LabelFunc: func() string { return locales.TerminalFind(cx) },
											OnPress:   do(workspace.Find),
										},
										motion.IconButton{
											TestID:    "btn-terminal-rename",
											Icon:      lucide.Pencil,
											LabelFunc: func() string { return locales.TerminalRename(cx) },
											OnPress: func() {
												if d := app.TerminalDesk.GetUntracked(); d != nil {
													if t, ok := d.Focused(); ok {
														renameID.Set(t.ID)
														renameDraft.Set(t.Title)
													}
												}
											},
										},
										motion.IconButton{
											TestID:    "btn-kill-terminal",
											Icon:      lucide.Trash,
											LabelFunc: func() string { return locales.TerminalKill(cx) },
											OnPress:   do(workspace.ClosePane),
										},
									}
								},
							},
							core.Show{When: func() bool { return dockOwner != "" }, Then: func(cx *core.Scope) core.Node {
								return motion.IconButton{TestID: "terminal-dock-hide", Icon: lucide.Minus, LabelFunc: func() string { return locales.TerminalDockHide(cx) }, OnPress: func() { app.Shell.TerminalDock.Set("") }}
							}},
						},
					},
				},
			}),
			terminalRenameDialog(cx, app, renameID, renameDraft),

			core.View{
				TestID: "terminal-viewport",
				Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
				Children: []core.Node{
					core.Show{
						When: hasTerminals.Get,
						Then: func(cx *core.Scope) core.Node { return app.TerminalDesk.GetUntracked().View() },
						Else: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 10},
								Children: []core.Node{
									theme.Icon(lucide.Terminal, 24, colors.Muted),
									theme.Textf(func() string { return locales.PaneTerminal(cx) }, 14, ui.Medium, colors.Text),
									motion.Action{
										TestID:   "btn-start-terminal",
										TextFunc: func() string { return locales.TerminalNew(cx) },
										Icon:     lucide.Plus,
										Variant:  ui.ButtonSecondary,
										OnPress:  func() { app.CreateAndAttachTerminal() },
									},
								},
							}
						},
					},
				},
			},
		},
	}
}
