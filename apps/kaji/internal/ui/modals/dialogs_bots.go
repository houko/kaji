package modals

import (
	"fmt"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/apps/kaji/internal/state"
	"github.com/yldm/kaji/apps/kaji/locales"
	"github.com/yldm/kaji/packages/protocol"
)

func newBotDialog(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	nameVal := core.NewSignal(cx, "")
	handleVal := core.NewSignal(cx, "")
	purposeVal := core.NewSignal(cx, "")
	permVal := core.NewSignal(cx, string(protocol.BotPermAsk))
	catFilter := core.NewSignal(cx, "all")
	importDir := core.NewSignal(cx, "")
	importReply := core.NewSignal(cx, "")

	cx.Effect(func() {
		if app.Bots.NewBotOpen.Get() {
			cx.Untrack(func() {
				permVal.Set(string(app.DaemonConfig.GetUntracked().Bots.EffectivePermissionMode()))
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
		return base.Button{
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
		return base.Button{
			TestID:    "bot-template-cat-" + id,
			LabelFunc: labelFn,
			OnPress:   func(core.PressEvent) { catFilter.Set(id) },
			Style:     core.Style{Padding: core.Symmetric(4, 10), CornerRadius: 12, BorderWidth: 1},
			StyleFunc: func() core.Style {
				if active() {
					return core.Style{Background: colors.Accent(), BorderColor: colors.Accent(), Color: core.RGB(0xffffff)}
				}
				return core.Style{Background: colors.Inset(), BorderColor: colors.Line(), Color: colors.Muted()}
			},
			Children: []core.Node{
				core.Text{ContentFunc: labelFn, Style: core.Style{FontSize: 12}},
			},
		}
	}

	return ui.Dialog{
		TestID:    "new-bot-dialog",
		Open:      app.Bots.NewBotOpen.Get,
		TitleFunc: func() string { return locales.BotsNewBot(cx) },
		Style:     core.Style{Width: core.Pt(640)},
		OnOpenChange: func(open bool, _ base.Reason) {
			app.Bots.NewBotOpen.Set(open)
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Gap: 12, Width: core.Pct(100), MinWidth: core.Pt(0)},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6},
						Children: []core.Node{
							tabBtn("templates", func() string { return locales.BotsModalTabTemplates(cx) }),
							tabBtn("scratch", func() string { return locales.BotsModalTabScratch(cx) }),
							tabBtn("import", func() string { return locales.BotsModalTabImport(cx) }),
						},
					},

					// Tab 1: 24 Built-in Templates
					core.Show{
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
																					core.Text{Content: tpl.Name, Style: core.Style{FontSize: 13.5, FontWeight: core.FontWeightSemibold}, StyleFunc: ui.Colored(colors.Text)},
																					core.Text{Content: tpl.Line, Style: core.Style{FontSize: 12}, StyleFunc: ui.Colored(colors.Muted)},
																				},
																			},
																			core.View{
																				Style: core.Style{FlexShrink: core.NoShrink},
																				Children: []core.Node{
																					ui.Button{
																						TestID:   "bot-template-use-" + tpl.ID,
																						TextFunc: func() string { return locales.BotsTemplateUse(cx) },
																						Variant:  ui.ButtonPrimary,
																						Size:     ui.SizeSmall,
																						Busy:     app.Bots.Busy.Get,
																						OnPress: func() {
																							app.Bots.CreateBot(protocol.BotCreateRequest{
																								TemplateID:     tpl.ID,
																								PermissionMode: protocol.BotPermissionMode(permVal.GetUntracked()),
																							}, nil)
																						},
																					},
																				},
																			},
																		},
																	},
																	core.Text{
																		Content:   fmt.Sprintf("%s · %s", tpl.Watches, tpl.Reports),
																		Style:     core.Style{FontSize: 11.5},
																		StyleFunc: ui.Colored(colors.Faint),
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
					core.Show{
						When: func() bool { return app.Bots.NewBotTab.Get() == "scratch" },
						Then: func(cx *core.Scope) core.Node {
							fieldLabel := func(fn func() string) core.Node {
								return core.Text{
									ContentFunc: fn,
									Style:       core.Style{FontSize: 12, FontWeight: core.FontWeightMedium},
									StyleFunc:   ui.Colored(colors.Muted),
								}
							}
							return core.View{
								Style: core.Style{Gap: 10, Width: core.Pct(100), MinWidth: core.Pt(0)},
								Children: []core.Node{
									core.View{
										Style: core.Style{Gap: 4},
										Children: []core.Node{
											fieldLabel(func() string { return locales.BotsFieldName(cx) }),
											ui.Input{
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
											ui.Input{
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
											ui.Input{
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
											ui.Select[string]{
												TestID:   "new-bot-permission",
												Value:    permVal.Get,
												OnChange: permVal.Set,
												Options: []ui.Option[string]{
													{Value: string(protocol.BotPermAsk), Label: locales.BotsPermAsk(cx)},
													{Value: string(protocol.BotPermAcceptEdits), Label: locales.BotsPermAcceptEdits(cx)},
													{Value: string(protocol.BotPermAuto), Label: locales.BotsPermAuto(cx)},
													{Value: string(protocol.BotPermFull), Label: locales.BotsPermFull(cx)},
												},
											},
										},
									},
									core.View{
										Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 8},
										Children: []core.Node{
											ui.Button{
												TextFunc: func() string { return locales.ActionCancel(cx) },
												Variant:  ui.ButtonGhost,
												Size:     ui.SizeSmall,
												OnPress:  func() { app.Bots.NewBotOpen.Set(false) },
											},
											ui.Button{
												TestID:   "new-bot-create-submit",
												TextFunc: func() string { return locales.BotsNewBot(cx) },
												Variant:  ui.ButtonPrimary,
												Size:     ui.SizeSmall,
												Busy:     app.Bots.Busy.Get,
												OnPress: func() {
													name := strings.TrimSpace(nameVal.GetUntracked())
													if name == "" {
														return
													}
													app.Bots.CreateBot(protocol.BotCreateRequest{
														Name:           name,
														Handle:         strings.TrimSpace(handleVal.GetUntracked()),
														Purpose:        strings.TrimSpace(purposeVal.GetUntracked()),
														PermissionMode: protocol.BotPermissionMode(permVal.GetUntracked()),
													}, func(protocol.Bot) {
														nameVal.Set("")
														handleVal.Set("")
														purposeVal.Set("")
													})
												},
											},
										},
									},
								},
							}
						},
					},

					// Tab 3: Safe Import from folder
					core.Show{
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
												StyleFunc:   ui.Colored(colors.Muted),
											},
											core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
												Children: []core.Node{
													core.View{
														Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0)},
														Children: []core.Node{
															ui.Input{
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
															ui.Button{
																TestID:   "bot-import-scan-btn",
																TextFunc: func() string { return locales.BotsImportScan(cx) },
																Variant:  ui.ButtonSecondary,
																Size:     ui.SizeSmall,
																Busy:     app.Bots.Busy.Get,
																OnPress:  func() { app.Bots.ScanImport(importDir.GetUntracked(), importReply.GetUntracked()) },
															},
														},
													},
												},
											},
										},
									},
									ui.Input{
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
											plan := app.Bots.ImportPlan.Get()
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
															return fmt.Sprintf("%s (@%s) · %s: %d · %s: %d (skipped secrets: %d, redacted lines: %d)",
																p.SuggestedName, p.SuggestedHandle,
																locales.BotsImportComesOver(cx), len(p.ComesOver),
																locales.BotsImportStaysBehind(cx), len(p.StaysBehind),
																p.SkippedSecrets, p.RedactedLines)
														},
														Style:     core.Style{FontSize: 12.5, FontWeight: core.FontWeightMedium},
														StyleFunc: ui.Colored(colors.Text),
													},
													core.View{
														Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd},
														Children: []core.Node{
															ui.Button{
																TestID:   "bot-import-apply-btn",
																TextFunc: func() string { return locales.BotsImportApply(cx) },
																Variant:  ui.ButtonPrimary,
																Size:     ui.SizeSmall,
																Busy:     app.Bots.Busy.Get,
																OnPress: func() {
																	if plan == nil {
																		return
																	}
																	app.Bots.ApplyImport(protocol.BotImportApplyRequest{
																		SourceDir:   plan.SourceDir,
																		PastedReply: importReply.GetUntracked(),
																	})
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
				},
			},
		},
	}
}

func newBotGroupDialog(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	nameVal := core.NewSignal(cx, "")
	descVal := core.NewSignal(cx, "")
	selectedIDs := core.NewSignalFunc(cx, []string(nil), nil)

	toggleMember := func(botID string) {
		cur := append([]string(nil), selectedIDs.GetUntracked()...)
		if idx := slices.Index(cur, botID); idx >= 0 {
			cur = slices.Delete(cur, idx, idx+1)
		} else {
			cur = append(cur, botID)
		}
		selectedIDs.Set(cur)
	}

	return ui.Dialog{
		TestID:    "new-bot-group-dialog",
		Open:      app.Bots.NewBotGroupOpen.Get,
		TitleFunc: func() string { return locales.BotsGroupCreateTitle(cx) },
		Style:     core.Style{Width: core.Pt(480)},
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
								StyleFunc:   ui.Colored(colors.Muted),
							},
							ui.Input{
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
								StyleFunc:   ui.Colored(colors.Muted),
							},
							ui.Input{
								TestID:          "new-bot-group-desc",
								Value:           descVal.Get,
								OnChange:        descVal.Set,
								PlaceholderFunc: func() string { return locales.BotsFieldPurpose(cx) },
								LabelFunc:       func() string { return locales.BotsFieldPurpose(cx) },
							},
						},
					},
					core.Text{
						ContentFunc: func() string { return locales.BotsGroupMembers(cx) },
						Style:       core.Style{FontSize: 12, FontWeight: core.FontWeightSemibold},
						StyleFunc:   ui.Colored(colors.Muted),
					},
					core.View{
						Style: core.Style{Gap: 4},
						Children: []core.Node{
							core.Each(app.Bots.Bots.Get, func(b protocol.Bot) string { return b.ID },
								func(cx *core.Scope, item func() protocol.Bot, _ func() int) core.Node {
									b := item()
									checked := func() bool { return slices.Contains(selectedIDs.Get(), b.ID) }
									return base.Button{
										TestID:  "bot-group-member-" + b.Handle,
										Label:   b.Name,
										OnPress: func(core.PressEvent) { toggleMember(b.ID) },
										Style:   core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Symmetric(6, 10), CornerRadius: 8, BorderWidth: 1},
										StyleFunc: func() core.Style {
											if checked() {
												return core.Style{Background: colors.Now().Selection, BorderColor: colors.Accent(), Color: colors.Text()}
											}
											return core.Style{Background: colors.Inset(), BorderColor: colors.Line(), Color: colors.Muted()}
										},
										Children: []core.Node{
											core.Text{Content: fmt.Sprintf("%s (@%s)", b.Name, b.Handle), Style: core.Style{FontSize: 13}},
											core.Text{
												ContentFunc: func() string {
													if checked() {
														return "✓"
													}
													return ""
												},
												Style: core.Style{FontSize: 13, FontWeight: core.FontWeightSemibold},
											},
										},
									}
								}),
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, JustifyContent: core.JustifyEnd, Gap: 8},
						Children: []core.Node{
							ui.Button{
								TextFunc: func() string { return locales.ActionCancel(cx) },
								Variant:  ui.ButtonGhost,
								Size:     ui.SizeSmall,
								OnPress:  func() { app.Bots.NewBotGroupOpen.Set(false) },
							},
							ui.Button{
								TestID:   "new-bot-group-submit",
								TextFunc: func() string { return locales.BotsNewGroup(cx) },
								Variant:  ui.ButtonPrimary,
								Size:     ui.SizeSmall,
								OnPress: func() {
									name := strings.TrimSpace(nameVal.GetUntracked())
									if name == "" {
										return
									}
									app.Bots.CreateGroup(protocol.BotGroup{
										Name:         name,
										Description:  strings.TrimSpace(descVal.GetUntracked()),
										MemberBotIDs: selectedIDs.GetUntracked(),
									})
									nameVal.Set("")
									descVal.Set("")
									selectedIDs.Set(nil)
								},
							},
						},
					},
				},
			},
		},
	}
}
