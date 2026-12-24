package workspace

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/secretsview"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type envEntry struct {
	Key   string
	Value string
}

// envEntries are env's variables by name.
func envEntries(env map[string]string) []envEntry {
	out := make([]envEntry, 0, len(env))
	for k, v := range env {
		out = append(out, envEntry{Key: k, Value: v})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Key < out[j].Key })
	return out
}

// setWorkspaceEnv gives the selected workspace's variable key a value, or removes it when value is nil. sync writes them to the .env file too.
func setWorkspaceEnv(app *state.AppState, key string, value *string, sync bool) {
	ws := app.SelectedWorkspace()
	if ws == nil || key == "" {
		return
	}
	next := map[string]string{}
	for k, v := range app.WorkspaceEnv.GetUntracked() {
		next[k] = v
	}
	if value != nil {
		next[key] = *value
	} else {
		delete(next, key)
	}
	app.SaveWorkspaceEnv(ws.ID, next, sync)
}

// startScript runs a script of the selected workspace.
func startScript(app *state.AppState, scriptID string) {
	cl, ws := app.Client(), app.SelectedWorkspace()
	if cl == nil || ws == nil {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if _, err := cl.StartScript(ctx, ws.ID, ws.Cwd, scriptID); err != nil {
			app.Scope.Post(func() { app.NotifyError(err.Error()) })
		}
	}()
}

// stopScript stops the run st describes.
func stopScript(app *state.AppState, st protocol.ScriptStatus) {
	cl, ws := app.Client(), app.SelectedWorkspace()
	if cl == nil || ws == nil || st.WorkspaceID != ws.ID {
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := cl.StopScriptRun(ctx, st); err != nil {
			app.Scope.Post(func() { app.NotifyError(err.Error()) })
		}
	}()
}

// scriptsConfigError says, while shown, why the scripts in the workspace's kaji.yaml are not listed.
func scriptsConfigError(cx *core.Scope, app *state.AppState, shown func() bool) core.Node {
	colors := ui.ColorsOf(cx)
	danger := func() core.Color { return theme.StatusDanger(cx.Dark()) }
	return core.Show{
		When: func() bool { return shown() && app.ScriptsError.Get() != "" },
		Then: func(cx *core.Scope) core.Node {
			return core.View{
				TestID: "scripts-config-error",
				Style:  core.Style{CornerRadius: 10, BorderWidth: 1, Padding: core.Symmetric(10, 12), Gap: 6},
				StyleFunc: func() core.Style {
					return core.Style{Background: colors.Surface(), BorderColor: colors.Border()}
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
						Children: []core.Node{
							theme.Icon(lucide.CircleAlert, 14, danger),
							core.View{Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)}, Children: []core.Node{
								theme.Textf(func() string { return locales.ScriptsConfigFailed(cx) }, 13.5, ui.Medium, colors.Text),
							}},
							motion.IconButton{TestID: "scripts-reload", Icon: lucide.RefreshCw, Size: 22, LabelFunc: func() string { return locales.FileReload(cx) }, OnPress: app.ReloadScripts},
						},
					},
					core.Text{
						ContentFunc: app.ScriptsError.Get,
						Selectable:  core.SelectableOn,
						Style:       core.Style{FontFamily: ui.Mono, FontSize: 11.5},
						StyleFunc:   func() core.Style { return core.Style{Color: danger()} },
					},
				},
			}
		},
	}
}

// scriptsPane lists discovered workspace scripts with start/stop controls, allocated ports, live logs,
// and Orca's per-workspace .env environment variable editor (automatically injected into terminals & scripts).
func scriptsPane(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	newEnvKey := core.NewSignal(cx, "")
	newEnvVal := core.NewSignal(cx, "")
	revealEnv := core.NewSignal(cx, false)
	syncDotEnv := core.NewSignal(cx, true)

	sortedEnv := core.NewMemoFunc(cx, func() []envEntry { return envEntries(app.WorkspaceEnv.Get()) }, nil)

	addEnvVar := func() {
		k := strings.TrimSpace(newEnvKey.GetUntracked())
		if k == "" || app.SelectedWorkspace() == nil {
			return
		}
		v := newEnvVal.GetUntracked()
		newEnvKey.Set("")
		newEnvVal.Set("")
		setWorkspaceEnv(app, k, &v, syncDotEnv.GetUntracked())
	}

	page := core.NewSignal(cx, "runbook")
	cx.Effect(func() {
		if page.Get() != "env" {
			revealEnv.Set(false)
		}
	})
	details := toolDetails.Use(cx)
	choose := func(name, model string, title func() string) core.Node {
		selected := func() bool { return page.Get() == name }
		return motion.Button{TestID: "script-" + name, LabelFunc: title, Selected: selected, OnPress: func(core.PressEvent) { page.Set(name) }, Style: core.Style{AlignItems: core.AlignCenter, Gap: 4, Padding: core.Symmetric(6, 12), CornerRadius: 16}, StyleFunc: func() core.Style {
			if selected() {
				return core.Style{Background: ui.Alpha(colors.Accent(), .15)}
			}
			return core.Style{}
		}, Children: []core.Node{motion.Miniature(model, 76, 68), theme.Textf(title, 13, ui.Medium, colors.Text)}}
	}
	entry := func(name string, content core.Node) core.Node {
		return core.View{StyleFunc: func() core.Style {
			if !details() && page.Get() != name {
				return core.Style{Display: core.DisplayNone}
			}
			return core.Style{}
		}, Children: []core.Node{content}}
	}
	return core.Scroll{
		TestID: "pane-scripts",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			core.View{
				Style: core.Style{Padding: core.All(16), Gap: 18},
				Children: []core.Node{
					// Worktree setup status, per-command logs and re-run
					setupSection(cx, app),

					core.Show{When: func() bool { return !details() }, Then: func(cx *core.Scope) core.Node {
						return core.View{Style: core.Style{Direction: core.Row, Wrap: core.Wrap, JustifyContent: core.JustifyCenter, Gap: 14}, Children: []core.Node{
							choose("runbook", "pane-scripts", func() string { return locales.PaneScripts(cx) }),
							choose("env", "flask", func() string { return locales.WsEnvTitle(cx) }),
							choose("secrets", "lockbox", func() string { return locales.SecretsTitle(cx) }),
						}}
					}},
					scriptsConfigError(cx, app, func() bool { return details() || page.Get() == "runbook" }),
					entry("runbook", core.Show{
						When: func() bool { return len(app.WorkspaceScripts.Get()) == 0 },
						Then: func(cx *core.Scope) core.Node {
							return core.Show{
								When: func() bool { return app.ScriptsError.Get() == "" },
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										Style: core.Style{AlignItems: core.AlignCenter, Gap: 8},
										Children: []core.Node{
											motion.Dial(cx, "pane-scripts"),
											theme.Textf(func() string { return locales.ScriptsEmpty(cx) }, 12.5, ui.Regular, colors.Muted),
											motion.Action{
												TestID:   "btn-scripts-configure",
												TextFunc: func() string { return locales.ScriptsConfigure(cx) },
												Icon:     lucide.Sparkles,
												Variant:  ui.ButtonOutline,
												Size:     ui.SizeSmall,
												OnPress:  app.ConfigureScripts,
											},
										},
									}
								},
							}
						},
						Else: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Gap: 10},
								Children: []core.Node{
									core.Each(app.WorkspaceScripts.Get, func(sc protocol.ScriptStatus) string {
										k := sc.WorkspaceID + "/" + sc.ScriptID
										if sc.StartedAt != nil {
											k += sc.StartedAt.Format(time.RFC3339Nano)
										}
										return k
									},
										func(cx *core.Scope, item func() protocol.ScriptStatus, _ func() int) core.Node {
											instance := item()
											hidden := core.NewSignal(cx, false)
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
																					if !item().Running {
																						return core.Style{Background: colors.Faint()}
																					}
																					switch item().Health {
																					case protocol.ScriptHealthPending:
																						return core.Style{Background: theme.DotWarning(cx.Dark())}
																					case protocol.ScriptHealthUnhealthy:
																						return core.Style{Background: theme.DotDanger(cx.Dark())}
																					}
																					return core.Style{Background: theme.DotSuccess(cx.Dark())}
																				},
																			},
																			core.Text{
																				ContentFunc: func() string { return item().Name },
																				Style:       core.Style{FontSize: 13.5, FontWeight: core.FontWeightMedium},
																				StyleFunc:   func() core.Style { return core.Style{Color: colors.Text()} },
																			},
																			core.Show{
																				When: func() bool { return item().Running && item().Health != "" },
																				Then: func(cx *core.Scope) core.Node {
																					return core.View{
																						TestID:   "script-health-" + item().ScriptID,
																						Children: []core.Node{scriptHealthBadge(cx, func() string { return item().Health })},
																					}
																				},
																			},
																			core.Show{
																				When: func() bool { return item().Running && item().Port > 0 },
																				Then: func(cx *core.Scope) core.Node {
																					return motion.Action{
																						TextFunc: func() string { return fmt.Sprintf(":%d", item().Port) },
																						Variant:  ui.ButtonGhost,
																						Size:     ui.SizeSmall,
																						OnPress: func() {
																							app.OpenURLInBrowser(fmt.Sprintf("http://127.0.0.1:%d", item().Port))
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
																			return motion.Action{
																				TextFunc: func() string { return locales.ScriptsStop(cx) },
																				Icon:     lucide.Square,
																				Variant:  ui.ButtonOutline,
																				Size:     ui.SizeSmall,
																				OnPress:  func() { stopScript(app, instance) },
																			}
																		},
																		Else: func(cx *core.Scope) core.Node {
																			return motion.Action{
																				TestID:   "script-run-" + item().ScriptID,
																				TextFunc: func() string { return locales.ScriptsRun(cx) },
																				Icon:     lucide.Play,
																				Variant:  ui.ButtonSecondary,
																				Size:     ui.SizeSmall,
																				OnPress:  func() { startScript(app, item().ScriptID) },
																			}
																		},
																	},
																},
															},
														},
													},
													core.Show{
														When: func() bool { return item().OutputTail != "" }, Then: func(cx *core.Scope) core.Node {
															return motion.Action{TestID: "toggle-script-log-" + instance.ScriptID, Variant: ui.ButtonGhost, Size: ui.SizeSmall, TextFunc: func() string {
																if hidden.Get() {
																	return locales.ShipShowOutput(cx)
																}
																return locales.TerminalDockHide(cx)
															}, OnPress: func() { hidden.Set(!hidden.GetUntracked()) }}
														}},
													core.Show{
														When: func() bool { return !hidden.Get() && item().OutputTail != "" },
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
																	selectableToolLog(cx, func() string { return item().OutputTail }, nil),
																},
															}
														},
													},
												},
											}
										}),
								},
							}
						},
					}),
					entry("env", core.View{
						TestID: "ws-env-section",
						Style:  core.Style{Padding: core.All(14), CornerRadius: 10, BorderWidth: 1, Gap: 10},
						StyleFunc: func() core.Style {
							return core.Style{Background: colors.Surface(), BorderColor: colors.Border()}
						},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Wrap: core.Wrap, Gap: 8},
								Children: []core.Node{
									core.View{
										Style: core.Style{Gap: 2},
										Children: []core.Node{
											theme.Textf(func() string { return locales.WsEnvTitle(cx) }, 14, ui.Semibold, colors.Text),
											theme.Textf(func() string { return locales.WsEnvSubtitle(cx) }, 12, ui.Regular, colors.Muted),
										},
									},
									core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
										Children: []core.Node{
											core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5},
												Children: []core.Node{
													motion.Checkbox{
														LabelFunc: func() string { return locales.WsEnvSyncDisk(cx) },
														Checked:   syncDotEnv.Get,
														OnChange:  syncDotEnv.Set,
													},
													theme.Textf(func() string { return locales.WsEnvSyncDisk(cx) }, 11.5, ui.Regular, colors.Muted),
												},
											},
											motion.IconButton{
												TestID:    "btn-ws-env-reveal",
												Icon:      lucide.Eye,
												Size:      26,
												Selected:  revealEnv.Get,
												LabelFunc: func() string { return locales.ScriptsToggleValues(cx) },
												OnPress:   func() { revealEnv.Update(func(v bool) bool { return !v }) },
											},
										},
									},
								},
							},
							// Existing env key/value rows
							core.Each(sortedEnv.Get, func(e envEntry) string { return e.Key },
								func(cx *core.Scope, item func() envEntry, _ func() int) core.Node {
									e := item()
									return core.View{
										TestID: "ws-env-row-" + e.Key,
										Style: core.Style{
											Direction:      core.Row,
											AlignItems:     core.AlignCenter,
											JustifyContent: core.JustifySpaceBetween,
											Padding:        core.Symmetric(6, 10),
											CornerRadius:   7,
											BorderWidth:    1,
											Gap:            8,
										},
										StyleFunc: func() core.Style {
											return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
										},
										Children: []core.Node{
											core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 10, FlexGrow: 1, MinWidth: core.Pt(0)},
												Children: []core.Node{
													core.Text{
														Content:   e.Key,
														Style:     core.Style{FontFamily: ui.Mono, FontSize: 12, FontWeight: core.FontWeightSemibold},
														StyleFunc: func() core.Style { return core.Style{Color: colors.Text()} },
													},
													core.Text{
														ContentFunc: func() string {
															if revealEnv.Get() {
																return item().Value
															}
															return "••••••••"
														},
														MaxLines:  1,
														Style:     core.Style{FontFamily: ui.Mono, FontSize: 12, FlexShrink: core.Shrink(1)},
														StyleFunc: func() core.Style { return core.Style{Color: colors.Muted()} },
													},
												},
											},
											motion.IconButton{
												Icon:      lucide.Trash,
												Size:      22,
												LabelFunc: func() string { return locales.ActionDelete(cx) },
												OnPress:   func() { setWorkspaceEnv(app, e.Key, nil, syncDotEnv.GetUntracked()) },
											},
										},
									}
								}),
							// Add new variable row
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
								Children: []core.Node{
									core.View{
										Style: core.Style{FlexGrow: 1},
										Children: []core.Node{
											motion.Input{
												TestID:          "ws-env-key-input",
												Value:           newEnvKey.Get,
												OnChange:        newEnvKey.Set,
												PlaceholderFunc: func() string { return locales.WsEnvKeyPlaceholder(cx) },
												LabelFunc:       func() string { return locales.WsEnvKeyPlaceholder(cx) },
											},
										},
									},
									core.View{
										Style: core.Style{FlexGrow: 1},
										Children: []core.Node{
											motion.Input{
												TestID:          "ws-env-val-input",
												Value:           newEnvVal.Get,
												OnChange:        newEnvVal.Set,
												OnSubmit:        func(string) { addEnvVar() },
												PlaceholderFunc: func() string { return locales.WsEnvValPlaceholder(cx) },
												LabelFunc:       func() string { return locales.WsEnvValPlaceholder(cx) },
											},
										},
									},
									motion.Action{
										TestID:   "btn-ws-env-add",
										TextFunc: func() string { return locales.WsEnvAddVar(cx) },
										Icon:     lucide.Plus,
										Variant:  ui.ButtonPrimary,
										Size:     ui.SizeSmall,
										OnPress:  addEnvVar,
									},
								},
							},
						},
					}),
					// Secrets in effect: inherited names locked, the workspace's own replaceable; values are never shown
					entry("secrets", secretsview.Section(cx, app, secretsview.Options{
						TestID: "ws-secrets",
						Scope:  protocol.SecretScopeWorkspace,
						ScopeID: func() string {
							if ws := app.SelectedWorkspace(); ws != nil {
								return ws.ID
							}
							return ""
						},
						Effective: app.WorkspaceSecrets.Get,
					})),
				},
			},
		},
	}
}

// scriptHealthBadge labels a running service's probe state so the colored dot is not the only signal.
func scriptHealthBadge(cx *core.Scope, health func() string) core.Node {
	return motion.Badge{
		TextFunc: func() string {
			switch health() {
			case protocol.ScriptHealthPending:
				return locales.ScriptsHealthPending(cx)
			case protocol.ScriptHealthUnhealthy:
				return locales.ScriptsHealthUnhealthy(cx)
			}
			return locales.ScriptsHealthHealthy(cx)
		},
		VariantFunc: func() ui.BadgeVariant {
			switch health() {
			case protocol.ScriptHealthPending:
				return ui.BadgeWarn
			case protocol.ScriptHealthUnhealthy:
				return ui.BadgeDanger
			}
			return ui.BadgeSuccess
		},
	}
}
