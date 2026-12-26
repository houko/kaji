package modals

import (
	"fmt"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm-ai/kaji/apps/kaji/internal/state"
	formdata "github.com/yldm-ai/kaji/apps/kaji/internal/ui/modals/forms"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/motion"
	sheetui "github.com/yldm-ai/kaji/apps/kaji/internal/ui/phone/sheets"
	"github.com/yldm-ai/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm-ai/kaji/apps/kaji/locales"
	"github.com/yldm-ai/kaji/packages/protocol"
)

func newBotDialog(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	nameVal := core.NewSignal(cx, "")
	handleVal := core.NewSignal(cx, "")
	purposeVal := core.NewSignal(cx, "")
	providerVal := core.NewSignal(cx, "")
	permVal := core.NewSignal(cx, string(protocol.BotPermAsk))
	catFilter := core.NewSignal(cx, "all")
	importDir := core.NewSignal(cx, "")
	importReply := core.NewSignal(cx, "")

	cx.Effect(func() {
		if app.Bots.NewBotOpen.Get() {
			cx.Untrack(func() {
				cfg := app.DaemonConfig.GetUntracked()
				permVal.Set(string(cfg.Bots.EffectivePermissionMode()))
				defProv := strings.TrimSpace(cfg.DefaultProvider)
				all := app.Providers.GetUntracked()
				// A default this computer does not offer is no choice of the list.
				if !slices.ContainsFunc(all, func(p protocol.ProviderSnapshotEntry) bool { return p.Enabled && p.Provider == defProv }) {
					if i := slices.IndexFunc(all, func(p protocol.ProviderSnapshotEntry) bool {
						return p.Enabled && p.Status == protocol.ProviderStatusReady
					}); i >= 0 {
						defProv = all[i].Provider
					}
				}
				providerVal.Set(defProv)
			})
		}
	})

	filteredTemplates := core.NewMemoFunc(cx, func() []protocol.BotTemplate {
		cat := catFilter.Get()
		all := app.Bots.Templates.Get()
		if cat == "" || cat == "all" {
			return all
		}
		var out []protocol.BotTemplate
		for _, t := range all {
			if strings.EqualFold(t.Category, cat) {
				out = append(out, t)
			}
		}
		return out
	}, nil)

	tabBtn := func(id string, labelFn func() string) core.Node {
		active := func() bool { return app.Bots.NewBotTab.Get() == id }
		return motion.Button{
			TestID:    "new-bot-tab-" + id,
			LabelFunc: labelFn,
			OnPress:   func(core.PressEvent) { app.Bots.NewBotTab.Set(id) },
			Style:     core.Style{Padding: core.Symmetric(6, 12), CornerRadius: 8, BorderWidth: 1},
			StyleFunc: func() core.Style {
				if active() {
					return core.Style{Background: colors.Now().Selection, BorderColor: colors.Accent(), Color: colors.Text()}
				}
				return core.Style{Background: colors.Inset(), BorderColor: colors.Line(), Color: colors.Muted()}
			},
			Children: []core.Node{
				core.Text{ContentFunc: labelFn, Style: core.Style{FontSize: 12.5, FontWeight: core.FontWeightMedium}},
			},
		}
	}

	catBtn := func(id string, labelFn func() string) core.Node {
		active := func() bool { return catFilter.Get() == id }
		return motion.Button{
			TestID:    "bot-template-cat-" + id,
			LabelFunc: labelFn,
			OnPress:   func(core.PressEvent) { catFilter.Set(id) },
			Style:     core.Style{Padding: core.Symmetric(4, 10), CornerRadius: 12, BorderWidth: 1},
			StyleFunc: func() core.Style {
				if active() {
					return core.Style{Background: colors.Accent(), BorderColor: colors.Accent(), Color: colors.OnAccent()}
				}
				return core.Style{Background: colors.Inset(), BorderColor: colors.Line(), Color: colors.Muted()}
			},
			Children: []core.Node{
				core.Text{ContentFunc: labelFn, Style: core.Style{FontSize: 12}},
			},
		}
	}

	providers := func() []ui.Option[string] {
		var opts []ui.Option[string]
		for _, p := range app.Providers.Get() {
			if !p.Enabled {
				continue
			}
			lbl := p.Label
			if lbl == "" {
				lbl = p.Provider
			}
			opts = append(opts, ui.Option[string]{Value: p.Provider, Label: lbl})
		}
		return opts
	}
	permissions := func() []ui.Option[string] {
		return []ui.Option[string]{
			{Value: string(protocol.BotPermAsk), Label: locales.BotsPermAsk(cx)},
			{Value: string(protocol.BotPermAcceptEdits), Label: locales.BotsPermAcceptEdits(cx)},
			{Value: string(protocol.BotPermAuto), Label: locales.BotsPermAuto(cx)},
			{Value: string(protocol.BotPermFull), Label: locales.BotsPermFull(cx)},
		}
	}
	useTemplate := func(cur protocol.BotTemplate) {
		name, line, _ := formdata.LocalizedTemplateText(cx, cur)
		app.Bots.CreateBot(protocol.BotCreateRequest{
			TemplateID:     cur.ID,
			Name:           name,
			Purpose:        line,
			Provider:       strings.TrimSpace(providerVal.GetUntracked()),
			PermissionMode: protocol.BotPermissionMode(permVal.GetUntracked()),
		}, nil)
	}
	create := func() {
		name := strings.TrimSpace(nameVal.GetUntracked())
		if name == "" {
			return
		}
		app.Bots.CreateBot(protocol.BotCreateRequest{
			Name:           name,
			Handle:         strings.TrimSpace(handleVal.GetUntracked()),
			Purpose:        strings.TrimSpace(purposeVal.GetUntracked()),
			Provider:       strings.TrimSpace(providerVal.GetUntracked()),
			PermissionMode: protocol.BotPermissionMode(permVal.GetUntracked()),
		}, func(protocol.Bot) {
			nameVal.Set("")
			handleVal.Set("")
			purposeVal.Set("")
		})
	}
	scanImport := func() { app.Bots.ScanImport(importDir.GetUntracked(), importReply.GetUntracked()) }
	applyImport := func() {
		// Read the plan at press time: a re-scan replaces it while this preview stays mounted.
		plan := app.Bots.ImportPlan.GetUntracked()
		if plan == nil {
			return
		}
		app.Bots.ApplyImport(protocol.BotImportApplyRequest{
			SourceDir:   plan.SourceDir,
			PastedReply: importReply.GetUntracked(),
			Provider:    strings.TrimSpace(providerVal.GetUntracked()),
		})
	}

	if cx.Env().Idiom() == core.IdiomPhone {
		return sheetui.NewBotSheet(cx, app, sheetui.NewBotForm{
			Name: nameVal, Handle: handleVal, Purpose: purposeVal, Provider: providerVal, Permission: permVal,
			Category: catFilter, ImportDir: importDir, ImportReply: importReply,
			Templates: filteredTemplates.Get, Providers: providers, Permissions: permissions,
			Use: useTemplate, Create: create, Scan: scanImport, Apply: applyImport,
		})
	}
	return motion.Dialog{
		TestID:    "new-bot-dialog",
		Open:      app.Bots.NewBotOpen.Get,
		TitleFunc: func() string { return locales.BotsNewBot(cx) },
		StyleFunc: func() core.Style {
			if w := cx.Env().Window().Width; w > 0 && w >= theme.CompactBreakpoint {
				return core.Style{Width: core.Pt(min(640, w-40))}
			}
			return core.Style{}
		},
		OnOpenChange: func(open bool, _ base.Reason) {
			app.Bots.NewBotOpen.Set(open)
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Gap: 12, Width: core.Pct(100), MinWidth: core.Pt(0)},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6},
								Children: []core.Node{
									tabBtn("templates", func() string { return locales.BotsModalTabTemplates(cx) }),
									tabBtn("scratch", func() string { return locales.BotsModalTabScratch(cx) }),
									tabBtn("import", func() string { return locales.BotsModalTabImport(cx) }),
								},
							},
							core.Show{
								When: func() bool { return len(app.Providers.Get()) > 0 },
								Then: func(cx *core.Scope) core.Node {
									return motion.Select[string]{
										TestID:      "new-bot-provider",
										Value:       providerVal.Get,
										OnChange:    providerVal.Set,
										OptionsFunc: providers,
									}
								},
							},
						},
					},

					// Tab 1: 24 Built-in Templates
					motion.Reveal{
						When: func() bool { return app.Bots.NewBotTab.Get() == "templates" },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Gap: 10, Width: core.Pct(100), MinWidth: core.Pt(0)},
								Children: []core.Node{
									core.View{
										Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6},
										Children: []core.Node{
											catBtn("all", func() string { return locales.BotsTemplateCatAll(cx) }),
											catBtn("coding", func() string { return locales.BotsTemplateCatCoding(cx) }),
											catBtn("releases", func() string { return locales.BotsTemplateCatReleases(cx) }),
											catBtn("support", func() string { return locales.BotsTemplateCatSupport(cx) }),
											catBtn("planning", func() string { return locales.BotsTemplateCatPlanning(cx) }),
											catBtn("ops", func() string { return locales.BotsTemplateCatOps(cx) }),
										},
									},
									core.Scroll{
										Style: core.Style{MaxHeight: core.Pt(380), Width: core.Pct(100)},
										Children: []core.Node{
											core.View{
												Style: core.Style{Gap: 8, Width: core.Pct(100), MinWidth: core.Pt(0), Padding: core.Edges{Right: 4}},
												Children: []core.Node{
													core.Each(filteredTemplates.Get, func(t protocol.BotTemplate) string { return t.ID },
														func(cx *core.Scope, item func() protocol.BotTemplate, _ func() int) core.Node {
															tpl := item()
															return core.View{
																TestID: "bot-template-card-" + tpl.ID,
																Style: core.Style{
																	Width:        core.Pct(100),
																	MinWidth:     core.Pt(0),
																	Padding:      core.Edges{Top: 10, Right: 12, Bottom: 10, Left: 12},
																	CornerRadius: 10,
																	BorderWidth:  1,
																	Gap:          6,
																},
																StyleFunc: func() core.Style {
																	return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
																},
																Children: []core.Node{
																	core.View{
																		Style: core.Style{Direction: core.Row, AlignItems: core.AlignStart, JustifyContent: core.JustifySpaceBetween, Gap: 10, Width: core.Pct(100), MinWidth: core.Pt(0)},
																		Children: []core.Node{
																			core.View{
																				Style: core.Style{Gap: 2, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
																				Children: []core.Node{
																					core.Text{
																						ContentFunc: func() string {
																							name, _, _ := formdata.LocalizedTemplateText(cx, item())
																							return name
																						},
																						Style:     core.Style{FontSize: 13.5, FontWeight: core.FontWeightSemibold},
																						StyleFunc: theme.Colored(colors.Text),
																					},
																					core.Text{
																						ContentFunc: func() string {
																							_, line, _ := formdata.LocalizedTemplateText(cx, item())
																							return line
																						},
																						Style:     core.Style{FontSize: 12},
																						StyleFunc: theme.Colored(colors.Muted),
																					},
																				},
																			},
																			core.View{
																				Style: core.Style{FlexShrink: core.NoShrink},
																				Children: []core.Node{
																					motion.Action{
																						TestID:   "bot-template-use-" + tpl.ID,
																						TextFunc: func() string { return locales.BotsTemplateUse(cx) },
																						Variant:  ui.ButtonPrimary,
																						Size:     ui.SizeSmall,
																						Busy:     app.Bots.Busy.Get,
																						OnPress:  func() { useTemplate(item()) },
																					},
																				},
																			},
																		},
																	},
																	core.Text{
																		ContentFunc: func() string {
																			_, _, detail := formdata.LocalizedTemplateText(cx, item())
																			return detail
																		},
																		Style:     core.Style{FontSize: 11.5},
																		StyleFunc: theme.Colored(colors.Faint),
																	},
																},
															}
														}),
												},
											},
										},
									},
								},
							}
						},
					},

					// Tab 2: Start from scratch
					motion.Reveal{
						When: func() bool { return app.Bots.NewBotTab.Get() == "scratch" },
						Then: func(cx *core.Scope) core.Node {
							fieldLabel := func(fn func() string) core.Node {
								return core.Text{
									ContentFunc: fn,
									Style:       core.Style{FontSize: 12, FontWeight: core.FontWeightMedium},
									StyleFunc:   theme.Colored(colors.Muted),
								}
							}
							return core.View{
								Style: core.Style{Gap: 10, Width: core.Pct(100), MinWidth: core.Pt(0)},
								Children: []core.Node{
									core.View{
										Style: core.Style{Gap: 4},
										Children: []core.Node{
											fieldLabel(func() string { return locales.BotsFieldName(cx) }),
											motion.Input{
												TestID:          "new-bot-name",
												Value:           nameVal.Get,
												OnChange:        nameVal.Set,
												PlaceholderFunc: func() string { return locales.BotsFieldName(cx) },
												LabelFunc:       func() string { return locales.BotsFieldName(cx) },
											},
										},
									},
									core.View{
										Style: core.Style{Gap: 4},
										Children: []core.Node{
											fieldLabel(func() string { return locales.BotsFieldHandle(cx) }),
											motion.Input{
												TestID:          "new-bot-handle",
												Value:           handleVal.Get,
												OnChange:        handleVal.Set,
												PlaceholderFunc: func() string { return locales.BotsHandlePlaceholder(cx) },
												LabelFunc:       func() string { return locales.BotsFieldHandle(cx) },
											},
										},
									},
									core.View{
										Style: core.Style{Gap: 4},
										Children: []core.Node{
											fieldLabel(func() string { return locales.BotsFieldPurpose(cx) }),
											motion.Input{
												TestID:          "new-bot-purpose",
												Value:           purposeVal.Get,
												OnChange:        purposeVal.Set,
												Multiline:       true,
												PlaceholderFunc: func() string { return locales.BotsFieldPurpose(cx) },
												LabelFunc:       func() string { return locales.BotsFieldPurpose(cx) },
												Style:           core.Style{MinHeight: core.Pt(70)},
											},
										},
									},
									core.View{
										Style: core.Style{Gap: 4},
										Children: []core.Node{
											fieldLabel(func() string { return locales.BotsPermissionMode(cx) }),
											motion.Select[string]{
												TestID:      "new-bot-permission",
												Value:       permVal.Get,
												OnChange:    permVal.Set,
												OptionsFunc: permissions,
											},
										},
									},
									core.View{
										Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 8},
										Children: []core.Node{
											motion.Action{
												TextFunc: func() string { return locales.ActionCancel(cx) },
												Variant:  ui.ButtonGhost,
												Size:     ui.SizeSmall,
												OnPress:  func() { app.Bots.NewBotOpen.Set(false) },
											},
											motion.Action{
												TestID:   "new-bot-create-submit",
												TextFunc: func() string { return locales.BotsNewBot(cx) },
												Variant:  ui.ButtonPrimary,
												Size:     ui.SizeSmall,
												Busy:     app.Bots.Busy.Get,
												OnPress:  create,
											},
										},
									},
								},
							}
						},
					},

					// Tab 3: Safe Import from folder
					motion.Reveal{
						When: func() bool { return app.Bots.NewBotTab.Get() == "import" },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Gap: 10, Width: core.Pct(100), MinWidth: core.Pt(0)},
								Children: []core.Node{
									core.View{
										Style: core.Style{Gap: 4},
										Children: []core.Node{
											core.Text{
												ContentFunc: func() string { return locales.BotsFieldFolder(cx) },
												Style:       core.Style{FontSize: 12, FontWeight: core.FontWeightMedium},
												StyleFunc:   theme.Colored(colors.Muted),
											},
											core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
												Children: []core.Node{
													core.View{
														Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
														Children: []core.Node{
															motion.Input{
																TestID:          "bot-import-dir",
																Value:           importDir.Get,
																OnChange:        importDir.Set,
																PlaceholderFunc: func() string { return locales.BotsFieldFolder(cx) },
																LabelFunc:       func() string { return locales.BotsFieldFolder(cx) },
															},
														},
													},
													core.View{
														Style: core.Style{FlexShrink: core.NoShrink},
														Children: []core.Node{
															motion.Action{
																TestID:   "bot-import-scan-btn",
																TextFunc: func() string { return locales.BotsImportScan(cx) },
																Variant:  ui.ButtonSecondary,
																Size:     ui.SizeSmall,
																Busy:     app.Bots.Busy.Get,
																OnPress:  scanImport,
															},
														},
													},
												},
											},
										},
									},
									motion.Input{
										TestID:          "bot-import-reply",
										Value:           importReply.Get,
										OnChange:        importReply.Set,
										Multiline:       true,
										PlaceholderFunc: func() string { return locales.BotsImportReplyPlaceholder(cx) },
										Style:           core.Style{MinHeight: core.Pt(64)},
									},
									core.Show{
										When: func() bool { return app.Bots.ImportPlan.Get() != nil },
										Then: func(cx *core.Scope) core.Node {
											return core.View{
												TestID: "bot-import-preview",
												Style:  core.Style{Padding: core.All(12), CornerRadius: 10, BorderWidth: 1, Gap: 8},
												StyleFunc: func() core.Style {
													return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
												},
												Children: []core.Node{
													core.Text{
														ContentFunc: func() string {
															p := app.Bots.ImportPlan.Get()
															if p == nil {
																return ""
															}
															return fmt.Sprintf("%s (@%s) · %s: %d · %s: %d (%s: %d, %s: %d)",
																p.SuggestedName, p.SuggestedHandle,
																locales.BotsImportComesOver(cx), len(p.ComesOver),
																locales.BotsImportStaysBehind(cx), len(p.StaysBehind),
																locales.BotsImportSkippedSecrets(cx), p.SkippedSecrets,
																locales.BotsImportRedactedLines(cx), p.RedactedLines)
														},
														Style:     core.Style{FontSize: 12.5, FontWeight: core.FontWeightMedium},
														StyleFunc: theme.Colored(colors.Text),
													},
													core.View{
														Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd},
														Children: []core.Node{
															motion.Action{
																TestID:   "bot-import-apply-btn",
																TextFunc: func() string { return locales.BotsImportApply(cx) },
																Variant:  ui.ButtonPrimary,
																Size:     ui.SizeSmall,
																Busy:     app.Bots.Busy.Get,
																OnPress:  applyImport,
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
				},
			},
		},
	}
}

func newBotGroupDialog(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	nameVal := core.NewSignal(cx, "")
	descVal := core.NewSignal(cx, "")
	routingVal := core.NewSignal(cx, string(protocol.BotGroupRoutingLead))
	leadVal := core.NewSignal(cx, "")
	selectedIDs := core.NewSignalFunc(cx, []string(nil), nil)

	toggleMember := func(botID string) {
		cur := append([]string(nil), selectedIDs.GetUntracked()...)
		if idx := slices.Index(cur, botID); idx >= 0 {
			cur = slices.Delete(cur, idx, idx+1)
			if leadVal.GetUntracked() == botID {
				leadVal.Set("")
			}
		} else {
			cur = append(cur, botID)
		}
		selectedIDs.Set(cur)
	}

	leadOptions := func() []ui.Option[string] {
		opts := []ui.Option[string]{{Value: "", Label: locales.BotsGroupLeadAuto(cx)}}
		sel := selectedIDs.Get()
		for _, b := range app.Bots.Bots.Get() {
			if slices.Contains(sel, b.ID) {
				opts = append(opts, ui.Option[string]{Value: b.ID, Label: fmt.Sprintf("%s (@%s)", b.Name, b.Handle)})
			}
		}
		return opts
	}

	routings := func() []ui.Option[string] {
		return []ui.Option[string]{
			{Value: string(protocol.BotGroupRoutingAuto), Label: locales.BotsGroupRoutingAuto(cx)},
			{Value: string(protocol.BotGroupRoutingLead), Label: locales.BotsGroupRoutingLead(cx)},
			{Value: string(protocol.BotGroupRoutingAll), Label: locales.BotsGroupRoutingAll(cx)},
			{Value: string(protocol.BotGroupRoutingMentionOnly), Label: locales.BotsGroupRoutingMentionOnly(cx)},
		}
	}
	// leads is whether one of the members can be named to answer first.
	leads := func() bool {
		return routingVal.Get() == string(protocol.BotGroupRoutingLead) && len(selectedIDs.Get()) > 0
	}
	create := func() {
		name := strings.TrimSpace(nameVal.GetUntracked())
		if name == "" {
			return
		}
		app.Bots.CreateGroup(protocol.BotGroup{
			Name:         name,
			Description:  strings.TrimSpace(descVal.GetUntracked()),
			MemberBotIDs: selectedIDs.GetUntracked(),
			RoutingMode:  protocol.BotGroupRoutingMode(routingVal.GetUntracked()),
			LeadBotID:    leadVal.GetUntracked(),
		})
		nameVal.Set("")
		descVal.Set("")
		routingVal.Set(string(protocol.BotGroupRoutingLead))
		leadVal.Set("")
		selectedIDs.Set(nil)
	}

	if cx.Env().Idiom() == core.IdiomPhone {
		return sheetui.NewBotGroupSheet(cx, app, sheetui.NewBotGroupForm{
			Name: nameVal, Purpose: descVal, Routing: routingVal, Lead: leadVal, Members: selectedIDs.Get,
			Toggle: toggleMember, Routings: routings, LeadOptions: leadOptions, Leads: leads, Create: create,
		})
	}
	return motion.Dialog{
		TestID:    "new-bot-group-dialog",
		Open:      app.Bots.NewBotGroupOpen.Get,
		TitleFunc: func() string { return locales.BotsGroupCreateTitle(cx) },
		StyleFunc: func() core.Style {
			if w := cx.Env().Window().Width; w > 0 && w >= theme.CompactBreakpoint {
				return core.Style{Width: core.Pt(min(520, w-40))}
			}
			return core.Style{}
		},
		OnOpenChange: func(open bool, _ base.Reason) {
			app.Bots.NewBotGroupOpen.Set(open)
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Gap: 10, Width: core.Pct(100), MinWidth: core.Pt(0)},
				Children: []core.Node{
					core.View{
						Style: core.Style{Gap: 4},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string { return locales.BotsFieldName(cx) },
								Style:       core.Style{FontSize: 12, FontWeight: core.FontWeightMedium},
								StyleFunc:   theme.Colored(colors.Muted),
							},
							motion.Input{
								TestID:          "new-bot-group-name",
								Value:           nameVal.Get,
								OnChange:        nameVal.Set,
								PlaceholderFunc: func() string { return locales.BotsFieldName(cx) },
								LabelFunc:       func() string { return locales.BotsFieldName(cx) },
							},
						},
					},
					core.View{
						Style: core.Style{Gap: 4},
						Children: []core.Node{
							core.Text{
								ContentFunc: func() string { return locales.BotsFieldPurpose(cx) },
								Style:       core.Style{FontSize: 12, FontWeight: core.FontWeightMedium},
								StyleFunc:   theme.Colored(colors.Muted),
							},
							motion.Input{
								TestID:          "new-bot-group-desc",
								Value:           descVal.Get,
								OnChange:        descVal.Set,
								PlaceholderFunc: func() string { return locales.BotsFieldPurpose(cx) },
								LabelFunc:       func() string { return locales.BotsFieldPurpose(cx) },
							},
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 10},
						Children: []core.Node{
							core.View{
								Style: core.Style{Gap: 4, FlexGrow: 1, MinWidth: core.Pt(180)},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string { return locales.BotsGroupRoutingLabel(cx) },
										Style:       core.Style{FontSize: 12, FontWeight: core.FontWeightMedium},
										StyleFunc:   theme.Colored(colors.Muted),
									},
									motion.Select[string]{
										TestID:      "new-bot-group-routing",
										Value:       routingVal.Get,
										OptionsFunc: routings,
										OnChange:    routingVal.Set,
									},
								},
							},
							core.Show{
								When: leads,
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										Style: core.Style{Gap: 4, FlexGrow: 1, MinWidth: core.Pt(180)},
										Children: []core.Node{
											core.Text{
												ContentFunc: func() string { return locales.BotsGroupLeadLabel(cx) },
												Style:       core.Style{FontSize: 12, FontWeight: core.FontWeightMedium},
												StyleFunc:   theme.Colored(colors.Muted),
											},
											motion.Select[string]{
												TestID:      "new-bot-group-lead",
												Value:       leadVal.Get,
												OptionsFunc: leadOptions,
												OnChange:    leadVal.Set,
											},
										},
									}
								},
							},
						},
					},
					core.Text{
						ContentFunc: func() string { return locales.BotsGroupMembers(cx) },
						Style:       core.Style{FontSize: 12, FontWeight: core.FontWeightSemibold},
						StyleFunc:   theme.Colored(colors.Muted),
					},
					core.Show{
						When: func() bool { return len(app.Bots.Bots.Get()) == 0 },
						Then: func(cx *core.Scope) core.Node {
							return core.Text{
								ContentFunc: func() string { return locales.BotsNoBotsYet(cx) },
								Style:       core.Style{FontSize: 12.5},
								StyleFunc:   theme.Colored(colors.Muted),
							}
						},
						Else: func(cx *core.Scope) core.Node {
							return core.Scroll{
								Style: core.Style{MaxHeight: core.Pt(240), Width: core.Pct(100)},
								Children: []core.Node{
									core.View{
										Style: core.Style{Gap: 5},
										Children: []core.Node{
											core.Each(app.Bots.Bots.Get, func(b protocol.Bot) string { return b.ID },
												func(cx *core.Scope, item func() protocol.Bot, _ func() int) core.Node {
													b0 := item()
													checked := func() bool { return slices.Contains(selectedIDs.Get(), item().ID) }
													return motion.Button{
														TestID:    "bot-group-member-" + b0.Handle,
														LabelFunc: func() string { return item().Name },
														OnPress:   func(core.PressEvent) { toggleMember(item().ID) },
														Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Symmetric(7, 10), CornerRadius: 8, BorderWidth: 1, Gap: 8},
														StyleFunc: func() core.Style {
															if checked() {
																return core.Style{Background: colors.Now().Selection, BorderColor: colors.Accent(), Color: colors.Text()}
															}
															return core.Style{Background: colors.Inset(), BorderColor: colors.Line(), Color: colors.Muted()}
														},
														Children: []core.Node{
															core.View{
																Style: core.Style{Gap: 2, FlexGrow: 1, MinWidth: core.Pt(0)},
																Children: []core.Node{
																	core.View{
																		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
																		Children: []core.Node{
																			core.Text{ContentFunc: func() string { return item().Name }, MaxLines: 1, Style: core.Style{FontSize: 13, FontWeight: core.FontWeightMedium}},
																			core.Text{ContentFunc: func() string { return "@" + item().Handle }, MaxLines: 1, Style: core.Style{FontSize: 11.5}, StyleFunc: theme.Colored(colors.Faint)},
																		},
																	},
																	core.Show{
																		When: func() bool { return strings.TrimSpace(item().Purpose) != "" },
																		Then: func(cx *core.Scope) core.Node {
																			return core.Text{
																				ContentFunc: func() string { return item().Purpose },
																				MaxLines:    1,
																				Style:       core.Style{FontSize: 11.5},
																				StyleFunc:   theme.Colored(colors.Faint),
																			}
																		},
																	},
																},
															},
															core.Text{
																ContentFunc: func() string {
																	if checked() {
																		return "✓"
																	}
																	return ""
																},
																Style: core.Style{FontSize: 13, FontWeight: core.FontWeightSemibold, FlexShrink: core.NoShrink},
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
					core.View{
						Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 8},
						Children: []core.Node{
							motion.Action{
								TextFunc: func() string { return locales.ActionCancel(cx) },
								Variant:  ui.ButtonGhost,
								Size:     ui.SizeSmall,
								OnPress:  func() { app.Bots.NewBotGroupOpen.Set(false) },
							},
							motion.Action{
								TestID:   "new-bot-group-submit",
								TextFunc: func() string { return locales.BotsNewGroup(cx) },
								Variant:  ui.ButtonPrimary,
								Size:     ui.SizeSmall,
								OnPress:  create,
							},
						},
					},
				},
			},
		},
	}
}
