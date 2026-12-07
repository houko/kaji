package screens

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/i18n"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
	"github.com/yldm/kaji/apps/kaji/internal/state"
	"github.com/yldm/kaji/apps/kaji/internal/ui/theme"
	"github.com/yldm/kaji/apps/kaji/locales"
	"github.com/yldm/kaji/packages/protocol"
)

func localizedConnectorHint(cx *core.Scope, c protocol.BotConnector, handle string) string {
	lang := strings.ToLower(i18n.Language(cx))
	target := strings.TrimSpace(c.ChannelOrRepo)
	h := "@" + strings.TrimPrefix(strings.TrimSpace(handle), "@")
	if strings.HasPrefix(lang, "zh") {
		switch c.Kind {
		case protocol.BotConnectorSlack:
			if target != "" {
				return fmt.Sprintf("在 %s 提及 %s 或直接私信 %s", target, h, h)
			}
			return fmt.Sprintf("在已连接频道提及 %s 或直接私信 %s", h, h)
		case protocol.BotConnectorGitHub:
			if target != "" {
				return fmt.Sprintf("在 %s 的 Issue / PR 中提及 @kaji %s", target, strings.TrimPrefix(h, "@"))
			}
			return fmt.Sprintf("在 Issue 或 Pull Request 中提及 @kaji %s", strings.TrimPrefix(h, "@"))
		case protocol.BotConnectorLinear:
			if target != "" {
				return fmt.Sprintf("在团队 %s 的议题中提及 @Kaji 或打标签 bot:%s", target, strings.TrimPrefix(h, "@"))
			}
			return fmt.Sprintf("在议题中提及 @Kaji %s 或打标签 bot:%s", strings.TrimPrefix(h, "@"), strings.TrimPrefix(h, "@"))
		case protocol.BotConnectorGoogle:
			return "已连接 Google（默认仅起草，经你确认后再外发）"
		case protocol.BotConnectorWebhook:
			return "使用 X-Kaji-Signature-256 签名向 Webhook URL 发送 JSON"
		case protocol.BotConnectorMCP:
			if target != "" {
				return fmt.Sprintf("已挂载 MCP 服务器 %s", target)
			}
			return "已为该机器人挂载 MCP 工具"
		}
	} else if strings.HasPrefix(lang, "ja") {
		switch c.Kind {
		case protocol.BotConnectorSlack:
			if target != "" {
				return fmt.Sprintf("%s で %s をメンション、または %s に DM", target, h, h)
			}
			return fmt.Sprintf("接続チャンネルで %s をメンション、または DM", h)
		case protocol.BotConnectorGitHub:
			if target != "" {
				return fmt.Sprintf("%s の Issue / PR で @kaji %s をメンション", target, strings.TrimPrefix(h, "@"))
			}
			return fmt.Sprintf("Issue や Pull Request で @kaji %s をメンション", strings.TrimPrefix(h, "@"))
		case protocol.BotConnectorLinear:
			if target != "" {
				return fmt.Sprintf("チーム %s の Issue で @Kaji をメンション、またはラベル bot:%s", target, strings.TrimPrefix(h, "@"))
			}
			return fmt.Sprintf("Issue で @Kaji %s をメンション、またはラベル bot:%s", strings.TrimPrefix(h, "@"), strings.TrimPrefix(h, "@"))
		case protocol.BotConnectorGoogle:
			return "Google 連携済み（下書き作成のみ・送信前に確認）"
		case protocol.BotConnectorWebhook:
			return "X-Kaji-Signature-256 署名付きで Webhook URL に JSON を POST"
		case protocol.BotConnectorMCP:
			if target != "" {
				return fmt.Sprintf("MCP サーバー %s を接続中", target)
			}
			return "MCP ツールをこのボットに接続済み"
		}
	}
	if strings.TrimSpace(c.HowToAsk) != "" {
		return c.HowToAsk
	}
	return protocol.FormatBotHowToAsk(c.Kind, handle, target)
}

func botAgentStatusLabel(cx *core.Scope, st protocol.AgentStatus) string {
	switch st {
	case protocol.AgentStatusInitializing:
		return locales.AgentStatusInitializing(cx)
	case protocol.AgentStatusRunning:
		return locales.AgentStatusRunning(cx)
	case protocol.AgentStatusIdle:
		return locales.AgentStatusIdle(cx)
	case protocol.AgentStatusError:
		return locales.AgentStatusError(cx)
	case protocol.AgentStatusClosed:
		return locales.AgentStatusClosed(cx)
	default:
		return string(st)
	}
}

// BotsScreen renders the Orca Bots shell header plus either the selected Bot workspace,
// the selected Bot Group chat, the Bots Hub directory (when bots/groups exist), or the empty welcome screen.
func BotsScreen(cx *core.Scope, app *state.AppState) core.Node {
	isCompact := core.NewMemo(cx, func() bool {
		w := cx.Env().Window().Width
		return w > 0 && w < theme.CompactBreakpoint
	})
	headerTitle := func() string {
		return locales.BotsSectionTitle(cx)
	}
	headerTrailing := core.View{
		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
		Children: []core.Node{
			core.Show{
				When: func() bool {
					return isCompact.Get() && (app.Bots.SelectedBot() != nil || app.Bots.SelectedGroup() != nil)
				},
				Then: func(cx *core.Scope) core.Node {
					return ui.Button{
						TestID:   "bot-hub-back-btn",
						TextFunc: func() string { return locales.BotsAllBots(cx) },
						Variant:  ui.ButtonGhost,
						Size:     ui.SizeSmall,
						OnPress: func() {
							app.Bots.SelectedBotID.Set("")
							app.Bots.SelectedGroupID.Set("")
						},
					}
				},
			},
			core.Show{
				When: func() bool {
					return app.Bots.SelectedBot() == nil && app.Bots.SelectedGroup() == nil
				},
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
						Children: []core.Node{
							ui.Button{
								TestID:   "bots-header-new-group-btn",
								TextFunc: func() string { return locales.BotsNewGroup(cx) },
								Variant:  ui.ButtonSecondary,
								Size:     ui.SizeSmall,
								OnPress:  func() { app.Bots.NewBotGroupOpen.Set(true) },
							},
							ui.Button{
								TestID:   "bots-header-new-btn",
								TextFunc: func() string { return locales.BotsNewBot(cx) },
								Variant:  ui.ButtonPrimary,
								Size:     ui.SizeSmall,
								OnPress:  func() { app.Bots.OpenNewBot("templates") },
							},
						},
					}
				},
			},
		},
	}

	return core.View{
		TestID: "screen-bots",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			screenHeader(cx, app, lucide.Bot, headerTitle, headerTrailing),
			core.Show{
				When: func() bool { return app.Bots.SelectedGroup() != nil },
				Then: func(cx *core.Scope) core.Node { return botGroupScreen(cx, app) },
				Else: func(cx *core.Scope) core.Node {
					return core.Show{
						When: func() bool { return app.Bots.SelectedBot() != nil },
						Then: func(cx *core.Scope) core.Node { return botWorkspaceScreen(cx, app) },
						Else: func(cx *core.Scope) core.Node {
							return core.Show{
								When: func() bool { return len(app.Bots.Bots.Get()) > 0 || len(app.Bots.Groups.Get()) > 0 },
								Then: func(cx *core.Scope) core.Node { return botsHubListScreen(cx, app) },
								Else: func(cx *core.Scope) core.Node { return botsEmptyScreen(cx, app) },
							}
						},
					}
				},
			},
		},
	}
}

func botsHubListScreen(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	return core.Scroll{
		Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
		Children: []core.Node{
			core.View{
				TestID: "bots-hub-list",
				Style:  core.Style{Width: core.Pct(100), MaxWidth: core.Pt(880), AlignSelf: core.AlignCenter, Padding: core.Edges{Top: 20, Right: 24, Bottom: 72, Left: 24}, Gap: 20},
				Children: []core.Node{
					core.Show{
						When: func() bool { return len(app.Bots.Bots.Get()) > 0 },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Gap: 8},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string { return locales.BotsSectionTitle(cx) },
										Style:       core.Style{FontSize: 13, FontWeight: core.FontWeightSemibold},
										StyleFunc:   ui.Colored(colors.Muted),
									},
									core.Each(app.Bots.Bots.Get, func(b protocol.Bot) string { return b.ID },
										func(cx *core.Scope, item func() protocol.Bot, _ func() int) core.Node {
											b0 := item()
											return base.Button{
												TestID:    "bots-hub-row-" + b0.Handle,
												LabelFunc: func() string { return item().Name },
												OnPress:   func(core.PressEvent) { app.Bots.SelectBot(item().ID) },
												Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Symmetric(10, 12), CornerRadius: 10, BorderWidth: 1, Gap: 10},
												StyleFunc: func() core.Style {
													return core.Style{Background: colors.Inset(), BorderColor: colors.Line(), Color: colors.Text()}
												},
												Children: []core.Node{
													core.View{
														Style: core.Style{Gap: 2, FlexGrow: 1, MinWidth: core.Pt(0)},
														Children: []core.Node{
															core.View{
																Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6},
																Children: []core.Node{
																	ui.Icon(lucide.Bot, 15, colors.Accent),
																	core.Text{ContentFunc: func() string { return item().Name }, MaxLines: 1, Style: core.Style{FontSize: 14, FontWeight: core.FontWeightSemibold}},
																	core.Text{ContentFunc: func() string { return "@" + item().Handle }, MaxLines: 1, Style: core.Style{FontSize: 12}, StyleFunc: ui.Colored(colors.Faint)},
																},
															},
															core.Show{
																When: func() bool { return strings.TrimSpace(item().Purpose) != "" },
																Then: func(cx *core.Scope) core.Node {
																	return core.Text{ContentFunc: func() string { return item().Purpose }, MaxLines: 2, Style: core.Style{FontSize: 12}, StyleFunc: ui.Colored(colors.Muted)}
																},
															},
														},
													},
													core.View{
														Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexShrink: core.NoShrink},
														Children: []core.Node{
															core.Show{
																When: func() bool { return item().NeedsYouCount > 0 },
																Then: func(cx *core.Scope) core.Node {
																	return core.View{
																		Style:     core.Style{Padding: core.Symmetric(2, 7), CornerRadius: 10},
																		StyleFunc: func() core.Style { return core.Style{Background: colors.Accent()} },
																		Children: []core.Node{
																			core.Text{ContentFunc: func() string { return strconv.Itoa(item().NeedsYouCount) }, Style: core.Style{FontSize: 11, FontWeight: core.FontWeightSemibold, Color: core.RGB(0xffffff)}},
																		},
																	}
																},
															},
															ui.Icon(lucide.ChevronRight, 14, colors.Faint),
														},
													},
												},
											}
										}),
								},
							}
						},
					},
					core.Show{
						When: func() bool { return len(app.Bots.Groups.Get()) > 0 },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Gap: 8},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string { return locales.BotsGroupsHeading(cx) },
										Style:       core.Style{FontSize: 13, FontWeight: core.FontWeightSemibold},
										StyleFunc:   ui.Colored(colors.Muted),
									},
									core.Each(app.Bots.Groups.Get, func(g protocol.BotGroup) string { return g.ID },
										func(cx *core.Scope, item func() protocol.BotGroup, _ func() int) core.Node {
											g0 := item()
											return base.Button{
												TestID:    "bots-hub-group-" + g0.ID,
												LabelFunc: func() string { return item().Name },
												OnPress:   func(core.PressEvent) { app.Bots.SelectGroup(item().ID) },
												Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Symmetric(10, 12), CornerRadius: 10, BorderWidth: 1, Gap: 10},
												StyleFunc: func() core.Style {
													return core.Style{Background: colors.Inset(), BorderColor: colors.Line(), Color: colors.Text()}
												},
												Children: []core.Node{
													core.View{
														Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexGrow: 1, MinWidth: core.Pt(0)},
														Children: []core.Node{
															ui.Icon(lucide.Users, 15, colors.Muted),
															core.Text{ContentFunc: func() string { return item().Name }, MaxLines: 1, Style: core.Style{FontSize: 14, FontWeight: core.FontWeightSemibold}},
														},
													},
													core.View{
														Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexShrink: core.NoShrink},
														Children: []core.Node{
															core.Text{ContentFunc: func() string { return strconv.Itoa(len(item().MemberBotIDs)) }, Style: core.Style{FontSize: 12}, StyleFunc: ui.Colored(colors.Faint)},
															ui.Icon(lucide.ChevronRight, 14, colors.Faint),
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
	}
}

func botsEmptyScreen(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	return core.View{
		TestID: "bots-empty-state",
		Style:  core.Style{FlexGrow: 1, AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Padding: core.All(24), Gap: 12},
		Children: []core.Node{
			ui.Icon(lucide.Bot, 36, colors.Accent),
			core.Text{
				ContentFunc: func() string { return locales.BotsEmptyTitle(cx) },
				Style:       core.Style{FontSize: 20, FontWeight: core.FontWeightSemibold, TextAlign: core.TextAlignCenter},
				StyleFunc:   ui.Colored(colors.Text),
			},
			core.Text{
				ContentFunc: func() string { return locales.BotsEmptyBody(cx) },
				Style:       core.Style{FontSize: 13.5, MaxWidth: core.Pt(460), TextAlign: core.TextAlignCenter},
				StyleFunc:   ui.Colored(colors.Muted),
			},
			core.View{
				Style: core.Style{Direction: core.Row, Wrap: core.Wrap, JustifyContent: core.JustifyCenter, Gap: 8},
				Children: []core.Node{
					ui.Button{
						TestID:   "bots-empty-new-btn",
						TextFunc: func() string { return locales.BotsNewBot(cx) },
						Variant:  ui.ButtonPrimary,
						OnPress:  func() { app.Bots.OpenNewBot("templates") },
					},
					ui.Button{
						TestID:   "bots-empty-import-btn",
						TextFunc: func() string { return locales.BotsModalTabImport(cx) },
						Variant:  ui.ButtonSecondary,
						OnPress:  func() { app.Bots.OpenNewBot("import") },
					},
				},
			},
		},
	}
}

func botWorkspaceScreen(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)

	tabBtn := func(tab state.BotTab, labelFn func() string, badgeFn func() int) core.Node {
		active := func() bool { return app.Bots.ActiveTab.Get() == tab }
		return base.Button{
			TestID:    "bot-tab-" + string(tab),
			LabelFunc: labelFn,
			OnPress: func(core.PressEvent) {
				app.Bots.ActiveTab.Set(tab)
				if b := app.Bots.SelectedBot(); b != nil {
					app.Bots.LoadBotDetails(b.ID)
				}
			},
			Style: core.Style{
				Direction:  core.Row,
				AlignItems: core.AlignCenter,
				Gap:        6,
				Padding:    core.Edges{Top: 8, Right: 12, Bottom: 9, Left: 12},
				Borders:    core.Edges{Bottom: 2},
			},
			StyleFunc: func() core.Style {
				if active() {
					return core.Style{
						Color:        colors.Text(),
						BorderColors: core.EdgeColors{Bottom: colors.Accent()},
					}
				}
				return core.Style{
					Color:        colors.Muted(),
					BorderColors: core.EdgeColors{Bottom: core.Transparent},
				}
			},
			Children: []core.Node{
				core.Text{
					ContentFunc: labelFn,
					Style:       core.Style{FontSize: 13},
					StyleFunc: func() core.Style {
						if active() {
							return core.Style{FontWeight: core.FontWeightSemibold}
						}
						return core.Style{FontWeight: core.FontWeightMedium}
					},
				},
				core.Show{
					When: func() bool { return badgeFn != nil && badgeFn() > 0 },
					Then: func(cx *core.Scope) core.Node {
						return core.View{
							Style:     core.Style{Padding: core.Symmetric(1, 6), CornerRadius: 10},
							StyleFunc: func() core.Style { return core.Style{Background: colors.Accent()} },
							Children: []core.Node{
								core.Text{
									ContentFunc: func() string { return strconv.Itoa(badgeFn()) },
									Style:       core.Style{FontSize: 10.5, FontWeight: core.FontWeightSemibold, Color: core.RGB(0xffffff)},
								},
							},
						}
					},
				},
			},
		}
	}

	return core.View{
		TestID: "bot-workspace",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			// Header
			core.View{
				TestID: "bot-header",
				Style:  core.Style{Padding: core.Edges{Top: 16, Bottom: 0}, Borders: core.Edges{Bottom: 1}},
				StyleFunc: func() core.Style {
					return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}}
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(880), AlignSelf: core.AlignCenter, Padding: core.Edges{Right: 24, Left: 24}, Gap: 10},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 12},
								Children: []core.Node{
									core.View{
										Style: core.Style{Gap: 3, FlexGrow: 1, MinWidth: core.Pt(200)},
										Children: []core.Node{
											core.View{
												Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 8},
												Children: []core.Node{
													ui.Icon(lucide.Bot, 18, colors.Accent),
													core.Text{
														TestID: "bot-header-name",
														ContentFunc: func() string {
															if b := app.Bots.SelectedBot(); b != nil {
																return b.Name
															}
															return ""
														},
														Style:     core.Style{FontSize: 18, FontWeight: core.FontWeightSemibold},
														StyleFunc: ui.Colored(colors.Text),
													},
													core.Text{
														ContentFunc: func() string {
															if b := app.Bots.SelectedBot(); b != nil {
																return "@" + b.Handle
															}
															return ""
														},
														Style:     core.Style{FontSize: 13},
														StyleFunc: ui.Colored(colors.Faint),
													},
													core.Show{
														When: func() bool {
															b := app.Bots.SelectedBot()
															return b != nil && b.Provider != ""
														},
														Then: func(cx *core.Scope) core.Node {
															return ui.Badge{
																TestID: "bot-header-provider-badge",
																TextFunc: func() string {
																	b := app.Bots.SelectedBot()
																	if b == nil {
																		return ""
																	}
																	label := b.Provider
																	if p := app.ProviderByID(b.Provider); p != nil && p.Label != "" {
																		label = p.Label
																	}
																	if b.Model != "" {
																		return label + " · " + b.Model
																	}
																	return label
																},
															}
														},
													},
													core.Show{
														When: func() bool {
															b := app.Bots.SelectedBot()
															return b != nil && b.Paused
														},
														Then: func(cx *core.Scope) core.Node {
															return ui.Badge{
																TestID:   "bot-paused-badge",
																TextFunc: func() string { return locales.BotsPausedBadge(cx) },
																Variant:  ui.BadgeWarn,
															}
														},
													},
												},
											},
											core.Text{
												ContentFunc: func() string {
													if b := app.Bots.SelectedBot(); b != nil {
														return b.Purpose
													}
													return ""
												},
												MaxLines:  2,
												Style:     core.Style{FontSize: 12.5},
												StyleFunc: ui.Colored(colors.Muted),
											},
										},
									},
									core.View{
										Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 6, FlexShrink: core.NoShrink},
										Children: []core.Node{
											ui.Button{
												TestID:   "bot-look-around-btn",
												TextFunc: func() string { return locales.BotsLookAround(cx) },
												Variant:  ui.ButtonSecondary,
												Size:     ui.SizeSmall,
												Busy:     app.Bots.LookAroundBusy.Get,
												OnPress: func() {
													if b := app.Bots.SelectedBot(); b != nil {
														app.Bots.RunLookAround(b.ID)
													}
												},
											},
											ui.Button{
												TestID: "bot-pause-toggle-btn",
												TextFunc: func() string {
													if b := app.Bots.SelectedBot(); b != nil && b.Paused {
														return locales.BotsResume(cx)
													}
													return locales.BotsPause(cx)
												},
												Variant: ui.ButtonSecondary,
												Size:    ui.SizeSmall,
												OnPress: func() {
													if b := app.Bots.SelectedBot(); b != nil {
														next := !b.Paused
														app.Bots.UpdateBot(protocol.BotUpdateRequest{BotID: b.ID, Paused: &next})
													}
												},
											},
											ui.IconButton{
												TestID:    "bot-delete-btn",
												Icon:      lucide.Trash,
												LabelFunc: func() string { return locales.ActionDelete(cx) },
												OnPress: func() {
													if b := app.Bots.SelectedBot(); b != nil {
														app.Bots.DeleteBot(b.ID, false)
													}
												},
											},
										},
									},
								},
							},
							core.View{
								Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 4},
								Children: []core.Node{
									tabBtn(state.BotTabHome, func() string { return locales.BotsTabHome(cx) }, nil),
									tabBtn(state.BotTabItems, func() string { return locales.BotsTabItems(cx) }, func() int {
										if b := app.Bots.SelectedBot(); b != nil {
											return b.NeedsYouCount
										}
										return 0
									}),
									tabBtn(state.BotTabMemory, func() string { return locales.BotsTabMemory(cx) }, nil),
									tabBtn(state.BotTabAccess, func() string { return locales.BotsTabAccess(cx) }, nil),
								},
							},
						},
					},
				},
			},

			// Tab Content
			core.Scroll{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
				Children: []core.Node{
					core.View{
						Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(880), AlignSelf: core.AlignCenter, Padding: core.Edges{Top: 20, Right: 24, Bottom: 72, Left: 24}, Gap: 20},
						Children: []core.Node{
							core.Show{
								When: func() bool { return app.Bots.ActiveTab.Get() == state.BotTabHome },
								Then: func(cx *core.Scope) core.Node { return botHomeTab(cx, app) },
							},
							core.Show{
								When: func() bool { return app.Bots.ActiveTab.Get() == state.BotTabItems },
								Then: func(cx *core.Scope) core.Node { return botItemsTab(cx, app) },
							},
							core.Show{
								When: func() bool { return app.Bots.ActiveTab.Get() == state.BotTabMemory },
								Then: func(cx *core.Scope) core.Node { return botMemoryTab(cx, app) },
							},
							core.Show{
								When: func() bool { return app.Bots.ActiveTab.Get() == state.BotTabAccess },
								Then: func(cx *core.Scope) core.Node { return botAccessTab(cx, app) },
							},
						},
					},
				},
			},
		},
	}
}

func botHomeTab(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	chatPrompt := core.NewSignal(cx, "")
	pendingNewChat := core.NewSignal(cx, false)
	workerOpen := core.NewSignal(cx, false)
	workerPrompt := core.NewSignal(cx, "")
	workerProject := core.NewSignal(cx, "")

	cx.Effect(func() {
		_ = app.Bots.SelectedBotID.Get()
		cx.Untrack(func() { pendingNewChat.Set(false) })
	})

	needsYou := core.NewMemoFunc(cx, func() []protocol.BotItem {
		var out []protocol.BotItem
		for _, it := range app.Bots.Items.Get() {
			if it.Status == protocol.BotItemNeedsYou {
				out = append(out, it)
			}
		}
		return out
	}, nil)

	sendChat := func(forceNew bool) {
		b := app.Bots.SelectedBot()
		if b == nil {
			return
		}
		text := strings.TrimSpace(chatPrompt.GetUntracked())
		if text == "" {
			if forceNew {
				pendingNewChat.Set(true)
			}
			return
		}
		useNew := forceNew || pendingNewChat.GetUntracked()
		pendingNewChat.Set(false)
		app.Bots.ChatWithOptions(b.ID, text, useNew)
		chatPrompt.Set("")
	}

	homeMessages := core.NewMemoFunc(cx, func() []protocol.TimelineRow {
		b := app.Bots.SelectedBot()
		if b == nil || b.HomeAgentID == "" {
			return nil
		}
		rows := app.TimelineSignal(b.HomeAgentID).Get()
		var msgs []protocol.TimelineRow
		for _, r := range rows {
			if r.Retired {
				continue
			}
			switch r.Item.Type {
			case protocol.TimelineUserMessage, protocol.TimelineAssistantMessage, protocol.TimelineError:
				if strings.TrimSpace(r.Item.Text) != "" {
					msgs = append(msgs, r)
				}
			case protocol.TimelineToolCall:
				if strings.TrimSpace(r.Item.ToolName) != "" {
					msgs = append(msgs, r)
				}
			}
		}
		if len(msgs) > 30 {
			msgs = msgs[len(msgs)-30:]
		}
		return msgs
	}, nil)

	homePendingPerms := core.NewMemoFunc(cx, func() []protocol.AgentPermissionRequest {
		b := app.Bots.SelectedBot()
		if b == nil {
			return nil
		}
		if ag := app.Bots.BotHomeAgent(*b); ag != nil {
			return ag.PendingPermissions
		}
		return nil
	}, nil)

	workers := core.NewMemoFunc(cx, func() []protocol.AgentSnapshot {
		b := app.Bots.SelectedBot()
		if b == nil {
			return nil
		}
		return app.Bots.BotWorkers(b.ID)
	}, nil)

	return core.View{
		TestID: "bot-home-tab",
		Style:  core.Style{Gap: 18},
		Children: []core.Node{
			// Unified quick chat composer card + Delegate worker toggle
			core.View{
				Style: core.Style{Gap: 10},
				Children: []core.Node{
					core.View{
						Style: core.Style{Padding: core.All(10), CornerRadius: 10, BorderWidth: 1, Gap: 8},
						StyleFunc: func() core.Style {
							return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
						},
						Children: []core.Node{
							ui.Input{
								TestID:          "bot-chat-input",
								Value:           chatPrompt.Get,
								OnChange:        chatPrompt.Set,
								OnSubmit:        func(string) { sendChat(false) },
								PlaceholderFunc: func() string { return locales.BotsChatPlaceholder(cx) },
							},
							core.View{
								Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
								Children: []core.Node{
									core.View{
										Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 6},
										Children: []core.Node{
											ui.Button{
												TestID:   "bot-worker-toggle-btn",
												Icon:     lucide.GitBranch,
												TextFunc: func() string { return locales.BotsSpawnWorker(cx) },
												Variant:  ui.ButtonSecondary,
												Size:     ui.SizeSmall,
												OnPress:  func() { workerOpen.Update(func(v bool) bool { return !v }) },
											},
											core.Show{
												When: func() bool {
													b := app.Bots.SelectedBot()
													return b != nil && b.HomeAgentID != ""
												},
												Then: func(cx *core.Scope) core.Node {
													return ui.Button{
														TestID:   "bot-chat-new-btn",
														TextFunc: func() string { return locales.BotsNewChat(cx) },
														Variant:  ui.ButtonGhost,
														Size:     ui.SizeSmall,
														OnPress:  func() { sendChat(true) },
													}
												},
											},
										},
									},
									ui.Button{
										TestID:   "bot-chat-send-btn",
										TextFunc: func() string { return locales.BotsSendChat(cx) },
										Variant:  ui.ButtonPrimary,
										Size:     ui.SizeSmall,
										OnPress:  func() { sendChat(false) },
									},
								},
							},
						},
					},

					// Inline Delegate Worker drawer
					core.Show{
						When: workerOpen.Get,
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								TestID: "bot-worker-panel",
								Style:  core.Style{Padding: core.All(12), CornerRadius: 10, BorderWidth: 1, Gap: 8},
								StyleFunc: func() core.Style {
									return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
								},
								Children: []core.Node{
									core.View{
										Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 8},
										Children: []core.Node{
											core.Show{
												When: func() bool { return len(app.Projects.Get()) > 0 },
												Then: func(cx *core.Scope) core.Node {
													return ui.Select[string]{
														TestID:   "bot-worker-project",
														Value:    workerProject.Get,
														OnChange: workerProject.Set,
														OptionsFunc: func() []ui.Option[string] {
															projs := app.Projects.Get()
															opts := make([]ui.Option[string], 0, len(projs)+1)
															opts = append(opts, ui.Option[string]{Value: "", Label: "—"})
															for _, p := range projs {
																opts = append(opts, ui.Option[string]{Value: p.ID, Label: p.Name})
															}
															return opts
														},
													}
												},
											},
											core.View{
												Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(180)},
												Children: []core.Node{
													ui.Input{
														TestID:          "bot-worker-prompt",
														Value:           workerPrompt.Get,
														OnChange:        workerPrompt.Set,
														PlaceholderFunc: func() string { return locales.BotsWorkerPromptPlaceholder(cx) },
													},
												},
											},
											ui.Button{
												TestID:   "bot-worker-spawn-btn",
												TextFunc: func() string { return locales.BotsSpawnWorker(cx) },
												Variant:  ui.ButtonPrimary,
												Size:     ui.SizeSmall,
												Busy:     app.Bots.WorkerBusy.Get,
												OnPress: func() {
													b := app.Bots.SelectedBot()
													p := strings.TrimSpace(workerPrompt.GetUntracked())
													if b == nil || p == "" {
														return
													}
													app.Bots.SpawnWorker(protocol.BotWorkerSpawnRequest{
														BotID:     b.ID,
														ProjectID: workerProject.GetUntracked(),
														Prompt:    p,
													})
													workerPrompt.Set("")
													workerOpen.Set(false)
												},
											},
										},
									},
								},
							}
						},
					},

					// Live Bot Home Session replies
					core.Show{
						When: func() bool {
							b := app.Bots.SelectedBot()
							return b != nil && b.HomeAgentID != "" && !pendingNewChat.Get()
						},
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								TestID: "bot-home-session-card",
								Style:  core.Style{Padding: core.All(12), CornerRadius: 10, BorderWidth: 1, Gap: 8},
								StyleFunc: func() core.Style {
									return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
								},
								Children: []core.Node{
									core.View{
										Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
										Children: []core.Node{
											core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8},
												Children: []core.Node{
													core.Text{
														ContentFunc: func() string { return locales.BotsHomeAgentTitle(cx) },
														Style:       core.Style{FontSize: 12.5, FontWeight: core.FontWeightSemibold},
														StyleFunc:   ui.Colored(colors.Text),
													},
													core.Show{
														When: func() bool {
															b := app.Bots.SelectedBot()
															if b == nil {
																return false
															}
															ag := app.Bots.BotHomeAgent(*b)
															return ag != nil && (ag.Status == protocol.AgentStatusRunning || ag.Status == protocol.AgentStatusInitializing)
														},
														Then: func(cx *core.Scope) core.Node { return ui.Spinner{Size: 12} },
													},
													core.Text{
														ContentFunc: func() string {
															b := app.Bots.SelectedBot()
															if b == nil {
																return ""
															}
															if ag := app.Bots.BotHomeAgent(*b); ag != nil {
																return botAgentStatusLabel(cx, ag.Status)
															}
															return ""
														},
														Style:     core.Style{FontSize: 11.5},
														StyleFunc: ui.Colored(colors.Faint),
													},
												},
											},
											core.Show{
												When: func() bool {
													b := app.Bots.SelectedBot()
													if b == nil {
														return false
													}
													ag := app.Bots.BotHomeAgent(*b)
													return ag != nil && (ag.Status == protocol.AgentStatusRunning || ag.Status == protocol.AgentStatusInitializing)
												},
												Then: func(cx *core.Scope) core.Node {
													return ui.Button{
														TestID:   "bot-home-stop-btn",
														TextFunc: func() string { return locales.AgentStop(cx) },
														Variant:  ui.ButtonSecondary,
														Size:     ui.SizeSmall,
														OnPress: func() {
															if b := app.Bots.SelectedBot(); b != nil && b.HomeAgentID != "" {
																app.Bots.StopAgent(b.HomeAgentID)
															}
														},
													}
												},
											},
										},
									},
									core.Show{
										When: func() bool { return len(homePendingPerms.Get()) > 0 },
										Then: func(cx *core.Scope) core.Node {
											return core.View{
												TestID: "bot-home-permissions",
												Style:  core.Style{Gap: 6},
												Children: []core.Node{
													core.Each(homePendingPerms.Get, func(p protocol.AgentPermissionRequest) string { return p.ID },
														func(cx *core.Scope, item func() protocol.AgentPermissionRequest, _ func() int) core.Node {
															p0 := item()
															return core.View{
																TestID: "bot-home-perm-" + p0.ID,
																Style:  core.Style{Padding: core.All(10), CornerRadius: 8, BorderWidth: 1, Gap: 6},
																StyleFunc: func() core.Style {
																	return core.Style{Background: colors.Surface(), BorderColor: colors.Accent()}
																},
																Children: []core.Node{
																	core.Text{
																		ContentFunc: func() string {
																			p := item()
																			if strings.TrimSpace(p.Command) != "" {
																				return p.ToolName + " · " + p.Command
																			}
																			if strings.TrimSpace(p.Description) != "" {
																				return p.ToolName + " · " + p.Description
																			}
																			return p.ToolName
																		},
																		Style:     core.Style{FontSize: 12, FontWeight: core.FontWeightMedium},
																		StyleFunc: ui.Colored(colors.Text),
																	},
																	core.View{
																		Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6},
																		Children: []core.Node{
																			ui.Button{
																				TestID:   "bot-home-perm-allow-" + p0.ID,
																				TextFunc: func() string { return locales.PermissionAllowOnce(cx) },
																				Variant:  ui.ButtonPrimary,
																				Size:     ui.SizeSmall,
																				OnPress: func() {
																					if b := app.Bots.SelectedBot(); b != nil && b.HomeAgentID != "" {
																						app.ResolvePermission(b.HomeAgentID, item().ID, protocol.PermissionAllowOnce)
																					}
																				},
																			},
																			ui.Button{
																				TestID:   "bot-home-perm-always-" + p0.ID,
																				TextFunc: func() string { return locales.PermissionAllowAlways(cx) },
																				Variant:  ui.ButtonSecondary,
																				Size:     ui.SizeSmall,
																				OnPress: func() {
																					if b := app.Bots.SelectedBot(); b != nil && b.HomeAgentID != "" {
																						app.ResolvePermission(b.HomeAgentID, item().ID, protocol.PermissionAllowAlways)
																					}
																				},
																			},
																			ui.Button{
																				TestID:   "bot-home-perm-deny-" + p0.ID,
																				TextFunc: func() string { return locales.PermissionDeny(cx) },
																				Variant:  ui.ButtonGhost,
																				Size:     ui.SizeSmall,
																				OnPress: func() {
																					if b := app.Bots.SelectedBot(); b != nil && b.HomeAgentID != "" {
																						app.DenyPermission(b.HomeAgentID, item().ID, "")
																					}
																				},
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
									core.Show{
										When: func() bool { return len(homeMessages.Get()) > 0 },
										Then: func(cx *core.Scope) core.Node {
											return core.Scroll{
												TestID: "bot-home-messages",
												Style:  core.Style{MaxHeight: core.Pt(380), Width: core.Pct(100)},
												Children: []core.Node{
													core.View{
														Style: core.Style{Gap: 8, Width: core.Pct(100), MinWidth: core.Pt(0), Padding: core.Edges{Right: 4}},
														Children: []core.Node{
															core.Each(homeMessages.Get, func(r protocol.TimelineRow) string { return fmt.Sprintf("%d-%s", r.Sequence, r.Item.ID) },
																func(cx *core.Scope, item func() protocol.TimelineRow, _ func() int) core.Node {
																	r0 := item()
																	switch r0.Item.Type {
																	case protocol.TimelineUserMessage:
																		return core.View{
																			Style: core.Style{Padding: core.Edges{Top: 6, Right: 10, Bottom: 6, Left: 10}, CornerRadius: 8, Borders: core.Edges{Left: 2}},
																			StyleFunc: func() core.Style {
																				return core.Style{Background: colors.Surface(), BorderColors: core.EdgeColors{Left: colors.Accent()}}
																			},
																			Children: []core.Node{
																				core.Text{
																					ContentFunc: func() string { return strings.TrimSpace(item().Item.Text) },
																					Style:       core.Style{FontSize: 12.5, FontWeight: core.FontWeightMedium},
																					StyleFunc:   ui.Colored(colors.Text),
																				},
																			},
																		}
																	case protocol.TimelineToolCall:
																		return core.View{
																			Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Symmetric(4, 8), CornerRadius: 6, BorderWidth: 1},
																			StyleFunc: func() core.Style {
																				return core.Style{Background: colors.Surface(), BorderColor: colors.Line()}
																			},
																			Children: []core.Node{
																				ui.Icon(lucide.Wrench, 12, colors.Muted),
																				core.Text{
																					ContentFunc: func() string {
																						it := item().Item
																						if it.ToolStatus != "" {
																							return fmt.Sprintf("%s · %s", it.ToolName, it.ToolStatus)
																						}
																						return it.ToolName
																					},
																					MaxLines:  1,
																					Style:     core.Style{FontSize: 11.5, FontFamily: ui.Mono},
																					StyleFunc: ui.Colored(colors.Muted),
																				},
																			},
																		}
																	case protocol.TimelineError:
																		return core.View{
																			Style: core.Style{Padding: core.All(8), CornerRadius: 8, BorderWidth: 1},
																			StyleFunc: func() core.Style {
																				return core.Style{Background: colors.Surface(), BorderColor: colors.Danger()}
																			},
																			Children: []core.Node{
																				core.Text{
																					ContentFunc: func() string { return strings.TrimSpace(item().Item.Text) },
																					Style:       core.Style{FontSize: 12.5},
																					StyleFunc:   ui.Colored(colors.Danger),
																				},
																			},
																		}
																	default:
																		return ui.TextView{
																			MarkdownFunc: func() string { return strings.TrimSpace(item().Item.Text) },
																			Selectable:   true,
																		}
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
						},
					},

					// Active Workers spawned by this bot
					core.Show{
						When: func() bool { return len(workers.Get()) > 0 },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								TestID: "bot-active-workers",
								Style:  core.Style{Gap: 6},
								Children: []core.Node{
									core.Text{
										ContentFunc: func() string { return locales.BotsActiveWorkers(cx) },
										Style:       core.Style{FontSize: 13, FontWeight: core.FontWeightSemibold},
										StyleFunc:   ui.Colored(colors.Muted),
									},
									core.Each(workers.Get, func(a protocol.AgentSnapshot) string { return a.ID },
										func(cx *core.Scope, item func() protocol.AgentSnapshot, _ func() int) core.Node {
											ag0 := item()
											return base.Button{
												TestID:    "bot-worker-row-" + ag0.ID,
												LabelFunc: func() string { return item().Title },
												OnPress: func(core.PressEvent) {
													ag := item()
													if ag.WorkspaceID != "" {
														app.SelectWorkspace(ag.WorkspaceID)
														app.SelectedAgentID.Set(ag.ID)
													}
												},
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Symmetric(8, 10), CornerRadius: 8, BorderWidth: 1, Gap: 8},
												StyleFunc: func() core.Style {
													return core.Style{Background: colors.Inset(), BorderColor: colors.Line(), Color: colors.Text()}
												},
												Children: []core.Node{
													core.Text{ContentFunc: func() string { return item().Title }, MaxLines: 1, Style: core.Style{FontSize: 12.5, FontWeight: core.FontWeightMedium, FlexGrow: 1, FlexShrink: core.Shrink(1)}},
													core.Text{ContentFunc: func() string { return botAgentStatusLabel(cx, item().Status) }, Style: core.Style{FontSize: 11.5}, StyleFunc: ui.Colored(colors.Faint)},
												},
											}
										}),
								},
							}
						},
					},
				},
			},

			// Needs You section
			core.View{
				TestID: "bot-needs-you-section",
				Style:  core.Style{Gap: 8},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string { return locales.BotsNeedsYou(cx) },
						Style:       core.Style{FontSize: 14, FontWeight: core.FontWeightSemibold},
						StyleFunc:   ui.Colored(colors.Text),
					},
					core.Show{
						When: func() bool { return len(needsYou.Get()) == 0 },
						Then: func(cx *core.Scope) core.Node {
							return core.Text{
								ContentFunc: func() string { return locales.BotsNeedsYouEmpty(cx) },
								Style:       core.Style{FontSize: 12.5},
								StyleFunc:   ui.Colored(colors.Muted),
							}
						},
						Else: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Gap: 8},
								Children: []core.Node{
									core.Each(needsYou.Get, func(it protocol.BotItem) string { return it.ID },
										func(cx *core.Scope, item func() protocol.BotItem, _ func() int) core.Node {
											return botItemCard(cx, app, item, true)
										}),
								},
							}
						},
					},
				},
			},

			// Look Around Suggestions section
			core.View{
				TestID: "bot-suggestions-section",
				Style:  core.Style{Gap: 8},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string { return locales.BotsLookAroundTitle(cx) },
						Style:       core.Style{FontSize: 14, FontWeight: core.FontWeightSemibold},
						StyleFunc:   ui.Colored(colors.Text),
					},
					core.Show{
						When: func() bool { return len(app.Bots.Suggestions.Get()) == 0 },
						Then: func(cx *core.Scope) core.Node {
							return core.Text{
								ContentFunc: func() string { return locales.BotsLookAroundEmpty(cx) },
								Style:       core.Style{FontSize: 12.5},
								StyleFunc:   ui.Colored(colors.Muted),
							}
						},
						Else: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Gap: 8},
								Children: []core.Node{
									core.Each(app.Bots.Suggestions.Get, func(s protocol.BotSuggestion) string { return s.ID },
										func(cx *core.Scope, item func() protocol.BotSuggestion, _ func() int) core.Node {
											sug := item()
											return core.View{
												TestID: "bot-suggestion-" + sug.ID,
												Style:  core.Style{Padding: core.All(12), CornerRadius: 10, BorderWidth: 1, Gap: 6},
												StyleFunc: func() core.Style {
													return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
												},
												Children: []core.Node{
													core.Text{ContentFunc: func() string { return item().Title }, Style: core.Style{FontSize: 13.5, FontWeight: core.FontWeightSemibold}, StyleFunc: ui.Colored(colors.Text)},
													core.Text{ContentFunc: func() string { return protocol.PlainMarkdown(item().Reason) }, Style: core.Style{FontSize: 12.5, LineHeight: 18}, StyleFunc: ui.Colored(colors.Muted)},
													core.View{
														Style: core.Style{Direction: core.Row, Gap: 6},
														Children: []core.Node{
															ui.Button{
																TestID:   "bot-suggestion-accept-" + sug.ID,
																TextFunc: func() string { return locales.BotsSuggestionAccept(cx) },
																Variant:  ui.ButtonPrimary,
																Size:     ui.SizeSmall,
																OnPress:  func() { app.Bots.AcceptSuggestion(sug.ID) },
															},
															ui.Button{
																TestID:   "bot-suggestion-dismiss-" + sug.ID,
																TextFunc: func() string { return locales.BotsSuggestionDismiss(cx) },
																Variant:  ui.ButtonGhost,
																Size:     ui.SizeSmall,
																OnPress:  func() { app.Bots.DismissSuggestion(sug.ID) },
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
	}
}

func botItemsTab(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	newTitle := core.NewSignal(cx, "")
	newStatus := core.NewSignal(cx, string(protocol.BotItemPlanned))

	groupSection := func(status protocol.BotItemStatus, labelFn func() string) core.Node {
		filtered := core.NewMemoFunc(cx, func() []protocol.BotItem {
			var out []protocol.BotItem
			for _, it := range app.Bots.Items.Get() {
				if it.Status == status {
					out = append(out, it)
				}
			}
			return out
		}, nil)
		return core.Show{
			When: func() bool { return len(filtered.Get()) > 0 },
			Then: func(cx *core.Scope) core.Node {
				return core.View{
					Style: core.Style{Gap: 6},
					Children: []core.Node{
						core.Text{
							ContentFunc: func() string { return fmt.Sprintf("%s (%d)", labelFn(), len(filtered.Get())) },
							Style:       core.Style{FontSize: 13, FontWeight: core.FontWeightSemibold},
							StyleFunc:   ui.Colored(colors.Muted),
						},
						core.Each(filtered.Get, func(it protocol.BotItem) string { return it.ID },
							func(cx *core.Scope, item func() protocol.BotItem, _ func() int) core.Node {
								return botItemCard(cx, app, item, status == protocol.BotItemNeedsYou)
							}),
					},
				}
			},
		}
	}

	return core.View{
		TestID: "bot-items-tab",
		Style:  core.Style{Gap: 14},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 8},
				Children: []core.Node{
					core.View{
						Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(160)},
						Children: []core.Node{
							ui.Input{
								TestID:          "bot-item-new-title",
								Value:           newTitle.Get,
								OnChange:        newTitle.Set,
								PlaceholderFunc: func() string { return locales.BotsCreateItemPlaceholder(cx) },
							},
						},
					},
					ui.Select[string]{
						TestID:   "bot-item-new-status",
						Value:    newStatus.Get,
						OnChange: newStatus.Set,
						OptionsFunc: func() []ui.Option[string] {
							return []ui.Option[string]{
								{Value: string(protocol.BotItemNeedsYou), Label: locales.BotsNeedsYou(cx)},
								{Value: string(protocol.BotItemInProgress), Label: locales.BotsInProgress(cx)},
								{Value: string(protocol.BotItemWaiting), Label: locales.BotsWaiting(cx)},
								{Value: string(protocol.BotItemPlanned), Label: locales.BotsPlanned(cx)},
							}
						},
					},
					ui.Button{
						TestID:   "bot-item-create-btn",
						TextFunc: func() string { return locales.BotsCreateItemAdd(cx) },
						Variant:  ui.ButtonPrimary,
						Size:     ui.SizeSmall,
						OnPress: func() {
							b := app.Bots.SelectedBot()
							title := strings.TrimSpace(newTitle.GetUntracked())
							if b == nil || title == "" {
								return
							}
							app.Bots.UpsertItem(protocol.BotItem{
								BotID:  b.ID,
								Title:  title,
								Status: protocol.BotItemStatus(newStatus.GetUntracked()),
							})
							newTitle.Set("")
						},
					},
				},
			},
			groupSection(protocol.BotItemNeedsYou, func() string { return locales.BotsNeedsYou(cx) }),
			groupSection(protocol.BotItemInProgress, func() string { return locales.BotsInProgress(cx) }),
			groupSection(protocol.BotItemWaiting, func() string { return locales.BotsWaiting(cx) }),
			groupSection(protocol.BotItemPlanned, func() string { return locales.BotsPlanned(cx) }),
			groupSection(protocol.BotItemClosed, func() string { return locales.BotsClosed(cx) }),
		},
	}
}

func botItemCard(cx *core.Scope, app *state.AppState, item func() protocol.BotItem, showReplyBox bool) core.Node {
	colors := ui.ColorsOf(cx)
	it0 := item()
	replyVal := core.NewSignal(cx, "")
	handoffTarget := core.NewSignal(cx, "")

	otherBots := core.NewMemoFunc(cx, func() []protocol.Bot {
		curBotID := item().BotID
		var out []protocol.Bot
		for _, b := range app.Bots.Bots.Get() {
			if b.ID != curBotID {
				out = append(out, b)
			}
		}
		return out
	}, nil)

	return core.View{
		TestID: "bot-item-" + it0.ID,
		Style:  core.Style{Padding: core.All(12), CornerRadius: 10, BorderWidth: 1, Gap: 8},
		StyleFunc: func() core.Style {
			return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
		},
		Children: []core.Node{
			core.View{
				Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
				Children: []core.Node{
					core.Text{
						ContentFunc: func() string {
							it := item()
							return fmt.Sprintf("#%d %s", it.Number, it.Title)
						},
						Style:     core.Style{FontSize: 13.5, FontWeight: core.FontWeightSemibold, FlexGrow: 1, MinWidth: core.Pt(140)},
						StyleFunc: ui.Colored(colors.Text),
					},
					core.View{
						Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 6, FlexShrink: core.NoShrink},
						Children: []core.Node{
							core.Show{
								When: func() bool { return len(otherBots.Get()) > 0 && item().Status != protocol.BotItemClosed },
								Then: func(cx *core.Scope) core.Node {
									return ui.Select[string]{
										TestID: "bot-item-handoff-" + it0.ID,
										Value:  handoffTarget.Get,
										OnChange: func(targetID string) {
											if targetID == "" {
												return
											}
											handoffTarget.Set("")
											app.Bots.ReassignItem(it0.ID, "bot", targetID, "")
										},
										OptionsFunc: func() []ui.Option[string] {
											bots := otherBots.Get()
											opts := make([]ui.Option[string], 0, len(bots)+1)
											opts = append(opts, ui.Option[string]{Value: "", Label: locales.BotsHandOffSelect(cx)})
											for _, ob := range bots {
												opts = append(opts, ui.Option[string]{Value: ob.ID, Label: "@" + ob.Handle})
											}
											return opts
										},
									}
								},
							},
							ui.Button{
								TestID:   "bot-item-reassign-owner-" + it0.ID,
								TextFunc: func() string { return locales.BotsReassignOwner(cx) },
								Variant:  ui.ButtonGhost,
								Size:     ui.SizeSmall,
								OnPress:  func() { app.Bots.ReassignItem(it0.ID, "owner", "", "") },
							},
							core.Show{
								When: func() bool { return item().Status != protocol.BotItemClosed },
								Then: func(cx *core.Scope) core.Node {
									return ui.Button{
										TestID:   "bot-item-close-" + it0.ID,
										TextFunc: func() string { return locales.BotsCloseItem(cx) },
										Variant:  ui.ButtonGhost,
										Size:     ui.SizeSmall,
										OnPress: func() {
											cp := item()
											cp.Status = protocol.BotItemClosed
											app.Bots.UpsertItem(cp)
										},
									}
								},
							},
							ui.IconButton{
								TestID:    "bot-item-delete-" + it0.ID,
								Icon:      lucide.Trash,
								LabelFunc: func() string { return locales.ActionDelete(cx) },
								OnPress:   func() { app.Bots.DeleteItem(it0.ID) },
							},
						},
					},
				},
			},
			core.Show{
				When: func() bool { return strings.TrimSpace(item().WaitReason) != "" },
				Then: func(cx *core.Scope) core.Node {
					return core.Text{
						ContentFunc: func() string { return locales.BotsWaiting(cx) + ": " + item().WaitReason },
						Style:       core.Style{FontSize: 11.5, FontWeight: core.FontWeightMedium},
						StyleFunc:   ui.Colored(colors.Accent),
					}
				},
			},
			core.Show{
				When: func() bool { return strings.TrimSpace(item().Summary) != "" },
				Then: func(cx *core.Scope) core.Node {
					return core.Text{
						ContentFunc: func() string { return item().Summary },
						Style:       core.Style{FontSize: 12.5},
						StyleFunc:   ui.Colored(colors.Muted),
					}
				},
			},
			core.Show{
				When: func() bool { return len(item().Comments) > 0 },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Gap: 4, Padding: core.Edges{Left: 8}, Borders: core.Edges{Left: 2}},
						StyleFunc: func() core.Style {
							return core.Style{BorderColors: core.EdgeColors{Left: colors.Line()}}
						},
						Children: []core.Node{
							core.Each(func() []protocol.BotItemComment { return item().Comments }, func(c protocol.BotItemComment) string { return c.ID },
								func(cx *core.Scope, ci func() protocol.BotItemComment, _ func() int) core.Node {
									c := ci()
									return core.Text{
										Content:   fmt.Sprintf("%s: %s", c.AuthorName, c.Body),
										Style:     core.Style{FontSize: 12},
										StyleFunc: ui.Colored(colors.Muted),
									}
								}),
						},
					}
				},
			},
			core.Show{
				When: func() bool { return len(item().SuggestedReplies) > 0 },
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6},
						Children: []core.Node{
							core.Each(func() []string { return item().SuggestedReplies }, func(s string) string { return s },
								func(cx *core.Scope, opt func() string, idx func() int) core.Node {
									return ui.Button{
										TestID:   fmt.Sprintf("bot-item-reply-chip-%s-%d", it0.ID, idx()),
										TextFunc: opt,
										Variant:  ui.ButtonSecondary,
										Size:     ui.SizeSmall,
										OnPress:  func() { app.Bots.ReplyItem(it0.ID, opt()) },
									}
								}),
						},
					}
				},
			},
			core.Show{
				When: func() bool { return showReplyBox },
				Then: func(cx *core.Scope) core.Node {
					sendReply := func() {
						txt := strings.TrimSpace(replyVal.GetUntracked())
						if txt == "" {
							return
						}
						app.Bots.ReplyItem(it0.ID, txt)
						replyVal.Set("")
					}
					return core.View{
						Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 6},
						Children: []core.Node{
							core.View{
								Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(160)},
								Children: []core.Node{
									ui.Input{
										TestID:          "bot-item-reply-input-" + it0.ID,
										Value:           replyVal.Get,
										OnChange:        replyVal.Set,
										OnSubmit:        func(string) { sendReply() },
										PlaceholderFunc: func() string { return locales.BotsReplyPlaceholder(cx) },
									},
								},
							},
							ui.Button{
								TestID:   "bot-item-reply-send-" + it0.ID,
								TextFunc: func() string { return locales.BotsSendReply(cx) },
								Variant:  ui.ButtonPrimary,
								Size:     ui.SizeSmall,
								OnPress:  sendReply,
							},
						},
					}
				},
			},
		},
	}
}

func botMemoryTab(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	soulDraft := core.NewSignal(cx, "")
	memDraft := core.NewSignal(cx, "")
	topicSlug := core.NewSignal(cx, "")
	topicBody := core.NewSignal(cx, "")
	skillSlug := core.NewSignal(cx, "")
	skillBody := core.NewSignal(cx, "")

	cx.Effect(func() {
		if snap := app.Bots.Memory.Get(); snap != nil {
			cx.Untrack(func() {
				soulDraft.Set(snap.Soul)
				memDraft.Set(snap.Memory)
			})
		}
	})

	return core.View{
		TestID: "bot-memory-tab",
		Style:  core.Style{Gap: 16},
		Children: []core.Node{
			// Disk folder path indicator
			core.Show{
				When: func() bool {
					s := app.Bots.Memory.Get()
					return s != nil && s.Dir != ""
				},
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Symmetric(6, 10), CornerRadius: 8, BorderWidth: 1, Gap: 8},
						StyleFunc: func() core.Style {
							return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
						},
						Children: []core.Node{
							core.Text{
								TestID: "bot-memory-dir",
								ContentFunc: func() string {
									if s := app.Bots.Memory.Get(); s != nil {
										return locales.BotsFolderLabel(cx) + ": " + s.Dir
									}
									return ""
								},
								MaxLines:  1,
								Style:     core.Style{FontSize: 11.5, FontFamily: ui.Mono, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
								StyleFunc: ui.Colored(colors.Faint),
							},
							ui.IconButton{
								Icon:      lucide.Copy,
								Size:      22,
								LabelFunc: func() string { return locales.ActionCopy(cx) },
								OnPress: func() {
									if s := app.Bots.Memory.Get(); s != nil && s.Dir != "" {
										cx.SetClipboard(s.Dir)
									}
								},
							},
						},
					}
				},
			},

			// Soul editor
			core.View{
				Style: core.Style{Gap: 6},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
						Children: []core.Node{
							core.Text{ContentFunc: func() string { return locales.BotsSoulTitle(cx) }, Style: core.Style{FontSize: 13.5, FontWeight: core.FontWeightSemibold}, StyleFunc: ui.Colored(colors.Text)},
							ui.Button{
								TestID:   "bot-soul-save-btn",
								TextFunc: func() string { return locales.ActionSave(cx) },
								Variant:  ui.ButtonPrimary,
								Size:     ui.SizeSmall,
								OnPress: func() {
									if b := app.Bots.SelectedBot(); b != nil {
										app.Bots.SaveSoul(b.ID, soulDraft.GetUntracked())
									}
								},
							},
						},
					},
					ui.Input{
						TestID:    "bot-soul-editor",
						Value:     soulDraft.Get,
						OnChange:  soulDraft.Set,
						Multiline: true,
						Style:     core.Style{Height: core.Pt(140), FontFamily: ui.Mono},
					},
				},
			},

			// Memory editor + Upkeep + Undo
			core.View{
				Style: core.Style{Gap: 6},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
						Children: []core.Node{
							core.Text{ContentFunc: func() string { return locales.BotsMemoryTitle(cx) }, Style: core.Style{FontSize: 13.5, FontWeight: core.FontWeightSemibold}, StyleFunc: ui.Colored(colors.Text)},
							core.View{
								Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6},
								Children: []core.Node{
									ui.Button{
										TestID:   "bot-memory-upkeep-btn",
										TextFunc: func() string { return locales.BotsMemoryUpkeep(cx) },
										Variant:  ui.ButtonSecondary,
										Size:     ui.SizeSmall,
										Busy:     app.Bots.UpkeepBusy.Get,
										OnPress: func() {
											if b := app.Bots.SelectedBot(); b != nil {
												app.Bots.RunMemoryUpkeep(b.ID)
											}
										},
									},
									core.Show{
										When: func() bool {
											s := app.Bots.Memory.Get()
											return s != nil && s.CanUndoMemory
										},
										Then: func(cx *core.Scope) core.Node {
											return ui.Button{
												TestID:   "bot-memory-undo-btn",
												TextFunc: func() string { return locales.BotsMemoryUndo(cx) },
												Variant:  ui.ButtonSecondary,
												Size:     ui.SizeSmall,
												OnPress: func() {
													if b := app.Bots.SelectedBot(); b != nil {
														app.Bots.UndoMemory(b.ID)
													}
												},
											}
										},
									},
									ui.Button{
										TestID:   "bot-memory-save-btn",
										TextFunc: func() string { return locales.ActionSave(cx) },
										Variant:  ui.ButtonPrimary,
										Size:     ui.SizeSmall,
										OnPress: func() {
											if b := app.Bots.SelectedBot(); b != nil {
												app.Bots.SaveMemory(b.ID, memDraft.GetUntracked())
											}
										},
									},
								},
							},
						},
					},
					ui.Input{
						TestID:    "bot-memory-editor",
						Value:     memDraft.Get,
						OnChange:  memDraft.Set,
						Multiline: true,
						Style:     core.Style{Height: core.Pt(130), FontFamily: ui.Mono},
					},
					core.Show{
						When: func() bool {
							s := app.Bots.Memory.Get()
							return s != nil && strings.TrimSpace(s.LastMemoryDiff) != ""
						},
						Then: func(cx *core.Scope) core.Node {
							return core.Text{
								TestID: "bot-memory-diff",
								ContentFunc: func() string {
									if s := app.Bots.Memory.Get(); s != nil {
										return s.LastMemoryDiff
									}
									return ""
								},
								Style:     core.Style{FontSize: 11.5},
								StyleFunc: ui.Colored(colors.Faint),
							}
						},
					},
				},
			},

			// Topics CRUD
			core.View{
				Style: core.Style{Gap: 6},
				Children: []core.Node{
					core.Text{ContentFunc: func() string { return locales.BotsTopicsTitle(cx) }, Style: core.Style{FontSize: 13.5, FontWeight: core.FontWeightSemibold}, StyleFunc: ui.Colored(colors.Text)},
					core.Show{
						When: func() bool {
							s := app.Bots.Memory.Get()
							return s != nil && len(s.Topics) > 0
						},
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Gap: 4},
								Children: []core.Node{
									core.Each(func() []protocol.BotMemoryTopic {
										if s := app.Bots.Memory.Get(); s != nil {
											return s.Topics
										}
										return nil
									}, func(t protocol.BotMemoryTopic) string { return t.Slug },
										func(cx *core.Scope, item func() protocol.BotMemoryTopic, _ func() int) core.Node {
											t0 := item()
											return core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Symmetric(6, 10), CornerRadius: 8, BorderWidth: 1, Gap: 8},
												StyleFunc: func() core.Style {
													return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
												},
												Children: []core.Node{
													base.Button{
														TestID:    "bot-topic-edit-" + t0.Slug,
														LabelFunc: func() string { return "memory/" + item().Slug + ".md" },
														OnPress: func(core.PressEvent) {
															cur := item()
															topicSlug.Set(cur.Slug)
															topicBody.Set(cur.Content)
														},
														Style: core.Style{Gap: 3, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Width: core.Pct(100), AlignItems: core.AlignStretch},
														Children: []core.Node{
															core.Text{ContentFunc: func() string { return "memory/" + item().Slug + ".md" }, Style: core.Style{FontSize: 12, FontWeight: core.FontWeightSemibold, FontFamily: ui.Mono}, StyleFunc: ui.Colored(colors.Text)},
															core.Text{ContentFunc: func() string { return protocol.PreviewText(protocol.PlainMarkdown(item().Content)) }, MaxLines: 2, Style: core.Style{FontSize: 12, Width: core.Pct(100)}, StyleFunc: ui.Colored(colors.Muted)},
														},
													},
													ui.IconButton{
														TestID:    "bot-topic-delete-" + t0.Slug,
														Icon:      lucide.Trash,
														LabelFunc: func() string { return locales.ActionDelete(cx) },
														OnPress: func() {
															if b := app.Bots.SelectedBot(); b != nil {
																app.Bots.SaveTopic(b.ID, item().Slug, "")
															}
														},
													},
												},
											}
										}),
								},
							}
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 6},
						Children: []core.Node{
							core.View{
								Style: core.Style{Width: core.Pt(160), FlexShrink: core.NoShrink},
								Children: []core.Node{
									ui.Input{TestID: "bot-topic-slug", Value: topicSlug.Get, OnChange: topicSlug.Set, PlaceholderFunc: func() string { return locales.BotsTopicSlugPlaceholder(cx) }},
								},
							},
							core.View{
								Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(160)},
								Children: []core.Node{
									ui.Input{
										TestID:          "bot-topic-content",
										Value:           topicBody.Get,
										OnChange:        topicBody.Set,
										OnSubmit:        func(string) {
											if b := app.Bots.SelectedBot(); b != nil && strings.TrimSpace(topicSlug.GetUntracked()) != "" {
												app.Bots.SaveTopic(b.ID, topicSlug.GetUntracked(), topicBody.GetUntracked())
												topicSlug.Set("")
												topicBody.Set("")
											}
										},
										PlaceholderFunc: func() string { return locales.BotsTopicContentPlaceholder(cx) },
									},
								},
							},
							core.View{
								Style: core.Style{FlexShrink: core.NoShrink},
								Children: []core.Node{
									ui.Button{
										TestID:   "bot-topic-save-btn",
										TextFunc: func() string { return locales.ActionSave(cx) },
										Variant:  ui.ButtonSecondary,
										Size:     ui.SizeSmall,
										OnPress: func() {
											if b := app.Bots.SelectedBot(); b != nil && strings.TrimSpace(topicSlug.GetUntracked()) != "" {
												app.Bots.SaveTopic(b.ID, topicSlug.GetUntracked(), topicBody.GetUntracked())
												topicSlug.Set("")
												topicBody.Set("")
											}
										},
									},
								},
							},
						},
					},
				},
			},

			// Skills CRUD
			core.View{
				TestID: "bot-skills-list",
				Style:  core.Style{Gap: 6},
				Children: []core.Node{
					core.Text{ContentFunc: func() string { return locales.BotsSkillsTitle(cx) }, Style: core.Style{FontSize: 13.5, FontWeight: core.FontWeightSemibold}, StyleFunc: ui.Colored(colors.Text)},
					core.Show{
						When: func() bool {
							s := app.Bots.Memory.Get()
							return s != nil && len(s.Skills) > 0
						},
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Gap: 4},
								Children: []core.Node{
									core.Each(func() []protocol.BotSkillFile {
										if s := app.Bots.Memory.Get(); s != nil {
											return s.Skills
										}
										return nil
									}, func(sk protocol.BotSkillFile) string { return sk.Slug },
										func(cx *core.Scope, item func() protocol.BotSkillFile, _ func() int) core.Node {
											sk0 := item()
											return core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Symmetric(6, 10), CornerRadius: 8, BorderWidth: 1, Gap: 8},
												StyleFunc: func() core.Style {
													return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
												},
												Children: []core.Node{
													base.Button{
														TestID:    "bot-skill-edit-" + sk0.Slug,
														LabelFunc: func() string { return "skills/" + item().Slug + "/SKILL.md" },
														OnPress: func(core.PressEvent) {
															cur := item()
															skillSlug.Set(cur.Slug)
															skillBody.Set(cur.Content)
														},
														Style: core.Style{Gap: 3, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0), Width: core.Pct(100), AlignItems: core.AlignStretch},
														Children: []core.Node{
															core.Text{ContentFunc: func() string { return "skills/" + item().Slug + "/SKILL.md" }, Style: core.Style{FontSize: 12, FontWeight: core.FontWeightSemibold, FontFamily: ui.Mono}, StyleFunc: ui.Colored(colors.Text)},
															core.Text{ContentFunc: func() string { return protocol.PreviewText(protocol.PlainMarkdown(item().Content)) }, MaxLines: 2, Style: core.Style{FontSize: 12, Width: core.Pct(100)}, StyleFunc: ui.Colored(colors.Muted)},
														},
													},
													ui.IconButton{
														TestID:    "bot-skill-delete-" + sk0.Slug,
														Icon:      lucide.Trash,
														LabelFunc: func() string { return locales.ActionDelete(cx) },
														OnPress: func() {
															if b := app.Bots.SelectedBot(); b != nil {
																app.Bots.SaveSkill(b.ID, item().Slug, "")
															}
														},
													},
												},
											}
										}),
								},
							}
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 6},
						Children: []core.Node{
							core.View{
								Style: core.Style{Width: core.Pt(160), FlexShrink: core.NoShrink},
								Children: []core.Node{
									ui.Input{TestID: "bot-skill-slug", Value: skillSlug.Get, OnChange: skillSlug.Set, PlaceholderFunc: func() string { return locales.BotsSkillSlugPlaceholder(cx) }},
								},
							},
							core.View{
								Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(160)},
								Children: []core.Node{
									ui.Input{
										TestID:          "bot-skill-content",
										Value:           skillBody.Get,
										OnChange:        skillBody.Set,
										OnSubmit:        func(string) {
											if b := app.Bots.SelectedBot(); b != nil && strings.TrimSpace(skillSlug.GetUntracked()) != "" {
												app.Bots.SaveSkill(b.ID, skillSlug.GetUntracked(), skillBody.GetUntracked())
												skillSlug.Set("")
												skillBody.Set("")
											}
										},
										PlaceholderFunc: func() string { return locales.BotsSkillContentPlaceholder(cx) },
									},
								},
							},
							core.View{
								Style: core.Style{FlexShrink: core.NoShrink},
								Children: []core.Node{
									ui.Button{
										TestID:   "bot-skill-save-btn",
										TextFunc: func() string { return locales.ActionSave(cx) },
										Variant:  ui.ButtonSecondary,
										Size:     ui.SizeSmall,
										OnPress: func() {
											if b := app.Bots.SelectedBot(); b != nil && strings.TrimSpace(skillSlug.GetUntracked()) != "" {
												app.Bots.SaveSkill(b.ID, skillSlug.GetUntracked(), skillBody.GetUntracked())
												skillSlug.Set("")
												skillBody.Set("")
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

func botAccessTab(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	nameDraft := core.NewSignal(cx, "")
	purposeDraft := core.NewSignal(cx, "")
	connKind := core.NewSignal(cx, string(protocol.BotConnectorSlack))
	connTarget := core.NewSignal(cx, "")
	accessSource := core.NewSignal(cx, string(protocol.BotConnectorSlack))
	accessPrincipal := core.NewSignal(cx, "")
	accessName := core.NewSignal(cx, "")

	cx.Effect(func() {
		if b := app.Bots.SelectedBot(); b != nil {
			cx.Untrack(func() {
				nameDraft.Set(b.Name)
				purposeDraft.Set(b.Purpose)
			})
		}
	})

	saveProfile := func() {
		b := app.Bots.SelectedBot()
		name := strings.TrimSpace(nameDraft.GetUntracked())
		if b == nil || name == "" {
			return
		}
		purpose := strings.TrimSpace(purposeDraft.GetUntracked())
		app.Bots.UpdateBot(protocol.BotUpdateRequest{
			BotID:   b.ID,
			Name:    &name,
			Purpose: &purpose,
		})
	}

	return core.View{
		TestID: "bot-access-tab",
		Style:  core.Style{Gap: 20},
		Children: []core.Node{
			// Bot Settings (Identity, Provider, Model, Permissions, Look Around, Memory Upkeep)
			ui.FormSection{
				TitleFunc: func() string { return locales.BotsProfileTitle(cx) },
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(10, 14)},
						Children: []core.Node{
							core.View{
								Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(160)},
								Children: []core.Node{
									ui.Input{
										TestID:          "bot-edit-name",
										Value:           nameDraft.Get,
										OnChange:        nameDraft.Set,
										OnSubmit:        func(string) { saveProfile() },
										PlaceholderFunc: func() string { return locales.BotsFieldName(cx) },
										LabelFunc:       func() string { return locales.BotsFieldName(cx) },
									},
								},
							},
							core.View{
								Style: core.Style{FlexGrow: 2, MinWidth: core.Pt(200)},
								Children: []core.Node{
									ui.Input{
										TestID:          "bot-edit-purpose",
										Value:           purposeDraft.Get,
										OnChange:        purposeDraft.Set,
										OnSubmit:        func(string) { saveProfile() },
										PlaceholderFunc: func() string { return locales.BotsFieldPurpose(cx) },
										LabelFunc:       func() string { return locales.BotsFieldPurpose(cx) },
									},
								},
							},
							ui.Button{
								TestID:   "bot-edit-profile-save",
								TextFunc: func() string { return locales.ActionSave(cx) },
								Variant:  ui.ButtonSecondary,
								Size:     ui.SizeSmall,
								OnPress:  saveProfile,
							},
						},
					},
					ui.FormRow{
						TitleFunc: func() string { return locales.ComposerProvider(cx) },
						Control: ui.Select[string]{
							TestID: "bot-provider-select",
							Value: func() string {
								if b := app.Bots.SelectedBot(); b != nil {
									return b.Provider
								}
								return ""
							},
							OnChange: func(v string) {
								if b := app.Bots.SelectedBot(); b != nil && v != "" && v != b.Provider {
									empty := ""
									app.Bots.UpdateBot(protocol.BotUpdateRequest{
										BotID:    b.ID,
										Provider: &v,
										Model:    &empty,
									})
								}
							},
							OptionsFunc: func() []ui.Option[string] {
								var opts []ui.Option[string]
								seen := map[string]bool{}
								for _, p := range app.Providers.Get() {
									if !p.Enabled {
										continue
									}
									lbl := p.Label
									if lbl == "" {
										lbl = p.Provider
									}
									opts = append(opts, ui.Option[string]{Value: p.Provider, Label: lbl})
									seen[p.Provider] = true
								}
								if b := app.Bots.SelectedBot(); b != nil && b.Provider != "" && !seen[b.Provider] {
									opts = append(opts, ui.Option[string]{Value: b.Provider, Label: b.Provider})
								}
								return opts
							},
						},
					},
					ui.FormRow{
						TitleFunc: func() string { return locales.ComposerModel(cx) },
						Control: ui.Select[string]{
							TestID: "bot-model-select",
							Value: func() string {
								if b := app.Bots.SelectedBot(); b != nil {
									return b.Model
								}
								return ""
							},
							OnChange: func(v string) {
								if b := app.Bots.SelectedBot(); b != nil && v != b.Model {
									app.Bots.UpdateBot(protocol.BotUpdateRequest{BotID: b.ID, Model: &v})
								}
							},
							OptionsFunc: func() []ui.Option[string] {
								opts := []ui.Option[string]{{Value: "", Label: locales.SavedPromptFieldDefault(cx)}}
								b := app.Bots.SelectedBot()
								if b == nil {
									return opts
								}
								seen := map[string]bool{"": true}
								if p := app.ProviderByID(b.Provider); p != nil {
									for _, m := range p.Models {
										if seen[m.ID] {
											continue
										}
										lbl := m.Label
										if lbl == "" {
											lbl = m.ID
										}
										opts = append(opts, ui.Option[string]{Value: m.ID, Label: lbl})
										seen[m.ID] = true
									}
								}
								if b.Model != "" && !seen[b.Model] {
									opts = append(opts, ui.Option[string]{Value: b.Model, Label: b.Model})
								}
								return opts
							},
						},
					},
					ui.FormRow{
						TitleFunc: func() string { return locales.BotsPermissionMode(cx) },
						Control: ui.Select[string]{
							TestID: "bot-permission-select",
							Value: func() string {
								if b := app.Bots.SelectedBot(); b != nil {
									return string(b.PermissionMode)
								}
								return string(protocol.BotPermAsk)
							},
							OnChange: func(v string) {
								if b := app.Bots.SelectedBot(); b != nil {
									pm := protocol.BotPermissionMode(v)
									app.Bots.UpdateBot(protocol.BotUpdateRequest{BotID: b.ID, PermissionMode: &pm})
								}
							},
							OptionsFunc: func() []ui.Option[string] {
								return []ui.Option[string]{
									{Value: string(protocol.BotPermAsk), Label: locales.BotsPermAsk(cx)},
									{Value: string(protocol.BotPermAcceptEdits), Label: locales.BotsPermAcceptEdits(cx)},
									{Value: string(protocol.BotPermAuto), Label: locales.BotsPermAuto(cx)},
									{Value: string(protocol.BotPermFull), Label: locales.BotsPermFull(cx)},
								}
							},
						},
					},
					ui.FormRow{
						TitleFunc: func() string { return locales.BotsLookAroundInterval(cx) },
						Control: ui.Select[string]{
							TestID: "bot-lookaround-select",
							Value: func() string {
								b := app.Bots.SelectedBot()
								if b == nil || !b.LookAroundEnabled || b.LookAroundHours <= 0 {
									return "0"
								}
								return strconv.Itoa(b.LookAroundHours)
							},
							OnChange: func(v string) {
								if b := app.Bots.SelectedBot(); b != nil {
									hrs, _ := strconv.Atoi(v)
									enabled := hrs > 0
									app.Bots.UpdateBot(protocol.BotUpdateRequest{
										BotID:             b.ID,
										LookAroundEnabled: &enabled,
										LookAroundHours:   &hrs,
									})
								}
							},
							OptionsFunc: func() []ui.Option[string] {
								return []ui.Option[string]{
									{Value: "0", Label: locales.BotsUpkeepOff(cx)},
									{Value: "2", Label: "2h"},
									{Value: "4", Label: "4h"},
									{Value: "8", Label: "8h"},
									{Value: "12", Label: "12h"},
								}
							},
						},
					},
					ui.FormRow{
						TitleFunc: func() string { return locales.BotsMemoryUpkeepLabel(cx) },
						Control: ui.Select[string]{
							TestID: "bot-upkeep-select",
							Value: func() string {
								if b := app.Bots.SelectedBot(); b != nil && b.MemoryUpkeep != "" {
									return string(b.MemoryUpkeep)
								}
								return string(protocol.BotMemoryUpkeepDaily)
							},
							OnChange: func(v string) {
								if b := app.Bots.SelectedBot(); b != nil {
									freq := protocol.BotMemoryUpkeepFrequency(v)
									app.Bots.UpdateBot(protocol.BotUpdateRequest{BotID: b.ID, MemoryUpkeep: &freq})
								}
							},
							OptionsFunc: func() []ui.Option[string] {
								return []ui.Option[string]{
									{Value: string(protocol.BotMemoryUpkeepDaily), Label: locales.BotsUpkeepDaily(cx)},
									{Value: string(protocol.BotMemoryUpkeepWeekly), Label: locales.BotsUpkeepWeekly(cx)},
									{Value: string(protocol.BotMemoryUpkeepOff), Label: locales.BotsUpkeepOff(cx)},
								}
							},
						},
					},
				},
			},

			// Connectors
			core.View{
				Style: core.Style{Gap: 8},
				Children: []core.Node{
					core.Text{ContentFunc: func() string { return locales.BotsConnectorsTitle(cx) }, Style: core.Style{FontSize: 14, FontWeight: core.FontWeightSemibold}, StyleFunc: ui.Colored(colors.Text)},
					core.View{
						Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 8},
						Children: []core.Node{
							ui.Select[string]{
								TestID:   "bot-connector-kind",
								Value:    connKind.Get,
								OnChange: connKind.Set,
								Options: []ui.Option[string]{
									{Value: string(protocol.BotConnectorSlack), Label: "Slack"},
									{Value: string(protocol.BotConnectorGitHub), Label: "GitHub"},
									{Value: string(protocol.BotConnectorLinear), Label: "Linear"},
									{Value: string(protocol.BotConnectorGoogle), Label: "Google"},
									{Value: string(protocol.BotConnectorWebhook), Label: "Webhook"},
									{Value: string(protocol.BotConnectorMCP), Label: "MCP"},
								},
							},
							core.View{
								Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(160)},
								Children: []core.Node{
									ui.Input{TestID: "bot-connector-target", Value: connTarget.Get, OnChange: connTarget.Set, PlaceholderFunc: func() string { return locales.BotsConnectorTargetPlaceholder(cx) }},
								},
							},
							ui.Button{
								TestID:   "bot-connector-add-btn",
								TextFunc: func() string { return locales.BotsConnectorAdd(cx) },
								Variant:  ui.ButtonPrimary,
								Size:     ui.SizeSmall,
								OnPress: func() {
									if b := app.Bots.SelectedBot(); b != nil {
										app.Bots.UpsertConnector(protocol.BotConnector{
											BotID:         b.ID,
											Kind:          protocol.BotConnectorKind(connKind.GetUntracked()),
											Enabled:       true,
											ChannelOrRepo: strings.TrimSpace(connTarget.GetUntracked()),
										})
										connTarget.Set("")
									}
								},
							},
						},
					},
					core.Show{
						When: func() bool { return app.Bots.RotatedWebhookSecret.Get() != "" },
						Then: func(cx *core.Scope) core.Node {
							return core.View{
								TestID: "bot-rotated-secret-banner",
								Style:  core.Style{Padding: core.All(10), CornerRadius: 8, BorderWidth: 1, Gap: 6},
								StyleFunc: func() core.Style {
									return core.Style{Background: colors.Inset(), BorderColor: colors.Accent()}
								},
								Children: []core.Node{
									core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
										Children: []core.Node{
											core.Text{ContentFunc: func() string { return locales.BotsConnectorNewSecret(cx) }, Style: core.Style{FontSize: 12, FontWeight: core.FontWeightSemibold}, StyleFunc: ui.Colored(colors.Accent)},
											core.View{
												Style: core.Style{Direction: core.Row, Gap: 6},
												Children: []core.Node{
													ui.Button{
														TestID:   "bot-secret-copy-btn",
														TextFunc: func() string { return locales.BotsCopySecret(cx) },
														Variant:  ui.ButtonSecondary,
														Size:     ui.SizeSmall,
														OnPress:  func() { cx.SetClipboard(app.Bots.RotatedWebhookSecret.GetUntracked()) },
													},
													ui.Button{
														TestID:   "bot-secret-dismiss-btn",
														TextFunc: func() string { return locales.BotsDismissBanner(cx) },
														Variant:  ui.ButtonGhost,
														Size:     ui.SizeSmall,
														OnPress:  func() { app.Bots.RotatedWebhookSecret.Set("") },
													},
												},
											},
										},
									},
									core.Text{ContentFunc: app.Bots.RotatedWebhookSecret.Get, Style: core.Style{FontSize: 12}, StyleFunc: ui.Colored(colors.Text)},
								},
							}
						},
					},
					core.Each(app.Bots.Connectors.Get, func(c protocol.BotConnector) string { return c.ID },
						func(cx *core.Scope, item func() protocol.BotConnector, _ func() int) core.Node {
							c0 := item()
							return core.View{
								TestID: "bot-connector-row-" + c0.ID,
								Style:  core.Style{Padding: core.All(10), CornerRadius: 8, BorderWidth: 1, Gap: 6},
								StyleFunc: func() core.Style {
									return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
								},
								Children: []core.Node{
									core.View{
										Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
										Children: []core.Node{
											core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 8, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(160)},
												Children: []core.Node{
													ui.Badge{
														TextFunc: func() string { return strings.ToUpper(string(item().Kind)) },
													},
													core.Text{
														ContentFunc: func() string {
															handle := ""
															if b := app.Bots.SelectedBot(); b != nil {
																handle = b.Handle
															}
															return localizedConnectorHint(cx, item(), handle)
														},
														Style:     core.Style{FontSize: 12.5, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
														StyleFunc: ui.Colored(colors.Text),
													},
												},
											},
											core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexShrink: core.NoShrink},
												Children: []core.Node{
													core.Show{
														When: func() bool { return item().WebhookURL != "" },
														Then: func(cx *core.Scope) core.Node {
															return ui.Button{
																TestID:   "bot-connector-rotate-" + c0.ID,
																TextFunc: func() string { return locales.BotsConnectorRotateKey(cx) },
																Variant:  ui.ButtonSecondary,
																Size:     ui.SizeSmall,
																OnPress: func() {
																	c := item()
																	app.Bots.RotateConnectorKey(c.BotID, c.ID)
																},
															}
														},
													},
													ui.Switch{
														Checked: func() bool { return item().Enabled },
														OnChange: func(v bool) {
															cp := item()
															cp.Enabled = v
															app.Bots.UpsertConnector(cp)
														},
													},
													ui.IconButton{
														TestID:    "bot-connector-delete-" + c0.ID,
														Icon:      lucide.Trash,
														LabelFunc: func() string { return locales.ActionDelete(cx) },
														OnPress: func() {
															c := item()
															app.Bots.DeleteConnector(c.BotID, c.ID)
														},
													},
												},
											},
										},
									},
									core.Show{
										When: func() bool { return item().WebhookURL != "" },
										Then: func(cx *core.Scope) core.Node {
											return core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Symmetric(4, 8), CornerRadius: 6, Gap: 8},
												StyleFunc: func() core.Style {
													return core.Style{Background: colors.Surface()}
												},
												Children: []core.Node{
													core.Text{
														ContentFunc: func() string {
															c := item()
															if c.WebhookKeyHint != "" {
																return c.WebhookURL + " · " + c.WebhookKeyHint
															}
															return c.WebhookURL
														},
														MaxLines:  1,
														Style:     core.Style{FontSize: 11.5, FontFamily: ui.Mono, FlexGrow: 1, FlexShrink: core.Shrink(1), MinWidth: core.Pt(0)},
														StyleFunc: ui.Colored(colors.Faint),
													},
													ui.Button{
														TestID:   "bot-connector-copy-url-" + c0.ID,
														Icon:     lucide.Copy,
														TextFunc: func() string { return locales.BotsCopyUrl(cx) },
														Variant:  ui.ButtonGhost,
														Size:     ui.SizeSmall,
														OnPress:  func() { cx.SetClipboard(item().WebhookURL) },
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

			// Who Can Ask
			core.View{
				TestID: "bot-who-can-ask-section",
				Style:  core.Style{Gap: 8},
				Children: []core.Node{
					core.View{
						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween},
						Children: []core.Node{
							core.Text{ContentFunc: func() string { return locales.BotsWhoCanAskTitle(cx) }, Style: core.Style{FontSize: 14, FontWeight: core.FontWeightSemibold}, StyleFunc: ui.Colored(colors.Text)},
							ui.Button{
								TestID:   "bot-keep-only-me-btn",
								TextFunc: func() string { return locales.BotsKeepOnlyMe(cx) },
								Variant:  ui.ButtonSecondary,
								Size:     ui.SizeSmall,
								OnPress: func() {
									if b := app.Bots.SelectedBot(); b != nil {
										app.Bots.KeepOnlyMe(b.ID)
									}
								},
							},
						},
					},
					core.View{
						Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 8},
						Children: []core.Node{
							core.View{
								Style: core.Style{FlexShrink: core.NoShrink},
								Children: []core.Node{
									ui.Select[string]{
										TestID:   "bot-access-source",
										Value:    accessSource.Get,
										OnChange: accessSource.Set,
										Options: []ui.Option[string]{
											{Value: string(protocol.BotConnectorSlack), Label: "Slack"},
											{Value: string(protocol.BotConnectorGitHub), Label: "GitHub"},
											{Value: string(protocol.BotConnectorLinear), Label: "Linear"},
										},
									},
								},
							},
							core.View{
								Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(140)},
								Children: []core.Node{
									ui.Input{TestID: "bot-access-principal", Value: accessPrincipal.Get, OnChange: accessPrincipal.Set, PlaceholderFunc: func() string { return locales.BotsAccessPrincipalPlaceholder(cx) }},
								},
							},
							core.View{
								Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(120)},
								Children: []core.Node{
									ui.Input{TestID: "bot-access-name", Value: accessName.Get, OnChange: accessName.Set, PlaceholderFunc: func() string { return locales.BotsAccessNamePlaceholder(cx) }},
								},
							},
							core.View{
								Style: core.Style{FlexShrink: core.NoShrink},
								Children: []core.Node{
									ui.Button{
										TestID:   "bot-access-add-btn",
										TextFunc: func() string { return locales.BotsWhoCanAskAdd(cx) },
										Variant:  ui.ButtonPrimary,
										Size:     ui.SizeSmall,
										OnPress: func() {
											b := app.Bots.SelectedBot()
											p := strings.TrimSpace(accessPrincipal.GetUntracked())
											if b == nil || p == "" {
												return
											}
											app.Bots.AddAccessRule(protocol.BotAccessRule{
												BotID:       b.ID,
												Source:      protocol.BotConnectorKind(accessSource.GetUntracked()),
												Principal:   p,
												DisplayName: strings.TrimSpace(accessName.GetUntracked()),
											})
											accessPrincipal.Set("")
											accessName.Set("")
										},
									},
								},
							},
						},
					},
					core.Show{
						When: func() bool { return len(app.Bots.AccessRules.Get()) == 0 },
						Then: func(cx *core.Scope) core.Node {
							return core.Text{
								TestID:      "bot-who-can-ask-empty",
								ContentFunc: func() string { return locales.BotsWhoCanAskEmpty(cx) },
								Style:       core.Style{FontSize: 12.5},
								StyleFunc:   ui.Colored(colors.Muted),
							}
						},
						Else: func(cx *core.Scope) core.Node {
							return core.View{
								Style: core.Style{Gap: 6},
								Children: []core.Node{
									core.Each(app.Bots.AccessRules.Get, func(r protocol.BotAccessRule) string { return r.ID },
										func(cx *core.Scope, item func() protocol.BotAccessRule, _ func() int) core.Node {
											r := item()
											return core.View{
												TestID: "bot-access-rule-" + r.ID,
												Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Symmetric(6, 10), CornerRadius: 8, BorderWidth: 1},
												StyleFunc: func() core.Style {
													return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
												},
												Children: []core.Node{
													core.Text{
														ContentFunc: func() string {
															r := item()
															if strings.TrimSpace(r.DisplayName) != "" {
																return fmt.Sprintf("%s · %s (%s)", r.Source, r.Principal, r.DisplayName)
															}
															return fmt.Sprintf("%s · %s", r.Source, r.Principal)
														},
														Style:     core.Style{FontSize: 12.5},
														StyleFunc: ui.Colored(colors.Text),
													},
													ui.IconButton{
														Icon:      lucide.Trash,
														LabelFunc: func() string { return locales.ActionDelete(cx) },
														OnPress: func() {
															r := item()
															app.Bots.RemoveAccessRule(r.BotID, r.ID)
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
	}
}

func botGroupSenderDisplay(cx *core.Scope, senderType, senderName string) string {
	if senderType == "owner" || strings.EqualFold(strings.TrimSpace(senderName), "owner") {
		lang := strings.ToLower(i18n.Language(cx))
		if strings.HasPrefix(lang, "zh") {
			return "我"
		}
		if strings.HasPrefix(lang, "ja") {
			return "自分"
		}
		return "You"
	}
	return senderName
}

func botGroupRoutingLabel(cx *core.Scope, mode protocol.BotGroupRoutingMode) string {
	switch mode {
	case protocol.BotGroupRoutingAll:
		return locales.BotsGroupRoutingAll(cx)
	case protocol.BotGroupRoutingMentionOnly:
		return locales.BotsGroupRoutingMentionOnly(cx)
	default:
		return locales.BotsGroupRoutingLead(cx)
	}
}

type groupMentionChoice struct {
	Key    string
	Handle string
	Title  string
	Detail string
	IsAll  bool
}

func extractTrailingMentionQuery(text string) (prefix string, query string, ok bool) {
	if text == "" {
		return "", "", false
	}
	// Trailing whitespace ends the mention token.
	last := text[len(text)-1]
	if last == ' ' || last == '\t' || last == '\n' || last == '\r' {
		return "", "", false
	}
	idx := strings.LastIndexByte(text, '@')
	if idx < 0 {
		return "", "", false
	}
	if idx > 0 {
		prev := text[idx-1]
		if (prev >= 'a' && prev <= 'z') || (prev >= 'A' && prev <= 'Z') || (prev >= '0' && prev <= '9') || prev == '.' || prev == '_' || prev == '%' || prev == '+' || prev == '-' {
			return "", "", false
		}
	}
	token := text[idx+1:]
	if strings.ContainsAny(token, " \t\n\r") {
		return "", "", false
	}
	return text[:idx], strings.ToLower(token), true
}

func botGroupScreen(cx *core.Scope, app *state.AppState) core.Node {
	colors := ui.ColorsOf(cx)
	draft := core.NewSignal(cx, "")
	editMembersOpen := core.NewSignal(cx, false)
	replyTo := core.NewSignalFunc(cx, (*protocol.BotGroupMessage)(nil), nil)
	editName := core.NewSignal(cx, "")
	editDesc := core.NewSignal(cx, "")
	lastSyncedGroupID := ""

	cx.Effect(func() {
		g := app.Bots.SelectedGroup()
		if g == nil {
			lastSyncedGroupID = ""
			replyTo.Set(nil)
			return
		}
		if g.ID != lastSyncedGroupID {
			lastSyncedGroupID = g.ID
			editName.Set(g.Name)
			editDesc.Set(g.Description)
			replyTo.Set(nil)
		}
	})

	appendMention := func(handle string) {
		cur := strings.TrimRight(draft.GetUntracked(), " ")
		if cur == "" {
			draft.Set("@" + handle + " ")
		} else {
			draft.Set(cur + " @" + handle + " ")
		}
	}

	sendGroup := func() {
		g := app.Bots.SelectedGroup()
		txt := strings.TrimSpace(draft.GetUntracked())
		if g == nil || txt == "" {
			return
		}
		replyID := ""
		if rt := replyTo.GetUntracked(); rt != nil {
			replyID = rt.ID
		}
		app.Bots.SendGroupMessage(g.ID, txt, replyID)
		draft.Set("")
		replyTo.Set(nil)
	}

	updateGroup := func(mutate func(*protocol.BotGroup)) {
		g := app.Bots.SelectedGroup()
		if g == nil {
			return
		}
		cp := *g
		cp.MemberBotIDs = append([]string(nil), g.MemberBotIDs...)
		mutate(&cp)
		app.Bots.CreateGroup(cp)
	}

	toggleGroupMember := func(botID string) {
		updateGroup(func(cp *protocol.BotGroup) {
			if idx := slices.Index(cp.MemberBotIDs, botID); idx >= 0 {
				if len(cp.MemberBotIDs) <= 1 {
					return
				}
				cp.MemberBotIDs = slices.Delete(cp.MemberBotIDs, idx, idx+1)
				if cp.LeadBotID == botID {
					cp.LeadBotID = ""
				}
			} else {
				cp.MemberBotIDs = append(cp.MemberBotIDs, botID)
			}
		})
	}

	members := core.NewMemoFunc(cx, func() []protocol.Bot {
		g := app.Bots.SelectedGroup()
		if g == nil {
			return nil
		}
		all := app.Bots.Bots.Get()
		var out []protocol.Bot
		for _, id := range g.MemberBotIDs {
			for _, b := range all {
				if b.ID == id {
					out = append(out, b)
					break
				}
			}
		}
		return out
	}, nil)

	activeAgents := core.NewMemoFunc(cx, func() []protocol.AgentSnapshot {
		g := app.Bots.SelectedGroup()
		if g == nil {
			return nil
		}
		return app.Bots.GroupActiveAgents(g.ID)
	}, nil)

	mentionSuggestions := core.NewMemoFunc(cx, func() []groupMentionChoice {
		_, query, active := extractTrailingMentionQuery(draft.Get())
		if !active {
			return nil
		}
		var out []groupMentionChoice
		if query == "" || strings.Contains("all", query) || strings.Contains("everyone", query) {
			out = append(out, groupMentionChoice{
				Key:    "all",
				Handle: "all",
				Title:  locales.BotsGroupMentionAll(cx),
				Detail: locales.BotsGroupMentionAllDesc(cx),
				IsAll:  true,
			})
		}
		for _, m := range members.Get() {
			if m.Paused {
				continue
			}
			if query == "" || strings.Contains(strings.ToLower(m.Handle), query) || strings.Contains(strings.ToLower(m.Name), query) {
				out = append(out, groupMentionChoice{
					Key:    m.ID,
					Handle: m.Handle,
					Title:  fmt.Sprintf("%s (@%s)", m.Name, m.Handle),
					Detail: m.Purpose,
				})
			}
		}
		return out
	}, nil)

	applyMentionChoice := func(handle string) {
		prefix, _, ok := extractTrailingMentionQuery(draft.GetUntracked())
		if !ok {
			appendMention(handle)
			return
		}
		draft.Set(prefix + "@" + handle + " ")
	}

	botLabelForAgent := func(ag protocol.AgentSnapshot) (name, handle string) {
		bid := ""
		if ag.Labels != nil {
			bid = ag.Labels["kaji.bot_id"]
			handle = ag.Labels["kaji.bot_handle"]
		}
		for _, b := range app.Bots.Bots.Get() {
			if b.ID == bid {
				return b.Name, b.Handle
			}
		}
		if handle != "" {
			return handle, handle
		}
		return ag.Title, ""
	}

	latestTurnStream := func(agentID string) (text string, tools []protocol.TimelineItem) {
		rows := app.TimelineSignal(agentID).Get()
		if len(rows) == 0 {
			return "", nil
		}
		start := 0
		for i := len(rows) - 1; i >= 0; i-- {
			if rows[i].Item.Type == protocol.TimelineUserMessage {
				start = i + 1
				break
			}
		}
		var b strings.Builder
		for _, r := range rows[start:] {
			switch r.Item.Type {
			case protocol.TimelineAssistantMessage:
				b.WriteString(r.Item.Text)
			case protocol.TimelineToolCall:
				tools = append(tools, r.Item)
			}
		}
		if len(tools) > 3 {
			tools = tools[len(tools)-3:]
		}
		return strings.TrimSpace(b.String()), tools
	}

	return core.View{
		TestID: "bot-group-screen",
		Style:  core.Style{FlexGrow: 1, MinHeight: core.Pt(0), MinWidth: core.Pt(0)},
		Children: []core.Node{
			// Group Header
			core.View{
				Style: core.Style{Padding: core.Edges{Top: 14, Bottom: 12}, Borders: core.Edges{Bottom: 1}},
				StyleFunc: func() core.Style {
					return core.Style{BorderColors: core.EdgeColors{Bottom: colors.Line()}}
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(880), AlignSelf: core.AlignCenter, Padding: core.Edges{Right: 24, Left: 24}, Gap: 8},
						Children: []core.Node{
							core.View{
								Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 12},
								Children: []core.Node{
									core.View{
										Style: core.Style{Gap: 3, FlexGrow: 1, MinWidth: core.Pt(200)},
										Children: []core.Node{
											core.View{
												Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 8},
												Children: []core.Node{
													ui.Icon(lucide.Users, 18, colors.Accent),
													core.Text{
														TestID: "bot-group-header-name",
														ContentFunc: func() string {
															if g := app.Bots.SelectedGroup(); g != nil {
																return g.Name
															}
															return ""
														},
														Style:     core.Style{FontSize: 18, FontWeight: core.FontWeightSemibold},
														StyleFunc: ui.Colored(colors.Text),
													},
													ui.Badge{
														TestID: "bot-group-routing-badge",
														TextFunc: func() string {
															if g := app.Bots.SelectedGroup(); g != nil {
																return botGroupRoutingLabel(cx, g.EffectiveRoutingMode())
															}
															return ""
														},
													},
												},
											},
											core.Show{
												When: func() bool {
													g := app.Bots.SelectedGroup()
													return g != nil && strings.TrimSpace(g.Description) != ""
												},
												Then: func(cx *core.Scope) core.Node {
													return core.Text{
														ContentFunc: func() string {
															if g := app.Bots.SelectedGroup(); g != nil {
																return g.Description
															}
															return ""
														},
														MaxLines:  2,
														Style:     core.Style{FontSize: 12.5},
														StyleFunc: ui.Colored(colors.Muted),
													}
												},
											},
										},
									},
									core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexShrink: core.NoShrink},
										Children: []core.Node{
											core.Show{
												When: func() bool { return len(activeAgents.Get()) > 0 },
												Then: func(cx *core.Scope) core.Node {
													return ui.Button{
														TestID:   "bot-group-stop-btn",
														TextFunc: func() string { return locales.AgentStop(cx) },
														Variant:  ui.ButtonSecondary,
														Size:     ui.SizeSmall,
														OnPress: func() {
															if g := app.Bots.SelectedGroup(); g != nil {
																app.Bots.StopGroup(g.ID)
															}
														},
													}
												},
											},
											ui.Button{
												TestID:   "bot-group-edit-members-btn",
												Icon:     lucide.Settings,
												TextFunc: func() string { return locales.BotsGroupSettings(cx) },
												Variant:  ui.ButtonSecondary,
												Size:     ui.SizeSmall,
												OnPress:  func() { editMembersOpen.Update(func(v bool) bool { return !v }) },
											},
											ui.IconButton{
												TestID:    "bot-group-clear-btn",
												Icon:      lucide.RefreshCw,
												LabelFunc: func() string { return locales.BotsGroupClear(cx) },
												OnPress: func() {
													if g := app.Bots.SelectedGroup(); g != nil {
														app.Bots.ClearGroup(g.ID)
														replyTo.Set(nil)
													}
												},
											},
											ui.IconButton{
												TestID:    "bot-group-delete-btn",
												Icon:      lucide.Trash,
												LabelFunc: func() string { return locales.ActionDelete(cx) },
												OnPress: func() {
													if g := app.Bots.SelectedGroup(); g != nil {
														app.Bots.DeleteGroup(g.ID)
													}
												},
											},
										},
									},
								},
							},
							// Quick-mention member chip strip (@all + each member with live spinner & Lead marker)
							core.View{
								TestID: "bot-group-member-chips",
								Style:  core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 6},
								Children: []core.Node{
									base.Button{
										TestID:    "bot-group-mention-all",
										LabelFunc: func() string { return locales.BotsGroupMentionAll(cx) },
										OnPress:   func(core.PressEvent) { appendMention("all") },
										Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, Padding: core.Symmetric(3, 9), CornerRadius: 12, BorderWidth: 1},
										StyleFunc: func() core.Style {
											return core.Style{Background: colors.Surface(), BorderColor: colors.Line(), Color: colors.Accent()}
										},
										Children: []core.Node{
											core.Text{ContentFunc: func() string { return locales.BotsGroupMentionAll(cx) }, Style: core.Style{FontSize: 11.5, FontWeight: core.FontWeightSemibold}},
										},
									},
									core.Each(members.Get, func(b protocol.Bot) string { return b.ID },
										func(cx *core.Scope, item func() protocol.Bot, _ func() int) core.Node {
											b0 := item()
											isLead := func() bool {
												g := app.Bots.SelectedGroup()
												return g != nil && g.LeadBotID == item().ID
											}
											isActive := func() bool {
												g := app.Bots.SelectedGroup()
												return g != nil && app.Bots.IsGroupBotActive(g.ID, item().ID)
											}
											return base.Button{
												TestID: "bot-group-mention-" + b0.Handle,
												Label:  "@" + b0.Handle,
												OnPress: func(core.PressEvent) {
													appendMention(item().Handle)
												},
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 5, Padding: core.Symmetric(3, 9), CornerRadius: 12, BorderWidth: 1},
												StyleFunc: func() core.Style {
													if isActive() {
														return core.Style{Background: colors.Now().Selection, BorderColor: colors.Accent(), Color: colors.Text()}
													}
													return core.Style{Background: colors.Inset(), BorderColor: colors.Line(), Color: colors.Muted()}
												},
												Children: []core.Node{
													core.Show{
														When: isActive,
														Then: func(cx *core.Scope) core.Node { return ui.Spinner{Size: 10} },
													},
													core.Text{
														ContentFunc: func() string { return "@" + item().Handle },
														Style:       core.Style{FontSize: 11.5, FontWeight: core.FontWeightMedium},
													},
													core.Show{
														When: isLead,
														Then: func(cx *core.Scope) core.Node {
															return core.Text{
																ContentFunc: func() string { return locales.BotsGroupLeadBadge(cx) },
																Style:       core.Style{FontSize: 10, FontWeight: core.FontWeightSemibold},
																StyleFunc:   ui.Colored(colors.Accent),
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
				},
			},

			// Collapsible Group Settings & Members Panel
			core.Show{
				When: editMembersOpen.Get,
				Then: func(cx *core.Scope) core.Node {
					return core.View{
						TestID: "bot-group-members-panel",
						Style:  core.Style{Padding: core.Symmetric(14, 0), Borders: core.Edges{Bottom: 1}},
						StyleFunc: func() core.Style {
							return core.Style{Background: colors.Inset(), BorderColors: core.EdgeColors{Bottom: colors.Line()}}
						},
						Children: []core.Node{
							core.View{
								Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(880), AlignSelf: core.AlignCenter, Padding: core.Edges{Right: 24, Left: 24}, Gap: 12},
								Children: []core.Node{
									ui.FormSection{
										Children: []core.Node{
											core.View{
												Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 8, Padding: core.Symmetric(10, 14)},
												Children: []core.Node{
													core.View{
														Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(180)},
														Children: []core.Node{
															ui.Input{
																TestID:          "bot-group-settings-name",
																Value:           editName.Get,
																OnChange:        editName.Set,
																PlaceholderFunc: func() string { return locales.BotsFieldName(cx) },
															},
														},
													},
													core.View{
														Style: core.Style{FlexGrow: 2, MinWidth: core.Pt(220)},
														Children: []core.Node{
															ui.Input{
																TestID:          "bot-group-settings-desc",
																Value:           editDesc.Get,
																OnChange:        editDesc.Set,
																PlaceholderFunc: func() string { return locales.BotsFieldPurpose(cx) },
															},
														},
													},
													ui.Button{
														TestID:   "bot-group-settings-save",
														TextFunc: func() string { return locales.ActionSave(cx) },
														Variant:  ui.ButtonSecondary,
														Size:     ui.SizeSmall,
														OnPress: func() {
															name := strings.TrimSpace(editName.GetUntracked())
															if name == "" {
																return
															}
															updateGroup(func(cp *protocol.BotGroup) {
																cp.Name = name
																cp.Description = strings.TrimSpace(editDesc.GetUntracked())
															})
														},
													},
												},
											},
											ui.FormRow{
												TitleFunc: func() string { return locales.BotsGroupRoutingLabel(cx) },
												Control: ui.Select[string]{
													TestID: "bot-group-routing-select",
													Value: func() string {
														if g := app.Bots.SelectedGroup(); g != nil {
															return string(g.EffectiveRoutingMode())
														}
														return string(protocol.BotGroupRoutingLead)
													},
													OptionsFunc: func() []ui.Option[string] {
														return []ui.Option[string]{
															{Value: string(protocol.BotGroupRoutingLead), Label: locales.BotsGroupRoutingLead(cx)},
															{Value: string(protocol.BotGroupRoutingAll), Label: locales.BotsGroupRoutingAll(cx)},
															{Value: string(protocol.BotGroupRoutingMentionOnly), Label: locales.BotsGroupRoutingMentionOnly(cx)},
														}
													},
													OnChange: func(v string) {
														updateGroup(func(cp *protocol.BotGroup) {
															cp.RoutingMode = protocol.BotGroupRoutingMode(v)
														})
													},
												},
											},
											ui.FormRow{
												TitleFunc: func() string { return locales.BotsGroupLeadLabel(cx) },
												Control: ui.Select[string]{
													TestID: "bot-group-lead-select",
													Value: func() string {
														if g := app.Bots.SelectedGroup(); g != nil {
															return g.LeadBotID
														}
														return ""
													},
													OptionsFunc: func() []ui.Option[string] {
														opts := []ui.Option[string]{{Value: "", Label: locales.BotsGroupLeadAuto(cx)}}
														for _, m := range members.Get() {
															opts = append(opts, ui.Option[string]{Value: m.ID, Label: fmt.Sprintf("%s (@%s)", m.Name, m.Handle)})
														}
														return opts
													},
													OnChange: func(v string) {
														updateGroup(func(cp *protocol.BotGroup) {
															cp.LeadBotID = v
														})
													},
												},
											},
											ui.FormRow{
												TitleFunc: func() string { return locales.BotsGroupMaxHopsLabel(cx) },
												Control: ui.Select[string]{
													TestID: "bot-group-max-hops-select",
													Value: func() string {
														if g := app.Bots.SelectedGroup(); g != nil {
															if g.DisableAutoHandoff {
																return "0"
															}
															return strconv.Itoa(g.EffectiveMaxAutoHops())
														}
														return "4"
													},
													OptionsFunc: func() []ui.Option[string] {
														return []ui.Option[string]{
															{Value: "0", Label: locales.BotsGroupHandoffsOff(cx)},
															{Value: "2", Label: "2"},
															{Value: "4", Label: "4"},
															{Value: "6", Label: "6"},
															{Value: "8", Label: "8"},
														}
													},
													OnChange: func(v string) {
														updateGroup(func(cp *protocol.BotGroup) {
															if v == "0" {
																cp.DisableAutoHandoff = true
																cp.MaxAutoHops = 0
																return
															}
															cp.DisableAutoHandoff = false
															if n, err := strconv.Atoi(v); err == nil && n > 0 {
																cp.MaxAutoHops = n
															}
														})
													},
												},
											},
										},
									},
									core.Show{
										When: func() bool {
											g := app.Bots.SelectedGroup()
											return g != nil && strings.TrimSpace(g.Dir) != ""
										},
										Then: func(cx *core.Scope) core.Node {
											return core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Symmetric(6, 12), CornerRadius: 8, BorderWidth: 1, Gap: 8},
												StyleFunc: func() core.Style {
													return core.Style{Background: colors.Surface(), BorderColor: colors.Line()}
												},
												Children: []core.Node{
													core.Text{
														ContentFunc: func() string {
															if g := app.Bots.SelectedGroup(); g != nil {
																return locales.BotsGroupFolderLabel(cx) + ": " + g.Dir
															}
															return ""
														},
														MaxLines:  1,
														Style:     core.Style{FontSize: 11.5, FontFamily: ui.Mono, FlexGrow: 1, FlexShrink: core.Shrink(1)},
														StyleFunc: ui.Colored(colors.Muted),
													},
													ui.IconButton{
														TestID:    "bot-group-copy-dir",
														Icon:      lucide.Copy,
														LabelFunc: func() string { return locales.ActionCopy(cx) },
														OnPress: func() {
															if g := app.Bots.SelectedGroup(); g != nil && g.Dir != "" {
																cx.SetClipboard(g.Dir)
															}
														},
													},
												},
											}
										},
									},
									core.View{
										Style: core.Style{Gap: 6},
										Children: []core.Node{
											core.Text{
												ContentFunc: func() string { return locales.BotsGroupMembers(cx) },
												Style:       core.Style{FontSize: 12, FontWeight: core.FontWeightSemibold},
												StyleFunc:   ui.Colored(colors.Muted),
											},
											core.View{
												Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6},
												Children: []core.Node{
													core.Each(app.Bots.Bots.Get, func(b protocol.Bot) string { return b.ID },
														func(cx *core.Scope, item func() protocol.Bot, _ func() int) core.Node {
															b0 := item()
															inGroup := func() bool {
																g := app.Bots.SelectedGroup()
																return g != nil && slices.Contains(g.MemberBotIDs, item().ID)
															}
															return base.Button{
																TestID:    "bot-group-toggle-member-" + b0.Handle,
																LabelFunc: func() string { return "@" + item().Handle },
																OnPress:   func(core.PressEvent) { toggleGroupMember(item().ID) },
																Style:     core.Style{Padding: core.Symmetric(4, 10), CornerRadius: 12, BorderWidth: 1},
																StyleFunc: func() core.Style {
																	if inGroup() {
																		return core.Style{Background: colors.Now().Selection, BorderColor: colors.Accent(), Color: colors.Text()}
																	}
																	return core.Style{Background: colors.Surface(), BorderColor: colors.Line(), Color: colors.Muted()}
																},
																Children: []core.Node{
																	core.Text{
																		ContentFunc: func() string {
																			if inGroup() {
																				return "✓ @" + item().Handle
																			}
																			return "+ @" + item().Handle
																		},
																		Style: core.Style{FontSize: 12},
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

			// Shared Message Stream + Live Active Bot Turn Cards
			core.Scroll{
				Style: core.Style{FlexGrow: 1, MinHeight: core.Pt(0)},
				Children: []core.Node{
					core.View{
						TestID: "bot-group-messages",
						Style:  core.Style{Width: core.Pct(100), MaxWidth: core.Pt(880), AlignSelf: core.AlignCenter, Padding: core.Edges{Top: 18, Right: 24, Bottom: 24, Left: 24}, Gap: 12},
						Children: []core.Node{
							core.Show{
								When: func() bool { return len(app.Bots.GroupMessages.Get()) == 0 && len(activeAgents.Get()) == 0 },
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										Style: core.Style{Padding: core.Symmetric(28, 12), AlignItems: core.AlignCenter, Gap: 6},
										Children: []core.Node{
											ui.Icon(lucide.Users, 24, colors.Faint),
											core.Text{
												ContentFunc: func() string { return locales.BotsGroupEmpty(cx) },
												Style:       core.Style{FontSize: 13, TextAlign: core.TextAlignCenter, MaxWidth: core.Pt(480)},
												StyleFunc:   ui.Colored(colors.Muted),
											},
										},
									}
								},
								Else: func(cx *core.Scope) core.Node {
									return core.View{
										Style: core.Style{Gap: 10},
										Children: []core.Node{
											core.Each(app.Bots.GroupMessages.Get, func(m protocol.BotGroupMessage) string { return m.ID },
												func(cx *core.Scope, item func() protocol.BotGroupMessage, _ func() int) core.Node {
													m0 := item()
													isOwner := m0.SenderType == "owner"
													return core.View{
														TestID: "bot-group-msg-" + m0.ID,
														Style:  core.Style{Direction: core.Row, Padding: core.All(12), CornerRadius: 10, BorderWidth: 1, Gap: 10},
														StyleFunc: func() core.Style {
															if isOwner {
																return core.Style{Background: colors.Surface(), BorderColor: colors.Line()}
															}
															return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
														},
														Children: []core.Node{
															core.Show{
																When: func() bool { return isOwner },
																Then: func(cx *core.Scope) core.Node {
																	return core.View{
																		Style:     core.Style{Width: core.Pt(3), AlignSelf: core.AlignStretch, CornerRadius: 2, FlexShrink: core.NoShrink},
																		StyleFunc: func() core.Style { return core.Style{Background: colors.Accent()} },
																	}
																},
															},
															core.View{
																Style: core.Style{FlexGrow: 1, MinWidth: core.Pt(0), Gap: 6},
																Children: []core.Node{
																	core.View{
																		Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
																		Children: []core.Node{
																			core.View{
																				Style: core.Style{Direction: core.Row, Wrap: core.Wrap, AlignItems: core.AlignCenter, Gap: 6, FlexGrow: 1, MinWidth: core.Pt(0)},
																				Children: []core.Node{
																					core.Show{
																						When: func() bool { return !isOwner },
																						Then: func(cx *core.Scope) core.Node { return ui.Icon(lucide.Bot, 13, colors.Accent) },
																					},
																					core.Text{
																						ContentFunc: func() string { return botGroupSenderDisplay(cx, item().SenderType, item().SenderName) },
																						Style:       core.Style{FontSize: 12.5, FontWeight: core.FontWeightSemibold},
																						StyleFunc: func() core.Style {
																							if isOwner {
																								return core.Style{Color: colors.Text()}
																							}
																							return core.Style{Color: colors.Accent()}
																						},
																					},
																					core.Show{
																						When: func() bool { return item().SenderHandle != "" },
																						Then: func(cx *core.Scope) core.Node {
																							return core.Text{
																								ContentFunc: func() string { return "@" + item().SenderHandle },
																								Style:       core.Style{FontSize: 11.5},
																								StyleFunc:   ui.Colored(colors.Faint),
																							}
																						},
																					},
																					core.Show{
																						When: func() bool { return item().Provider != "" },
																						Then: func(cx *core.Scope) core.Node {
																							return core.Text{
																								ContentFunc: func() string {
																									m := item()
																									label := m.Provider
																									if p := app.ProviderByID(m.Provider); p != nil && p.Label != "" {
																										label = p.Label
																									}
																									if m.Model != "" {
																										return "· " + label + " / " + m.Model
																									}
																									return "· " + label
																								},
																								Style:     core.Style{FontSize: 11},
																								StyleFunc: ui.Colored(colors.Faint),
																							}
																						},
																					},
																					core.Show{
																						When: func() bool { return !item().CreatedAt.IsZero() },
																						Then: func(cx *core.Scope) core.Node {
																							return core.Text{
																								ContentFunc: func() string { return item().CreatedAt.Local().Format("15:04") },
																								Style:       core.Style{FontSize: 11},
																								StyleFunc:   ui.Colored(colors.Faint),
																							}
																						},
																					},
																				},
																			},
																			core.View{
																				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 4, FlexShrink: core.NoShrink},
																				Children: []core.Node{
																					ui.Button{
																						TestID:   "bot-group-reply-" + m0.ID,
																						TextFunc: func() string { return locales.BotsGroupReplyAction(cx) },
																						Variant:  ui.ButtonGhost,
																						Size:     ui.SizeSmall,
																						OnPress: func() {
																							cp := item()
																							replyTo.Set(&cp)
																						},
																					},
																					core.Show{
																						When: func() bool { return !isOwner && item().SenderID != "" },
																						Then: func(cx *core.Scope) core.Node {
																							return ui.Button{
																								TestID:   "bot-group-continue-" + m0.ID,
																								Icon:     lucide.ArrowRight,
																								TextFunc: func() string { return locales.BotsGroupContinueDirect(cx) },
																								Variant:  ui.ButtonGhost,
																								Size:     ui.SizeSmall,
																								OnPress: func() {
																									if g := app.Bots.SelectedGroup(); g != nil {
																										app.Bots.ContinueWithBot(g.ID, item().SenderID, "")
																									}
																								},
																							}
																						},
																					},
																				},
																			},
																		},
																	},
																	core.Show{
																		When: func() bool { return strings.TrimSpace(item().ReplyToSnippet) != "" },
																		Then: func(cx *core.Scope) core.Node {
																			return core.View{
																				Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Padding: core.Symmetric(5, 8), CornerRadius: 6, Gap: 8},
																				StyleFunc: func() core.Style {
																					return core.Style{Background: colors.Surface()}
																				},
																				Children: []core.Node{
																					core.View{
																						Style:     core.Style{Width: core.Pt(2), Height: core.Pt(14), CornerRadius: 1, FlexShrink: core.NoShrink},
																						StyleFunc: func() core.Style { return core.Style{Background: colors.Faint()} },
																					},
																					core.Text{
																						ContentFunc: func() string {
																							m := item()
																							if m.ReplyToSender != "" {
																								return locales.BotsGroupReplyingTo(cx) + " " + botGroupSenderDisplay(cx, "", m.ReplyToSender) + ": " + m.ReplyToSnippet
																							}
																							return m.ReplyToSnippet
																						},
																						MaxLines:  1,
																						Style:     core.Style{FontSize: 11.5, FlexGrow: 1, FlexShrink: core.Shrink(1)},
																						StyleFunc: ui.Colored(colors.Muted),
																					},
																				},
																			}
																		},
																	},
																	ui.TextView{
																		MarkdownFunc: func() string { return item().Content },
																		Selectable:   true,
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

							// Live Streaming Active Bot Turn Cards
							core.Show{
								When: func() bool { return len(activeAgents.Get()) > 0 },
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										TestID: "bot-group-live-turns",
										Style:  core.Style{Gap: 10},
										Children: []core.Node{
											core.Each(activeAgents.Get, func(ag protocol.AgentSnapshot) string { return ag.ID },
												func(cx *core.Scope, item func() protocol.AgentSnapshot, _ func() int) core.Node {
													ag0 := item()
													return core.View{
														TestID: "bot-group-live-" + ag0.ID,
														Style:  core.Style{Padding: core.All(12), CornerRadius: 10, BorderWidth: 1, Gap: 8},
														StyleFunc: func() core.Style {
															return core.Style{Background: colors.Inset(), BorderColor: colors.Accent()}
														},
														Children: []core.Node{
															core.View{
																Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
																Children: []core.Node{
																	core.View{
																		Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 7, FlexGrow: 1, MinWidth: core.Pt(0)},
																		Children: []core.Node{
																			ui.Icon(lucide.Bot, 14, colors.Accent),
																			core.Text{
																				ContentFunc: func() string {
																					name, _ := botLabelForAgent(item())
																					return name
																				},
																				Style:     core.Style{FontSize: 12.5, FontWeight: core.FontWeightSemibold},
																				StyleFunc: ui.Colored(colors.Accent),
																			},
																			core.Text{
																				ContentFunc: func() string {
																					_, handle := botLabelForAgent(item())
																					if handle != "" {
																						return "@" + handle
																					}
																					return ""
																				},
																				Style:     core.Style{FontSize: 11.5},
																				StyleFunc: ui.Colored(colors.Faint),
																			},
																			ui.Spinner{Size: 11},
																			core.Text{
																				ContentFunc: func() string { return locales.BotsGroupThinking(cx) },
																				Style:       core.Style{FontSize: 11.5},
																				StyleFunc:   ui.Colored(colors.Muted),
																			},
																		},
																	},
																	ui.Button{
																		TestID:   "bot-group-live-stop-" + ag0.ID,
																		TextFunc: func() string { return locales.AgentStop(cx) },
																		Variant:  ui.ButtonSecondary,
																		Size:     ui.SizeSmall,
																		OnPress:  func() { app.Bots.StopAgent(item().ID) },
																	},
																},
															},
															// Inline permission requests for this bot
															core.Show{
																When: func() bool { return len(item().PendingPermissions) > 0 },
																Then: func(cx *core.Scope) core.Node {
																	return core.View{
																		Style: core.Style{Gap: 6},
																		Children: []core.Node{
																			core.Each(func() []protocol.AgentPermissionRequest { return item().PendingPermissions },
																				func(p protocol.AgentPermissionRequest) string { return p.ID },
																				func(cx *core.Scope, pItem func() protocol.AgentPermissionRequest, _ func() int) core.Node {
																					p0 := pItem()
																					return core.View{
																						TestID: "bot-group-perm-" + p0.ID,
																						Style:  core.Style{Padding: core.All(10), CornerRadius: 8, BorderWidth: 1, Gap: 6},
																						StyleFunc: func() core.Style {
																							return core.Style{Background: colors.Surface(), BorderColor: colors.Accent()}
																						},
																						Children: []core.Node{
																							core.Text{
																								ContentFunc: func() string {
																									p := pItem()
																									if strings.TrimSpace(p.Command) != "" {
																										return p.ToolName + " · " + p.Command
																									}
																									if strings.TrimSpace(p.Description) != "" {
																										return p.ToolName + " · " + p.Description
																									}
																									return p.ToolName
																								},
																								Style:     core.Style{FontSize: 12, FontWeight: core.FontWeightMedium},
																								StyleFunc: ui.Colored(colors.Text),
																							},
																							core.View{
																								Style: core.Style{Direction: core.Row, Wrap: core.Wrap, Gap: 6},
																								Children: []core.Node{
																									ui.Button{
																										TestID:   "bot-group-perm-allow-" + p0.ID,
																										TextFunc: func() string { return locales.PermissionAllowOnce(cx) },
																										Variant:  ui.ButtonPrimary,
																										Size:     ui.SizeSmall,
																										OnPress:  func() { app.ResolvePermission(item().ID, pItem().ID, protocol.PermissionAllowOnce) },
																									},
																									ui.Button{
																										TestID:   "bot-group-perm-always-" + p0.ID,
																										TextFunc: func() string { return locales.PermissionAllowAlways(cx) },
																										Variant:  ui.ButtonSecondary,
																										Size:     ui.SizeSmall,
																										OnPress:  func() { app.ResolvePermission(item().ID, pItem().ID, protocol.PermissionAllowAlways) },
																									},
																									ui.Button{
																										TestID:   "bot-group-perm-deny-" + p0.ID,
																										TextFunc: func() string { return locales.PermissionDeny(cx) },
																										Variant:  ui.ButtonGhost,
																										Size:     ui.SizeSmall,
																										OnPress:  func() { app.DenyPermission(item().ID, pItem().ID, "") },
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
															// Recent tool call pills for this live turn
															core.Show{
																When: func() bool {
																	_, tools := latestTurnStream(item().ID)
																	return len(tools) > 0
																},
																Then: func(cx *core.Scope) core.Node {
																	return core.View{
																		Style: core.Style{Gap: 4},
																		Children: []core.Node{
																			core.Each(func() []protocol.TimelineItem {
																				_, tools := latestTurnStream(item().ID)
																				return tools
																			}, func(ti protocol.TimelineItem) string { return ti.ID },
																				func(cx *core.Scope, ti func() protocol.TimelineItem, _ func() int) core.Node {
																					return core.View{
																						Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, Padding: core.Symmetric(4, 8), CornerRadius: 6, BorderWidth: 1},
																						StyleFunc: func() core.Style {
																							return core.Style{Background: colors.Surface(), BorderColor: colors.Line()}
																						},
																						Children: []core.Node{
																							ui.Icon(lucide.Wrench, 11, colors.Faint),
																							core.Text{
																								ContentFunc: func() string {
																									t := ti()
																									if t.ToolStatus != "" {
																										return t.ToolName + " · " + string(t.ToolStatus)
																									}
																									return t.ToolName
																								},
																								MaxLines:  1,
																								Style:     core.Style{FontSize: 11.5, FontFamily: ui.Mono},
																								StyleFunc: ui.Colored(colors.Muted),
																							},
																						},
																					}
																				}),
																		},
																	}
																},
															},
															// Live streaming Markdown output
															core.Show{
																When: func() bool {
																	txt, _ := latestTurnStream(item().ID)
																	return txt != ""
																},
																Then: func(cx *core.Scope) core.Node {
																	return ui.TextView{
																		MarkdownFunc: func() string {
																			txt, _ := latestTurnStream(item().ID)
																			return txt
																		},
																		Selectable: true,
																	}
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

			// Unified Bottom Composer Area with @mention Autocomplete Popup & Reply Banner
			core.View{
				Style: core.Style{Padding: core.Edges{Top: 10, Bottom: 16}, Borders: core.Edges{Top: 1}},
				StyleFunc: func() core.Style {
					return core.Style{BorderColors: core.EdgeColors{Top: colors.Line()}}
				},
				Children: []core.Node{
					core.View{
						Style: core.Style{Width: core.Pct(100), MaxWidth: core.Pt(880), AlignSelf: core.AlignCenter, Padding: core.Edges{Right: 24, Left: 24}, Gap: 8},
						Children: []core.Node{
							// Live @mention picker popup when typing @
							core.Show{
								When: func() bool { return len(mentionSuggestions.Get()) > 0 },
								Then: func(cx *core.Scope) core.Node {
									return core.View{
										TestID: "bot-group-mention-popup",
										Style:  core.Style{Padding: core.All(6), CornerRadius: 10, BorderWidth: 1, Gap: 4},
										StyleFunc: func() core.Style {
											return core.Style{Background: colors.Surface(), BorderColor: colors.Line()}
										},
										Children: []core.Node{
											core.Each(mentionSuggestions.Get, func(o groupMentionChoice) string { return o.Key },
												func(cx *core.Scope, item func() groupMentionChoice, _ func() int) core.Node {
													o0 := item()
													return base.Button{
														TestID:    "bot-group-mention-opt-" + o0.Handle,
														LabelFunc: func() string { return item().Title },
														OnPress:   func(core.PressEvent) { applyMentionChoice(item().Handle) },
														Style:     core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Symmetric(6, 10), CornerRadius: 7, Gap: 10},
														StyleFunc: func() core.Style {
															return core.Style{Background: colors.Inset(), Color: colors.Text()}
														},
														Children: []core.Node{
															core.View{
																Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexShrink: core.NoShrink},
																Children: []core.Node{
																	core.Show{
																		When: func() bool { return item().IsAll },
																		Then: func(cx *core.Scope) core.Node { return ui.Icon(lucide.Users, 13, colors.Accent) },
																		Else: func(cx *core.Scope) core.Node { return ui.Icon(lucide.Bot, 13, colors.Accent) },
																	},
																	core.Text{
																		ContentFunc: func() string { return item().Title },
																		Style:       core.Style{FontSize: 12.5, FontWeight: core.FontWeightMedium},
																	},
																},
															},
															core.Show{
																When: func() bool { return strings.TrimSpace(item().Detail) != "" },
																Then: func(cx *core.Scope) core.Node {
																	return core.Text{
																		ContentFunc: func() string { return item().Detail },
																		MaxLines:    1,
																		Style:       core.Style{FontSize: 11.5, FlexGrow: 1, FlexShrink: core.Shrink(1), TextAlign: core.TextAlignEnd},
																		StyleFunc:   ui.Colored(colors.Faint),
																	}
																},
															},
														},
													}
												}),
										},
									}
								},
							},
							// Unified bordered composer card (matching Bot Home)
							core.View{
								Style: core.Style{Padding: core.All(10), CornerRadius: 10, BorderWidth: 1, Gap: 8},
								StyleFunc: func() core.Style {
									return core.Style{Background: colors.Inset(), BorderColor: colors.Line()}
								},
								Children: []core.Node{
									core.Show{
										When: func() bool { return replyTo.Get() != nil },
										Then: func(cx *core.Scope) core.Node {
											return core.View{
												TestID: "bot-group-reply-banner",
												Style:  core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Padding: core.Symmetric(5, 8), CornerRadius: 6, Gap: 8},
												StyleFunc: func() core.Style {
													return core.Style{Background: colors.Surface()}
												},
												Children: []core.Node{
													core.View{
														Style:     core.Style{Width: core.Pt(3), Height: core.Pt(16), CornerRadius: 2, FlexShrink: core.NoShrink},
														StyleFunc: func() core.Style { return core.Style{Background: colors.Accent()} },
													},
													core.Text{
														ContentFunc: func() string {
															rt := replyTo.Get()
															if rt == nil {
																return ""
															}
															return locales.BotsGroupReplyingTo(cx) + " " + botGroupSenderDisplay(cx, rt.SenderType, rt.SenderName) + ": " + protocol.PreviewText(protocol.PlainMarkdown(rt.Content))
														},
														MaxLines:  1,
														Style:     core.Style{FontSize: 12, FlexGrow: 1, FlexShrink: core.Shrink(1)},
														StyleFunc: ui.Colored(colors.Muted),
													},
													ui.IconButton{
														TestID:    "bot-group-reply-clear",
														Icon:      lucide.X,
														LabelFunc: func() string { return locales.ActionCancel(cx) },
														OnPress:   func() { replyTo.Set(nil) },
													},
												},
											}
										},
									},
									ui.Input{
										TestID:          "bot-group-composer",
										Value:           draft.Get,
										OnChange:        draft.Set,
										OnSubmit:        func(string) { sendGroup() },
										PlaceholderFunc: func() string { return locales.BotsGroupComposerPlaceholder(cx) },
									},
									core.View{
										Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, JustifyContent: core.JustifySpaceBetween, Gap: 8},
										Children: []core.Node{
											core.Text{
												ContentFunc: func() string {
													if g := app.Bots.SelectedGroup(); g != nil {
														return botGroupRoutingLabel(cx, g.EffectiveRoutingMode())
													}
													return ""
												},
												Style:     core.Style{FontSize: 11.5},
												StyleFunc: ui.Colored(colors.Faint),
											},
											core.View{
												Style: core.Style{Direction: core.Row, AlignItems: core.AlignCenter, Gap: 6, FlexShrink: core.NoShrink},
												Children: []core.Node{
													ui.Button{
														TestID:   "bot-group-send-btn",
														TextFunc: func() string { return locales.BotsSendChat(cx) },
														Variant:  ui.ButtonPrimary,
														Size:     ui.SizeSmall,
														OnPress:  sendGroup,
													},
												},
											},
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
