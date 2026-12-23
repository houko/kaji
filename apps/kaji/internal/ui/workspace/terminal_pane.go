package workspace

import (
	"fmt"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/base/terminal"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	uiterm "github.com/nsgo-dev/nsgo/ui/terminal"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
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
					return terminalPane(cx, app, func() bool { return false }, sh.TerminalDock.GetUntracked())
				}}},
			},
		},
	}
}

// attachTerminals attaches an existing terminal or launches a fresh shell when the user enters a workspace's Terminal pane. gone reports that the pane no longer belongs to a workspace.
func attachTerminals(cx *core.Scope, app *state.AppState, gone func(workspace string) bool) {
	autoStartedWS := core.NewSignal(cx, "")
	cx.Effect(func() {
		_ = app.ConnGen.Get()
		ws := app.SelectedWorkspace()
		allTerms := app.Terminals.Get()
		activeID := app.ActiveTerminalID.Get()
		cx.Untrack(func() {
			if ws == nil || gone(ws.ID) {
				return
			}
			// Terminals of the workspace shown before the list reloads are not this workspace's.
			terms := make([]protocol.TerminalInfo, 0, len(allTerms))
			for _, t := range allTerms {
				if t.WorkspaceID == "" || t.WorkspaceID == ws.ID {
					terms = append(terms, t)
				}
			}
			if len(terms) > 0 {
				target := terms[0]
				for _, t := range terms {
					if t.ID == activeID {
						target = t
						break
					}
				}
				if app.LiveTerminal(target.ID) == nil {
					app.AttachTerminal(target)
				} else if activeID == "" {
					app.ActiveTerminalID.Set(target.ID)
				}
				return
			}
			if autoStartedWS.GetUntracked() != ws.ID {
				autoStartedWS.Set(ws.ID)
				// A workspace created with a terminal launch target starts that profile's terminal.
				profileID, _ := app.TakeTerminalLaunchProfile()
				app.CreateAndAttachTerminalWithProfile(profileID)
			}
		})
	})

	// Looking at a terminal clears its finished or needs-input attention.
	cx.Effect(func() {
		id := app.ActiveTerminalID.Get()
		cx.Untrack(func() { app.FocusTerminal(id) })
	})
}

// terminalPane embeds NSGo's Ghostty-powered ui/terminal.View connected over the daemon's binary PTY stream, with Orca-style side-by-side multi-terminal split grid support.
func terminalPane(cx *core.Scope, app *state.AppState, isCompact func() bool, dockOwner string) core.Node {
	colors := ui.ColorsOf(cx)
	var passKeys []string
	if dockOwner != "" {
		toggle, _ := state.ShortcutActionByID("terminal.dock")
		if app.Shell.ShortcutCombo(toggle.ID) == toggle.Default {
			passKeys = []string{toggle.Default}
		}
	}
	findOpen := core.NewSignal(cx, false)
	renameOpen := core.NewSignal(cx, false)
	renameDraft := core.NewSignal(cx, "")

	// A workspace change can reach the effect before the old dock unmounts.
	attachTerminals(cx, app, func(ws string) bool { return dockOwner != "" && (ws != dockOwner || !app.DockVisible()) })

	sendKeys := func(seq []byte) {
		tid := app.ActiveTerminalID.GetUntracked()
		if lt := app.LiveTerminal(tid); lt != nil && lt.Conn != nil {
			go func() { _, _ = lt.Conn.Write(seq) }()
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
									core.Each(app.Terminals.Get, func(t protocol.TerminalInfo) string { return t.ID },
										func(cx *core.Scope, item func() protocol.TerminalInfo, _ func() int) core.Node {
											selected := func() bool { return app.ActiveTerminalID.Get() == item().ID }
											return motion.Button{
												TestID:    "terminal-tab-" + item().ID,
												LabelFunc: func() string { return item().Title },
												OnPress: func(core.PressEvent) {
													app.AttachTerminal(item())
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
													if selected() {
														return core.Style{Background: colors.Raised(), BorderColor: colors.Border(), Color: colors.Text()}
													}
													return core.Style{BorderColor: colors.Line(), Color: colors.Muted()}
												},
												Children: []core.Node{
													terminalActivityDot(cx, item),
													ui.Icon(lucide.Terminal, 12, ui.Inherited),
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
								When: func() bool { return app.ActiveTerminalID.Get() != "" && (isCompact == nil || !isCompact()) },
								Then: func(cx *core.Scope) core.Node {
									return motion.Action{
										TestID: "btn-terminal-split",
										Icon:   lucide.Columns2,
										TextFunc: func() string {
											if app.SplitTerminalID.Get() != "" {
												return locales.TerminalUnsplit(cx)
											}
											return locales.TerminalSplit(cx)
										},
										Variant: ui.ButtonOutline,
										Size:    ui.SizeSmall,
										OnPress: app.ToggleTerminalSplit,
									}
								},
							},
							core.Show{
								When: func() bool { return app.ActiveTerminalID.Get() != "" },
								Then: func(cx *core.Scope) core.Node {
									return core.Group{
										motion.IconButton{
											TestID:    "btn-terminal-find",
											Icon:      lucide.Search,
											LabelFunc: func() string { return locales.TerminalFind(cx) },
											Selected:  findOpen.Get,
											OnPress:   func() { findOpen.Set(!findOpen.GetUntracked()) },
										},
										motion.IconButton{
											TestID:    "btn-terminal-rename",
											Icon:      lucide.Pencil,
											LabelFunc: func() string { return locales.TerminalRename(cx) },
											OnPress: func() {
												tid := app.ActiveTerminalID.GetUntracked()
												for _, t := range app.Terminals.GetUntracked() {
													if t.ID == tid {
														renameDraft.Set(t.Title)
													}
												}
												renameOpen.Set(true)
											},
										},
									}
								},
							},
							core.Show{
								When: func() bool { return app.ActiveTerminalID.Get() != "" },
								Then: func(cx *core.Scope) core.Node {
									return motion.IconButton{
										TestID:    "btn-kill-terminal",
										Icon:      lucide.Trash,
										LabelFunc: func() string { return locales.TerminalKill(cx) },
										OnPress: func() {
											if tid := app.ActiveTerminalID.GetUntracked(); tid != "" {
												app.KillTerminal(tid)
											}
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
			motion.Reveal{
				When: func() bool { return findOpen.Get() && app.ActiveTerminalID.Get() != "" },
				Then: func(cx *core.Scope) core.Node { return terminalFindBar(cx, app, findOpen) },
			},
			terminalRenameDialog(cx, app, renameOpen, renameDraft),

			// Terminal viewport (single or Orca-style side-by-side split grid)
			core.View{
				TestID: "terminal-viewport",
				Style:  core.Style{Direction: core.Row, FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
				// Dropped files type their quoted paths into the active terminal (Paseo's terminal file drop).
				OnFileDrop: func(uris []string) {
					text := droppedPathsText(uris)
					if lt := app.LiveTerminal(app.ActiveTerminalID.GetUntracked()); lt != nil && lt.Session != nil && text != "" {
						lt.Session.Paste(text)
					}
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
						Children: []core.Node{
							core.Each(func() []struct {
								info protocol.TerminalInfo
								gen  uint64
							} {
								gen := app.ConnGen.Get()
								tid := app.ActiveTerminalID.Get()
								if tid == "" || app.LiveTerminal(tid) == nil {
									return nil
								}
								for _, t := range app.Terminals.Get() {
									if t.ID == tid {
										return []struct {
											info protocol.TerminalInfo
											gen  uint64
										}{{info: t, gen: gen}}
									}
								}
								return nil
							}, func(item struct {
								info protocol.TerminalInfo
								gen  uint64
							}) string {
								return fmt.Sprintf("%s:%d", item.info.ID, item.gen)
							},
								func(cx *core.Scope, item func() struct {
									info protocol.TerminalInfo
									gen  uint64
								}, _ func() int) core.Node {
									tid := item().info.ID
									lt := app.LiveTerminal(tid)
									if lt == nil || lt.Session == nil {
										return nil
									}
									termTheme := terminal.DarkTheme()
									if !cx.Dark() {
										termTheme = terminal.LightTheme()
									}
									cx.Cleanup(func() { app.TerminalFocusLost(tid) })
									return uiterm.View{
										PassKeys:  passKeys,
										TestID:    "terminal-view-" + tid,
										Label:     locales.TerminalInteractive(cx),
										Terminal:  lt.Session,
										Theme:     termTheme,
										Font:      core.Font{Size: core.Points(app.CodeSize.Get())},
										AutoFocus: true,
										OnFocus:   func() { app.TerminalFocusGained(tid) },
										OnBlur:    func() { app.TerminalFocusLost(tid) },
										Style:     core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
									}
								}),
							core.Show{
								When: func() bool {
									tid := app.ActiveTerminalID.Get()
									return tid == "" || app.LiveTerminal(tid) == nil
								},
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 10},
										Children: []core.Node{
											ui.Icon(lucide.Terminal, 24, colors.Muted),
											ui.Textf(func() string { return locales.PaneTerminal(cx) }, 14, ui.Medium, colors.Text),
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
					core.Show{
						When: func() bool {
							sid := app.SplitTerminalID.Get()
							return sid != "" && sid != app.ActiveTerminalID.Get() && app.LiveTerminal(sid) != nil && (isCompact == nil || !isCompact())
						},
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								TestID: "terminal-split-pane",
								Style: core.Style{
									FlexGrow:  1,
									MinHeight: core.Pt(0),
									MinWidth:  core.Pt(0),
									Borders:   core.Edges{Left: 1},
								},
								StyleFunc: func() core.Style {
									return core.Style{BorderColors: core.EdgeColors{Left: colors.Line()}}
								},
								Children: []core.Node{
									core.Each(func() []struct {
										info protocol.TerminalInfo
										gen  uint64
									} {
										gen := app.ConnGen.Get()
										sid := app.SplitTerminalID.Get()
										if sid == "" || app.LiveTerminal(sid) == nil {
											return nil
										}
										for _, t := range app.Terminals.Get() {
											if t.ID == sid {
												return []struct {
													info protocol.TerminalInfo
													gen  uint64
												}{{info: t, gen: gen}}
											}
										}
										return nil
									}, func(item struct {
										info protocol.TerminalInfo
										gen  uint64
									}) string {
										return fmt.Sprintf("%s:%d", item.info.ID, item.gen)
									},
										func(cx *core.Scope, item func() struct {
											info protocol.TerminalInfo
											gen  uint64
										}, _ func() int) core.Node {
											sid := item().info.ID
											lt := app.LiveTerminal(sid)
											if lt == nil || lt.Session == nil {
												return nil
											}
											termTheme := terminal.DarkTheme()
											if !cx.Dark() {
												termTheme = terminal.LightTheme()
											}
											cx.Cleanup(func() { app.TerminalFocusLost(sid) })
											return uiterm.View{
												PassKeys: passKeys,
												TestID:   "terminal-split-view-" + sid,
												Label:    locales.TerminalSplit(cx),
												Terminal: lt.Session,
												Theme:    termTheme,
												Font:     core.Font{Size: core.Points(app.CodeSize.Get())},
												OnFocus:  func() { app.TerminalFocusGained(sid) },
												OnBlur:   func() { app.TerminalFocusLost(sid) },
												Style:    core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
											}
										}),
								},
							}
						},
					},
				},
			},

			// Mobile accessory keybar (Esc, Tab, Ctrl+C, Arrows, Enter) matching original Paseo mobile terminal
			core.Show{
				When: func() bool { return isCompact != nil && isCompact() && app.ActiveTerminalID.Get() != "" },
				Then: func(cx *core.Scope) core.Node {
					keys := []struct {
						label string
						seq   []byte
					}{
						{"Esc", []byte{0x1b}},
						{"Tab", []byte{'\t'}},
						{"Ctrl+C", []byte{0x03}},
						{"↑", []byte("\x1b[A")},
						{"↓", []byte("\x1b[B")},
						{"←", []byte("\x1b[D")},
						{"→", []byte("\x1b[C")},
						{"Enter", []byte{'\r'}},
					}
					btns := make([]core.Node, 0, len(keys))
					for _, k := range keys {
						item := k
						btns = append(btns, motion.Action{
							Text:    item.label,
							Variant: ui.ButtonSecondary,
							Size:    ui.SizeSmall,
							OnPress: func() { sendKeys(item.seq) },
						})
					}
					return core.Scroll{
						Horizontal: true,
						Style: core.Style{
							Borders:    core.Edges{Top: 1},
							FlexShrink: core.NoShrink,
						},
						StyleFunc: func() core.Style {
							return core.Style{Background: colors.Surface(), BorderColors: core.EdgeColors{Top: colors.Line()}}
						},
						Children: []core.Node{
							core.View{
								Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Symmetric(6, 10)},
								Children: btns,
							},
						},
					}
				},
			},
		},
	}
}
