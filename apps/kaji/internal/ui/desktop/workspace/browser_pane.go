package workspace

import (
	"fmt"
	"strconv"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/workspace"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// BrowserPane embeds NSGo's native core.WebView with multi-tab browsing, navigation chrome,
// mobile layout emulation toggle, MCP browser automation bridge, and localhost preview links.
func BrowserPane(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	br, b := app.Browser, workspace.NewBrowserModel(cx, app)
	bar, console := b.Bar, b.Console
	wsID, activeID, activeTab, activeRef, empty := b.WorkspaceID, b.ActiveID, b.ActiveTab, b.ActiveRef, b.Empty
	navigate, addTab, evalJS, toggleDesignMode, captureActiveElement := b.Navigate, b.AddTab, b.EvalJS, b.ToggleDesignMode, b.CaptureActiveElement
	devToolsOpen := console.Open
	profiles := workspace.NewBrowserProfiles(cx, b)
	jsInput := core.NewSignal(cx, "")
	designInstruction := core.NewSignal(cx, "")

	tab := core.NewMemo(cx, activeID)
	landing := func() bool {
		return empty() && !app.BrowserDesignMode.Get() && !devToolsOpen.Get() && len(br.WorkspaceTabs(wsID())) == 1
	}
	field := &core.Ref{}
	cx.Cleanup(br.OnEditAddress(func() {
		field.Focus()
		field.SetSelection(0, core.UTF16Len(bar.Text.GetUntracked()))
	}))
	address := func() core.Node {
		return motion.Input{Ref: field, TestID: "browser-url-input", Value: bar.Text.Get, OnChange: bar.Typed, OnSubmit: bar.Submit, PlaceholderFunc: func() string { return locales.BrowserUrlPlaceholder(cx) }, LabelFunc: func() string { return locales.PaneBrowser(cx) }}
	}
	goButton := func(variant ui.ButtonVariant) core.Node {
		return motion.Action{TestID: "browser-go-btn", TextFunc: func() string { return locales.BrowserGo(cx) }, Variant: variant, Size: ui.SizeSmall, OnPress: func() { bar.Submit(bar.Text.GetUntracked()) }}
	}

	return core.View{
		TestID: "pane-browser",
		Style:  core.Style{Animated: motion.Swap(cx, func() { tab.Get() }), FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			core.Show{When: func() bool { return !landing() }, Then: func(cx *core.Scope) core.Node {
				return core.Group{
					// Multi-tab strip
					core.View{
						Style: core.Style{
							Direction:  core.Row,
							AlignItems: core.AlignCenter,
							Gap:        4,
							Padding:    core.Symmetric(4, 8),
							Borders:    core.Edges{Bottom: 1},
							FlexShrink: core.NoShrink,
						},
						StyleFunc: func() core.Style {
							return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Bottom: colors.Line()}}
						},
						Children: []core.Node{
							core.Scroll{
								Horizontal: true,
								Style:      core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
								Children: []core.Node{
									core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
										Children: []core.Node{
											core.Each(func() []state.BrowserTab { return br.WorkspaceTabs(wsID()) }, func(t state.BrowserTab) string { return t.ID },
												func(cx *core.Scope, item func() state.BrowserTab, _ func() int) core.Node {
													isActive := func() bool { return activeID() == item().ID }
													tabIcon := lucide.Globe
													if core.Untracked(cx, item).BySession {
														tabIcon = lucide.Bot
													}
													return core.View{
														Style: core.Style{
															Direction:    core.Row,
															AlignItems:   core.AlignCenter,
															Gap:          4,
															Padding:      core.Symmetric(3, 8),
															CornerRadius: 6,
															BorderWidth:  1,
														},
														StyleFunc: func() core.Style {
															if isActive() {
																return core.Style{Background: colors.Surface(), BorderColor: colors.Border()}
															}
															return core.Style{BorderColor: colors.Line()}
														},
														Children: []core.Node{
															motion.Button{
																TestID: fmt.Sprintf("browser-tab-%d", core.Untracked(cx, item).Seq),
																LabelFunc: func() string {
																	label := item().Label()
																	if item().Profile != "" {
																		label += " · " + br.ProfileName(item().Profile)
																	}
																	if item().BySession {
																		label += " · " + locales.BrowserSessionTab(cx)
																	}
																	return label
																},
																OnPress: func(core.PressEvent) { br.Activate(item().WorkspaceID, item().ID) },
																Style:   core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4},
																Children: []core.Node{
																	theme.Icon(tabIcon, 12, colors.Muted),
																	core.Text{
																		ContentFunc: func() string { return item().Label() },
																		MaxLines:    1,
																		Style:       core.Style{FontSize: 11.5, MaxWidth: core.Pt(180)},
																		StyleFunc: func() core.Style {
																			if isActive() {
																				return core.Style{Color: colors.Text()}
																			}
																			return core.Style{Color: colors.Muted()}
																		},
																	},
																	core.Show{When: func() bool { return item().Profile != "" }, Then: func(*core.Scope) core.Node {
																		return core.Text{ContentFunc: func() string { return br.ProfileName(item().Profile) }, MaxLines: 1, Style: core.Style{FontSize: 11.5, FontWeight: ui.Medium, MaxWidth: core.Pt(100)}, StyleFunc: theme.Colored(colors.Accent)}
																	}},
																},
															},
															core.Show{
																When: func() bool { return len(br.WorkspaceTabs(wsID())) > 1 },
																Then: func(cx *core.Scope) core.Node {
																	return motion.IconButton{
																		Icon:      lucide.X,
																		Size:      16,
																		LabelFunc: func() string { return locales.ActionClose(cx) },
																		OnPress:   func() { br.CloseTab(item().ID) },
																	}
																},
															},
														},
													}
												}),
										},
									},
								},
							},
							motion.IconButton{
								TestID:    "browser-new-tab-btn",
								Icon:      lucide.Plus,
								Size:      22,
								LabelFunc: func() string { return locales.BrowserNewTab(cx) },
								OnPress:   func() { addTab("") },
							},
						},
					},

					// Browser navigation toolbar
					core.View{TestID: "browser-navigation",
						Style: core.Style{
							Direction:  core.Row,
							AlignItems: core.AlignCenter,
							Wrap:       core.Wrap,
							Gap:        6,
							Padding:    core.Symmetric(6, 10),
							Borders:    core.Edges{Bottom: 1},
							FlexShrink: core.NoShrink,
						},
						StyleFunc: func() core.Style {
							return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}}
						},
						Children: []core.Node{
							motion.IconButton{
								Icon:      lucide.ArrowLeft,
								Size:      26,
								LabelFunc: func() string { return locales.BrowserBack(cx) },
								OnPress: func() {
									if ref := activeRef(); ref != nil {
										ref.GoBack()
									}
								},
							},
							motion.IconButton{
								Icon:      lucide.ArrowRight,
								Size:      26,
								LabelFunc: func() string { return locales.BrowserForward(cx) },
								OnPress: func() {
									if ref := activeRef(); ref != nil {
										ref.GoForward()
									}
								},
							},
							motion.IconButton{
								Icon:      lucide.RotateCw,
								Size:      26,
								LabelFunc: func() string { return locales.BrowserReload(cx) },
								OnPress: func() {
									app.Browser.Reload(core.Untracked(cx, activeID))
								},
							},
							bar.Around(core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexGrow: 1, MinWidth: core.Pt(190)},
								core.View{Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)}, Children: []core.Node{address()}},
								goButton(ui.ButtonSecondary),
							),
							core.Show{When: b.Selected, Then: func(cx *core.Scope) core.Node {
								return motion.Action{TestID: "btn-browser-quote", TextFunc: func() string { return locales.ComposerQuote(cx) }, Icon: lucide.TextQuote, Variant: ui.ButtonSecondary, Size: ui.SizeSmall, OnPress: b.Quote}
							}},
							motion.Action{
								TestID:   "btn-browser-design-mode",
								TextFunc: func() string { return locales.BrowserDesignMode(cx) },
								Icon:     lucide.Crosshair,
								Variant:  ui.ButtonOutline,
								Size:     ui.SizeSmall,
								OnPress:  toggleDesignMode,
							},
							core.Show{
								When: func() bool {
									t, ok := activeTab()
									return ok && t.ViewportW > 0 && t.ViewportH > 0
								},
								Then: func(cx *core.Scope) core.Node {
									return motion.Action{
										TestID: "browser-viewport-reset",
										TextFunc: func() string {
											t, _ := activeTab()
											return fmt.Sprintf("%d × %d", t.ViewportW, t.ViewportH)
										},
										LabelFunc: func() string { return locales.BrowserViewportReset(cx) },
										Icon:      lucide.Minimize2,
										Variant:   ui.ButtonOutline,
										Size:      ui.SizeSmall,
										OnPress: func() {
											if t, ok := activeTab(); ok {
												br.SetViewport(t.ID, 0, 0)
											}
										},
									}
								},
							},
							profiles.Menu(cx, false),
							motion.IconButton{
								TestID:    "browser-mobile-toggle",
								Icon:      lucide.Smartphone,
								Size:      26,
								Selected:  app.BrowserMobileMode.Get,
								LabelFunc: func() string { return locales.BrowserMobileToggle(cx) },
								OnPress:   func() { app.BrowserMobileMode.Update(func(v bool) bool { return !v }) },
							},
							motion.IconButton{
								TestID:    "browser-devtools-toggle",
								Icon:      lucide.Terminal,
								Size:      26,
								Selected:  devToolsOpen.Get,
								LabelFunc: func() string { return console.Title(cx) },
								OnPress:   func() { devToolsOpen.Update(func(v bool) bool { return !v }) },
							},
							core.Show{When: func() bool { return console.ErrorCount() > 0 }, Then: func(cx *core.Scope) core.Node {
								return core.View{TestID: "browser-console-errors", Style: core.Style{Margin: core.Edges{Left: -4}}, Children: []core.Node{
									theme.Textf(func() string { return strconv.Itoa(console.ErrorCount()) }, 11, ui.Semibold, colors.Danger),
								}}
							}},
						},
					},
				}
			}},
			// Quick localhost pills from running scripts
			core.Show{
				When: func() bool {
					for _, sc := range app.WorkspaceScripts.Get() {
						if sc.Running && sc.Port > 0 {
							return true
						}
					}
					return false
				},
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{
							Direction:  core.Row,
							AlignItems: core.AlignCenter,
							Gap:        6,
							Padding:    core.Symmetric(4, 10),
							Borders:    core.Edges{Bottom: 1},
							FlexShrink: core.NoShrink,
						},
						StyleFunc: func() core.Style {
							return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Bottom: colors.Line()}}
						},
						Children: []core.Node{
							core.EachFunc(app.WorkspaceScripts.Get, func(sc protocol.ScriptStatus) string { return sc.ScriptID }, workspace.EqualScriptStatus,
								func(cx *core.Scope, item func() protocol.ScriptStatus, _ func() int) core.Node {
									return core.Show{
										When: func() bool { return item().Running && item().Port > 0 },
										Then: func(cx *core.Scope) core.Node {
											sc := item()
											target := fmt.Sprintf("http://127.0.0.1:%d", sc.Port)
											return motion.Action{
												Text:    fmt.Sprintf("%s :%d", sc.Name, sc.Port),
												Variant: ui.ButtonOutline,
												Size:    ui.SizeSmall,
												OnPress: func() { navigate(target) },
											}
										},
									}
								}),
						},
					}
				},
			},

			// Orca Browser Design Mode Banner & Captured Element Inspector Card
			core.Show{
				When: app.BrowserDesignMode.Get,
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						TestID: "browser-design-bar",
						Style: core.Style{
							Padding:    core.Symmetric(8, 12),
							Borders:    core.Edges{Bottom: 1},
							Gap:        8,
							FlexShrink: core.NoShrink,
						},
						StyleFunc: func() core.Style {
							return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Bottom: colors.Accent()}}
						},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Wrap: core.Wrap, Gap: 8},
								Children: []core.Node{
									core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexShrink: core.Shrink(1)},
										Children: []core.Node{
											theme.Icon(lucide.Crosshair, 14, colors.Accent),
											theme.Textf(func() string { return locales.BrowserDesignHint(cx) }, 12, ui.Regular, colors.Text),
										},
									},
									core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
										Children: []core.Node{
											motion.Action{
												TestID:   "btn-browser-design-pick",
												TextFunc: func() string { return locales.BrowserDesignCaptureSample(cx) },
												Icon:     lucide.Sparkles,
												Variant:  ui.ButtonSecondary,
												Size:     ui.SizeSmall,
												OnPress:  captureActiveElement,
											},
											motion.IconButton{
												Icon:      lucide.X,
												Size:      22,
												LabelFunc: func() string { return locales.ActionClose(cx) },
												OnPress:   toggleDesignMode,
											},
										},
									},
								},
							},
							motion.Reveal{
								When: func() bool { return app.BrowserPickedElement.Get() != nil },
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										TestID: "browser-design-card",
										Style:  core.Style{Padding: core.All(10), CornerRadius: 8, BorderWidth: 1, Gap: 8},
										StyleFunc: func() core.Style {
											return core.Style{Background: colors.Surface(), BorderColor: colors.Border()}
										},
										Children: []core.Node{
											core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Wrap: core.Wrap, Gap: 6},
												Children: []core.Node{
													core.Text{
														ContentFunc: func() string {
															if p := app.BrowserPickedElement.Get(); p != nil {
																return fmt.Sprintf("<%s>  %s  (%.0f×%.0f)", p.Tag, p.Selector, p.Rect.W, p.Rect.H)
															}
															return ""
														},
														MaxLines:  1,
														Style:     core.Style{FontFamily: ui.Mono, FontSize: 12, FontWeight: core.FontWeightMedium},
														StyleFunc: func() core.Style { return core.Style{Color: colors.Accent()} },
													},
													motion.IconButton{
														Icon:      lucide.X,
														Size:      20,
														LabelFunc: func() string { return locales.BrowserClearCapture(cx) },
														OnPress:   func() { app.BrowserPickedElement.Set(nil) },
													},
												},
											},
											core.Text{
												ContentFunc: func() string {
													if p := app.BrowserPickedElement.Get(); p != nil {
														return p.HTML
													}
													return ""
												},
												MaxLines:  2,
												Style:     core.Style{FontFamily: ui.Mono, FontSize: 11},
												StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
											},
											core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
												Children: []core.Node{
													core.View{
														Style: core.Style{FlexGrow: 1},
														Children: []core.Node{
															motion.Input{
																TestID:          "browser-design-instruction-input",
																Value:           designInstruction.Get,
																OnChange:        designInstruction.Set,
																PlaceholderFunc: func() string { return locales.BrowserDesignInstruction(cx) },
																LabelFunc:       func() string { return locales.BrowserDesignMode(cx) },
															},
														},
													},
													motion.Action{
														TestID:   "btn-browser-design-send",
														TextFunc: func() string { return locales.BrowserDesignSend(cx) },
														Icon:     lucide.Send,
														Variant:  ui.ButtonPrimary,
														Size:     ui.SizeSmall,
														OnPress: func() {
															if p := app.BrowserPickedElement.GetUntracked(); p != nil && app.SendDesignPickToSession(*p, designInstruction.GetUntracked()) {
																designInstruction.Set("")
															}
														},
													},
												},
											},
										},
									}
								},
							},
						},
					}
				},
			},

			// Only an explicit address or a running service starts a page load.
			core.Show{When: empty, Then: func(cx *core.Scope) core.Node {
				return core.Scroll{TestID: "browser-compass", Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)}, Children: []core.Node{
					core.View{Style: core.Style{AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 18, Padding: core.All(20)}, StyleFunc: func() core.Style { return core.Style{MinHeight: core.Pt(min(656, cx.Env().Window().Height*.7))} }, Children: []core.Node{
						motion.Dial(cx, "pane-browser"),
						theme.Textf(func() string { return locales.PaneBrowser(cx) }, 24, ui.Semibold, colors.Accent),
						core.Show{When: landing, Then: func(cx *core.Scope) core.Node {
							t, _ := activeTab()
							return core.View{Style: core.Style{Gap: 18, Width: core.Pct(100), MaxWidth: core.Pt(540)}, Children: []core.Node{
								core.View{TestID: fmt.Sprintf("browser-tab-%d", t.Seq), Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.Symmetric(10, 16), Gap: 12, CornerRadius: 28, BorderWidth: 1, BorderColor: motion.Gilt()}, StyleFunc: theme.Filled(colors.Inset), Children: []core.Node{
									motion.Crest(lucide.Compass, 32, nil),
									bar.Around(core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 12, FlexGrow: 1, MinWidth: core.Pt(0)},
										core.View{Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)}, Children: []core.Node{address()}},
										goButton(ui.ButtonPrimary),
									),
								}},
								core.View{Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyCenter, Wrap: core.Wrap, Gap: 10}, Children: []core.Node{
									motion.Action{TestID: "browser-new-tab-btn", Icon: lucide.Plus, Variant: ui.ButtonOutline, TextFunc: func() string { return locales.BrowserNewTab(cx) }, OnPress: func() { addTab("") }},
									motion.Action{TestID: "btn-browser-design-mode", Icon: lucide.Crosshair, Variant: ui.ButtonOutline, TextFunc: func() string { return locales.BrowserDesignMode(cx) }, OnPress: toggleDesignMode},
									profiles.Menu(cx, true),
									motion.IconButton{TestID: "browser-devtools-toggle", Icon: lucide.Terminal, Size: 30, LabelFunc: func() string { return locales.BrowserDevtoolsTitle(cx) }, OnPress: func() { devToolsOpen.Set(true) }},
								}},
							}}
						}},
					}},
				}}
			}},
			// Native WebView surface
			core.View{StyleFunc: func() core.Style {
				if empty() {
					// Behind the start page, hidden but full size: the background tabs a session drives keep a real viewport, where a collapsed surface would give their pages no height, so no element of theirs could ever be hit and every click or fill would wait for one until it timed out.
					return core.Style{Position: core.Absolute, Top: core.Pt(0), Left: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Overflow: core.Hidden, Visibility: core.VisibilityHidden}
				}
				return core.Style{FlexGrow: 1}
			},
				Style: core.Style{MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
				Children: []core.Node{
					core.Show{
						When: func() bool { return cx.Env().HasWebView() },
						Then: func(cx *core.Scope) core.Node {
							return b.Stack(cx)
						},
						Else: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 8},
								Children: []core.Node{
									theme.Icon(lucide.Globe, 24, colors.Muted),
									theme.Textf(func() string { return locales.BrowserWebViewUnavailable(cx) }, 13, ui.Regular, colors.Muted),
								},
							}
						},
					},
				},
			},

			workspace.BrowserDownloads(cx, app),
			profiles.Dialogs(cx),

			// Built-in DevTools Console & DOM Inspector drawer
			motion.Reveal{
				When: devToolsOpen.Get,
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						TestID: "browser-devtools-drawer",
						Style: core.Style{
							Height:     core.Pt(210),
							Borders:    core.Edges{Top: 1},
							FlexShrink: core.NoShrink,
						},
						StyleFunc: func() core.Style {
							return core.Style{
								Background:   colors.Inset(),
								BorderColors: core.EdgeColors{Top: colors.Line()},
							}
						},
						Children: []core.Node{
							core.View{
								Style: core.Style{
									Direction:      core.Row,
									AlignItems:     core.AlignCenter,
									JustifyContent: core.JustifySpaceBetween,
									Padding:        core.Symmetric(5, 10),
									Borders:        core.Edges{Bottom: 1},
									Gap:            6,
									FlexShrink:     core.NoShrink,
								},
								StyleFunc: func() core.Style {
									return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}}
								},
								Children: []core.Node{
									core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
										Children: []core.Node{
											theme.Icon(lucide.Terminal, 13, colors.Accent),
											theme.Text(locales.BrowserDevtoolsTitle(cx), 11.5, ui.Semibold, colors.Text),
											motion.Action{
												TextFunc: func() string { return locales.BrowserInspectDom(cx) },
												Variant:  ui.ButtonGhost,
												Size:     ui.SizeSmall,
												OnPress: func() {
													evalJS(workspace.BrowserInspectJS)
												},
											},
											motion.Action{
												TextFunc: func() string { return locales.BrowserListLinks(cx) },
												Variant:  ui.ButtonGhost,
												Size:     ui.SizeSmall,
												OnPress: func() {
													evalJS(workspace.BrowserLinksJS)
												},
											},
										},
									},
									core.View{Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6}, Children: []core.Node{
										core.Show{When: func() bool { return len(console.Errors()) > 0 }, Then: func(cx *core.Scope) core.Node {
											return motion.Action{TestID: "browser-console-send", Icon: lucide.TextQuote, TextFunc: func() string { return locales.BrowserConsoleSendErrors(cx) }, Variant: ui.ButtonGhost, Size: ui.SizeSmall, OnPress: func() { console.Quote(core.Untracked(cx, console.Errors)) }}
										}},
										motion.Action{
											TextFunc: func() string { return locales.BrowserClearLogs(cx) },
											Variant:  ui.ButtonGhost,
											Size:     ui.SizeSmall,
											OnPress:  console.Clear,
										},
									}},
								},
							},
							console.List(cx),
							core.View{
								Style: core.Style{
									Direction:  core.Row,
									AlignItems: core.AlignCenter,
									Gap:        6,
									Padding:    core.Symmetric(5, 10),
									Borders:    core.Edges{Top: 1},
									FlexShrink: core.NoShrink,
								},
								StyleFunc: func() core.Style {
									return core.Style{BorderColors: core.EdgeColors{Top: colors.Line()}}
								},
								Children: []core.Node{
									core.View{
										Style: core.Style{FlexGrow: 1},
										Children: []core.Node{
											motion.Input{
												TestID:      "browser-devtools-input",
												Value:       jsInput.Get,
												OnChange:    jsInput.Set,
												OnSubmit:    func(v string) { evalJS(v); jsInput.Set("") },
												Placeholder: "document.title",
												LabelFunc:   func() string { return locales.BrowserDevtoolsTitle(cx) },
											},
										},
									},
									motion.Action{
										TestID:   "browser-devtools-run",
										TextFunc: func() string { return locales.BrowserEvalBtn(cx) },
										Variant:  ui.ButtonSecondary,
										Size:     ui.SizeSmall,
										OnPress: func() {
											v := jsInput.GetUntracked()
											evalJS(v)
											jsInput.Set("")
										},
									},
								},
							},
						},
					}
				},
			},
		},
	}
}
