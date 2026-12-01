package workspace

import (
	"context"
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/internal/ui/theme"
	"github.com/yldm/kaji/locales"
	"github.com/yldm/kaji/pkg/protocol"
)

// scriptsPane lists discovered workspace scripts with start/stop controls, allocated ports, and live logs.
func scriptsPane(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	selectedScript := core.NewSignal(cx, "")

	startScript := func(scriptID string) {
		cl := app.Client()
		ws := app.SelectedWorkspace()
		if cl == nil || ws == nil {
			return
		}
		selectedScript.Set(scriptID)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if _, err := cl.StartScript(ctx, ws.ID, ws.Cwd, scriptID); err != nil {
				app.Scope.Post(func() { app.NotifyError(err.Error()) })
			}
		}()
	}

	stopScript := func(scriptID string) {
		cl := app.Client()
		ws := app.SelectedWorkspace()
		if cl == nil || ws == nil {
			return
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			_ = cl.StopScript(ctx, ws.ID, scriptID)
		}()
	}

	return core.View{
		TestID: "pane-scripts",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			core.Show{
				When: func() bool { return len(app.WorkspaceScripts.Get()) == 0 },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 8},
						Children: []core.Node{
							ui.Icon(lucide.Play, 24, colors.Muted),
							ui.Textf(func() string { return locales.ScriptsEmpty(cx) }, 13, ui.Regular, colors.Muted),
						},
					}
				},
				Else: func(cx *core.Scope) core.Node {
					return core.Scroll{
						Style: core.Style{FlexGrow: 1},
						Children: []core.Node{
							core.View{
								Style: core.Style{Padding: core.All(16), Gap: 12},
								Children: []core.Node{
									core.Each(app.WorkspaceScripts.Get, func(sc protocol.ScriptStatus) string { return sc.ScriptID },
										func(cx *core.Scope, item func() protocol.ScriptStatus, _ func() int) core.Node {
											return core.View{
												Style: core.Style{
													CornerRadius: 10,
													BorderWidth:  1,
													Overflow:     core.Hidden,
												},
												StyleFunc: func() core.Style {
													return core.Style{Background: colors.Surface(), BorderColor: colors.Border()}
												},
												Children: []core.Node{
													core.View{
														Style: core.Style{
															Direction:      core.Row,
															AlignItems:     core.AlignCenter,
															JustifyContent: core.JustifySpaceBetween,
															Padding:        core.Symmetric(10, 12),
															Gap:            10,
														},
														Children: []core.Node{
															core.View{
																Style: core.Style{Gap: 2, FlexGrow: 1, MinWidth: core.Pt(0)},
																Children: []core.Node{
																	core.View{
																		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
																		Children: []core.Node{
																			core.View{
																				Style: core.Style{Width: core.Pt(7), Height: core.Pt(7), CornerRadius: 4},
																				StyleFunc: func() core.Style {
																					if item().Running {
																						return core.Style{Background: theme.DotSuccess(cx.Dark())}
																					}
																					return core.Style{Background: colors.Faint()}
																				},
																			},
																			core.Text{
																				ContentFunc: func() string { return item().Name },
																				Style:       core.Style{FontSize: 13.5, FontWeight: core.FontWeightMedium},
																				StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
																			},
																			core.Show{
																				When: func() bool { return item().Running && item().Port > 0 },
																				Then: func(cx *core.Scope) core.Node {
																					return ui.Button{
																						TextFunc: func() string { return fmt.Sprintf(":%d", item().Port) },
																						Variant:  ui.ButtonGhost,
																						Size:     ui.SizeSmall,
																						OnPress: func() {
																							app.BrowserURL.Set(fmt.Sprintf("http://127.0.0.1:%d", item().Port))
																							app.ActivePane.Set(state.PaneBrowser)
																						},
																					}
																				},
																			},
																		},
																	},
																	core.Text{
																		ContentFunc: func() string { return item().Command },
																		MaxLines:    1,
																		Style:       core.Style{FontFamily: ui.Mono, FontSize: 11.5},
																		StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
																	},
																},
															},
															core.View{
																Style: core.Style{Direction: core.Row, Gap: 6, FlexShrink: core.NoShrink},
																Children: []core.Node{
																	core.Show{
																		When: func() bool { return item().Running },
																		Then: func(cx *core.Scope) core.Node {
																			return ui.Button{
																				TextFunc: func() string { return locales.ScriptsStop(cx) },
																				Icon:     lucide.Square,
																				Variant:  ui.ButtonOutline,
																				Size:     ui.SizeSmall,
																				OnPress:  func() { stopScript(item().ScriptID) },
																			}
																		},
																		Else: func(cx *core.Scope) core.Node {
																			return ui.Button{
																				TextFunc: func() string { return locales.ScriptsRun(cx) },
																				Icon:     lucide.Play,
																				Variant:  ui.ButtonSecondary,
																				Size:     ui.SizeSmall,
																				OnPress:  func() { startScript(item().ScriptID) },
																			}
																		},
																	},
																},
															},
														},
													},
													core.Show{
														When: func() bool { return item().OutputTail != "" },
														Then: func(cx *core.Scope) core.Node {
															return core.View{
																Style: core.Style{
																	Padding: core.All(10),
																	Borders: core.Edges{Top: 1},
																},
																StyleFunc: func() core.Style {
																	return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Top: colors.Line()}}
																},
																Children: []core.Node{
																	core.Text{
																		ContentFunc: func() string { return item().OutputTail },
																		Style:       core.Style{FontFamily: ui.Mono, FontSize: 11.5},
																		StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
																	},
																},
															}
														},
													},
												},
											}
										}),
								},
							},
						},
					}
				},
			},
		},
	}
}
