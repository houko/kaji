package screens

import (
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// providerDetailDialog shows one provider's enablement, model curation, catalog refresh, update check/update, diagnostics and removal (Paseo provider-settings/internal/provider-detail.tsx).
// providerActions are the provider list's install and custom-path actions, which a phone reaches from the provider's details instead of its row.
type providerActions struct {
	install    func(id string)
	editBinary func(id string)
}

func providerDetailDialog(cx *core.Scope, app *state.AppState, providerID *core.Signal[string], actions providerActions) core.Node {
	compact := compactMemo(cx)
	inventory := func() bool { return relayInventory.Use(cx) || compact.Get() }
	colors := ui.ColorsOf(cx)
	busy := core.NewSignal(cx, "")
	failure := core.NewSignal(cx, "")
	success := core.NewSignal(cx, "")
	diagnostic := core.NewSignal(cx, "")
	check := core.NewSignal[*protocol.ProviderUpdateCheck](cx, nil)

	entry := func() *protocol.ProviderSnapshotEntry { return app.ProviderByID(providerID.Get()) }
	isKajiAgent := func() bool { p := entry(); return p != nil && p.IsKajiAgent() }
	isNSGoBot := func() bool { p := entry(); return p != nil && p.IsNSGoBot() }
	needsNoProgram := func() bool { p := entry(); return p != nil && p.NeedsNoProgram() }
	// report puts the error of an action, or none as it starts, in place of what the last one said.
	report := func(err string) {
		failure.Set(err)
		success.Set("")
	}
	begin := func(action string) {
		busy.Set(action)
		report("")
	}
	reset := func() {
		busy.Set("")
		report("")
		diagnostic.Set("")
		check.Set(nil)
	}
	close := func() {
		providerID.Set("")
		reset()
	}
	isShown := func(modelID string) bool {
		p := entry()
		if p == nil {
			return false
		}
		if len(p.ShownModels) == 0 {
			return true
		}
		for _, id := range p.ShownModels {
			if id == modelID {
				return true
			}
		}
		return false
	}
	toggleShown := func(modelID string, on bool) {
		p := entry()
		if p == nil {
			return
		}
		var next []string
		for _, m := range p.Models {
			shown := isShown(m.ID)
			if m.ID == modelID {
				shown = on
			}
			if shown {
				next = append(next, m.ID)
			}
		}
		if len(next) == len(p.Models) {
			next = nil
		}
		id := p.Provider
		app.SaveProviderConf(id, func(c *protocol.ProviderUserConf) { c.ShownModels = next })
	}
	versionDetail := func() string {
		p := entry()
		if p == nil {
			return ""
		}
		parts := []string{}
		if p.Extends != "" {
			name := p.Extends
			if b := app.ProviderByID(name); b != nil && b.Label != "" {
				name = b.Label
			}
			parts = append(parts, locales.ProviderBasedOn(cx, name))
		}
		if p.BinaryPath != "" {
			parts = append(parts, tildePath(p.BinaryPath))
		}
		if p.Version != "" {
			parts = append(parts, p.Version)
		}
		if len(parts) == 0 {
			return p.Description
		}
		return strings.Join(parts, " · ")
	}
	updateText := func() string {
		c := check.Get()
		if c == nil {
			if p := entry(); p != nil && p.UpdateAvailable {
				return locales.ProviderUpdateAvailable(cx, p.LatestVersion)
			}
			return ""
		}
		switch c.Status {
		case "available":
			return locales.ProviderUpdateAvailable(cx, c.LatestVersion)
		case "current":
			return locales.ProviderUpToDate(cx)
		default:
			return locales.ProviderUpdateUnknown(cx) + ": " + c.Message
		}
	}
	canUpdate := func() bool {
		if c := check.Get(); c != nil {
			return c.CanUpdate && c.Status == "available"
		}
		p := entry()
		return p != nil && p.UpdateAvailable
	}

	actionButton := func(testID string, icon func() *core.SVG, text func() string, onPress func()) core.Node {
		return motion.Action{
			TestID:   testID,
			Icon:     icon,
			TextFunc: text,
			Variant:  ui.ButtonOutline,
			Size:     ui.SizeSmall,
			Disabled: func() bool { return busy.Get() != "" },
			OnPress:  onPress,
		}
	}

	return motion.Dialog{
		TestID: "provider-detail-dialog",
		StyleFunc: func() core.Style {
			if w := cx.Env().Window().Width; w > 0 && w >= theme.CompactBreakpoint {
				return core.Style{Width: core.Pt(min(540, w-40))}
			}
			return core.Style{}
		},
		Open: func() bool { return providerID.Get() != "" && entry() != nil },
		TitleFunc: func() string {
			if p := entry(); p != nil && p.Label != "" {
				return p.Label
			}
			return providerID.Get()
		},
		DescriptionFunc: versionDetail,
		OnOpenChange: func(open bool, _ base.Reason) {
			if !open {
				close()
			}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Gap: 12},
				Children: []core.Node{
					motion.FormSection{
						Children: []core.Node{
							motion.FormRow{
								TitleFunc: func() string { return locales.ProviderEnabled(cx) },
								Control: motion.Switch{
									TestID:  "provider-enabled-switch",
									Checked: func() bool { p := entry(); return p != nil && p.Enabled },
									OnChange: func(on bool) {
										id := providerID.GetUntracked()
										app.SaveProviderConf(id, func(c *protocol.ProviderUserConf) { c.Disabled = !on })
									},
								},
							},
							core.Show{
								When: func() bool { return updateText() != "" },
								Then: func(cx *core.Scope) core.Node {
									return motion.FormRow{
										TitleFunc: updateText,
										Control: core.Show{
											When: canUpdate,
											Then: func(cx *core.Scope) core.Node {
												return motion.Action{
													TestID:   "provider-update-btn",
													Icon:     lucide.Download,
													TextFunc: func() string { return locales.ProviderUpdateRun(cx) },
													Variant:  ui.ButtonPrimary,
													Size:     ui.SizeSmall,
													Disabled: func() bool { return busy.Get() != "" },
													OnPress: func() {
														id := providerID.GetUntracked()
														begin("update")
														app.UpdateProviderCLI(id, func(res protocol.ProviderUpdateResult, err error) {
															busy.Set("")
															diagnostic.Set(res.Output)
															if err != nil {
																report(err.Error())
																return
															}
															check.Set(nil)
															success.Set(locales.ProviderUpToDate(cx))
														})
													},
												}
											},
										},
									}
								},
							},
						},
					},
					core.Show{
						When: isKajiAgent,
						Then: func(cx *core.Scope) core.Node {
							return kajiAgentServiceForm(cx, app, providerID.GetUntracked(), busy, report)
						},
					},
					core.Show{
						When: isNSGoBot,
						Then: func(cx *core.Scope) core.Node {
							return nsgoBotForm(cx, app, providerID.GetUntracked(), busy, report)
						},
					},
					core.Show{
						When: func() bool { p := entry(); return p != nil && p.AccountDir != "" },
						Then: func(cx *core.Scope) core.Node {
							return agentAccount(cx, app, *app.ProviderByID(providerID.GetUntracked()), busy, begin, report)
						},
					},
					core.Show{
						When: func() bool { p := entry(); return p != nil && protocol.ProviderAccountEnv(p.Provider) != "" },
						Then: func(cx *core.Scope) core.Node {
							return agentAccountForm(cx, app, providerID.GetUntracked(), busy, report, func(provider string) {
								reset()
								providerID.Set(provider)
							})
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6},
						Children: []core.Node{
							core.Show{
								When: func() bool { p := entry(); return inventory() && p != nil && p.InstallCommand != "" },
								Then: func(cx *core.Scope) core.Node {
									return actionButton("provider-detail-install-btn", lucide.Download, func() string { return locales.ProviderInstallRun(cx) }, func() {
										id := providerID.GetUntracked()
										close()
										actions.install(id)
									})
								},
							},
							core.Show{
								When: func() bool { return inventory() && !needsNoProgram() },
								Then: func(cx *core.Scope) core.Node {
									return actionButton("provider-detail-binary-btn", lucide.Settings, func() string { return locales.ProviderCustomBinary(cx) }, func() {
										id := providerID.GetUntracked()
										close()
										actions.editBinary(id)
									})
								},
							},
							actionButton("provider-refresh-btn", lucide.RefreshCw, func() string { return locales.ProviderRefresh(cx) }, func() {
								id := providerID.GetUntracked()
								begin("refresh")
								app.RefreshProviderCatalog(id, func(err error) {
									busy.Set("")
									if err != nil {
										report(err.Error())
									}
								})
							}),
							core.Show{
								When: func() bool { return !needsNoProgram() },
								Then: func(cx *core.Scope) core.Node {
									return actionButton("provider-check-update-btn", lucide.Download, func() string { return locales.ProviderCheckUpdate(cx) }, func() {
										id := providerID.GetUntracked()
										begin("check")
										app.CheckProviderUpdate(id, func(c protocol.ProviderUpdateCheck, err error) {
											busy.Set("")
											if err != nil {
												report(err.Error())
												return
											}
											check.Set(&c)
										})
									})
								},
							},
							actionButton("provider-diagnostic-btn", lucide.Stethoscope, func() string { return locales.ProviderDiagnostic(cx) }, func() {
								id := providerID.GetUntracked()
								begin("diagnostic")
								app.LoadProviderDiagnostic(id, func(d protocol.ProviderDiagnostic, err error) {
									busy.Set("")
									if err != nil {
										report(err.Error())
										return
									}
									diagnostic.Set(d.Text)
								})
							}),
							core.Show{
								When: func() bool { p := entry(); return p != nil && p.Source == "custom" },
								Then: func(cx *core.Scope) core.Node {
									return motion.Action{
										TestID:   "provider-remove-btn",
										Icon:     lucide.Trash,
										TextFunc: func() string { return locales.ProviderRemove(cx) },
										Variant:  ui.ButtonDanger,
										Size:     ui.SizeSmall,
										OnPress: func() {
											id := providerID.GetUntracked()
											close()
											app.RemoveProvider(id)
										},
									}
								},
							},
							core.Show{
								When: func() bool { return busy.Get() != "" },
								Then: func(cx *core.Scope) core.Node { return ui.Spinner{Size: 14} },
							},
						},
					},
					core.Show{
						When: func() bool { return failure.Get() != "" || entry() != nil && entry().CatalogError != "" },
						Then: func(cx *core.Scope) core.Node {
							return theme.Textf(func() string {
								if s := failure.Get(); s != "" {
									return s
								}
								if p := entry(); p != nil {
									return p.CatalogError
								}
								return ""
							}, 12, ui.Regular, colors.Danger)
						},
					},
					core.Show{
						When: func() bool { return success.Get() != "" },
						Then: func(cx *core.Scope) core.Node {
							return theme.Textf(success.Get, 12, ui.Regular, func() core.Color { return theme.StatusSuccess(cx.Dark()) })
						},
					},
					core.Show{
						When: func() bool { return strings.TrimSpace(diagnostic.Get()) != "" },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Gap: 4},
								Children: []core.Node{
									core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
										Children: []core.Node{
											theme.Textf(func() string { return locales.ProviderDiagnostic(cx) }, 12, ui.Medium, colors.Muted),
											motion.IconButton{
												TestID:    "provider-diagnostic-copy",
												Icon:      lucide.Copy,
												Size:      24,
												LabelFunc: func() string { return locales.ActionCopy(cx) },
												OnPress:   func() { cx.SetClipboard(diagnostic.GetUntracked()) },
											},
										},
									},
									core.Scroll{
										TestID:    "provider-diagnostic-output",
										Style:     core.Style{MaxHeight: core.Pt(180), Padding: core.All(8), CornerRadius: 6, BorderWidth: 1},
										StyleFunc: func() core.Style { return core.Style{Background: colors.Inset(), BorderColor: colors.Line()} },
										Children:  []core.Node{core.Text{ContentFunc: diagnostic.Get, Style: core.Style{FontFamily: ui.Mono, FontSize: 11.5}}},
									},
								},
							}
						},
					},
					core.Show{
						When: func() bool { p := entry(); return p != nil && len(p.Models) > 0 },
						Then: func(cx *core.Scope) core.Node {
							return motion.FormSection{
								TitleFunc: func() string { return locales.ProviderShownModels(cx) },
								Children: []core.Node{
									core.Scroll{
										Style: core.Style{MaxHeight: core.Pt(240)},
										Children: []core.Node{
											core.Each(func() []protocol.AgentModelDefinition {
												if p := entry(); p != nil {
													return p.Models
												}
												return nil
											}, func(m protocol.AgentModelDefinition) string { return m.ID },
												func(cx *core.Scope, item func() protocol.AgentModelDefinition, _ func() int) core.Node {
													return motion.FormRow{
														TitleFunc: func() string { return item().Label },
														DetailFunc: func() string {
															// Every bot has one model, always under the same ID.
															if isNSGoBot() {
																return ""
															}
															return item().ID
														},
														Control: motion.Checkbox{
															TestID:    "provider-model-" + item().ID,
															LabelFunc: func() string { return item().Label },
															Checked:   func() bool { return isShown(item().ID) },
															OnChange:  func(on bool) { toggleShown(item().ID, on) },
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
			},
		},
		Footer: []core.Node{
			motion.Action{
				TestID:   "provider-detail-close",
				TextFunc: func() string { return locales.ActionClose(cx) },
				Variant:  ui.ButtonGhost,
				Size:     ui.SizeSmall,
				OnPress:  close,
			},
		},
	}
}

// acpCatalogDialog lists the ACP agent presets and adds one as a provider (Paseo packages/app/src/data/acp-provider-catalog.ts). setUp opens the settings of an added provider that cannot run without them.
func acpCatalogDialog(cx *core.Scope, app *state.AppState, open *core.Signal[bool], setUp func(id string)) core.Node {
	colors := ui.ColorsOf(cx)
	entries := core.NewSignalFunc(cx, []protocol.ACPCatalogEntry(nil), nil)
	filter := core.NewSignal(cx, "")
	adding := core.NewSignal(cx, "")
	load := func() {
		app.LoadACPCatalog(func(list []protocol.ACPCatalogEntry, err error) {
			if err != nil {
				app.NotifyError(err.Error())
				return
			}
			entries.Set(list)
		})
	}
	cx.Effect(func() {
		if open.Get() {
			cx.Untrack(load)
		}
	})
	visible := func() []protocol.ACPCatalogEntry {
		q := strings.ToLower(strings.TrimSpace(filter.Get()))
		var out []protocol.ACPCatalogEntry
		for _, e := range entries.Get() {
			if q == "" || strings.Contains(strings.ToLower(e.Title+" "+e.ID+" "+e.Description), q) {
				out = append(out, e)
			}
		}
		return out
	}
	return motion.Dialog{
		TestID: "acp-catalog-dialog",
		StyleFunc: func() core.Style {
			if w := cx.Env().Window().Width; w > 0 && w >= theme.CompactBreakpoint {
				return core.Style{Width: core.Pt(min(560, w-40))}
			}
			return core.Style{}
		},
		Open:      open.Get,
		TitleFunc: func() string { return locales.AcpCatalogTitle(cx) },
		OnOpenChange: func(o bool, _ base.Reason) {
			open.Set(o)
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Gap: 10},
				Children: []core.Node{
					motion.Input{
						TestID:          "acp-catalog-filter",
						Value:           filter.Get,
						OnChange:        filter.Set,
						PlaceholderFunc: func() string { return locales.AcpCatalogFilter(cx) },
						LabelFunc:       func() string { return locales.AcpCatalogFilter(cx) },
					},
					core.Scroll{
						Style: core.Style{MaxHeight: core.Pt(420)},
						Children: []core.Node{
							motion.FormSection{
								Children: []core.Node{
									core.Each(visible, func(e protocol.ACPCatalogEntry) string { return e.ID },
										func(cx *core.Scope, item func() protocol.ACPCatalogEntry, _ func() int) core.Node {
											return motion.FormRow{
												TitleFunc:  func() string { return item().Title },
												DetailFunc: func() string { return item().Description },
												Below: core.Show{
													When: func() bool { return len(item().Command) > 0 },
													Then: func(cx *core.Scope) core.Node {
														return core.Text{
															ContentFunc: func() string { return strings.Join(item().Command, " ") },
															MaxLines:    1,
															Style:       core.Style{FontFamily: ui.Mono, FontSize: 11},
															StyleFunc:   func() core.Style { return core.Style{Color: colors.Muted()} },
														}
													},
												},
												Control: motion.Action{
													TestID: "acp-catalog-add-" + item().ID,
													TextFunc: func() string {
														if item().Added {
															return locales.AcpCatalogAdded(cx)
														}
														return locales.AcpCatalogAdd(cx)
													},
													Variant:  ui.ButtonOutline,
													Size:     ui.SizeSmall,
													Disabled: func() bool { return item().Added || adding.Get() != "" },
													OnPress: func() {
														id, needsSetup := item().ID, item().Extends != ""
														adding.Set(id)
														app.AddACPPreset(id, func(err error) {
															adding.Set("")
															if err != nil {
																app.NotifyError(err.Error())
																return
															}
															if needsSetup {
																open.Set(false)
																setUp(id)
																return
															}
															load()
														})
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
		Footer: []core.Node{
			motion.Action{
				TestID:   "acp-catalog-close",
				TextFunc: func() string { return locales.ActionClose(cx) },
				Variant:  ui.ButtonGhost,
				Size:     ui.SizeSmall,
				OnPress:  func() { open.Set(false) },
			},
		},
	}
}
