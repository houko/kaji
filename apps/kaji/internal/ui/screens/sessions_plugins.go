package screens

import (
	"context"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// settingsPlugins is Settings → Plugins, which manages daemon-hosted plugins: source install (directory, Git, npm), the global switch, per-plugin status, hooks, settings forms, panels, actions, updates and logs.
func settingsPlugins(cx *core.Scope, app *state.AppState) core.Node {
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
					// The saved path fills the field only while this plugin's settings are still open and nothing was typed meanwhile.
					app.Scope.Post(func() {
						if editingPluginID.GetUntracked() == pluginID && binaryPathInput.GetUntracked() == "" {
							binaryPathInput.Set(bp)
						}
					})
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
				app.NotifyInfo(pid + ": " + locales.ActionSave(cx))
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

	globalOn, globalPressed, globalFailed := PressedSwitch(cx, func() bool { return app.DaemonConfig.Get().PluginsEnabled })
	setGlobal := func(on bool) {
		cl := app.Client()
		if cl == nil {
			return
		}
		globalPressed(on)
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			if err := cl.SetPluginsEnabled(ctx, on); err != nil {
				app.Scope.Post(func() {
					globalFailed()
					app.NotifyError(err.Error())
				})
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

	toggleSwitch := func(cx *core.Scope, item func() protocol.PluginManifest) core.Node {
		checked, pressed, failed := PressedSwitch(cx, func() bool { return item().Enabled })
		return motion.Switch{
			TestID:  "plugin-toggle-" + item().ID,
			Checked: checked,
			OnChange: func(on bool) {
				cl := app.Client()
				if cl == nil {
					return
				}
				pressed(on)
				id := item().ID
				go func() {
					ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
					defer cancel()
					if _, err := cl.TogglePlugin(ctx, id, on); err != nil {
						app.Scope.Post(func() {
							failed()
							app.NotifyError(err.Error())
						})
					}
					app.RefreshAll()
				}()
			},
		}
	}

	pluginList := func(items func() []protocol.PluginManifest, title func() string, testID string, isInstalled bool) core.Node {
		return core.Show{
			When: func() bool { return len(items()) > 0 },
			Then: func(cx *core.Scope) core.Node {
				return motion.FormSection{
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
										motion.Badge{TextFunc: func() string { return item().Metadata["kind"] }},
										core.Show{
											When: func() bool { return item().Metadata["hasSettings"] == "true" },
											Then: func(cx *core.Scope) core.Node {
												return motion.IconButton{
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
								controls = append(controls, toggleSwitch(cx, item))
								if isInstalled {
									controls = append(controls, motion.IconButton{
										TestID:    "plugin-remove-" + item().ID,
										Icon:      lucide.Trash,
										Size:      26,
										LabelFunc: func() string { return locales.SessionDelete(cx) },
										OnPress: func() {
											cl := app.Client()
											if cl == nil {
												return
											}
											id := item().ID
											if detailPluginID.GetUntracked() == id {
												detailPluginID.Set("")
											}
											// An open settings form of the removed plugin would otherwise stay, falling back to the binary path form once the plugin is gone.
											if editingPluginID.GetUntracked() == id {
												editingPluginID.Set("")
											}
											go func() {
												ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
												defer cancel()
												if err := cl.RemovePlugin(ctx, id); err != nil {
													app.Scope.Post(func() { app.NotifyError(err.Error()) })
												}
												app.RefreshAll()
											}()
										},
									})
								}
								return motion.FormRow{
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

	compact := compactMemo(cx)
	return core.View{
		TestID: "settings-plugins",
		Style:  core.Style{Gap: 20},
		Children: []core.Node{
			motion.FormSection{
				TitleFunc: func() string { return locales.SettingsPluginInstall(cx) },
				Children: []core.Node{
					settingItem(cx, app, "plugins.install", core.View{
						Style: core.Style{Direction: core.Row, Gap: 8, Padding: core.All(12)},
						StyleFunc: func() core.Style {
							if compact.Get() {
								return core.Style{Wrap: core.Wrap}
							}
							return core.Style{}
						},
						Children: []core.Node{
							core.View{
								Style: core.Style{FlexGrow: 1},
								StyleFunc: func() core.Style {
									if compact.Get() {
										return core.Style{MinWidth: core.Pt(200)}
									}
									return core.Style{}
								},
								Children: []core.Node{
									motion.Input{
										TestID:          "plugin-dir-input",
										Value:           sourceInput.Get,
										OnChange:        sourceInput.Set,
										PlaceholderFunc: func() string { return locales.PluginsSourcePlaceholder(cx) },
										LabelFunc:       func() string { return locales.PluginsSourceLabel(cx) },
										OnSubmit:        func(string) { installSource() },
									},
								},
							},
							motion.Action{
								TestID:   "plugin-install-btn",
								TextFunc: func() string { return locales.SettingsPluginInstall(cx) },
								Variant:  ui.ButtonPrimary,
								Busy:     installing.Get,
								OnPress:  installSource,
							},
						},
					}),
					hostValues{app, []core.Node{settingItem(cx, app, "plugins.enabled", motion.FormRow{
						TitleFunc:  func() string { return locales.PluginsGlobalTitle(cx) },
						DetailFunc: func() string { return locales.PluginsGlobalDetail(cx) },
						Control: motion.Switch{
							TestID:    "plugin-global-switch",
							LabelFunc: func() string { return locales.PluginsGlobalTitle(cx) },
							Checked:   globalOn,
							OnChange:  setGlobal,
						},
					})}},
				},
			},
			core.Show{
				When: func() bool { return len(app.Plugins.Get()) == 0 },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Padding: core.All(24), AlignItems: core.AlignCenter},
						Children: []core.Node{
							theme.Textf(func() string { return locales.SettingsPluginEmpty(cx) }, 13, ui.Regular, colors.Muted),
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
					return motion.FormSection{
						TitleFunc: func() string { return locales.PluginsSettingsTitle(cx) + " · " + id },
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, Padding: core.All(12)},
								Children: []core.Node{
									core.View{
										Style: core.Style{FlexGrow: 1},
										Children: []core.Node{
											motion.Input{
												TestID:          "plugin-settings-binary-input",
												Value:           binaryPathInput.Get,
												OnChange:        binaryPathInput.Set,
												PlaceholderFunc: func() string { return locales.PluginsBinaryPath(cx) },
												LabelFunc:       func() string { return locales.PluginsBinaryPath(cx) },
											},
										},
									},
									motion.Action{
										TestID:   "plugin-settings-save-btn",
										TextFunc: func() string { return locales.ActionSave(cx) },
										Variant:  ui.ButtonPrimary,
										Size:     ui.SizeSmall,
										OnPress:  savePluginSettings,
									},
									motion.Action{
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
	}
}

// PressedSwitch is the value of a switch the daemon owns: after a press it shows the pressed value until actual agrees, so a second press before the daemon's answer flips the switch back instead of repeating the first. failed hands the switch back to actual when the request did not go through.
func PressedSwitch(cx *core.Scope, actual func() bool) (checked func() bool, pressed func(bool), failed func()) {
	want := core.NewSignal[*bool](cx, nil)
	cx.Effect(func() {
		if w := want.Get(); w != nil && *w == actual() {
			cx.Untrack(func() { want.Set(nil) })
		}
	})
	checked = func() bool {
		if w := want.Get(); w != nil {
			return *w
		}
		return actual()
	}
	return checked, func(on bool) { want.Set(&on) }, func() { want.Set(nil) }
}
