package screens

import (
	"context"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/internal/state"
	"github.com/yldm/kaji/internal/ui/theme"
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
																Leading: theme.ProviderMark{Provider: s.Provider, Extends: app.ProviderExtends(s.Provider), Size: 18},
																Title:   s.Title,
																Detail:  s.Provider + " · " + s.UpdatedAt.Format("2006-01-02 15:04"),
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

// PluginsScreen manages daemon-hosted plugins: source install (directory, Git, npm), the global switch, per-plugin status, settings forms, panels, actions, updates and logs.
func PluginsScreen(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	sourceInput := core.NewSignal(cx, "")
	installing := core.NewSignal(cx, false)
	editingPluginID := core.NewSignal(cx, "")
	detailPluginID := core.NewSignal(cx, "")
	binaryPathInput := core.NewSignal(cx, "")

	openPluginSettings := func(pluginID string) {
		if editingPluginID.GetUntracked() == pluginID {
			editingPluginID.Set("")
			return
		}
		editingPluginID.Set(pluginID)
		binaryPathInput.Set("")
		if p, ok := findPlugin(app, pluginID); ok && len(p.Settings) > 0 {
			return
		}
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
	openDetail := func(pluginID string) {
		if detailPluginID.GetUntracked() == pluginID {
			detailPluginID.Set("")
			return
		}
		detailPluginID.Set(pluginID)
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

	installSource := func() {
		cl := app.Client()
		src := strings.TrimSpace(sourceInput.GetUntracked())
		if cl == nil || src == "" || installing.GetUntracked() {
			return
		}
		installing.Set(true)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
			defer cancel()
			_, err := cl.InstallPluginSource(ctx, protocol.PluginSourceInstallRequest{Source: src})
			app.Scope.Post(func() {
				installing.Set(false)
				if err != nil {
					app.NotifyError(err.Error())
					return
				}
				sourceInput.Set("")
				app.NotifyInfo(locales.PluginsInstalledToast(cx))
			})
			app.RefreshAll()
		}()
	}

	setGlobal := func(on bool) {
		cl := app.Client()
		if cl == nil {
			return
		}
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			if err := cl.SetPluginsEnabled(ctx, on); err != nil {
				app.Scope.Post(func() { app.NotifyError(err.Error()) })
			}
			app.RefreshAll()
		}()
	}

	installed := func() []protocol.PluginManifest {
		var out []protocol.PluginManifest
		for _, p := range app.Plugins.Get() {
			if p.Source != "builtin" {
				out = append(out, p)
			}
		}
		return out
	}
	builtins := func() []protocol.PluginManifest {
		var out []protocol.PluginManifest
		for _, p := range app.Plugins.Get() {
			if p.Source == "builtin" {
				out = append(out, p)
			}
		}
		return out
	}

	toggleSwitch := func(item func() protocol.PluginManifest) core.Node {
		return ui.Switch{
			TestID:  "plugin-toggle-" + item().ID,
			Checked: func() bool { return item().Enabled },
			OnChange: func(on bool) {
				cl := app.Client()
				if cl == nil {
					return
				}
				id := item().ID
				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
					defer cancel()
					_, _ = cl.TogglePlugin(ctx, id, on)
					app.RefreshAll()
				}()
			},
		}
	}

	pluginList := func(items func() []protocol.PluginManifest, title func() string, testID string, isInstalled bool) core.Node {
		return core.Show{
			When: func() bool { return len(items()) > 0 },
			Then: func(cx *core.Scope) core.Node {
				return ui.FormSection{
					TestID:    testID,
					TitleFunc: title,
					Children: []core.Node{
						core.Each(items, func(p protocol.PluginManifest) string { return p.ID },
							func(cx *core.Scope, item func() protocol.PluginManifest, _ func() int) core.Node {
								controls := []core.Node{}
								if isInstalled {
									controls = append(controls, pluginRowControls(cx, app, item, func(id string) bool { return detailPluginID.Get() == id }, openDetail, openPluginSettings)...)
								} else {
									controls = append(controls,
										ui.Badge{TextFunc: func() string { return item().Metadata["kind"] }},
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
									)
								}
								controls = append(controls, toggleSwitch(item))
								if isInstalled {
									controls = append(controls, ui.IconButton{
										TestID:    "plugin-remove-" + item().ID,
										Icon:      lucide.Trash,
										Size:      26,
										LabelFunc: func() string { return locales.AgentDelete(cx) },
										OnPress: func() {
											cl := app.Client()
											if cl == nil {
												return
											}
											id := item().ID
											if detailPluginID.GetUntracked() == id {
												detailPluginID.Set("")
											}
											go func() {
												ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
												defer cancel()
												_ = cl.RemovePlugin(ctx, id)
												app.RefreshAll()
											}()
										},
									})
								}
								return ui.FormRow{
									TitleFunc: func() string { return item().Name + " v" + item().Version },
									DetailFunc: func() string {
										p := item()
										if p.StatusError != "" {
											return p.StatusError
										}
										return p.Description
									},
									Control: core.View{
										Style:    core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
										Children: controls,
									},
								}
							}),
					},
				}
			},
		}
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
								Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(760), Gap: 20},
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
																TestID:          "plugin-dir-input",
																Value:           sourceInput.Get,
																OnChange:        sourceInput.Set,
																PlaceholderFunc: func() string { return locales.PluginsSourcePlaceholder(cx) },
																LabelFunc:       func() string { return locales.PluginsSourceLabel(cx) },
																OnSubmit:        func(string) { installSource() },
															},
														},
													},
													ui.Button{
														TestID:   "plugin-install-btn",
														TextFunc: func() string { return locales.SettingsPluginInstall(cx) },
														Variant:  ui.ButtonPrimary,
														Busy:     installing.Get,
														OnPress:  installSource,
													},
												},
											},
											ui.FormRow{
												TitleFunc:  func() string { return locales.PluginsGlobalTitle(cx) },
												DetailFunc: func() string { return locales.PluginsGlobalDetail(cx) },
												Control: ui.Switch{
													TestID:    "plugin-global-switch",
													LabelFunc: func() string { return locales.PluginsGlobalTitle(cx) },
													Checked:   func() bool { return app.DaemonConfig.Get().PluginsEnabled },
													OnChange:  setGlobal,
												},
											},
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
									},
									pluginList(installed, func() string { return locales.PluginsInstalledSection(cx) }, "plugins-installed", true),
									core.Each(func() []string { return singleKey(editingPluginID.Get()) }, func(k string) string { return k },
										func(cx *core.Scope, key func() string, _ func() int) core.Node {
											id := key()
											if p, ok := findPlugin(app, id); ok && len(p.Settings) > 0 {
												return pluginSettingsForm(cx, app, id, func() { editingPluginID.Set("") })
											}
											return ui.FormSection{
												TitleFunc: func() string { return locales.PluginsSettingsTitle(cx) + " · " + id },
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
										}),
									core.Each(func() []string { return singleKey(detailPluginID.Get()) }, func(k string) string { return k },
										func(cx *core.Scope, key func() string, _ func() int) core.Node {
											return pluginDetail(cx, app, key())
										}),
									pluginList(builtins, func() string { return locales.PluginsBuiltinSection(cx) }, "plugins-builtin", false),
								},
							},
						},
					},
				},
			},
		},
	}
}
