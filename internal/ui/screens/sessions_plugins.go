package screens

import (
	"context"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/locales"
	"github.com/yldm/kaji/pkg/protocol"
)

// SessionsScreen displays historical provider sessions (Claude Code, Codex, etc.) ready to resume.
func SessionsScreen(cx *core.Scope, app *state.AppState) core.Node {
	return core.View{
		TestID: "screen-sessions",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			screenHeader(cx, app, lucide.ClockFading, func() string { return locales.SessionsTitle(cx) },
				ui.IconButton{
					Icon:      lucide.RefreshCw,
					LabelFunc: func() string { return locales.ExplorerRefresh(cx) },
					OnPress:   app.RefreshAll,
				}),
			core.Show{
				When: func() bool { return len(app.Sessions.Get()) == 0 },
				Then: func(cx *core.Scope) core.Node {
					return centeredEmpty(cx, lucide.ClockFading, func() string { return locales.SessionsEmpty(cx) }, nil)
				},
				Else: func(cx *core.Scope) core.Node {
					return core.Scroll{
						Style: core.Style{FlexGrow: 1},
						Children: []core.Node{
							core.View{
								Style: core.Style{Padding: core.All(24), AlignItems: core.AlignCenter},
								Children: []core.Node{
									core.View{
										Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(720)},
										Children: []core.Node{
											ui.FormSection{
												TitleFunc: func() string { return locales.SessionsTitle(cx) },
												Children: []core.Node{
													core.Each(app.Sessions.Get, func(s protocol.ProviderSessionSummary) string { return s.Provider + ":" + s.SessionID },
														func(cx *core.Scope, item func() protocol.ProviderSessionSummary, _ func() int) core.Node {
															s := item()
															return ui.FormRow{
																Title:  s.Title,
																Detail: s.Provider + " · " + s.UpdatedAt.Format("2006-01-02 15:04"),
																Control: ui.Button{
																	TextFunc: func() string { return locales.SessionsResume(cx) },
																	Variant:  ui.ButtonOutline,
																	Size:     ui.SizeSmall,
																	OnPress: func() {
																		cl := app.Client()
																		if cl == nil {
																			return
																		}
																		wsID := app.SelectedWorkspaceID.GetUntracked()
																		go func() {
																			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
																			defer cancel()
																			ag, err := cl.CreateAgent(ctx, protocol.CreateAgentRequest{
																				WorkspaceID: wsID,
																				Cwd:         s.Cwd,
																				Config:      protocol.AgentConfig{Provider: s.Provider, Title: s.Title},
																				ResumeFrom:  &protocol.AgentPersistenceHandle{Provider: s.Provider, SessionID: s.SessionID},
																			})
																			if err != nil {
																				app.Scope.Post(func() { app.NotifyError(err.Error()) })
																				return
																			}
																			app.Scope.Post(func() {
																				app.SelectAgent(ag.ID)
																				app.ActiveNav.Set(state.NavWorkspace)
																			})
																			app.RefreshAll()
																		}()
																	},
																},
															}
														}),
												},
											},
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

// PluginsScreen manages daemon-hosted plugins (directory install, toggle, remove, plugin settings, slash commands).
func PluginsScreen(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	dirInput := core.NewSignal(cx, "")
	editingPluginID := core.NewSignal(cx, "")
	binaryPathInput := core.NewSignal(cx, "")

	openPluginSettings := func(pluginID string) {
		if editingPluginID.GetUntracked() == pluginID {
			editingPluginID.Set("")
			return
		}
		editingPluginID.Set(pluginID)
		binaryPathInput.Set("")
		cl := app.Client()
		if cl == nil {
			return
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			if vals, err := cl.GetPluginSettings(ctx, pluginID); err == nil {
				if bp, _ := vals["binaryPath"].(string); bp != "" {
					app.Scope.Post(func() { binaryPathInput.Set(bp) })
				}
			}
		}()
	}

	savePluginSettings := func() {
		cl := app.Client()
		pid := editingPluginID.GetUntracked()
		if cl == nil || pid == "" {
			return
		}
		bp := strings.TrimSpace(binaryPathInput.GetUntracked())
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
			defer cancel()
			if err := cl.SavePluginSettings(ctx, pid, map[string]any{"binaryPath": bp}); err != nil {
				app.Scope.Post(func() { app.NotifyError(err.Error()) })
				return
			}
			app.Scope.Post(func() {
				editingPluginID.Set("")
				app.NotifyInfo(pid + ": saved")
			})
		}()
	}

	installDir := func() {
		cl := app.Client()
		p := strings.TrimSpace(dirInput.GetUntracked())
		if cl == nil || p == "" {
			return
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if _, err := cl.InstallPluginDir(ctx, p); err != nil {
				app.Scope.Post(func() { app.NotifyError(err.Error()) })
				return
			}
			app.Scope.Post(func() {
				dirInput.Set("")
				app.NotifyInfo("Installed plugin")
			})
			app.RefreshAll()
		}()
	}

	return core.View{
		TestID: "screen-plugins",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			screenHeader(cx, app, lucide.Puzzle, func() string { return locales.NavPlugins(cx) }, nil),
			core.Scroll{
				Style: core.Style{FlexGrow: 1},
				Children: []core.Node{
					core.View{
						Style: core.Style{Padding: core.All(24), AlignItems: core.AlignCenter},
						Children: []core.Node{
							core.View{
								Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(720), Gap: 20},
								Children: []core.Node{
									ui.FormSection{
										TitleFunc: func() string { return locales.SettingsPluginInstall(cx) },
										Children: []core.Node{
											core.View{
												Style: core.Style{Direction: core.Row, Gap: 8, Padding: core.All(12)},
												Children: []core.Node{
													core.View{
														Style: core.Style{FlexGrow: 1},
														Children: []core.Node{
															ui.Input{
																TestID:      "plugin-dir-input",
																Value:       dirInput.Get,
																OnChange:    dirInput.Set,
																Placeholder: "/path/to/plugin-directory",
																Label:       "Plugin directory",
															},
														},
													},
													ui.Button{
														TestID:   "plugin-install-btn",
														TextFunc: func() string { return locales.SettingsPluginInstall(cx) },
														Variant:  ui.ButtonPrimary,
														OnPress:  installDir,
													},
												},
											},
										},
									},
									core.Show{
										When: func() bool { return editingPluginID.Get() != "" },
										Then: func(cx *core.Scope) core.Node {
											return ui.FormSection{
												TitleFunc: func() string {
													return locales.PluginsSettingsTitle(cx) + " · " + editingPluginID.Get()
												},
												Children: []core.Node{
													core.View{
														Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.All(12)},
														Children: []core.Node{
															core.View{
																Style: core.Style{FlexGrow: 1},
																Children: []core.Node{
																	ui.Input{
																		TestID:          "plugin-settings-binary-input",
																		Value:           binaryPathInput.Get,
																		OnChange:        binaryPathInput.Set,
																		PlaceholderFunc: func() string { return locales.PluginsBinaryPath(cx) },
																		LabelFunc:       func() string { return locales.PluginsBinaryPath(cx) },
																	},
																},
															},
															ui.Button{
																TestID:   "plugin-settings-save-btn",
																TextFunc: func() string { return locales.ActionSave(cx) },
																Variant:  ui.ButtonPrimary,
																Size:     ui.SizeSmall,
																OnPress:  savePluginSettings,
															},
															ui.Button{
																TextFunc: func() string { return locales.ActionCancel(cx) },
																Variant:  ui.ButtonGhost,
																Size:     ui.SizeSmall,
																OnPress:  func() { editingPluginID.Set("") },
															},
														},
													},
												},
											}
										},
									},
									core.Show{
										When: func() bool { return len(app.Plugins.Get()) == 0 },
										Then: func(cx *core.Scope) core.Node {
											return core.View{
												Style: core.Style{Padding: core.All(24), AlignItems: core.AlignCenter},
												Children: []core.Node{
													ui.Textf(func() string { return locales.SettingsPluginEmpty(cx) }, 13, ui.Regular, colors.Muted),
												},
											}
										},
										Else: func(cx *core.Scope) core.Node {
											return ui.FormSection{
												TitleFunc: func() string { return locales.NavPlugins(cx) },
												Children: []core.Node{
													core.Each(app.Plugins.Get, func(p protocol.PluginManifest) string { return p.ID },
														func(cx *core.Scope, item func() protocol.PluginManifest, _ func() int) core.Node {
															return ui.FormRow{
																TitleFunc: func() string { return item().Name + " v" + item().Version },
																DetailFunc: func() string {
																	p := item()
																	if kind := p.Metadata["kind"]; kind != "" {
																		return "[" + kind + "] " + p.Description
																	}
																	return p.Description
																},
																Control: core.View{
																	Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
																	Children: []core.Node{
																		ui.Badge{TextFunc: func() string {
																			if k := item().Metadata["kind"]; k != "" {
																				return k
																			}
																			return item().Source
																		}},
																		core.Show{
																			When: func() bool { return item().Metadata["hasSettings"] == "true" },
																			Then: func(cx *core.Scope) core.Node {
																				return ui.IconButton{
																					TestID:    "plugin-settings-" + item().ID,
																					Icon:      lucide.Settings,
																					Size:      26,
																					LabelFunc: func() string { return locales.PluginsSettingsTitle(cx) },
																					OnPress:   func() { openPluginSettings(item().ID) },
																				}
																			},
																		},
																		ui.Switch{
																			Checked: func() bool { return item().Enabled },
																			OnChange: func(on bool) {
																				cl := app.Client()
																				if cl == nil {
																					return
																				}
																				id := item().ID
																				go func() {
																					ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
																					defer cancel()
																					_, _ = cl.TogglePlugin(ctx, id, on)
																					app.RefreshAll()
																				}()
																			},
																		},
																		core.Show{
																			When: func() bool { return item().Source != "builtin" },
																			Then: func(cx *core.Scope) core.Node {
																				return ui.IconButton{
																					Icon:      lucide.Trash,
																					Size:      26,
																					LabelFunc: func() string { return locales.AgentDelete(cx) },
																					OnPress: func() {
																						cl := app.Client()
																						if cl == nil {
																							return
																						}
																						id := item().ID
																						go func() {
																							ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
																							defer cancel()
																							_ = cl.RemovePlugin(ctx, id)
																							app.RefreshAll()
																						}()
																					},
																				}
																			},
																		},
																	},
																},
															}
														}),
												},
											}
										},
									},
								},
							},
						},
					},
				},
			},
		},
	}
}
